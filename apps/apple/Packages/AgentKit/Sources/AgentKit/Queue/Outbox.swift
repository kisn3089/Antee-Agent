// 손으로 쓴 파일. 앱 → 커넥터 오프라인 큐(DESIGN.md ADR-021, PROTOCOL.md §2 "앱→커넥터").
import Foundation
import os
#if os(macOS)
import Security
#endif

/// App Group 컨테이너의 `outbox/`에 봉투 하나당 파일 하나(`<시각>-<봉투 id>.json`)를 두는 큐.
///
/// 여러 프로세스(앱·위젯·NSE·App Intents)가 같은 폴더를 잠금 없이 함께 쓴다:
/// - 넣기: 임시 파일에 끝까지 쓰고 fsync한 뒤 rename한다. rename은 원자적이라 다른 프로세스는 반쯤 쓴 파일을 보지 못한다.
///   프로세스마다 서로 다른 이름만 만드므로 쓰기끼리 부딪히지 않는다.
/// - 비우기: 이름순으로 보내고 2xx를 받은 파일만 지운다. 두 프로세스가 같은 파일을 함께 보내도
///   커넥터가 봉투 id로 멱등 처리하고, 이미 지워진 파일은 건너뛴다.
/// 워치는 이 큐를 직접 쓰지 않는다: 아이폰이 WCSession으로 받은 봉투를 `enqueue`한다(ADR-021).
public struct Outbox: Sendable {
    public let directory: URL

    /// `container`: App Group 컨테이너(FileManager.containerURL(forSecurityApplicationGroupIdentifier:)). 그 안에 outbox/를 만든다.
    public init(container: URL) throws {
        directory = container.appending(path: "outbox", directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        removeStaleTemps()
    }

    /// 쓰다가 프로세스가 죽어 남은 `.tmp`(봉투 전문이 들어 있을 수 있음)를 지운다. 1분 넘은 것만: 다른 프로세스가 지금 쓰는 것은 건드리지 않는다.
    /// 삭제는 덮어쓰기가 아니다(APFS·데이터 보호에 맡김).
    private func removeStaleTemps() {
        let fm = FileManager.default
        let old = Date.now.addingTimeInterval(-60)
        for name in (try? fm.contentsOfDirectory(atPath: directory.path)) ?? [] where name.hasPrefix(".") && name.hasSuffix(".tmp") {
            let url = directory.appending(path: name)
            if let at = try? fm.attributesOfItem(atPath: url.path)[.modificationDate] as? Date, at < old { try? fm.removeItem(at: url) }
        }
    }

    /// 큐를 통째로 비운다(쓰다 남은 `.tmp` 포함). 페어링 해제 때 부른다: 사용자가 이 커넥터를 버렸으니 보내지 못한 봉투도 버린다.
    public func removeAll() {
        let fm = FileManager.default
        for name in (try? fm.contentsOfDirectory(atPath: directory.path)) ?? [] { try? fm.removeItem(at: directory.appending(path: name)) }
    }

    /// 아직 보내지 않은 봉투들(이름순 = 보낼 순서). 앱이 다시 켜졌을 때 큐에 남은 것을 화면 상태에 되살리는 데 쓴다. 읽지 못한 파일은 건너뛴다.
    public func pendingFrames() -> [Envelope] {
        pendingNames().compactMap { try? JSONDecoder().decode(Envelope.self, from: Data(contentsOf: directory.appending(path: $0))) }
    }

    /// 앱들이 함께 쓸 App Group id. entitlement는 서명 설정 때 켠다(ADR-024).
    public static let appGroup = "group.com.antee"

    /// 큐를 둘 컨테이너: App Group을 쓸 수 있으면 그것, 아니면 이 앱의 Application Support/<번들 id>.
    /// 쓸 수 있는지는 디스크를 건드려 보지 않고 정한다(macOS의 다른 앱 데이터 접근 묻기·실행마다 위치가 바뀌는 일을 피한다):
    /// iOS는 entitlement가 없으면 경로가 nil, macOS는 entitlement가 없어도 경로를 주므로 자기 entitlement에 appGroup이 있는지 본다.
    /// shortcut: App Group entitlement가 없는 빌드(ADR-024 서명 전, 개인 팀 서명)는 앱 폴더에 쌓여 위젯·NSE·App Intents와 나눌 수 없다.
    /// entitlement를 켠 빌드를 내기 전에 앱 폴더 outbox/에 남은 파일을 App Group으로 옮기는 처리를 먼저 넣는다(안 그러면 보내지 못한 봉투가 버려진다).
    public static func defaultContainer() throws -> URL {
        let group = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup)
        #if os(macOS)
        return try container(groupURL: group, entitled: hasAppGroupEntitlement())
        #else
        return try container(groupURL: group, entitled: true)
        #endif
    }

    static func container(groupURL: URL?, entitled: Bool) throws -> URL {
        if entitled, let groupURL { return groupURL }
        // 번들 id 폴더: 샌드박스 밖 macOS에서는 Application Support가 모든 앱의 공용 폴더라 outbox/가 섞이지 않게 한다.
        return try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
            .appending(path: Bundle.main.bundleIdentifier ?? "antee", directoryHint: .isDirectory)
    }

    #if os(macOS)
    /// 이 프로세스 서명의 `com.apple.security.application-groups`에 appGroup이 있는가.
    private static func hasAppGroupEntitlement() -> Bool {
        guard let task = SecTaskCreateFromSelf(nil),
              let groups = SecTaskCopyValueForEntitlement(task, "com.apple.security.application-groups" as CFString, nil) as? [String]
        else { return false }
        return groups.contains(appGroup)
    }
    #endif

    /// 봉투를 큐에 넣는다. 돌아오면 디스크에 있다(프로세스가 죽어도 남는다).
    /// 봉투 id는 파일 이름이 되므로 영문·숫자·`-`·`_`·`.`만 받는다(`/`·`..`로 폴더 밖에 쓰지 못하게). UUID는 통과한다.
    public func enqueue(_ frame: Envelope) throws {
        guard Self.isSafeID(frame.id) else { throw CocoaError(.fileWriteInvalidFileName) }
        let data = try JSONEncoder().encode(frame)
        let fm = FileManager.default
        let tmp = directory.appending(path: ".\(UUID().uuidString).tmp") // 점으로 시작: 비우기가 보지 않는다
        guard fm.createFile(atPath: tmp.path, contents: nil) else { throw CocoaError(.fileWriteUnknown) }
        do {
            let handle = try FileHandle(forWritingTo: tmp)
            defer { try? handle.close() }
            try handle.write(contentsOf: data)
            // fsync. 프로세스 크래시에는 안전하다. 전원 차단까지는 보장하지 않는다: Darwin fsync는 디스크 캐시를 비우지 않고(F_FULLFSYNC 아님)
            // 폴더 fsync도 하지 않는다. shortcut: 전원 차단 내구성이 필요해지면 F_FULLFSYNC + 폴더 fsync를 넣는다.
            try handle.synchronize()
            // 이름에 시각을 앞세워 이름순 = 넣은 순서. 같은 프로세스 안에서는 단조 증가, 프로세스 사이는 벽시계 기준(대략 순서).
            let name = String(format: "%020llu-%@.json", Self.nextStamp(), frame.id)
            try fm.moveItem(at: tmp, to: directory.appending(path: name)) // 같은 볼륨 안이라 rename(2)
        } catch {
            try? fm.removeItem(at: tmp)
            throw error
        }
        // 쓰다가 프로세스가 죽어 남은 .tmp는 비우기가 무시하고, 다음 init이 1분 넘은 것을 지운다(removeStaleTemps).
    }

    /// 큐를 이름순으로 보낸다. 2xx와 프레임 4xx(`.rejected`: 400·413·422)는 지우고,
    /// 403·그 밖의 4xx(`.misconfigured`: 421 등)·5xx·연결 실패에서 멈춘다(남은 파일은 다음 비우기에).
    /// 예외: 대화 저장이 필요한 프레임(`run.start`·`thread.update`·`soul.*`)이 500(커넥터는 살아 있지만 저장하지 못함, PROTOCOL.md §6B·§6C)이면
    /// 그것과 뒤의 같은 종류는 남겨 두고, 저장이 필요 없는 프레임(중단·승인 응답·정지)은 먼저 보낸다. 대화 저장소 장애가 정지 버튼을 막지 않게.
    /// - 남겨 둔 것끼리는 순서를 지킨다(뒤의 `run.start`가 앞의 것을 앞지르지 않음).
    /// - `agent.halt`가 남겨 둔 `run.start`를 앞질러도 된다: 커넥터가 정지보다 먼저 보낸·받은 `run.start`를 재개 뒤에도
    ///   실행하지 않는다(PROTOCOL.md §6B "정지 전 지시"). 판단은 커넥터 한 곳에서 한다.
    /// - `run.cancel`·승인 응답은 상태 레코드의 runId·approvalId에 답하므로 그 실행의 `run.start`는 이미 처리되었다. 앞지를 수 없다.
    /// 403(해제됨)도 파일을 남긴다: 다시 페어링하면 보낼 수 있고, 버리는 것은 사용자가 정한다(앱의 "페어링 해제"가 `removeAll`로 버린다. 로그아웃은 남긴다).
    /// 409(킬 스위치 중 거절 등, 지금은 조회에서만 옴)도 프레임 탓이 아니므로 지우지 않고 멈춘다.
    /// 재연결(`ConnectionState.connected`)·앱 활성화·새로 넣은 직후에 부른다. 겹쳐 불러도 된다.
    public func flush(via transport: some ConnectorTransport) async -> FlushResult {
        var result = FlushResult()
        let fm = FileManager.default
        var held: [(url: URL, frame: Envelope)] = [] // 500으로 남겨 둔 대화 저장 프레임
        for name in pendingNames() {
            let url = directory.appending(path: name)
            let data: Data
            do { data = try Data(contentsOf: url) } catch {
                if !fm.fileExists(atPath: url.path) { continue } // 다른 프로세스가 이미 보내고 지움
                break // 잠긴 기기 등 지금 못 읽음: 순서를 지키려고 여기서 멈추고 다음에 다시
            }
            guard let frame = try? JSONDecoder().decode(Envelope.self, from: data) else {
                try? fm.removeItem(at: url) // 원자 저장이라 생기지 않아야 하지만, 생기면 큐를 막지 않게 버리고 알린다
                result.rejected.append(Rejection(frame: nil, error: nil))
                continue
            }
            let type = frame.body["type"]
            let isSoul = if case .string(let t)? = type { t.hasPrefix("soul.") } else { false } // 진행을 커넥터 DB에 저장한다(§6C)
            let needsStore = type == .string("run.start") || type == .string("thread.update") || isSoul
            if needsStore, !held.isEmpty {
                held.append((url, frame)) // 앞에 남겨 둔 것보다 먼저 보내지 않는다
                continue
            }
            do {
                _ = try await transport.send(frame)
                try? fm.removeItem(at: url) // 이미 없으면(다른 프로세스가 지움) 그대로 둔다
                result.sent += 1
            } catch let error as ConnectorError {
                if case .rejected(409, _) = error {
                    result.stopped = error
                    break
                }
                if case .rejected = error {
                    try? fm.removeItem(at: url)
                    result.rejected.append(Rejection(frame: frame, error: error))
                    continue
                }
                if needsStore, case .unavailable(status: 500?) = error {
                    held.append((url, frame))
                    result.stopped = error // 백오프로 다시 비운다
                    continue
                }
                result.stopped = error
                break
            } catch {
                break // 취소
            }
        }
        return result
    }

    /// 아직 보내지 않은 봉투 id들(파일 이름 `<시각 20자리>-<id>.json`에서).
    public var pendingIDs: Set<String> {
        Set(pendingNames().map { String($0.dropFirst(21).dropLast(5)) })
    }

    /// 아직 보내지 않은 파일 수(화면의 "보내는 중 n개" 표시용).
    public var pendingCount: Int { pendingNames().count }

    private func pendingNames() -> [String] {
        let names = (try? FileManager.default.contentsOfDirectory(atPath: directory.path)) ?? []
        return names.filter { $0.hasSuffix(".json") && !$0.hasPrefix(".") }.sorted()
    }

    static func isSafeID(_ id: String) -> Bool {
        !id.isEmpty && id.utf8.count <= 128 && id != "." && id != ".."
            && id.unicodeScalars.allSatisfy { $0.isASCII && ($0.properties.isAlphabetic || ("0"..."9").contains($0) || "-_.".unicodeScalars.contains($0)) }
    }

    /// 마이크로초 벽시계. 같은 프로세스 안에서 같은 값이 두 번 나오지 않게 직전 값 + 1 이상으로 올린다.
    /// OSAllocatedUnfairLock: 여러 스레드가 함께 쓰는 값을 지키는 가벼운 잠금(Swift 6에서 Sendable로 인정됨).
    private static let lastStamp = OSAllocatedUnfairLock(initialState: UInt64(0))
    private static func nextStamp() -> UInt64 {
        lastStamp.withLock { last in
            last = max(last + 1, UInt64(Date.now.timeIntervalSince1970 * 1_000_000))
            return last
        }
    }
}

public struct FlushResult: Sendable, Equatable {
    /// 2xx를 받아 지운 수.
    public var sent = 0
    /// 영구 실패라 지운 것들. 앱이 사용자에게 알린다(PROTOCOL.md §2: 4xx는 재시도하지 않고 알림).
    public var rejected: [Rejection] = []
    /// 멈춘 이유: `.forbidden`(해제됨), `.misconfigured`(주소·버전 안 맞음), `.unavailable`(나중에 다시). nil이면 끝까지 갔거나 취소됨.
    public var stopped: ConnectorError?
}

public struct Rejection: Sendable, Equatable {
    /// 보내려던 봉투. nil이면 큐 파일을 읽을 수 없어 버린 것.
    public let frame: Envelope?
    /// 커넥터의 거절(`.rejected`). nil이면 큐 파일을 읽을 수 없어 버린 것.
    public let error: ConnectorError?
}
