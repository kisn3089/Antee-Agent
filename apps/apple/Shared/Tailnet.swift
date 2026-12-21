// 앱에 내장한 tailnet 노드(ADR-025). TailscaleKit을 쓰는 코드는 이 파일에만 둔다:
// AgentKit은 TailscaleKit 없이 macOS `swift test`로 돌아야 하고, 노드는 앱 프로세스 하나에서만 산다(위젯·NSE는 참가하지 않음).
// iOS 앱과 macOS 앱(클라이언트 모드, ADR-028)이 함께 쓴다. 플랫폼 차이는 호스트 이름과 상태 폴더 위치·보호뿐이다.
import AgentKit
import Foundation
import TailscaleKit
#if os(iOS)
import UIKit
#endif

/// 노드 수명: 시작 → 로그인 단계 조회 → 연결되면 노드를 거치는 URLSession을 내준다. 시스템 Tailscale 앱(VPN)은 쓰지 않는다.
/// 노드 키가 든 상태 폴더는 백업에서 뺀다. 로거를 넘기지 않아(nil) 앱 로그에 남기지 않고,
/// Tailscale 로그 서버 업로드(logtail)는 빌드 태그 `ts_omit_logtail`로 바이너리에서 뺐다(build-tailscalekit.sh).
@MainActor @Observable
final class Tailnet {
    private(set) var login: TailnetLogin = .starting
    /// 연결된 뒤에만 있다. 모든 커넥터 요청은 이 세션으로 보낸다(127.0.0.1 SOCKS5 → 내장 노드).
    private(set) var session: URLSession?
    private(set) var failed = false
    /// 이 노드의 StableNodeID(커넥터 `devices.json`의 `nodeId`와 같은 값). 연결된 뒤에만 있다.
    private(set) var nodeID: String?
    /// 로그인했는지. 화면은 이 값으로 로그인 화면을 고르고, 세션은 노드를 다시 만드는 동안 잠깐 nil일 수 있다.
    /// 앱을 다시 켰을 때 로그인 화면이 번쩍이지 않게 저장해 둔다. 노드가 NeedsLogin을 알리면 false로 돌아간다.
    private(set) var loggedIn = UserDefaults.standard.bool(forKey: Tailnet.loggedInKey)
    private static let loggedInKey = "antee.tailnet.loggedIn"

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

    /// tailnet 로그아웃(LocalAPI `POST /localapi/v0/logout`: 노드 키를 만료시키고 로그인 정보를 지운다).
    /// 상태 폴더는 지우지 않는다: 그 안의 머신 키가 남아야 같은 계정으로 다시 로그인했을 때 같은 노드(StableNodeID)로 잡혀
    /// 커넥터의 페어링 기록이 그대로 맞는다(ADR-025). 실패하면(연결 끊김 등) 로그인 상태를 그대로 두고 던진다.
    func logout() async throws {
        guard let node else { throw URLError(.notConnectedToInternet) }
        try await Self.localAPILogout(node)
        setLoggedIn(false)
        // tsnet은 시작할 때만 대화형 로그인을 연다. 새 노드로 다시 시작해야 로그인 주소가 나온다.
        await restart()
    }

    /// `down()`은 쓰지 않는다(업스트림 이슈 #21005: 실제로는 up을 부름). close로 끝낸다.
    private func stop() async {
        task?.cancel()
        task = nil
        session?.invalidateAndCancel()
        session = nil
        nodeID = nil
        login = .starting
        failed = false
        // close를 기다리는 사이 다른 호출이 끼어들어도(재진입) 같은 노드를 두 번 닫거나 새 노드를 지우지 않게 먼저 비운다.
        let old = node
        node = nil
        try? await old?.close()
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
                switch login {
                case .running:
                    setLoggedIn(true)
                    nodeID = TailnetLogin.nodeID(statusJSON: status)
                case .needsLogin, .needsMachineAuth: setLoggedIn(false) // 키 만료·다른 기기에서 복원 등
                case .starting: break
                }
                if login == .running { break }
                try await Task.sleep(for: .seconds(1))
            }
            let (sessionConfig, _) = try await URLSessionConfiguration.tailscaleSession(node)
            try Task.checkCancellation()
            session = URLSession(configuration: sessionConfig)
        } catch {
            // 취소된 옛 작업이 새 노드의 상태를 덮지 않게. 오류 내용(경로 등)은 화면·로그에 내지 않는다.
            if !Task.isCancelled && !(error is CancellationError) { failed = true }
        }
    }

    private func setLoggedIn(_ value: Bool) {
        loggedIn = value
        UserDefaults.standard.set(value, forKey: Self.loggedInKey)
    }

    /// TailscaleKit `LocalAPIClient.logout()`은 internal이라, 같은 요청(LocalAPIClient.basicAuthURLRequest와 같은 모양)을 직접 보낸다.
    /// LocalAPI는 노드가 연 127.0.0.1 루프백 리스너에서 받고, 자격 증명은 노드가 실행마다 만든 localAPIKey다(밖으로 내지 않음).
    private static func localAPILogout(_ node: TailscaleNode) async throws {
        let (config, loopback) = try await URLSessionConfiguration.tailscaleSession(node)
        guard let ip = loopback.ip, let port = loopback.port,
              let url = URL(string: "http://\(ip):\(port)/localapi/v0/logout") else { throw URLError(.badURL) }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("Basic " + Data("tsnet:\(loopback.localAPIKey)".utf8).base64EncodedString(), forHTTPHeaderField: "Authorization")
        req.setValue("localapi", forHTTPHeaderField: "Sec-Tailscale")
        let session = URLSession(configuration: config)
        defer { session.finishTasksAndInvalidate() }
        let (_, response) = try await session.data(for: req)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else { throw URLError(.badServerResponse) }
    }

    #if os(iOS)
    /// Tailscale이 같은 이름을 자동으로 구분한다(antee-iphone-1 …). UIDevice.name은 entitlement 없이는 "iPhone"뿐이라 쓰지 않는다.
    private static var hostName: String { UIDevice.current.userInterfaceIdiom == .pad ? "antee-ipad" : "antee-iphone" }

    private static let stateDir = URL.applicationSupportDirectory.appending(path: "tailscale", directoryHint: .isDirectory)
    #else
    /// 서버 맥의 커넥터 노드(기본 `antee`)와 겹치지 않는 이름.
    private static let hostName = "antee-mac"

    /// macOS 앱은 샌드박스가 없어(ADR-028) Application Support가 모든 앱이 함께 쓰는 폴더다. 번들 ID 폴더 안에 둔다.
    /// 커넥터 노드 상태(~/.antee/tsnet)와는 다른 폴더라, 서버를 켠 맥에서도 두 노드가 섞이지 않는다.
    private static let stateDir = URL.applicationSupportDirectory
        .appending(path: Bundle.main.bundleIdentifier ?? "com.antee.mac", directoryHint: .isDirectory)
        .appending(path: "tailscale", directoryHint: .isDirectory)
    #endif

    /// 노드 개인 키가 든다(비밀). 기기 잠금 후 첫 해제 전에는 읽을 수 없게 하고(안의 새 파일은 폴더의 보호 등급을 물려받음),
    /// iCloud·기기 백업에 넣지 않는다(다른 기기에서 복원되면 같은 노드 키를 두 기기가 쓰게 된다).
    /// macOS에는 파일 보호 등급이 없어 대신 0700으로 다른 사용자를 막는다(Time Machine 백업 제외는 같다).
    private static func prepareStateDir() throws -> URL {
        #if os(iOS)
        try FileManager.default.createDirectory(at: stateDir, withIntermediateDirectories: true,
                                                attributes: [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication])
        #else
        try FileManager.default.createDirectory(at: stateDir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: stateDir.path(percentEncoded: false))
        #endif
        var dir = stateDir
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try dir.setResourceValues(values)
        return dir
    }
}
