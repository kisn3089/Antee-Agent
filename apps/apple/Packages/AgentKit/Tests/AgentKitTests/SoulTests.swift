import Foundation
import Testing
@testable import AgentKit

// 에이전트 성격 정하기(SOUL.md 온보딩) 화면 상태. PROTOCOL.md §6C.

private func env(_ json: String) -> Envelope { try! JSONDecoder().decode(Envelope.self, from: Data(json.utf8)) }

private func antee(_ body: String, id: String = UUID().uuidString, agent: String? = "hermes") -> String {
    let a = agent.map { #","agentId":"\#($0)""# } ?? ""
    return #"{"v":1,"id":"\#(id)","ch":"antee","ts":"2026-12-22T09:00:00Z"\#(a),"body":\#(body)}"#
}

private func welcome(soul: String?, name: String? = nil, thread: String? = nil, instance: String = "i1") -> Envelope {
    var agent = #"{"id":"hermes","kind":"hermes""#
    if let soul { agent += #","soul":"\#(soul)""# }
    if let name { agent += #","displayName":"\#(name)""# }
    if let thread { agent += #","soulThreadId":"\#(thread)""# }
    agent += "}"
    return env(antee(#"{"type":"welcome","connectorVersion":"t","agui":"1.0","status":"osc7501-0.4","instance":"\#(instance)","agents":[\#(agent)]}"#, agent: nil))
}

private let texts = #"{"confirmExisting":"다 있어요","keep":"이대로 쓰기","reask":"일부 고치기","later":"나중에 하기","consent":"바꿉니다","secretWarning":"비밀 같아요","tooLarge":"길어요"}"#
private let steps = #"[{"id":"name","prompt":"저를 뭐라고 부를까요?","suggestions":[],"maxChars":40,"keepable":false,"answer":"모모"},{"id":"user","prompt":"당신에 대해 알려 주세요","suggestions":[],"maxChars":2000,"keepable":true}]"#

/// soul.session 본문.
private func session(_ phase: String, id: String = "s1", rev: Int = 1, purpose: String = "onboarding", current: String? = nil,
                     draft: Bool = false, name: String? = nil, error: String? = nil) -> String {
    var s = #"{"sessionId":"\#(id)","agentId":"hermes","purpose":"\#(purpose)","phase":"\#(phase)","revision":\#(rev),"existing":{"exists":false,"isDefault":true,"chars":0,"tooLarge":false},"covered":[],"steps":\#(steps),"texts":\#(texts)"#
    if let current { s += #","current":"\#(current)""# }
    if draft { s += #","draft":{"content":"이름: 모모","warnings":["secret_like"],"revisesLeft":9}"# }
    if let name { s += #","displayName":"\#(name)""# }
    if let error { s += #","error":{"code":"\#(error)","message":"분석/초안 중 도구 호출이 감지되어 중단했어요."}"# }
    return #"{"type":"soul.session","session":\#(s)}}"#
}

private func sessionFrame(_ body: String) -> ConnectionEvent { .frame(env(antee(body))) }

private func errorFrame(_ code: String, requestId: String) -> ConnectionEvent {
    .frame(env(antee(#"{"type":"error","code":"\#(code)","message":"커넥터 문구","requestId":"\#(requestId)"}"#)))
}

private func body(_ frame: Envelope) -> [String: JSONValue] { frame.body }

/// soul.* 프레임만(끝난 뒤 다시 묻는 hello는 뺀다).
private func soulFrames(_ fake: FakeConnector) -> [Envelope] {
    fake.frames.filter { if case .string(let t)? = $0.body["type"] { t.hasPrefix("soul.") } else { false } }
}

@MainActor private func store(_ fake: FakeConnector) -> ChatStore {
    let chat = ChatStore(outbox: nil)
    chat.soul.transport = InMemoryTransport(connector: fake)
    return chat
}

@MainActor @Suite(.timeLimit(.minutes(1))) struct SoulTests {
    /// 온보딩은 커넥터가 needed라고 할 때만 연다(앱이 첫 페어링을 판단하지 않음). 두 번째 기기는 done/skipped라 안 뜬다.
    @Test func onboardingOnlyWhenNeeded() {
        for (soul, shows) in [("needed", true), ("done", false), ("skipped", false), ("unsupported", false), (nil, false)] as [(String?, Bool)] {
            let chat = ChatStore(outbox: nil)
            chat.apply(.frame(welcome(soul: soul)))
            #expect(chat.soul.showsOnboarding("hermes") == shows, "soul=\(soul ?? "nil")")
            #expect(chat.soul.needsBegin("hermes") == shows)
        }
        let chat = ChatStore(outbox: nil)
        chat.apply(.frame(welcome(soul: "unsupported")))
        #expect(!chat.soul.canEdit("hermes"))
        chat.apply(.frame(welcome(soul: "done")))
        #expect(chat.soul.canEdit("hermes"))
    }

    /// SoulSession.phase → 화면 단계. 판단 없이 그대로 옮긴다.
    @Test func screenMapping() {
        let chat = ChatStore(outbox: nil)
        chat.apply(.frame(welcome(soul: "needed")))
        let soul = chat.soul
        #expect(soul.screen(of: "hermes") == .loading)
        chat.apply(sessionFrame(session("analyzing", rev: 1)))
        #expect(soul.screen(of: "hermes") == .working)
        chat.apply(sessionFrame(session("asking", rev: 2, current: "user")))
        guard case .asking(let step) = soul.screen(of: "hermes") else { Issue.record("asking이 아님"); return }
        #expect(step.id == "user" && step.prompt == "당신에 대해 알려 주세요" && step.keepable)
        chat.apply(sessionFrame(session("confirmExisting", rev: 3)))
        #expect(soul.screen(of: "hermes") == .confirmExisting)
        chat.apply(sessionFrame(session("drafting", rev: 4)))
        #expect(soul.screen(of: "hermes") == .working)
        chat.apply(sessionFrame(session("review", rev: 5, draft: true)))
        guard case .review(let draft) = soul.screen(of: "hermes") else { Issue.record("review가 아님"); return }
        #expect(draft.warnings == ["secret_like"] && draft.revisesLeft == 9)
        chat.apply(sessionFrame(session("failed", rev: 6, error: "soul_tool_refused")))
        #expect(soul.screen(of: "hermes") == .failed)
        #expect(soul.sessions["hermes"]?.error?.code == "soul_tool_refused")
        chat.apply(sessionFrame(session("someNewPhase", rev: 7)))
        #expect(soul.screen(of: "hermes") == .working) // 모르는 단계도 멈추지 않는다
        chat.apply(sessionFrame(session("review", rev: 5, draft: true)))
        #expect(soul.screen(of: "hermes") == .working) // 같은 진행의 옛 revision은 버린다
    }

    /// begin은 조회: 응답 본문의 soul.session을 쓴다. locale을 보낸다. 거절되면 이유를 보인다.
    @Test func beginUsesReplyBody() async {
        let fake = FakeConnector()
        fake.replyFrames(.status(200, Data(antee(session("asking", current: "name")).utf8)),
                         .status(422, Data(antee(#"{"type":"error","code":"soul_unsupported","message":"지원하지 않음"}"#).utf8)))
        let chat = store(fake)
        chat.apply(.frame(welcome(soul: "needed")))
        await chat.soul.begin("hermes", purpose: "onboarding")
        #expect(fake.frames.first?.body["purpose"] == .string("onboarding"))
        #expect(fake.frames.first?.body["locale"] != nil)
        #expect(chat.soul.screen(of: "hermes") != .loading)
        #expect(!chat.soul.needsBegin("hermes"))

        let other = store(fake)
        other.apply(.frame(welcome(soul: "needed")))
        await other.soul.begin("hermes", purpose: "onboarding")
        #expect(other.soul.screen(of: "hermes") == .unavailable("지원하지 않음"))
        #expect(!other.soul.needsBegin("hermes")) // 실패한 begin을 되풀이하지 않는다(다시 시도 버튼으로)
        other.soul.retryBegin("hermes")
        #expect(other.soul.needsBegin("hermes"))
    }

    /// "이대로 쓰기"(soul.keep)와 "일부 고치기"(soul.reask). baseRevision은 받은 revision, 이름은 바꿨을 때만 보낸다.
    @Test func keepAndReask() async {
        let fake = FakeConnector()
        let chat = store(fake)
        chat.apply(.frame(welcome(soul: "needed")))
        chat.apply(sessionFrame(session("confirmExisting", rev: 3, name: "모모")))
        #expect(await chat.soul.keepExisting("hermes", displayName: "모모"))
        #expect(await chat.soul.keepExisting("hermes", displayName: " 루나 "))
        #expect(await chat.soul.reask("hermes"))
        let frames = soulFrames(fake)
        #expect(frames.map { $0.body["type"] } == [.string("soul.keep"), .string("soul.keep"), .string("soul.reask")])
        #expect(frames[0].body["displayName"] == nil)
        #expect(frames[1].body["displayName"] == .string("루나"))
        #expect(frames.allSatisfy { $0.body["sessionId"] == .string("s1") && $0.body["baseRevision"] == .integer(3) })
    }

    /// "나중에 하기": soul.cancel → 커넥터가 cancelled로 끝내면 대화 화면으로. 다음 welcome(skipped)에도 다시 묻지 않는다.
    @Test func laterSkips() async {
        let fake = FakeConnector()
        let chat = store(fake)
        chat.apply(.frame(welcome(soul: "needed")))
        chat.apply(sessionFrame(session("asking", rev: 2, current: "name")))
        await chat.soul.later("hermes")
        #expect(soulFrames(fake).last?.body["type"] == .string("soul.cancel"))
        #expect(chat.soul.showsOnboarding("hermes")) // 커넥터가 끝내기 전까지는 그대로
        chat.apply(sessionFrame(session("cancelled", rev: 3)))
        #expect(!chat.soul.showsOnboarding("hermes"))
        #expect(chat.soul.notice == nil) // 이 기기가 누른 것이라 "끝났어요" 알림 없음
        chat.apply(.frame(welcome(soul: "skipped")))
        #expect(!chat.soul.showsOnboarding("hermes"))

        // 끝난 뒤 다음 welcome 전에 아직 needed로 보여도 다시 열지 않는다(새 진행을 만들지 않게).
        let other = ChatStore(outbox: nil)
        other.apply(.frame(welcome(soul: "needed")))
        other.apply(sessionFrame(session("asking", rev: 2, current: "name")))
        other.apply(sessionFrame(session("cancelled", rev: 3)))
        #expect(!other.soul.showsOnboarding("hermes"))
        #expect(other.soul.notice?.code == "expired") // 다른 기기·만료로 끝남
        // 진행이 없을 때(시작 실패)의 "나중에 하기"는 이 화면만 닫는다.
        let third = ChatStore(outbox: nil)
        third.apply(.frame(welcome(soul: "needed")))
        await third.soul.later("hermes")
        #expect(!third.soul.showsOnboarding("hermes"))
    }

    /// 비밀 모양 답: 커넥터가 저장하지 않고 soul_secret_like → 확인하면 같은 글을 confirmSecret: true로 새 봉투로 다시 보낸다.
    @Test func confirmSecretResends() async {
        let fake = FakeConnector()
        let chat = store(fake)
        chat.apply(.frame(welcome(soul: "needed")))
        chat.apply(sessionFrame(session("asking", rev: 2, current: "user")))
        #expect(await chat.soul.answer("hermes", text: "sk-abc"))
        let first = soulFrames(fake)[0]
        #expect(first.body["confirmSecret"] == nil && first.body["text"] == .string("sk-abc"))
        chat.apply(errorFrame("soul_secret_like", requestId: first.id))
        #expect(chat.soul.secretCheck?.message == "커넥터 문구")
        #expect(await chat.soul.confirmSecret())
        #expect(chat.soul.secretCheck == nil)
        let second = soulFrames(fake)[1]
        #expect(second.id != first.id)
        #expect(second.body["confirmSecret"] == .bool(true) && second.body["text"] == .string("sk-abc") && second.body["stepId"] == .string("user"))

        // 저장(soul.apply)도 같다. 고치기를 고르면 다시 보내지 않는다.
        chat.apply(sessionFrame(session("review", rev: 5, draft: true)))
        #expect(await chat.soul.save("hermes", content: "고친 글"))
        chat.apply(errorFrame("soul_secret_like", requestId: soulFrames(fake)[2].id))
        chat.soul.dismissSecret()
        #expect(await !chat.soul.confirmSecret())
        #expect(soulFrames(fake).count == 3)
        // 다른 기기·다른 요청의 오류는 이 저장소가 받지 않는다.
        #expect(!chat.soul.apply(error: Antee.Error(code: "soul_secret_like", message: "m", requestId: "someone-else")))
    }

    /// soul_changed: 알리고, 커넥터가 새 sessionId로 보낸 진행으로 처음부터. 옛 초안은 남지 않는다.
    @Test func soulChangedResets() async {
        let fake = FakeConnector()
        let chat = store(fake)
        chat.apply(.frame(welcome(soul: "needed")))
        chat.apply(sessionFrame(session("review", rev: 5, draft: true)))
        #expect(await chat.soul.save("hermes", content: "이름: 모모"))
        chat.apply(errorFrame("soul_changed", requestId: soulFrames(fake)[0].id))
        #expect(chat.soul.notice?.code == "soul_changed")
        chat.apply(sessionFrame(session("asking", id: "s2", rev: 1, current: "name")))
        #expect(chat.soul.sessions["hermes"]?.sessionId == "s2")
        #expect(chat.soul.sessions["hermes"]?.draft == nil)
        guard case .asking = chat.soul.screen(of: "hermes") else { Issue.record("처음부터 묻지 않음"); return }
        #expect(await chat.soul.answer("hermes", text: "루나"))
        #expect(soulFrames(fake).last?.body["sessionId"] == .string("s2") && soulFrames(fake).last?.body["baseRevision"] == .integer(1))

        // unknown_soul_session(만료 등): 진행을 지운다.
        chat.apply(errorFrame("unknown_soul_session", requestId: soulFrames(fake).last!.id))
        #expect(chat.soul.sessions["hermes"] == nil && !chat.soul.showsOnboarding("hermes"))
    }

    /// 저장 완료(done): 온보딩을 닫고 정한 이름을 보인다. soul_refresh_failed는 알림으로 남는다.
    @Test func doneShowsDisplayName() async {
        let fake = FakeConnector()
        let chat = store(fake)
        chat.apply(.frame(welcome(soul: "needed")))
        #expect(chat.soul.displayName(of: "hermes") == "hermes")
        chat.apply(sessionFrame(session("review", rev: 5, draft: true, name: "모모")))
        #expect(await chat.soul.save("hermes", content: "글"))
        chat.apply(errorFrame("soul_refresh_failed", requestId: soulFrames(fake)[0].id))
        chat.apply(sessionFrame(session("done", rev: 6, name: "모모")))
        #expect(!chat.soul.showsOnboarding("hermes"))
        #expect(chat.soul.displayName(of: "hermes") == "모모")
        #expect(chat.soul.notice?.code == "soul_refresh_failed")
        chat.apply(.frame(welcome(soul: "done", name: "모모")))
        #expect(chat.soul.displayName(of: "hermes") == "모모")
    }

    /// 커넥터가 다시 시작하면(instance 바뀜) 진행은 만료됐다: 알리고 받아 둔 진행을 버린다.
    @Test func restartExpires() {
        let chat = ChatStore(outbox: nil)
        chat.apply(.frame(welcome(soul: "needed", instance: "a")))
        chat.apply(sessionFrame(session("asking", rev: 2, current: "name")))
        chat.apply(.frame(welcome(soul: "needed", instance: "b")))
        #expect(chat.soul.sessions.isEmpty)
        #expect(chat.soul.notice?.code == "expired")
        #expect(chat.soul.needsBegin("hermes")) // 아직 needed라 다시 연다
    }

    /// 성격 정하기 대화(soulThreadId)는 읽기 전용: 보내기 불가, 큐에도 넣지 않는다. 기록은 질문 말풍선·알림 줄로 보인다.
    @Test func soulThreadIsReadOnly() throws {
        let outbox = try Outbox(container: FileManager.default.temporaryDirectory.appending(path: "soul-test-\(UUID().uuidString)"))
        let chat = ChatStore(outbox: outbox)
        chat.apply(.frame(welcome(soul: "done", thread: "st")))
        #expect(chat.soul.isSoulThread("st") && !chat.soul.isSoulThread("other"))
        #expect(!chat.canSend(to: "hermes", in: "st"))
        #expect(chat.send("안녕", to: "hermes", in: "st") == nil)
        #expect(outbox.pendingCount == 0)
        #expect(chat.canSend(to: "hermes", in: "other"))

        let q = #"{"type":"ACTIVITY_SNAPSHOT","messageId":"s1.name.q","activityType":"antee.soul","content":{"kind":"question","sessionId":"s1","stepId":"name","prompt":"저를 뭐라고 부를까요?"}}"#
        let r = #"{"type":"ACTIVITY_SNAPSHOT","messageId":"s1.result","activityType":"antee.soul","content":{"kind":"result","sessionId":"s1","outcome":"skipped"}}"#
        for b in [q, r] {
            chat.apply(.frame(env(#"{"v":1,"id":"\#(UUID().uuidString)","ch":"agui","ts":"2026-12-22T09:00:00Z","agentId":"hermes","threadId":"st","body":\#(b)}"#)))
        }
        let items = chat.items(in: "st")
        guard items.count == 2, case .message(let m) = items[0].kind, case .notice(let n, false) = items[1].kind else { Issue.record("기록 모양이 다름: \(items)"); return }
        #expect(m.role == .assistant && m.text == "저를 뭐라고 부를까요?")
        #expect(n == "나중에 하기로 건너뛰었습니다.")
    }
}
