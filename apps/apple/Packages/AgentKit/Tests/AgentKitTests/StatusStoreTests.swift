import Foundation
import Testing
@testable import AgentKit

private func env(_ data: Data) throws -> Envelope { try JSONDecoder().decode(Envelope.self, from: data) }

private func status(_ op: String, _ records: String, agent: String? = "hermes") throws -> Envelope {
    let a = agent.map { #","agentId":"\#($0)""# } ?? ""
    let key = op == "snapshot" ? "records" : "record"
    return try env(Data(#"{"v":1,"id":"x","ch":"status","ts":"2026-12-17T09:00:00Z"\#(a),"body":{"op":"\#(op)","\#(key)":\#(records)}}"#.utf8))
}

private func rec(_ state: String, id: String? = nil, kind: String? = nil, agent: String? = nil) -> String {
    let rid = id.map { #""\#($0)""# } ?? "null"
    let k = kind.map { #","kind":"\#($0)""# } ?? ""
    let a = agent.map { #","agentId":"\#($0)""# } ?? ""
    return #"{"id":\#(rid),"state":"\#(state)"\#(k)\#(a)}"#
}

private func agui(_ type: String, run: String = "r1") throws -> Envelope {
    try env(Data(#"{"v":1,"id":"x","ch":"agui","ts":"2026-12-17T09:00:00Z","agentId":"hermes","runId":"\#(run)","body":{"type":"\#(type)"}}"#.utf8))
}

@MainActor
private func online() -> StatusStore {
    let s = StatusStore()
    s.apply(.state(.connected))
    return s
}

@MainActor @Suite struct StatusStoreTests {
    @Test func upsertReplacesWholeRecord() throws {
        let s = online()
        s.apply(try status("upsert", #"{"id":null,"state":"working","progress":40,"msg":"a"}"#))
        s.apply(try status("upsert", rec("working")))
        #expect(s.root(of: "hermes") == StatusRecord(id: nil, state: "working")) // 부분 갱신 없음: progress·msg 사라짐
    }

    @Test func unknownStateIsIgnored() throws {
        let s = online()
        s.apply(try status("upsert", rec("working")))
        s.apply(try status("upsert", rec("sleeping")))
        #expect(s.root(of: "hermes")?.state == "working")
    }

    @Test func clearRemovesRecordAndChildren() throws {
        let s = online()
        for id in ["deploy", "deploy/us", "deploy/us/db", "deployx", "other"] { s.apply(try status("upsert", rec("working", id: id))) }
        s.apply(try status("clear", rec("idle", id: "deploy")))
        #expect(s.children(of: "hermes").map(\.id) == ["deployx", "other"]) // 접두사가 같아도 자식이 아니면 남는다
        s.apply(try status("upsert", rec("working")))
        s.apply(try status("clear", rec("idle"))) // 루트 clear = 그 에이전트 전부
        #expect(s.root(of: "hermes") == nil && s.children(of: "hermes").isEmpty)
    }

    /// 스냅숏은 전체 교체. 봉투에 agentId가 없고 레코드마다 있다(connector/server Hub.snapshot).
    @Test func snapshotReplacesEverything() throws {
        let s = online()
        s.apply(try status("upsert", rec("working", id: "old")))
        s.apply(try agui("TEXT_MESSAGE_CONTENT"))
        s.apply(try status("snapshot", "[\(rec("blocked", kind: "permission", agent: "hermes")),\(rec("done", agent: "codex"))]", agent: nil))
        #expect(s.children(of: "hermes").isEmpty)
        #expect(s.avatar(for: "hermes") == .blocked)
        #expect(s.avatar(for: "codex") == .done)
    }

    @Test func recordLimitEvictsLeastRecentlyUpdated() throws {
        let s = online()
        for i in 0..<StatusStore.recordLimit { s.apply(try status("upsert", rec("working", id: "t/\(i)"))) }
        s.apply(try status("upsert", rec("done", id: "t/0"))) // t/0을 다시 갱신 → 가장 오래된 것은 t/1
        s.apply(try status("upsert", rec("working", id: "t/new")))
        let ids = Set(s.children(of: "hermes").compactMap(\.id))
        #expect(ids.count == StatusStore.recordLimit)
        #expect(ids.contains("t/0") && ids.contains("t/new") && !ids.contains("t/1"))
    }

    /// 루트가 가장 오래된 레코드여도 상한이 작동하고, 루트는 지우지 않는다.
    @Test func recordLimitKeepsRoot() throws {
        let s = online()
        s.apply(try status("upsert", rec("working")))
        for i in 0..<1000 { s.apply(try status("upsert", rec("working", id: "t/\(i)"))) }
        #expect(s.children(of: "hermes").count == StatusStore.recordLimit - 1)
        #expect(s.root(of: "hermes")?.state == "working")
        #expect(s.children(of: "hermes").contains { $0.id == "t/999" })
    }

    @Test func blockedChildForBadge() throws {
        let s = online()
        s.apply(try status("upsert", rec("working")))
        s.apply(try status("upsert", rec("working", id: "run/a")))
        #expect(s.blockedChild(of: "hermes") == nil)
        s.apply(try status("upsert", rec("blocked", id: "run/b", kind: "question")))
        #expect(s.blockedChild(of: "hermes")?.id == "run/b")
    }

    /// PROTOCOL.md §4.6 표: (루트 state, 진행 중 AG-UI, 연결) → 아바타.
    @Test(arguments: [
        ("idle", [String](), true, AvatarState.idle),
        ("working", [], true, .working),
        ("blocked", [], true, .blocked),
        ("done", [], true, .done),
        ("error", [], true, .error),
        ("working", ["REASONING_START"], true, .thinking),
        ("working", ["REASONING_START", "REASONING_END"], true, .working),
        ("working", ["TEXT_MESSAGE_START"], true, .working), // 내용이 와야 speaking
        ("working", ["TEXT_MESSAGE_CONTENT"], true, .speaking),
        ("working", ["REASONING_START", "TEXT_MESSAGE_CONTENT"], true, .speaking), // 둘 다면 speaking
        ("working", ["TEXT_MESSAGE_CONTENT", "TEXT_MESSAGE_END"], true, .working),
        ("working", ["TEXT_MESSAGE_CONTENT", "RUN_FINISHED"], true, .working),
        ("blocked", ["TEXT_MESSAGE_CONTENT"], true, .blocked), // 레코드가 working일 때만 표현 상태
        ("working", ["TEXT_MESSAGE_CONTENT"], false, .offline),
        ("done", [], false, .offline),
    ])
    func avatarComposition(root: String, events: [String], connected: Bool, want: AvatarState) throws {
        let s = online()
        s.apply(try status("upsert", rec(root)))
        for e in events { s.apply(try agui(e)) }
        if !connected { s.apply(.state(.waiting(retryIn: .seconds(1)))) }
        #expect(s.avatar(for: "hermes") == want)
    }

    @Test func offlineUntilConnectedAndNoRootIsIdle() {
        let s = StatusStore()
        #expect(s.avatar(for: "hermes") == .offline)
        s.apply(.state(.connected))
        #expect(s.avatar(for: "hermes") == .idle)
        s.apply(.state(.unpaired))
        #expect(s.avatar(for: "hermes") == .offline)
    }

    /// 실행 둘: 한쪽 응답이 끝나도 다른 쪽이 말하는 중이면 speaking 유지.
    @Test func speakingIsPerRun() throws {
        let s = online()
        s.apply(try status("upsert", rec("working")))
        s.apply(try agui("TEXT_MESSAGE_CONTENT", run: "a"))
        s.apply(try agui("TEXT_MESSAGE_CONTENT", run: "b"))
        s.apply(try agui("TEXT_MESSAGE_END", run: "a"))
        #expect(s.avatar(for: "hermes") == .speaking)
    }

    /// 커넥터 골든(Hermes 어댑터 출력, 승인 흐름)을 그대로 흘린다. 어댑터 출력에는 루트가 없어(루트는 Hub가 만든다)
    /// 실행 레코드 run/<id>로 배지·자식을 확인하고, 루트 working을 깔아 speaking 전환을 본다.
    @Test func replaysConnectorGolden() throws {
        let file = repoRoot.appending(path: "connector/adapters/hermes/testdata/golden/run-approval-once.jsonl")
        let lines = try String(contentsOf: file, encoding: .utf8).split(separator: "\n")
        let s = online()
        s.apply(try status("upsert", rec("working")))
        var sawBadge = false, sawSpeaking = false
        for line in lines {
            s.apply(try env(Data(line.utf8)))
            if let b = s.blockedChild(of: "hermes") {
                sawBadge = b.kind == "permission" && b.approvalId != nil
            }
            sawSpeaking = sawSpeaking || s.avatar(for: "hermes") == .speaking
        }
        #expect(sawBadge && sawSpeaking)
        #expect(s.children(of: "hermes").map(\.state) == ["done"])
        #expect(s.avatar(for: "hermes") == .working) // RUN_FINISHED로 speaking 끝남
    }
}
