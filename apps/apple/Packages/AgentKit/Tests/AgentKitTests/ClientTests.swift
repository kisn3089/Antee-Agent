import Foundation
import Testing
@testable import AgentKit

// MARK: - SSE 파서

private func parse(_ text: String) throws -> [StreamItem] {
    var p = SSEParser()
    // 바이트로 나눈다: String은 "\r\n"을 한 글자로 봐서 "\n"으로 나뉘지 않는다.
    return try Data(text.utf8).split(separator: UInt8(ascii: "\n"), omittingEmptySubsequences: false)
        .compactMap { try p.feed(Data($0)) }
}

@Test func sseParsesConnectorFrames() throws {
    // server.stream 모양: id 없는 welcome, id 있는 이벤트, heartbeat 주석.
    let items = try parse("data: {\"a\":1}\n\n:\n\nid: 7\ndata: {\"b\":2}\n\n")
    #expect(items == [StreamItem(id: nil, data: Data(#"{"a":1}"#.utf8)), StreamItem(id: "7", data: Data(#"{"b":2}"#.utf8))])
}

@Test func sseSpecDetails() throws {
    // 여러 data 줄은 \n으로 잇는다, CRLF, 콜론 뒤 공백 없음, 모르는 필드·data 없는 이벤트·NUL id 무시.
    let items = try parse("data:x\r\ndata: y\r\nevent: e\r\n\r\nid: 1\n\nid: a\u{0}b\ndata: z\n\n")
    #expect(items == [StreamItem(id: nil, data: Data("x\ny".utf8)), StreamItem(id: nil, data: Data("z".utf8))])
}

@Test func sseRejectsHugeEvent() {
    var p = SSEParser()
    let line = Data("data: ".utf8) + Data(repeating: 0x61, count: SSEParser.maxEventBytes / 2)
    #expect(throws: ConnectorError.self) {
        for _ in 0..<3 { _ = try p.feed(line) }
    }
}

// MARK: - 페어링 링크

@Test func pairingLinkParsesConnectorURL() throws {
    // connector/cmd/connector/pair.go pairURL 모양. 토큰은 rand.Text()(base32 대문자·숫자).
    let link = try #require(PairingLink(URL(string: "antee://pair?host=mac-mini.tail1234.ts.net&token=ABCDEFGH234567")!))
    #expect(link.host == "mac-mini.tail1234.ts.net")
    #expect(link.token == "ABCDEFGH234567")
    #expect(link.connectorURL.absoluteString == "https://mac-mini.tail1234.ts.net/")
    #expect(!"\(link)".contains("ABCDEFGH234567")) // 토큰은 로그·print에 나오지 않는다
    var dumped = ""
    dump(link, to: &dumped) // dump·디버거(Mirror)에도
    #expect(!dumped.contains("ABCDEFGH234567") && dumped.contains("mac-mini.tail1234.ts.net"))
}

@Test(arguments: [
    "https://pair?host=a.ts.net&token=T",          // scheme
    "antee://other?host=a.ts.net&token=T",         // 동작
    "antee://pair?token=T",                         // host 없음
    "antee://pair?host=a.ts.net",                   // token 없음
    "antee://pair?host=a.ts.net&host=b.ts.net&token=T", // 두 번
    "antee://pair?host=evil.com/x&token=T",         // 경로 끼우기
    "antee://pair?host=evil.com:8443&token=T",      // 포트
    "antee://pair?host=u@evil.com&token=T",         // 사용자 정보
    "antee://pair?host=a.ts.net&token=a%20b",       // 토큰 글자
    "antee://pair?host=evil.example.com&token=T",   // tailnet 이름(*.ts.net)이 아님
    "antee://pair?host=ts.net&token=T",
    "antee://pair?host=a.ts.net.evil.com&token=T",
])
func pairingLinkRejects(_ s: String) {
    #expect(PairingLink(URL(string: s)!) == nil)
}

/// 붙여넣기: 앞뒤·중간의 공백·줄바꿈과 보이지 않는 문자(ZWSP·BOM·제어 문자)를 지운 뒤 같은 검사를 한다.
@Test func pairingLinkAcceptsPastedTextWithInvisibleCharacters() throws {
    let link = try #require(PairingLink(pasted: "\u{FEFF} antee://pair?host=mac-mini.tail1234.ts.net&\u{200B}token=ABC\nDEF\u{7}\n"))
    #expect(link.host == "mac-mini.tail1234.ts.net")
    #expect(link.token == "ABCDEF")
    #expect(PairingLink(pasted: "antee://pair?host=evil.com&token=\u{200B}T") == nil) // 지운 뒤에도 검사는 그대로
    #expect(PairingLink(pasted: "\u{200B}") == nil)
}

/// 페어링 전체 흐름: 링크 → URLSession POST /v1/pair → 커넥터 주소.
@Test func pairingLinkPairsOverURLSession() async throws {
    let c = FakeConnector()
    let t = StubURLProtocol.transport(for: c)
    let link = try #require(PairingLink(URL(string: "antee://pair?host=\(t.baseURL.host()!)&token=TOK")!))
    #expect(try await link.pair(session: t.session) == t.baseURL)
    #expect(c.tokens == ["TOK"])
}

// MARK: - 연결·재연결

private let fast = Backoff(base: .milliseconds(1), cap: .milliseconds(4))

/// 상태 이벤트 중 waiting의 대기 시간은 비교하지 않는다.
private func simplified(_ e: ConnectionEvent) -> String {
    switch e {
    case .state(.connecting): "connecting"
    case .state(.connected): "connected"
    case .state(.waiting): "waiting"
    case .state(.unpaired): "unpaired"
    case .frame(let env): "frame:\(env.id)"
    }
}

/// 연결에서 n개 이벤트를 받고 그만 읽는다(그만 읽으면 연결이 끝나야 한다).
private func take(_ n: Int, from conn: Connection) async -> [String] {
    var got: [String] = []
    for await e in conn.events() {
        got.append(simplified(e))
        if got.count == n { break }
    }
    return got
}

@Suite(.timeLimit(.minutes(1))) struct ConnectionTests {
    @Test(arguments: TransportKind.allCases)
    func reconnectsWithLastEventID(kind: TransportKind) async {
        let c = FakeConnector()
        c.replyStream(.events([StreamItem(id: nil, data: welcomeData), StreamItem(id: "5", data: statusData("working", envID: "s1"))]),
                      .networkError, .status(503),
                      .events([StreamItem(id: "6", data: statusData("done", envID: "s2"))]))
        let got = await take(11, from: Connection(transport: kind.make(c), backoff: fast))
        #expect(got == ["connecting", "connected", "frame:w", "frame:s1", "waiting",
                        "connecting", "waiting", "connecting", "waiting",
                        "connecting", "connected"])
        // 끊긴 뒤 모든 재시도가 마지막 id(5)를 보낸다. id 없는 welcome은 마지막 id를 바꾸지 않는다.
        #expect(c.lastEventIDs.prefix(4) == [nil, "5", "5", "5"])
    }

    @Test(arguments: TransportKind.allCases)
    func stopsOnForbidden(kind: TransportKind) async {
        let c = FakeConnector()
        c.replyStream(.status(503), .status(403))
        var got: [String] = []
        for await e in Connection(transport: kind.make(c), backoff: fast).events() { got.append(simplified(e)) }
        #expect(got == ["connecting", "waiting", "connecting", "unpaired"]) // 403 뒤에는 시퀀스가 끝난다
        #expect(c.lastEventIDs.count == 2)
    }

    @Test func recheckAfterReconnectAndUnpair() async {
        let c = FakeConnector()
        c.replyStream(.networkError, .events([]), .status(403)) // 처음에 닿지 못함 → 다시 붙음 → 기기 해제
        var states: [ConnectionState] = []
        for await e in Connection(transport: InMemoryTransport(connector: c), backoff: Backoff(base: .milliseconds(1))).events() {
            if case .state(let s) = e { states.append(s) }
        }
        #expect(states.filter(\.needsCheck) == [.connected, .unpaired])
    }

    @Test func skipsUndecodableFrame() async {
        let c = FakeConnector()
        c.replyStream(.events([StreamItem(id: "1", data: Data("깨진 JSON".utf8)), StreamItem(id: "2", data: statusData("idle", envID: "ok"))]))
        let got = await take(3, from: Connection(transport: InMemoryTransport(connector: c), backoff: fast))
        #expect(got == ["connecting", "connected", "frame:ok"])
    }

    /// 당기는 방식: 소비자가 읽은 만큼만 전송에서 당긴다(쌓아 두지 않음 → TCP 배압).
    @Test func pullsOnlyWhatConsumerReads() async {
        let c = FakeConnector()
        c.replyStream(.events((0..<100).map { StreamItem(id: "\($0)", data: statusData("working", envID: "e\($0)")) }))
        let got = await take(3, from: Connection(transport: InMemoryTransport(connector: c), backoff: fast))
        #expect(got == ["connecting", "connected", "frame:e0"])
        try? await Task.sleep(for: .milliseconds(50))
        #expect(c.pulled == 1)
    }

    /// 열리자마자 이벤트 없이 끊기면 백오프를 초기화하지 않는다(최소 대기로 폭주하지 않게). 이벤트를 받으면 초기화.
    @Test func backoffResetsOnlyAfterFirstEvent() async {
        let c = FakeConnector()
        c.replyStream(.events([]), .events([]), .events([]), .events([StreamItem(id: "1", data: statusData("idle"))]), .events([]))
        var waits: [Duration] = []
        for await e in Connection(transport: InMemoryTransport(connector: c), backoff: fast).events() {
            if case .state(.waiting(let d)) = e { waits.append(d) }
            if waits.count == 5 { break }
        }
        #expect(waits == [1, 2, 4, 1, 2].map { Duration.milliseconds($0) })
    }

    @Test func backoffDoublesUpToCap() {
        let b = Backoff(base: .seconds(1), cap: .seconds(30))
        #expect((0..<7).map { b.delay(attempt: $0) } == [1, 2, 4, 8, 16, 30, 30].map { Duration.seconds($0) })
        #expect(b.delay(attempt: 1000) == .seconds(30))
    }
}

// MARK: - 앱이 보내는 봉투 인코딩

/// connector/server parseFrame이 받는 모양: v=1, id, ts(RFC 3339), 모르는 키 없음, body.type은 생성 타입 상수.
@Test func appEnvelopeEncodesConnectorShape() throws {
    let env = try Envelope(ch: Channel.antee, body: Antee.ApprovalRespond(approvalId: "ap1", decision: "once"))
    let obj = try JSONDecoder().decode([String: JSONValue].self, from: JSONEncoder().encode(env))
    #expect(Set(obj.keys) == ["v", "id", "ch", "ts", "body"])
    #expect(obj["v"] == .integer(1) && obj["ch"] == .string("antee"))
    guard case .string(let ts)? = obj["ts"] else { Issue.record("ts 없음"); return }
    #expect(try Date(ts, strategy: .iso8601) <= Date.now)
    #expect(obj["body"] == .object(["type": .string("approval.respond"), "approvalId": .string("ap1"), "decision": .string("once")]))
    #expect(Outbox.isSafeID(env.id)) // 새 id는 큐 파일 이름으로 쓸 수 있다
}
