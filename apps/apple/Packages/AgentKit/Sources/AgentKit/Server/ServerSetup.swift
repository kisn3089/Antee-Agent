// 손으로 쓴 파일. 맥 앱에서 서버를 처음 켤 때 커넥터 설정을 만드는 최소 경로(ADR-028).
// Hermes 설정은 읽기만 한다: API 서버를 켜는 등 Hermes 설정을 고치는 일은 `antee setup`(P1.5, ADR-017)의 몫이다.
#if os(macOS)
import Darwin
import Foundation

/// 커넥터 설정 폴더(~/.antee)와 Hermes(~/.hermes)를 본다. 앱 번들 LaunchAgent는 셸 환경 변수를 받지 않으므로
/// ANTEE_HOME·HERMES_HOME은 보지 않고 홈 폴더 기본 위치만 쓴다(커넥터도 변수가 없으면 같은 위치를 쓴다).
public struct ServerSetup: Sendable {
    public let anteeHome: URL
    let hermesEnv: URL
    let hermesBin: URL

    public init(home: URL = FileManager.default.homeDirectoryForCurrentUser) {
        anteeHome = home.appending(path: ".antee", directoryHint: .isDirectory)
        hermesEnv = home.appending(path: ".hermes/.env")
        hermesBin = home.appending(path: ".local/bin/hermes") // 커넥터 hermes_bin 기본값(킬 스위치용)
    }

    public var socketPath: String { anteeHome.appending(path: "run/connector.sock").path(percentEncoded: false) }
    public var logURL: URL { anteeHome.appending(path: "connector.log") }
    var configURL: URL { anteeHome.appending(path: "connector.json") }
    var keyURL: URL { anteeHome.appending(path: "secrets/hermes.key") } // DESIGN.md §5.1·ADR-017 위치

    public enum Check: Sendable, Equatable {
        /// connector.json이 있다. 앱은 이미 있는 설정을 고치지 않는다.
        case configured
        /// 설정을 만들 수 있다(동의를 받은 뒤 `writeConfig`).
        case ready(port: Int)
        case hermesNotFound
        /// API_SERVER_ENABLED가 켜져 있지 않거나 API_SERVER_KEY가 없다.
        case apiServerOff
        /// API_SERVER_HOST가 루프백이 아니다(ADR-017: 설치를 멈춘다).
        case notLoopback(String)
        case hermesCLIMissing(String)
    }

    public func check() -> Check {
        if FileManager.default.fileExists(atPath: configURL.path(percentEncoded: false)) { return .configured }
        return hermesAPI().check
    }

    /// 동의를 받은 뒤에만 부른다. 키는 메모리에서 0600 파일로만 옮기고 화면·로그·인자에 내지 않는다(ADR-017).
    /// 키 파일을 먼저 쓰고 connector.json을 나중에 쓴다: connector.json이 "설정 끝"의 표시라 중간에 실패해도 다시 시도할 수 있다.
    public func writeConfig() throws {
        let api = hermesAPI()
        guard case .ready(let port) = api.check, let key = api.key else { throw CocoaError(.fileReadNoPermission) }
        try makePrivateDir(anteeHome)
        try makePrivateDir(keyURL.deletingLastPathComponent())
        try writePrivate(Data((key + "\n").utf8), to: keyURL)
        struct Agent: Encodable {
            let id = "hermes", kind = "hermes"
            let base_url: String, api_key_file: String, hermes_bin: String
        }
        struct Config: Encodable { let agents: [Agent] }
        let config = Config(agents: [Agent(base_url: "http://127.0.0.1:\(port)", api_key_file: "secrets/hermes.key",
                                           hermes_bin: hermesBin.path(percentEncoded: false))])
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        try writePrivate(try encoder.encode(config), to: configURL)
    }

    /// .env를 읽어 상태와(준비됐으면) 키를 돌려준다. 키는 이 구조체 밖으로 공개하지 않는다.
    private func hermesAPI() -> (check: Check, key: String?) {
        guard let text = try? String(contentsOf: hermesEnv, encoding: .utf8) else { return (.hermesNotFound, nil) }
        let env = Self.parseEnv(text)
        guard ["true", "1", "yes"].contains(env["API_SERVER_ENABLED"]?.lowercased() ?? ""),
              let key = env["API_SERVER_KEY"], !key.isEmpty else { return (.apiServerOff, nil) }
        let host = env["API_SERVER_HOST"] ?? "127.0.0.1"
        guard ["127.0.0.1", "localhost", "::1"].contains(host) else { return (.notLoopback(host), nil) }
        guard let port = Int(env["API_SERVER_PORT"] ?? "8642"), (1...65535).contains(port) else { return (.apiServerOff, nil) }
        // shortcut: hermes CLI는 설치 스크립트 위치(~/.local/bin)만 찾는다. 다른 위치 설치가 생기면 PATH 후보를 더 본다.
        guard FileManager.default.isExecutableFile(atPath: hermesBin.path(percentEncoded: false)) else {
            return (.hermesCLIMissing(hermesBin.path(percentEncoded: false)), nil)
        }
        return (.ready(port: port), key)
    }

    /// dotenv 한 줄 `KEY=value`. `export ` 앞머리, 따옴표로 감싼 값, 따옴표 없는 값 뒤의 ` #주석`을 처리한다.
    static func parseEnv(_ text: String) -> [String: String] {
        var env: [String: String] = [:]
        for raw in text.split(whereSeparator: \.isNewline) {
            var line = raw.trimmingCharacters(in: .whitespaces)
            if line.isEmpty || line.hasPrefix("#") { continue }
            if line.hasPrefix("export ") { line.removeFirst("export ".count) }
            guard let eq = line.firstIndex(of: "=") else { continue }
            let key = line[..<eq].trimmingCharacters(in: .whitespaces)
            var value = line[line.index(after: eq)...].trimmingCharacters(in: .whitespaces)
            if let q = value.first, q == "\"" || q == "'", value.count >= 2, value.last == q {
                value = String(value.dropFirst().dropLast())
            } else if let hash = value.range(of: " #") {
                value = value[..<hash.lowerBound].trimmingCharacters(in: .whitespaces)
            }
            env[key] = value
        }
        return env
    }

    /// 0700 폴더. 이미 있던 폴더도 0700으로 고친다(노드 키·소켓·키 파일이 들어간다).
    private func makePrivateDir(_ url: URL) throws {
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: url.path(percentEncoded: false))
    }

    /// 처음부터 0600으로 만든 임시 파일에 쓰고 rename한다. 다른 권한으로 잠깐이라도 열려 있는 순간이 없다
    /// (FileManager.createFile은 만든 뒤 권한을 바꿀 수 있어 쓰지 않는다). O_NOFOLLOW: 임시 경로가 심볼릭 링크면 따라가지 않는다.
    private func writePrivate(_ data: Data, to url: URL) throws {
        let path = url.path(percentEncoded: false)
        let tmp = path + ".tmp"
        unlink(tmp)
        let fd = open(tmp, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0o600)
        guard fd >= 0 else { throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }
        let written = data.withUnsafeBytes { write(fd, $0.baseAddress, $0.count) }
        let synced = fsync(fd) == 0
        close(fd)
        guard written == data.count, synced, rename(tmp, path) == 0 else {
            unlink(tmp)
            throw POSIXError(.EIO)
        }
    }
}
#endif
