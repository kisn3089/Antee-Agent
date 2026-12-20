import Foundation
import Testing
@testable import AgentKit

/// 테스트마다 빈 UserDefaults 도메인을 쓴다(병렬 테스트끼리 섞이지 않게).
private func freshDefaults() -> UserDefaults { UserDefaults(suiteName: "paired-test-\(UUID().uuidString)")! }

@MainActor @Suite(.timeLimit(.minutes(1))) struct PairedConnectorTests {
    @Test func pairStoresHostOnlyAndSurvivesRestart() async throws {
        let c = FakeConnector()
        let t = StubURLProtocol.transport(for: c)
        let d = freshDefaults()
        let store = PairedConnector(defaults: d)
        #expect(store.host == nil)

        let link = try #require(PairingLink(URL(string: "antee://pair?host=\(t.baseURL.host()!)&token=TOK")!))
        try await store.pair(link, session: t.session)
        #expect(c.tokens == ["TOK"])
        #expect(store.host == link.host)
        #expect(PairedConnector(defaults: d).host == link.host) // 앱을 다시 켜도 남는다
        // 1회용 토큰은 어디에도 저장하지 않는다.
        #expect(!d.dictionaryRepresentation().values.contains { "\($0)".contains("TOK") })

        store.forget()
        #expect(store.host == nil)
        #expect(PairedConnector(defaults: d).host == nil)
    }

    @Test func failedPairStoresNothing() async throws {
        let c = FakeConnector()
        c.replyPair(.status(403))
        let t = StubURLProtocol.transport(for: c)
        let d = freshDefaults()
        let store = PairedConnector(defaults: d)
        let link = try #require(PairingLink(URL(string: "antee://pair?host=\(t.baseURL.host()!)&token=TOK")!))
        await #expect(throws: ConnectorError.forbidden) { try await store.pair(link, session: t.session) }
        #expect(store.host == nil)
        #expect(d.string(forKey: PairedConnector.hostKey) == nil)
    }

    @Test func helloGoesToPairedHostAndMaps403() async throws {
        let c = FakeConnector()
        c.replyFrames(.status(200, welcomeData), .status(403))
        let t = StubURLProtocol.transport(for: c)
        let store = PairedConnector(defaults: freshDefaults())
        let hello = Antee.Hello(appVersion: "0.1", deviceId: "nABC")
        await #expect(throws: ConnectorError.forbidden) { _ = try await store.hello(hello, session: t.session) } // 페어링 전
        #expect(c.frames.isEmpty)

        let link = try #require(PairingLink(URL(string: "antee://pair?host=\(t.baseURL.host()!)&token=TOK")!))
        try await store.pair(link, session: t.session)
        #expect(try await store.hello(hello, session: t.session).agents.count == 1)
        await #expect(throws: ConnectorError.forbidden) { _ = try await store.hello(hello, session: t.session) }
        #expect(store.host == link.host) // 403이어도 저장한 host를 지우지 않는다
    }

    @Test func ignoresStoredValueThatIsNotATailnetName() {
        let d = freshDefaults()
        d.set("evil.example.com", forKey: PairedConnector.hostKey)
        #expect(PairedConnector(defaults: d).host == nil)
    }
}
