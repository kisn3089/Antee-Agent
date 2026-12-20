// 손으로 쓴 파일. 커넥터 스트림 연결·재연결(PROTOCOL.md §2 "커넥터→앱", DESIGN.md §8.7).
import Foundation
import os

public enum ConnectionState: Sendable, Equatable {
    case connecting
    /// 스트림이 열림. 앱은 이때 오프라인 큐를 비운다(`Outbox.flush`).
    case connected
    /// 끊김. `retryIn` 뒤에 다시 붙는다.
    case waiting(retryIn: Duration)
    /// 403: 기기가 해제됨. 다시 붙지 않는다(다시 페어링해야 함).
    case unpaired

    /// 이 상태가 되면 hello로 연결을 다시 확인해야 하는가: 스트림이 (다시) 열렸거나 기기가 해제됨.
    /// 직전 상태로 고르지 않는다: 다시 붙을 때는 늘 waiting → connecting → connected라 connected 직전은 waiting이 아니다.
    public var needsCheck: Bool { self == .connected || self == .unpaired }
}

public enum ConnectionEvent: Sendable, Equatable {
    case state(ConnectionState)
    case frame(Envelope)
}

/// 재연결 대기 시간: base × 2^시도, 상한 cap. 연결이 열리면 처음부터 다시 센다.
public struct Backoff: Sendable {
    public var base: Duration
    public var cap: Duration

    public init(base: Duration = .seconds(1), cap: Duration = .seconds(30)) {
        self.base = base
        self.cap = cap
    }

    func delay(attempt: Int) -> Duration { min(cap, base * (1 << min(attempt, 20))) } // 시프트 넘침 방지로 20에서 멈춤
}

/// 마지막으로 받은 SSE id(커넥터 순번). `Connection`을 새로 만들어도(노드를 다시 만들어 세션이 바뀔 때 등) 같은 커서를 넘기면
/// 끊긴 지점부터 이어 받는다. 커서 없이 새로 붙으면 커넥터는 welcome + 스냅숏만 보내 그 사이 대화 이벤트를 놓친다.
/// final class + 잠금: 여러 Task가 함께 읽고 쓰는 값이라 참조 하나를 잠금으로 지킨다(Sendable).
public final class StreamCursor: Sendable {
    private let value = OSAllocatedUnfairLock<String?>(initialState: nil)
    public init() {}
    public var lastEventID: String? {
        get { value.withLock { $0 } }
        set { value.withLock { $0 = newValue } }
    }
}

/// 커넥터 스트림을 끊기지 않게 유지한다. 마지막 SSE id를 `cursor`에 기억해 다시 붙을 때 `Last-Event-ID`로 보낸다.
public struct Connection: Sendable {
    public let transport: any ConnectorTransport
    public var backoff: Backoff
    public let cursor: StreamCursor

    public init(transport: any ConnectorTransport, backoff: Backoff = Backoff(), cursor: StreamCursor = StreamCursor()) {
        self.transport = transport
        self.backoff = backoff
        self.cursor = cursor
    }

    /// 상태 변화와 받은 봉투를 순서대로 내보낸다. 403이면 `.unpaired`를 내고 끝난다.
    /// 당기는(pull) 방식이라 소비자가 다음 이벤트를 달라고 할 때만 스트림에서 읽는다(버퍼에 쌓지 않아 TCP 배압이 걸린다).
    /// 시퀀스를 그만 읽으면(for await를 도는 Task 취소, 화면 이탈) 재연결과 HTTP 연결도 끝난다.
    /// 읽을 수 없는 봉투(디코딩 실패)는 건너뛴다: 같은 순번을 다시 받아도 같으므로 멈추는 것보다 낫다.
    public func events() -> AsyncStream<ConnectionEvent> {
        let loop = ReconnectLoop(transport: transport, backoff: backoff, cursor: cursor)
        return AsyncStream { await loop.next() }
    }
}

/// 재연결 상태 기계. `next()`를 부를 때마다 다음 이벤트 하나를 돌려준다.
/// @unchecked Sendable: AsyncStream(unfolding:)은 produce를 한 번에 하나씩만 부르므로(동시 소비자 없음) 이 상태를 동시에 만지지 않는다.
private final class ReconnectLoop: @unchecked Sendable {
    private enum Phase {
        case open                                              // 다음에 스트림을 연다
        case read(AsyncThrowingStream<StreamItem, any Error>.AsyncIterator)
        case wait(Duration)                                    // 기다렸다가 다시 연다
        case done
    }

    private let transport: any ConnectorTransport
    private let backoff: Backoff
    private var phase = Phase.open
    private let cursor: StreamCursor
    private var attempt = 0
    private var announced = false // .connecting을 이번 시도에 이미 알렸는가

    init(transport: any ConnectorTransport, backoff: Backoff, cursor: StreamCursor) {
        self.transport = transport
        self.backoff = backoff
        self.cursor = cursor
    }

    func next() async -> ConnectionEvent? {
        while true {
            if Task.isCancelled { phase = .done }
            switch phase {
            case .done:
                return nil
            case .open:
                if !announced {
                    announced = true
                    return .state(.connecting)
                }
                announced = false
                do {
                    phase = .read(try await transport.openStream(lastEventID: cursor.lastEventID).makeAsyncIterator())
                    return .state(.connected)
                } catch ConnectorError.forbidden {
                    phase = .done
                    return .state(.unpaired)
                } catch {
                    return waitBeforeRetry() // 5xx·네트워크·주소 오류는 기다렸다 다시. 취소면 위에서 끝난다
                }
            case .read(var items):
                do {
                    if let item = try await items.next() {
                        phase = .read(items)
                        attempt = 0 // 첫 이벤트를 받은 뒤에야 초기화: 열자마자 끊기는 반복이 최소 대기로 폭주하지 않게
                        if let id = item.id { cursor.lastEventID = id }
                        if let env = try? JSONDecoder().decode(Envelope.self, from: item.data) { return .frame(env) }
                        continue
                    }
                } catch ConnectorError.forbidden {
                    phase = .done
                    return .state(.unpaired)
                } catch {}
                if Task.isCancelled { continue }
                return waitBeforeRetry()
            case .wait(let delay):
                do { try await Task.sleep(for: delay) } catch { phase = .done; continue } // 취소되면 sleep이 바로 던진다
                phase = .open
            }
        }
    }

    private func waitBeforeRetry() -> ConnectionEvent? {
        if Task.isCancelled { phase = .done; return nil }
        let delay = backoff.delay(attempt: attempt)
        attempt += 1
        phase = .wait(delay)
        return .state(.waiting(retryIn: delay))
    }
}
