import Foundation
import Testing
@testable import AgentKit

/// 저장소 루트. 이 파일 경로에서 올라간다: Tests/AgentKitTests → AgentKit → Packages → apple → apps → 루트
private let repoRoot = URL(fileURLWithPath: #filePath)
    .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
    try JSONDecoder().decode(T.self, from: Data(json.utf8))
}

/// 커넥터가 실제로 내보낸 봉투(Hermes 어댑터 골든 파일)를 전부 디코딩한다.
/// 커넥터가 내보내는 AG-UI type은 모두 아는 것이어야 한다(.unknown이면 생성 타입이 커넥터와 어긋난 것).
@Test func decodesConnectorGoldenFrames() throws {
    let dir = repoRoot.appendingPathComponent("connector/adapters/hermes/testdata/golden")
    let files = try FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)
        .filter { $0.pathExtension == "jsonl" }
    #expect(!files.isEmpty)
    var counts: [String: Int] = [:]
    for file in files {
        for line in try String(contentsOf: file, encoding: .utf8).split(separator: "\n") {
            let env = try decode(Envelope.self, String(line))
            counts[env.ch, default: 0] += 1
            switch env.ch {
            case "agui":
                if case .unknown(let type, _) = try env.decodeBody(AGUI.Event.self) {
                    Issue.record("모르는 AG-UI type \(type): \(file.lastPathComponent)")
                }
            case "status":
                _ = try env.decodeBody(StatusBody.self)
            default:
                Issue.record("예상 밖 채널 \(env.ch)")
            }
        }
    }
    #expect(counts["agui", default: 0] > 0 && counts["status", default: 0] > 0)
}

/// server_test.go가 주고받는 ch=antee 프레임 모양.
@Test func decodesAnteeMessages() throws {
    let welcome = try decode(Envelope.self, #"{"v":1,"id":"","ch":"antee","ts":"2026-12-17T09:00:00+09:00","body":{"type":"welcome","connectorVersion":"test","agui":"1.0","status":"osc7501-0.4","agents":[{"id":"hermes","kind":"hermes"}]}}"#)
    guard case .welcome(let w) = try welcome.decodeBody(Antee.Message.self) else { Issue.record("welcome 아님"); return }
    #expect(w.agents == [Antee.Agent(id: "hermes", kind: "hermes")])

    let hello = try decode(Antee.Message.self, #"{"type":"hello","appVersion":"0.1","deviceId":"d"}"#)
    #expect(hello == .hello(Antee.Hello(appVersion: "0.1", deviceId: "d")))

    let err = try decode(Antee.Message.self, #"{"type":"error","code":"bad_frame","message":"x","requestId":"1"}"#)
    guard case .error(let e) = err else { Issue.record("error 아님"); return }
    #expect(e.requestId == "1")
}

/// 앞으로 추가될 이벤트는 디코딩 실패 대신 .unknown으로 받고, 다시 인코딩하면 원본과 같다.
@Test func unknownEventIsPreserved() throws {
    let json = #"{"type":"SOME_FUTURE_EVENT","x":[1,true,null,"s"]}"#
    let ev = try decode(AGUI.Event.self, json)
    guard case .unknown(let type, _) = ev else { Issue.record("unknown 아님: \(ev)"); return }
    #expect(type == "SOME_FUTURE_EVENT")
    let again = try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(ev))
    #expect(again == (try decode(JSONValue.self, json)))
}

/// required + null 허용 필드(StatusRecord.id)는 nil이어도 키를 빼지 않고 null로 보낸다(null = 루트 레코드).
@Test func nullableRequiredEncodesNull() throws {
    let data = try JSONEncoder().encode(StatusRecord(state: "idle"))
    let obj = try JSONDecoder().decode([String: JSONValue].self, from: data)
    #expect(obj["id"] == .null)
    #expect(obj["progress"] == nil)
}

/// 문자열 | 배열 유니언 (TOOL_CALL_RESULT.content).
@Test func decodesTypeUnion() throws {
    let s = try decode(AGUI.Event.self, #"{"type":"TOOL_CALL_RESULT","messageId":"m","toolCallId":"t","content":"ok"}"#)
    guard case .toolCallResult(let r) = s else { Issue.record("toolCallResult 아님"); return }
    #expect(r.content == .string("ok"))
    let a = try decode(AGUI.ToolCallResultEventContent.self, #"[{"type":"text","text":"hi"}]"#)
    #expect(a == .array([.text(AGUI.TextPart(text: "hi"))]))
}

/// 키가 없으면 실패해야 한다: required + null 허용 필드는 "null(루트)"과 "없음"이 다르다.
@Test func nullableRequiredRejectsMissingKey() throws {
    #expect(try decode(StatusRecord.self, #"{"id":null,"state":"idle"}"#).id == nil)
    #expect(throws: DecodingError.self) { try decode(StatusRecord.self, #"{"state":"idle"}"#) }
}

/// 앱이 커넥터로 보내는 메시지의 인코딩 골든. 기대 JSON은 커넥터가 받는 모양(server_test.go·session_test.go,
/// protocol_gen.go의 json 태그)과 키·값이 같다. 선택 필드는 nil이면 키를 뺀다(Go omitempty와 같음).
@Test func encodesAppMessages() throws {
    let cases: [(Antee.Message, String)] = [
        (.hello(.init(appVersion: "0.1", deviceId: "d")), #"{"type":"hello","appVersion":"0.1","deviceId":"d"}"#),
        (.runStart(.init(agentId: "mini", threadId: "t", input: "x")), #"{"type":"run.start","agentId":"mini","threadId":"t","input":"x"}"#),
        (.runStart(.init(agentId: "mini", input: "x")), #"{"type":"run.start","agentId":"mini","input":"x"}"#),
        (.runCancel(.init(runId: "r")), #"{"type":"run.cancel","runId":"r"}"#),
        (.approvalRespond(.init(approvalId: "p", decision: "once")), #"{"type":"approval.respond","approvalId":"p","decision":"once"}"#),
        (.clarifyRespond(.init(approvalId: "p", answer: "a")), #"{"type":"clarify.respond","approvalId":"p","answer":"a"}"#),
    ]
    for (msg, want) in cases {
        let got = try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(msg))
        #expect(got == (try decode(JSONValue.self, want)), "\(msg)")
        #expect(try decode(Antee.Message.self, want) == msg) // 왕복
    }
}

/// 판별 값은 상수라 다른 type으로 인코딩할 수 없고(init 인자 없음, let), 갈래 타입에 다른 type을 넣어 디코딩하면 실패한다.
@Test func discriminatorIsFixed() throws {
    #expect(Antee.ApprovalRespond(approvalId: "p", decision: "once").type == "approval.respond")
    #expect(throws: DecodingError.self) {
        try decode(Antee.ApprovalRespond.self, #"{"type":"run.cancel","approvalId":"p","decision":"once"}"#)
    }
    #expect(throws: DecodingError.self) { try decode(Envelope.self, #"{"v":2,"id":"","ch":"antee","ts":"","body":{}}"#) }
}

/// 2^53을 넘는 정수가 JSONValue·decodeBody 왕복에서 깎이지 않는다.
@Test func largeIntegersKeepPrecision() throws {
    let big: Int64 = 9_007_199_254_740_993
    #expect(try decode(JSONValue.self, "\(big)") == .integer(big))
    #expect(try decode(JSONValue.self, "1.5") == .number(1.5))
    #expect(try decode(JSONValue.self, "1.0") == .integer(1)) // 정수로 읽히는 실수는 .integer (같은 JSON 숫자)
    let env = try decode(Envelope.self, #"{"v":1,"id":"","ch":"agui","ts":"","body":{"type":"RUN_STARTED","threadId":"t","runId":"r","timestamp":9007199254740993}}"#)
    guard case .runStarted(let e) = try env.decodeBody(AGUI.Event.self) else { Issue.record("runStarted 아님"); return }
    #expect(e.timestamp == big)
}
