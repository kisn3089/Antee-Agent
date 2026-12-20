// 손으로 쓴 파일. 맥 앱 서버 화면이 같은 맥·같은 계정에서 도는 커넥터에 묻는 로컬 소켓 클라이언트(ADR-028, PROTOCOL.md §2 "로컬 소켓").
// 소켓은 커넥터 설정 폴더 run/connector.sock(0600, 폴더 0700)이라 같은 macOS 계정만 연결할 수 있다.
#if os(macOS)
import Darwin
import Foundation

public enum LocalConnectorError: Error, Equatable {
    /// 소켓이 없거나 받지 않는다: 커넥터가 꺼져 있거나 시작 전에 실패했다(connector.log를 본다).
    case notRunning
    /// 커넥터가 요청을 거절했다(예: 로그인 전 pair). 문구는 커넥터가 준 것.
    case rejected(String)
    case invalidResponse
}

/// 커넥터 상태를 화면 단계로 바꾼 것. 로그인 주소는 `TailnetLogin`과 같은 규칙(https + login.tailscale.com)일 때만 받는다.
public enum ServerState: Sendable, Equatable {
    case starting
    case needsLogin(URL)
    case needsMachineAuth
    case running(host: String, devices: Int)

    public init(_ reply: LocalReply) {
        switch reply.state {
        case LocalStateValue.needsLogin:
            if let url = reply.authUrl.flatMap(URL.init(string:)), url.scheme == "https", url.host() == TailnetLogin.loginHost {
                self = .needsLogin(url)
            } else {
                self = .starting
            }
        case LocalStateValue.needsMachineAuth: self = .needsMachineAuth
        case LocalStateValue.running:
            if let host = reply.host, PairingLink.isHostName(host) {
                self = .running(host: host, devices: Int(reply.devices))
            } else {
                self = .starting
            }
        default: self = .starting
        }
    }
}

/// LocalReply.state 값. 원천은 proto/schema/local.schema.json의 enum이다(Swift 생성기는 문자열 enum을 String으로 두므로
/// 여기 적고, 스키마와 같은지는 테스트가 본다).
enum LocalStateValue {
    static let starting = "starting"
    static let needsLogin = "needs-login"
    static let needsMachineAuth = "needs-machine-auth"
    static let running = "running"
    static let all = [starting, needsLogin, needsMachineAuth, running]
}

public enum LocalConnector {
    /// 명령 한 줄(state | pair)을 보내고 응답 한 줄(LocalReply)을 받는다. 소켓 호출은 막히는(blocking) 시스템 호출이라
    /// 메인 스레드가 멈추지 않게 detached 작업에서 돌린다(5초 시간 제한).
    public static func ask(_ command: String, socketPath: String) async throws -> LocalReply {
        try await Task.detached { try askBlocking(command, socketPath: socketPath) }.value
    }

    static func askBlocking(_ command: String, socketPath: String) throws -> LocalReply {
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw LocalConnectorError.notRunning }
        defer { close(fd) }
        var timeout = timeval(tv_sec: 5, tv_usec: 0)
        setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, socklen_t(MemoryLayout<timeval>.size))
        setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, socklen_t(MemoryLayout<timeval>.size))
        setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, [Int32(1)], socklen_t(MemoryLayout<Int32>.size)) // 커넥터가 먼저 닫아도 앱이 죽지 않게

        // sockaddr_un: C 구조체라 경로를 고정 크기 바이트 배열(sun_path)에 직접 복사한다. 0으로 초기화돼 있어 끝 NUL이 남는다.
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let path = Array(socketPath.utf8)
        guard path.count < MemoryLayout.size(ofValue: addr.sun_path) else { throw LocalConnectorError.notRunning }
        withUnsafeMutableBytes(of: &addr.sun_path) { $0.copyBytes(from: path) }
        let connected = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
        }
        guard connected == 0 else { throw LocalConnectorError.notRunning }

        let request = Array((command + "\n").utf8)
        guard write(fd, request, request.count) == request.count else { throw LocalConnectorError.invalidResponse }
        // 응답은 한 줄, 커넥터가 쓰고 닫는다. 4KB 넘게 오면 버린다.
        var data = Data()
        var buf = [UInt8](repeating: 0, count: 1024)
        while data.count <= 4096 {
            let n = read(fd, &buf, buf.count)
            if n < 0 { throw LocalConnectorError.invalidResponse } // 시간 초과 포함
            if n == 0 { break }
            data.append(contentsOf: buf[..<n])
        }
        guard data.count <= 4096, let reply = try? JSONDecoder().decode(LocalReply.self, from: data) else {
            throw LocalConnectorError.invalidResponse
        }
        if let error = reply.error, !error.isEmpty { throw LocalConnectorError.rejected(error) }
        return reply
    }
}
#endif
