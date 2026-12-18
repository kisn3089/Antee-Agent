// 앱에 내장한 tailnet 노드(ADR-025). TailscaleKit을 쓰는 코드는 이 파일에만 둔다:
// AgentKit은 TailscaleKit 없이 macOS `swift test`로 돌아야 하고, 노드는 iOS 앱 프로세스 하나에서만 산다(위젯·NSE는 참가하지 않음).
import AgentKit
import Foundation
import TailscaleKit
import UIKit

/// 노드 수명: 시작 → 로그인 단계 조회 → 연결되면 노드를 거치는 URLSession을 내준다. 시스템 Tailscale 앱(VPN)은 쓰지 않는다.
/// 노드 개인 키가 든 상태 폴더는 로그를 남기지 않고(logger nil) 백업에서 뺀다.
@MainActor @Observable
final class Tailnet {
    private(set) var login: TailnetLogin = .starting
    /// 연결된 뒤에만 있다. 모든 커넥터 요청은 이 세션으로 보낸다(127.0.0.1 SOCKS5 → 내장 노드).
    private(set) var session: URLSession?
    private(set) var failed = false

    @ObservationIgnored private var node: TailscaleNode?
    @ObservationIgnored private var task: Task<Void, Never>?

    func start() {
        guard task == nil else { return }
        task = Task { await run() }
    }

    /// 일시정지된 앱의 127.0.0.1 리스너는 iOS가 회수하고, TailscaleKit은 그 주소를 캐시해 다시 열지 않는다(`loopback()`).
    /// 그래서 백그라운드에서 돌아오면 노드를 새로 만든다. 상태 폴더가 남아 있어 다시 로그인하지 않는다.
    func restart() async {
        await stop()
        start()
    }

    /// 상태 폴더(노드 키)를 지우고 새 노드로 다시 로그인 화면부터 시작한다.
    /// shortcut: Tailscale 관리 콘솔에는 이 기기가 오프라인으로 남는다(TailscaleKit의 LocalAPI logout이 public이 아님). 콘솔에서 지우거나, 공개되면 호출로 바꾼다.
    func logout() async {
        await stop()
        try? FileManager.default.removeItem(at: Self.stateDir)
        start()
    }

    /// `down()`은 쓰지 않는다(업스트림 이슈 #21005: 실제로는 up을 부름). close로 끝낸다.
    private func stop() async {
        task?.cancel()
        task = nil
        session?.invalidateAndCancel()
        session = nil
        login = .starting
        failed = false
        if let node { try? await node.close() }
        node = nil
    }

    private func run() async {
        do {
            let config = Configuration(hostName: Self.hostName, path: try Self.prepareStateDir().path(percentEncoded: false),
                                       authKey: nil, // 인증 키를 쓰지 않는다: 앱 안 브라우저 로그인만(ADR-025)
                                       controlURL: kDefaultControlURL, ephemeral: false) // ephemeral이면 재시작마다 다시 로그인해야 한다
            // 노드 시작은 디스크·네트워크를 만지는 동기 C 호출이라 메인 스레드 밖에서 한다. TailscaleNode는 actor라 넘겨받아도 안전(Sendable).
            let node = try await Task.detached { try TailscaleNode(config: config, logger: nil) }.value
            guard !Task.isCancelled else { try? await node.close(); return }
            self.node = node
            // 로그인 주소·단계는 statusJSON을 1초마다 읽어 얻는다. IPN 버스 long-poll은 조용한 tailnet에서 60초마다 끊겨(#21220)
            // 재구독 코드가 필요하고, statusJSON은 loopback이 회수돼도 동작한다.
            while true {
                let status = try await node.statusJSON()
                try Task.checkCancellation() // 기다리는 사이 stop()이 불렸으면 그 뒤 상태를 덮어쓰지 않는다
                login = try TailnetLogin(statusJSON: status)
                if login == .running { break }
                try await Task.sleep(for: .seconds(1))
            }
            let (sessionConfig, _) = try await URLSessionConfiguration.tailscaleSession(node)
            try Task.checkCancellation()
            session = URLSession(configuration: sessionConfig)
        } catch is CancellationError {
        } catch {
            failed = true // 오류 내용(경로 등)은 화면·로그에 내지 않는다
        }
    }

    /// Tailscale이 같은 이름을 자동으로 구분한다(antee-iphone-1 …). UIDevice.name은 entitlement 없이는 "iPhone"뿐이라 쓰지 않는다.
    private static var hostName: String { UIDevice.current.userInterfaceIdiom == .pad ? "antee-ipad" : "antee-iphone" }

    private static let stateDir = URL.applicationSupportDirectory.appending(path: "tailscale", directoryHint: .isDirectory)

    /// 노드 개인 키가 든다(비밀). 기기 잠금 후 첫 해제 전에는 읽을 수 없게 하고(안의 새 파일은 폴더의 보호 등급을 물려받음),
    /// iCloud·기기 백업에 넣지 않는다(다른 기기에서 복원되면 같은 노드 키를 두 기기가 쓰게 된다).
    private static func prepareStateDir() throws -> URL {
        try FileManager.default.createDirectory(at: stateDir, withIntermediateDirectories: true,
                                                attributes: [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication])
        var dir = stateDir
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try dir.setResourceValues(values)
        return dir
    }
}
