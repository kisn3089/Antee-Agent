// 손으로 쓴 파일. 커넥터 스트림 연결·재연결(PROTOCOL.md §2 "커넥터→앱", DESIGN.md §8.7).
import Foundation

public enum ConnectionState: Sendable, Equatable {
    case connecting
    /// 스트림이 열림. 앱은 이때 오프라인 큐를 비운다(`Outbox.flush`).
    case connected
    /// 끊김. `retryIn` 뒤에 다시 붙는다.
    case waiting(retryIn: Duration)
    /// 403: 기기가 해제됨. 다시 붙지 않는다(다시 페어링해야 함).
    case unpaired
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

/// 커넥터 스트림을 끊기지 않게 유지한다. 마지막 SSE id를 기억해 다시 붙을 때 `Last-Event-ID`로 보낸다.
public struct Connection: Sendable {
    public let transport: any ConnectorTransport
    public var backoff: Backoff

    public init(transport: any ConnectorTransport, backoff: Backoff = Backoff()) {
        self.transport = transport
        self.backoff = backoff
    }

    /// 상태 변화와 받은 봉투를 순서대로 내보낸다. 403이면 `.unpaired`를 내고 끝난다.
    /// 시퀀스를 그만 읽으면(for await를 도는 Task 취소, 화면 이탈) 재연결 루프와 HTTP 연결도 끝난다.
    /// 읽을 수 없는 봉투(디코딩 실패)는 건너뛴다: 같은 순번을 다시 받아도 같으므로 멈추는 것보다 낫다.
    public func events() -> AsyncStream<ConnectionEvent> {
        let transport = transport, backoff = backoff
        return AsyncStream { continuation in
            let loop = Task {
                var lastEventID: String?
                var attempt = 0
                while !Task.isCancelled {
                    continuation.yield(.state(.connecting))
                    do {
                        let items = try await transport.openStream(lastEventID: lastEventID)
                        attempt = 0
                        continuation.yield(.state(.connected))
                        for try await item in items {
                            if let id = item.id { lastEventID = id }
                            if let env = try? JSONDecoder().decode(Envelope.self, from: item.data) {
                                continuation.yield(.frame(env))
                            }
                        }
                    } catch ConnectorError.forbidden {
                        continuation.yield(.state(.unpaired))
                        break
                    } catch {
                        // 그 밖의 에러(5xx·네트워크·취소)는 아래에서 기다렸다 다시 붙거나, 취소면 끝난다.
                    }
                    if Task.isCancelled { break }
                    let delay = backoff.delay(attempt: attempt)
                    attempt += 1
                    continuation.yield(.state(.waiting(retryIn: delay)))
                    do { try await Task.sleep(for: delay) } catch { break } // 취소되면 sleep이 바로 던진다
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in loop.cancel() }
        }
    }
}
