import Foundation
import Testing
@testable import AgentKit

private func login(_ json: String) throws -> TailnetLogin { try TailnetLogin(statusJSON: Data(json.utf8)) }

@Test func tailnetLoginMapsBackendState() throws {
    #expect(try login(#"{"BackendState":"Running","AuthURL":"","Self":{"HostName":"antee-iphone"}}"#) == .running)
    #expect(try login(#"{"BackendState":"NeedsMachineAuth"}"#) == .needsMachineAuth)
    #expect(try login(#"{"BackendState":"NeedsLogin","AuthURL":"https://login.tailscale.com/a/abc123"}"#)
        == .needsLogin(URL(string: "https://login.tailscale.com/a/abc123")!))
    // 로그인 주소가 아직 없거나 https가 아니면 기다린다(앱 안 브라우저에 넘기지 않는다).
    #expect(try login(#"{"BackendState":"NeedsLogin","AuthURL":""}"#) == .starting)
    #expect(try login(#"{"BackendState":"NeedsLogin","AuthURL":"javascript:alert(1)"}"#) == .starting)
    #expect(try login(#"{"BackendState":"NeedsLogin","AuthURL":"http://login.tailscale.com/a/x"}"#) == .starting)
    // 제어 서버의 로그인 호스트가 아니면 열지 않는다(비슷한 이름 포함).
    #expect(try login(#"{"BackendState":"NeedsLogin","AuthURL":"https://evil.example.com/a/x"}"#) == .starting)
    #expect(try login(#"{"BackendState":"NeedsLogin","AuthURL":"https://login.tailscale.com.evil.com/a/x"}"#) == .starting)
    #expect(try login(#"{"BackendState":"NoState"}"#) == .starting)
    #expect(try login(#"{"BackendState":"Stopped"}"#) == .starting)
}

@Test func tailnetLoginRejectsMalformedStatus() {
    #expect(throws: (any Error).self) { try login("{}") }
    #expect(throws: (any Error).self) { try login("not json") }
}
