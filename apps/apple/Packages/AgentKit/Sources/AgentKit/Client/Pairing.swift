// 손으로 쓴 파일. QR·링크 페어링(PROTOCOL.md §2 "페어링", 링크 모양: connector/cmd/connector/pair.go pairURL).
import Foundation

/// `antee://pair?host=<MagicDNS 이름>&token=<1회용 토큰>`. QR·링크는 누구나 만들 수 있고 웹·다른 앱에서도 열 수 있으므로 값을 검사해서 받는다.
/// host는 tailnet MagicDNS 이름(`*.ts.net`)만 받는다. tsnet 인증서가 그 이름에만 발급되므로 잃는 것이 없다.
/// **앱은 페어링 전에 `host`를 사용자에게 보여 주고 확인받는다**(내가 띄운 커넥터가 맞는지). 확인 화면은 앱 몫이다.
/// 토큰은 비밀이라 `description`(print·로그·문자열 보간)과 `customMirror`(dump·디버거)에 넣지 않는다.
public struct PairingLink: Sendable, Equatable, CustomStringConvertible, CustomReflectable {
    /// 커넥터 MagicDNS 이름. 확인 화면에 그대로 보여 준다.
    public let host: String
    public let token: String

    /// 모양이 다르면 nil: scheme·경로가 다름, host·token이 없거나 두 번 이상, host가 이름이 아님(포트·경로·사용자 정보 등).
    public init?(_ url: URL) {
        guard let c = URLComponents(url: url, resolvingAgainstBaseURL: false),
              c.scheme?.lowercased() == "antee", c.host?.lowercased() == "pair",
              c.path.isEmpty || c.path == "/", c.user == nil, c.port == nil,
              let items = c.queryItems else { return nil }
        func one(_ name: String) -> String? {
            let values = items.filter { $0.name == name }
            return values.count == 1 ? values[0].value : nil
        }
        guard let host = one("host")?.lowercased(), Self.isHostName(host),
              let token = one("token"), !token.isEmpty, token.utf8.count <= 256,
              token.unicodeScalars.allSatisfy({ $0.isASCII && $0.properties.isAlphabetic || ("0"..."9").contains($0) || "-_".unicodeScalars.contains($0) })
        else { return nil }
        self.host = host
        self.token = token
    }

    /// 붙여 넣은 글자. 화면 공유 클립보드·채팅 앱이 끼우는 공백·줄바꿈·보이지 않는 문자(zero-width 등)를 모두 지운 뒤 검사한다.
    /// 링크에는 원래 이런 문자가 없으므로 지워도 다른 링크가 되지 않는다. 검사는 위 init이 그대로 한다.
    public init?(pasted text: String) {
        let kept = text.unicodeScalars.filter {
            !$0.properties.isWhitespace && ![.format, .control].contains($0.properties.generalCategory)
        }
        guard let url = URL(string: String(String.UnicodeScalarView(kept))) else { return nil }
        self.init(url)
    }

    /// 커넥터 주소. tsnet이 MagicDNS 이름으로 인증서를 받는 HTTPS :443이다(PROTOCOL.md §2 "주소").
    public var connectorURL: URL { URL(string: "https://\(host)/")! } // host는 isHostName을 통과한 글자뿐이라 실패하지 않는다

    public var description: String { "PairingLink(host: \(host), token: <가림>)" }
    public var customMirror: Mirror { Mirror(self, children: ["host": host, "token": "<가림>"]) }

    /// 커넥터에 이 기기를 등록하고 커넥터 주소를 돌려준다. 주소 저장은 PairedConnector(UserDefaults, 비밀 아님)가 한다.
    /// 에러: 403 `.forbidden`(토큰이 틀림·만료·이미 씀, 또는 허용 사용자가 아님), 503 `.unavailable`(잠시 뒤 다시).
    public func pair(session: URLSession = .shared) async throws -> URL {
        try await URLSessionTransport(baseURL: connectorURL, session: session).pair(token: token)
        return connectorURL
    }

    /// `<이름>.ts.net`이고 DNS 이름 글자만(영문 소문자·숫자·`-`·`.`). 포트·경로·사용자 정보·IPv6 괄호를 끼워 다른 곳으로 보내지 못하게 한다.
    static func isHostName(_ s: String) -> Bool {
        s.hasSuffix(".ts.net") && s.utf8.count <= 253 && !s.hasPrefix(".") && !s.hasPrefix("-") && !s.contains("..")
            && s.unicodeScalars.allSatisfy { ("a"..."z").contains($0) || ("0"..."9").contains($0) || $0 == "-" || $0 == "." }
    }
}
