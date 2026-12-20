#if os(macOS)
import Darwin
import Foundation
import Testing
@testable import AgentKit

/// 맥 앱 서버 모드의 설정 만들기·로컬 소켓(ADR-028).
@Suite(.timeLimit(.minutes(1))) struct ServerSetupTests {
    private let secret = "fake-hermes-key-for-test"

    private func home(env: String?, cli: Bool = true) throws -> URL {
        let home = FileManager.default.temporaryDirectory.appending(path: "antee-setup-\(UUID().uuidString)")
        if let env {
            try FileManager.default.createDirectory(at: home.appending(path: ".hermes"), withIntermediateDirectories: true)
            try env.write(to: home.appending(path: ".hermes/.env"), atomically: true, encoding: .utf8)
        }
        if cli {
            let bin = home.appending(path: ".local/bin")
            try FileManager.default.createDirectory(at: bin, withIntermediateDirectories: true)
            FileManager.default.createFile(atPath: bin.appending(path: "hermes").path(), contents: Data(), attributes: [.posixPermissions: 0o755])
        }
        return home
    }

    private func remove(_ urls: URL...) { for u in urls { try? FileManager.default.removeItem(at: u) } }

    private func perm(_ url: URL) throws -> Int {
        try #require(FileManager.default.attributesOfItem(atPath: url.path(percentEncoded: false))[.posixPermissions] as? Int)
    }

    @Test func parseEnv() {
        let env = ServerSetup.parseEnv("""
        # 주석
        export API_SERVER_ENABLED=true
        API_SERVER_KEY="quoted value"
        API_SERVER_PORT=9000 # 포트
        BROKEN
        EMPTY=
        """)
        #expect(env == ["API_SERVER_ENABLED": "true", "API_SERVER_KEY": "quoted value", "API_SERVER_PORT": "9000", "EMPTY": ""])
    }

    @Test func parseEnvQuotesAndEdgeCases() {
        let env = ServerSetup.parseEnv("A=\"abc\" # 주석\r\nexport\tB=v\r\nC='x # y'\nD=\"q\\\"e\\nf\"\nE=\"abc\" junk\nF=\"open\nG=a#b\n")
        #expect(env["A"] == "abc") // 닫는 따옴표 뒤 주석은 값이 아니다(따옴표까지 키로 복사하지 않음)
        #expect(env["B"] == "v") // export + 탭, CRLF
        #expect(env["C"] == "x # y")
        #expect(env["D"] == "q\"e\nf") // 큰따옴표 안 \" \n 풀기
        #expect(env["E"] == nil && env["F"] == nil) // 닫는 따옴표 뒤 쓰레기·닫지 않은 따옴표는 줄을 버린다
        #expect(env["G"] == "a#b") // 공백 없는 #은 값의 일부
    }

    @Test func checkStates() throws {
        let cases: [(String?, Bool, ServerSetup.Check?)] = [
            (nil, true, .hermesNotFound),
            ("API_SERVER_KEY=\(secret)", true, .apiServerOff),
            ("API_SERVER_ENABLED=true", true, .apiServerOff),
            ("API_SERVER_ENABLED=true\nAPI_SERVER_KEY=k\nAPI_SERVER_HOST=0.0.0.0", true, .notLoopback("0.0.0.0")),
            ("API_SERVER_ENABLED=true\nAPI_SERVER_KEY=k", false, nil), // hermesCLIMissing(경로)
            ("API_SERVER_ENABLED=1\nAPI_SERVER_KEY=k\nAPI_SERVER_PORT=9000", true, .ready(port: 9000)),
        ]
        for (env, cli, want) in cases {
            let h = try home(env: env, cli: cli)
            defer { remove(h) }
            let got = ServerSetup(home: h).check()
            if let want { #expect(got == want) } else if case .hermesCLIMissing = got {} else { Issue.record("hermes CLI 없이 \(got)") }
        }
    }

    @Test func writeConfigMakesPrivateFiles() throws {
        let h = try home(env: "API_SERVER_ENABLED=true\nAPI_SERVER_KEY=\(secret)")
        defer { remove(h) }
        let setup = ServerSetup(home: h)
        try setup.writeConfig()
        #expect(setup.check() == .configured)
        #expect(throws: ServerSetup.SetupError.alreadyConfigured) { try setup.writeConfig() } // 있는 설정은 덮어쓰지 않는다
        #expect(try String(contentsOf: setup.keyURL, encoding: .utf8) == secret + "\n")
        #expect(try perm(setup.keyURL) == 0o600) // 커넥터 readKey가 그룹·다른 사용자 권한을 거절한다
        #expect(try perm(setup.configURL) == 0o600)
        #expect(try perm(setup.anteeHome) == 0o700)
        #expect(try perm(setup.keyURL.deletingLastPathComponent()) == 0o700)
        let config = try String(contentsOf: setup.configURL, encoding: .utf8)
        #expect(config.contains("\"base_url\" : \"http://127.0.0.1:8642\""))
        #expect(config.contains("\"api_key_file\" : \"secrets/hermes.key\""))
        #expect(!config.contains(secret)) // 설정에는 키 파일 경로만
    }

    @Test func writeConfigRefusesWhenNotReady() throws {
        let h = try home(env: "API_SERVER_ENABLED=false\nAPI_SERVER_KEY=\(secret)")
        defer { remove(h) }
        let setup = ServerSetup(home: h)
        #expect(throws: ServerSetup.SetupError.notReady) { try setup.writeConfig() }
        #expect(!FileManager.default.fileExists(atPath: setup.configURL.path()))
    }

    @Test func writeConfigKeepsDifferentKeyFile() throws {
        let h = try home(env: "API_SERVER_ENABLED=true\nAPI_SERVER_KEY=\(secret)")
        defer { remove(h) }
        let setup = ServerSetup(home: h)
        try FileManager.default.createDirectory(at: setup.keyURL.deletingLastPathComponent(), withIntermediateDirectories: true)
        try "other-key\n".write(to: setup.keyURL, atomically: true, encoding: .utf8)
        #expect(throws: ServerSetup.SetupError.keyFileExists) { try setup.writeConfig() }
        #expect(try String(contentsOf: setup.keyURL, encoding: .utf8) == "other-key\n")
        #expect(!FileManager.default.fileExists(atPath: setup.configURL.path()))
        // 지난 시도가 남긴 같은 키 파일이면 이어서 설정을 만든다.
        try (secret + "\n").write(to: setup.keyURL, atomically: true, encoding: .utf8)
        try setup.writeConfig()
        #expect(setup.check() == .configured)
    }

    /// Swift 생성기는 문자열 enum을 String으로 두므로 손으로 적은 값이 스키마 enum과 같은지 본다.
    @Test func localStateValuesMatchSchema() throws {
        let schema = URL(filePath: #filePath).deletingLastPathComponent()
            .appending(path: "../../../../../../proto/schema/local.schema.json").standardized
        struct Schema: Decodable { struct P: Decodable { struct S: Decodable { let `enum`: [String] }; let state: S }; let properties: P }
        let s = try JSONDecoder().decode(Schema.self, from: Data(contentsOf: schema))
        #expect(s.properties.state.enum == LocalStateValue.all)
    }

    @Test func serverStateMapping() {
        #expect(ServerState(LocalReply(state: "needs-login", authUrl: "https://login.tailscale.com/a/x", devices: 0))
            == .needsLogin(URL(string: "https://login.tailscale.com/a/x")!))
        #expect(ServerState(LocalReply(state: "needs-login", authUrl: "https://evil.example/a/x", devices: 0)) == .starting)
        #expect(ServerState(LocalReply(state: "running", host: "antee.tail1.ts.net", devices: 2)) == .running(host: "antee.tail1.ts.net", devices: 2))
        #expect(ServerState(LocalReply(state: "running", host: "evil.example", devices: 2)) == .starting)
        #expect(ServerState(LocalReply(state: "needs-machine-auth", devices: 0)) == .needsMachineAuth)
    }

    /// 커넥터 소켓 흉내: 요청 한 줄을 읽고 정해 둔 응답을 쓰고 닫는다(Go servePairing과 같은 순서).
    @Test func askRoundTrip() async throws {
        let dir = "/tmp/antee-\(UUID().uuidString.prefix(8))" // 소켓 경로 104바이트 제한: temporaryDirectory는 길다
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(atPath: dir) }
        let path = dir + "/c.sock"
        let server = try listenUnix(path)
        defer { close(server) }
        let replies = [#"{"state":"running","host":"antee.tail1.ts.net","devices":1,"link":"antee://pair?host=antee.tail1.ts.net&token=T"}"#,
                       #"{"state":"starting","devices":0,"error":"커넥터가 아직 tailnet에 연결되지 않음"}"#]
        let got = Thread.detachNewThreadWithResult { serve(server, replies: replies) }

        let r = try await LocalConnector.ask("pair", socketPath: path)
        #expect(r.link == "antee://pair?host=antee.tail1.ts.net&token=T")
        await #expect(throws: LocalConnectorError.rejected("커넥터가 아직 tailnet에 연결되지 않음")) {
            try await LocalConnector.ask("pair", socketPath: path)
        }
        #expect(await got.value == ["pair", "pair"])
        await #expect(throws: LocalConnectorError.notRunning) { try await LocalConnector.ask("state", socketPath: dir + "/none.sock") }
    }
}

private func listenUnix(_ path: String) throws -> Int32 {
    let fd = socket(AF_UNIX, SOCK_STREAM, 0)
    var addr = sockaddr_un()
    addr.sun_family = sa_family_t(AF_UNIX)
    withUnsafeMutableBytes(of: &addr.sun_path) { $0.copyBytes(from: Array(path.utf8)) }
    let ok = withUnsafePointer(to: &addr) {
        $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { bind(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
    }
    guard ok == 0, listen(fd, 4) == 0 else { throw POSIXError(.EADDRINUSE) }
    return fd
}

private func serve(_ server: Int32, replies: [String]) -> [String] {
    var requests: [String] = []
    for reply in replies {
        let c = accept(server, nil, nil)
        var buf = [UInt8](repeating: 0, count: 64)
        let n = read(c, &buf, buf.count)
        requests.append(String(decoding: buf[..<max(n, 0)], as: UTF8.self).trimmingCharacters(in: .newlines))
        let out = Array((reply + "\n").utf8)
        _ = write(c, out, out.count)
        close(c)
    }
    return requests
}

private extension Thread {
    /// 막히는 accept를 협력 스레드 풀 밖에서 돌린다(풀 스레드를 막으면 같은 테스트의 ask가 굶을 수 있다).
    static func detachNewThreadWithResult<T: Sendable>(_ body: @escaping @Sendable () -> T) -> Task<T, Never> {
        let (stream, cont) = AsyncStream.makeStream(of: T.self)
        Thread.detachNewThread { cont.yield(body()); cont.finish() }
        return Task { for await v in stream { return v }; fatalError("스레드가 값 없이 끝남") }
    }
}
#endif
