import Foundation
import Testing
@testable import AgentKit

/// ConnectorTransport 계약 스위트. 전송 구현마다 같은 시험을 돌린다(새 전송을 붙이면 Kind에 한 줄 추가).
enum TransportKind: String, CaseIterable, CustomTestStringConvertible {
    case inMemory, urlSession
    var testDescription: String { rawValue }

    func make(_ c: FakeConnector) -> any ConnectorTransport {
        switch self {
        case .inMemory: InMemoryTransport(connector: c)
        case .urlSession: StubURLProtocol.transport(for: c)
        }
    }
}

private func frame() throws -> Envelope {
    try Envelope(ch: Channel.antee, body: Antee.RunStart(agentId: "hermes", input: "안녕"))
}

private func expectError(_ want: ConnectorError, _ work: () async throws -> Void) async {
    do {
        try await work()
        Issue.record("에러 없음, want \(want)")
    } catch {
        #expect(error as? ConnectorError == want)
    }
}

@Suite(.timeLimit(.minutes(1))) struct TransportContractTests {
    @Test(arguments: TransportKind.allCases)
    func send204ReturnsNilAndDeliversFrame(kind: TransportKind) async throws {
        let c = FakeConnector()
        let f = try frame()
        #expect(try await kind.make(c).send(f) == nil)
        #expect(c.frames == [f])
    }

    @Test(arguments: TransportKind.allCases)
    func helloGetsWelcome(kind: TransportKind) async throws {
        let c = FakeConnector()
        c.replyFrames(.status(200, welcomeData))
        let w = try await kind.make(c).hello(Antee.Hello(appVersion: "0.1", deviceId: "d"))
        #expect(w.agents == [Antee.Agent(id: "hermes", kind: "hermes")])
        guard case .hello(let h)? = try? c.frames.first?.decodeBody(Antee.Message.self) else { Issue.record("hello 아님"); return }
        #expect(h.deviceId == "d")
    }

    @Test(arguments: TransportKind.allCases)
    func sendStatusMapping(kind: TransportKind) async throws {
        let c = FakeConnector()
        c.replyFrames(.status(422, errorData("unsupported", requestId: "x")), .status(403, errorData("forbidden")),
                      .status(503, errorData("identify_failed")), .status(500), .networkError,
                      .status(421, errorData("wrong_host")), .status(404, errorData("not_found")), .status(413, errorData("too_large")))
        let t = kind.make(c)
        let f = try frame()
        await expectError(.rejected(status: 422, error: Antee.Error(code: "unsupported", message: "m", requestId: "x"))) { _ = try await t.send(f) }
        await expectError(.forbidden) { _ = try await t.send(f) }
        await expectError(.unavailable(status: 503)) { _ = try await t.send(f) }
        await expectError(.unavailable(status: 500)) { _ = try await t.send(f) }
        await expectError(.unavailable(status: nil)) { _ = try await t.send(f) }
        // 프레임 탓이 아닌 4xx(server.go host 검사 421, 없는 경로 404)는 rejected가 아니라 misconfigured.
        await expectError(.misconfigured(status: 421)) { _ = try await t.send(f) }
        await expectError(.misconfigured(status: 404)) { _ = try await t.send(f) }
        await expectError(.rejected(status: 413, error: Antee.Error(code: "too_large", message: "m"))) { _ = try await t.send(f) }
    }

    @Test(arguments: TransportKind.allCases)
    func pairing(kind: TransportKind) async throws {
        let c = FakeConnector()
        c.replyPair(.status(204), .status(403, errorData("forbidden")), .status(503, errorData("identify_failed")))
        let t = kind.make(c)
        try await t.pair(token: "TOKEN1")
        await expectError(.forbidden) { try await t.pair(token: "TOKEN2") }
        await expectError(.unavailable(status: 503)) { try await t.pair(token: "TOKEN3") }
        #expect(c.tokens == ["TOKEN1", "TOKEN2", "TOKEN3"])
    }

    @Test(arguments: TransportKind.allCases)
    func streamDeliversItemsInOrder(kind: TransportKind) async throws {
        let c = FakeConnector()
        let items = [StreamItem(id: nil, data: welcomeData), StreamItem(id: "11", data: statusData("working")),
                     StreamItem(id: "12", data: statusData("done"))]
        c.replyStream(.events(items))
        var got: [StreamItem] = []
        for try await item in try await kind.make(c).openStream(lastEventID: "10") { got.append(item) }
        #expect(got == items)
        #expect(c.lastEventIDs == ["10"])
    }

    @Test(arguments: TransportKind.allCases)
    func streamOpenErrors(kind: TransportKind) async throws {
        let c = FakeConnector()
        c.replyStream(.status(403), .status(503), .networkError, .status(421))
        let t = kind.make(c)
        await expectError(.forbidden) { _ = try await t.openStream(lastEventID: nil) }
        await expectError(.unavailable(status: 503)) { _ = try await t.openStream(lastEventID: nil) }
        await expectError(.unavailable(status: nil)) { _ = try await t.openStream(lastEventID: nil) }
        await expectError(.misconfigured(status: 421)) { _ = try await t.openStream(lastEventID: nil) }
    }

    /// 열린 채로 아무것도 오지 않는 스트림도, 읽던 Task를 취소하면 끝난다.
    @Test(arguments: TransportKind.allCases)
    func streamEndsOnCancel(kind: TransportKind) async throws {
        let c = FakeConnector()
        let t = kind.make(c)
        let reader = Task {
            for try await _ in try await t.openStream(lastEventID: nil) {}
        }
        try await Task.sleep(for: .milliseconds(50))
        reader.cancel()
        _ = await reader.result // 끝나지 않으면 테스트가 멈춘다
        // 취소가 전송까지 전해져 연결이 닫힌다(URLSession이면 URLProtocol.stopLoading). 닫힘 알림은 비동기라 잠깐 기다린다.
        for _ in 0..<100 where c.closedOpenStreams == 0 { try await Task.sleep(for: .milliseconds(10)) }
        #expect(c.closedOpenStreams == 1)
    }
}
