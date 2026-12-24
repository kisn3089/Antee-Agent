import Foundation
import Testing
@testable import AgentKit

// 에이전트 성격 정하기(SOUL.md 온보딩) 화면 상태. PROTOCOL.md §6C.

private func env(_ json: String) -> Envelope { try! JSONDecoder().decode(Envelope.self, from: Data(json.utf8)) }

private func antee(_ body: String, id: String = UUID().uuidString, agent: String? = "hermes") -> String {
    let a = agent.map { #","agentId":"\#($0)""# } ?? ""
    return #"{"v":1,"id":"\#(id)","ch":"antee","ts":"2026-12-22T09:00:00Z"\#(a),"body":\#(body)}"#
}

private func welcomeBody(soul: String?, name: String? = nil, thread: String? = nil, instance: String = "i1") -> String {
    var agent = #"{"id":"hermes","kind":"hermes""#
    if let soul { agent += #","soul":"\#(soul)""# }
    if let name { agent += #","displayName":"\#(name)""# }
    if let thread { agent += #","soulThreadId":"\#(thread)""# }
    agent += "}"
    return #"{"type":"welcome","connectorVersion":"t","agui":"1.0","status":"osc7501-0.4","instance":"\#(instance)","agents":[\#(agent)]}"#
}

private func welcome(soul: String?, name: String? = nil, thread: String? = nil, instance: String = "i1") -> Envelope {
    env(antee(welcomeBody(soul: soul, name: name, thread: thread, instance: instance), agent: nil))
}

private let texts = #"{"confirmExisting":"다 있어요","keep":"이대로 쓰기","reask":"일부 고치기","later":"나중에 하기","consent":"바꿉니다","secretWarning":"비밀 같아요","tooLarge":"길어요"}"#
private let steps = #"[{"id":"name","prompt":"저를 뭐라고 부를까요?","suggestions":[],"maxChars":40,"keepable":false,"answer":"모모"},{"id":"user","prompt":"당신에 대해 알려 주세요","suggestions":[],"maxChars":2000,"keepable":true}]"#

/// soul.session 본문.
private func session(_ phase: String, id: String = "s1", rev: Int = 1, purpose: String = "onboarding", current: String? = nil,
                     draft: String? = nil, name: String? = nil, error: String? = nil) -> String {
    var s = #"{"sessionId":"\#(id)","agentId":"hermes","purpose":"\#(purpose)","phase":"\#(phase)","revision":\#(rev),"existing":{"exists":false,"isDefault":true,"chars":0,"tooLarge":false},"covered":[],"steps":\#(steps),"texts":\#(texts)"#
    if let current { s += #","current":"\#(current)""# }
    if let draft { s += #","draft":{"content":"\#(draft)","warnings":["secret_like"],"revisesLeft":9}"# }
    if let name { s += #","displayName":"\#(name)""# }
    if let error { s += #","error":{"code":"\#(error)","message":"초안을 만들지 못했어요."}"# }
    return #"{"type":"soul.session","session":\#(s)}}"#
}

private func sessionFrame(_ body: String) -> ConnectionEvent { .frame(env(antee(body))) }

private func errorFrame(_ code: String, requestId: String) -> ConnectionEvent {
    .frame(env(antee(#"{"type":"error","code":"\#(code)","message":"커넥터 문구","requestId":"\#(requestId)"}"#)))
}

/// 처리 메시지(soul.begin·hello 제외)를 봉투 id 기준 한 번씩(같은 봉투 재전송은 하나로).
private func soulFrames(_ fake: FakeConnector) -> [Envelope] {
    var seen: Set<String> = []
    return fake.frames.filter {
        guard case .string(let t)? = $0.body["type"], t.hasPrefix("soul."), t != "soul.begin" else { return false }
        return seen.insert($0.id).inserted
    }
}

@MainActor private func eventually(_ cond: () -> Bool) async {
    for _ in 0..<300 where !cond() { try? await Task.sleep(for: .milliseconds(10)) }
}

/// 큐(임시 폴더 Outbox)와 스트림이 붙은 저장소. 자동 재시도는 끼지 않게 백오프를 길게.
@MainActor private final class Rig {
    let fake = FakeConnector()
    let outbox: Outbox
    let chat: ChatStore
    private var stream: Task<Void, Never>?

    init(outbox existing: Outbox? = nil, soul: SoulStore = SoulStore()) async throws {
        outbox = try existing ?? Outbox(container: FileManager.default.temporaryDirectory.appending(path: "soul-test-\(UUID().uuidString)"))
        chat = ChatStore(outbox: outbox, backoff: Backoff(base: .seconds(60)), soul: soul)
        let chat = chat, fake = fake
        stream = Task { await chat.run(transport: InMemoryTransport(connector: fake)) }
        await eventually { chat.connection == .connected }
    }

    var soul: SoulStore { chat.soul }

    /// 큐가 빌 때까지(2xx·4xx) 기다린다.
    func drained() async {
        await chat.flush()
        await eventually { outbox.pendingCount == 0 && !chat.soul.sending }
    }

    /// 큐 폴더의 모든 파일(점 파일 포함) 내용.
    func diskContents() -> String {
        let names = (try? FileManager.default.contentsOfDirectory(atPath: outbox.directory.path)) ?? []
        return names.compactMap { try? String(contentsOf: outbox.directory.appending(path: $0), encoding: .utf8) }.joined()
    }

    deinit { stream?.cancel() }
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

    /// SoulSession.phase → 화면 단계. 판단 없이 그대로 옮긴다. 재시작 뒤 drafting은 커넥터가 review/failed + soul_draft_failed로 보낸다.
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
        chat.apply(sessionFrame(session("review", rev: 5, draft: "이름: 모모", error: "soul_draft_failed")))
        guard case .review(let draft) = soul.screen(of: "hermes") else { Issue.record("review가 아님"); return }
        #expect(draft.warnings == ["secret_like"] && draft.revisesLeft == 9)
        #expect(soul.sessions["hermes"]?.error?.code == "soul_draft_failed")
        chat.apply(sessionFrame(session("failed", rev: 6, error: "soul_draft_failed")))
        #expect(soul.screen(of: "hermes") == .failed)
        chat.apply(sessionFrame(session("someNewPhase", rev: 7)))
        #expect(soul.screen(of: "hermes") == .working) // 모르는 단계도 멈추지 않는다
        chat.apply(sessionFrame(session("review", rev: 5, draft: "이름: 모모")))
        #expect(soul.screen(of: "hermes") == .working) // 같은 진행의 옛 revision은 버린다
    }

    /// begin은 조회: 큐를 거치지 않고 바로 보내 응답 본문의 soul.session을 쓴다. locale을 보낸다. 거절되면 이유를 보인다.
    @Test func beginUsesReplyBody() async throws {
        let rig = try await Rig()
        rig.fake.replyFrames(.status(200, Data(antee(session("asking", current: "name")).utf8)),
                             .status(422, Data(antee(#"{"type":"error","code":"soul_unsupported","message":"지원하지 않음"}"#).utf8)))
        rig.chat.apply(.frame(welcome(soul: "needed")))
        await rig.soul.begin("hermes", purpose: "onboarding")
        #expect(rig.fake.frames.first?.body["purpose"] == .string("onboarding"))
        #expect(rig.fake.frames.first?.body["locale"] == .string(AgentLanguage.current().rawValue)) // 기기 로캘이 아니라 대화 언어 설정
        #expect(rig.outbox.pendingCount == 0 && rig.chat.pendingCount == 0)
        #expect(rig.soul.screen(of: "hermes") != .loading)
        #expect(!rig.soul.needsBegin("hermes"))

        let other = ChatStore(outbox: nil)
        other.soul.transport = InMemoryTransport(connector: rig.fake)
        other.apply(.frame(welcome(soul: "needed")))
        await other.soul.begin("hermes", purpose: "onboarding")
        #expect(other.soul.screen(of: "hermes") == .unavailable("지원하지 않음"))
        #expect(!other.soul.needsBegin("hermes")) // 실패한 begin을 되풀이하지 않는다(다시 시도 버튼으로)
        other.soul.retryBegin("hermes")
        #expect(other.soul.needsBegin("hermes"))
    }

    /// 화면의 `.task(id:)`는 begin이 needsBegin을 바꾸면 취소된다. 그 취소가 요청까지 번지면 응답 없이 "불러오는 중"에 멈춘다.
    @Test func beginIfNeededSurvivesCallerCancel() async throws {
        let rig = try await Rig()
        let slow = SlowTransport(inner: InMemoryTransport(connector: rig.fake))
        rig.soul.transport = slow
        rig.fake.replyFrames(.status(200, Data(antee(session("asking", current: "name")).utf8)))
        rig.chat.apply(.frame(welcome(soul: "needed")))
        let caller = Task { await rig.soul.beginIfNeeded("hermes") }
        await eventually { !rig.soul.needsBegin("hermes") } // 보내는 중
        caller.cancel() // 화면이 task id 변경으로 취소한 것과 같다
        await caller.value
        #expect(rig.soul.sessions["hermes"] != nil)
        #expect(rig.soul.screen(of: "hermes") != .loading)
    }

    /// 처리 메시지는 큐로 간다. 한 번에 하나: 앞 것이 커넥터에 닿기 전에는 다음 요청을 받지 않는다(커넥터가 마지막 봉투 id로 멱등).
    /// "이대로 쓰기"(soul.keep)·"일부 고치기"(soul.reask)의 baseRevision은 받은 revision, 이름은 바꿨을 때만 보낸다.
    @Test func actionsGoThroughOutboxOneAtATime() async throws {
        let rig = try await Rig()
        rig.fake.replyFrames(.status(503))
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("confirmExisting", rev: 3, name: "모모")))
        #expect(rig.soul.keepExisting("hermes", displayName: "모모"))
        #expect(rig.soul.sending && rig.outbox.pendingCount == 1) // 디스크 큐에 있다
        #expect(!rig.soul.reask("hermes")) // 보내는 중에는 다음 요청을 막는다
        await eventually { rig.fake.frames.count == 1 } // 503: 남는다
        #expect(rig.outbox.pendingCount == 1 && rig.soul.sending)
        await rig.drained() // 다시 보내 204
        #expect(rig.soul.keepExisting("hermes", displayName: " 루나 "))
        await rig.drained()
        #expect(rig.soul.reask("hermes"))
        await rig.drained()
        let frames = soulFrames(rig.fake)
        #expect(frames.map { $0.body["type"] } == [.string("soul.keep"), .string("soul.keep"), .string("soul.reask")])
        #expect(rig.fake.frames.filter { $0.id == frames[0].id }.count >= 2) // 같은 봉투를 다시 보냄(멱등 키)
        #expect(frames[0].body["displayName"] == nil)
        #expect(frames[1].body["displayName"] == .string("루나"))
        #expect(frames.allSatisfy { $0.body["sessionId"] == .string("s1") && $0.body["baseRevision"] == .integer(3) })
    }

    /// 커넥터 저장 실패: HTTP 500(store_failed)은 큐에 남아 다시 보내고, error 봉투의 store_failed는 알린다. 4xx 거절도 알린다.
    @Test func storeFailedAndRejection() async throws {
        let rig = try await Rig()
        rig.fake.replyFrames(.status(500, errorData("store_failed")), .status(400, errorData("invalid_body")))
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("asking", rev: 2, current: "user")))
        rig.soul.setAnswerText("hermes", "개발자예요")
        #expect(rig.soul.answer("hermes"))
        await eventually { rig.fake.frames.count == 1 }
        #expect(rig.outbox.pendingCount == 1 && rig.soul.notice == nil) // 500은 실패가 아니라 다시 보낼 것
        await rig.drained() // 두 번째 시도는 400
        #expect(rig.soul.notice?.code == "invalid_body")
        #expect(rig.soul.answerText("hermes") == "개발자예요") // 거절돼도 글은 남는다
        #expect(rig.soul.answer("hermes")) // 거절된 뒤 다시 보낼 수 있다
        await rig.drained()
        rig.chat.apply(errorFrame("store_failed", requestId: soulFrames(rig.fake).last!.id))
        #expect(rig.soul.notice?.code == "store_failed" && rig.soul.notice?.message == "커넥터 문구")
        #expect(rig.soul.sessions["hermes"] != nil) // 진행 그대로
    }

    /// Outbox 파일에 soul.apply 전문이 잠시 남는다: 커넥터가 받으면(2xx) 바로 지워져 큐 폴더 어디에도 남지 않는다.
    @Test func applyContentLeavesDiskAfterSend() async throws {
        let rig = try await Rig()
        rig.fake.replyFrames(.networkError)
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("review", rev: 5, draft: "초안")))
        rig.soul.setReviewText("hermes", "비밀-전문-12345")
        #expect(rig.soul.save("hermes"))
        await eventually { rig.fake.frames.count == 1 }
        #expect(rig.diskContents().contains("비밀-전문-12345")) // 보내지 못한 동안은 디스크에 있다(유실 금지)
        await rig.drained()
        #expect(soulFrames(rig.fake).last?.body["content"] == .string("비밀-전문-12345"))
        #expect(!rig.diskContents().contains("비밀-전문-12345"))
        #expect(rig.outbox.pendingCount == 0)
    }

    /// "나중에 하기": soul.cancel을 큐에 넣고 바로 닫는다(오프라인이어도). 커넥터가 cancelled로 끝내면 알림 없이 끝. 다음 welcome(skipped)에도 다시 묻지 않는다.
    /// 다른 기기에서 끝난 진행은 이 기기에 보이던 것만 알린다.
    @Test func laterSkips() async throws {
        let rig = try await Rig()
        rig.fake.replyFrames(.networkError)
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("asking", rev: 2, current: "name")))
        rig.soul.later("hermes")
        #expect(!rig.soul.showsOnboarding("hermes")) // 커넥터에 닿기 전에도 닫는다
        #expect(rig.outbox.pendingCount == 1)
        await rig.drained()
        #expect(soulFrames(rig.fake).last?.body["type"] == .string("soul.cancel"))
        rig.chat.apply(sessionFrame(session("cancelled", rev: 3)))
        #expect(!rig.soul.showsOnboarding("hermes"))
        #expect(rig.soul.notice == nil) // 이 기기가 누른 것이라 알림 없음
        rig.chat.apply(.frame(welcome(soul: "skipped")))
        #expect(!rig.soul.showsOnboarding("hermes"))

        // 이 기기에 보이던 온보딩이 다른 기기에서 끝남: 알린다. 끝난 뒤 다음 welcome 전에 needed로 보여도 다시 열지 않는다.
        let other = ChatStore(outbox: nil)
        other.apply(.frame(welcome(soul: "needed")))
        other.apply(sessionFrame(session("asking", rev: 2, current: "name")))
        other.apply(sessionFrame(session("cancelled", rev: 3)))
        #expect(!other.soul.showsOnboarding("hermes"))
        #expect(other.soul.notice?.code == "ended")
        // 다른 기기가 연 고치기(edit)는 이 기기에 보이지 않았으니 끝나도 알리지 않는다.
        let bystander = ChatStore(outbox: nil)
        bystander.apply(.frame(welcome(soul: "done")))
        bystander.apply(sessionFrame(session("asking", rev: 2, purpose: "edit", current: "name")))
        #expect(!bystander.soul.showsOnboarding("hermes"))
        bystander.apply(sessionFrame(session("cancelled", rev: 3, purpose: "edit")))
        #expect(bystander.soul.notice == nil)
        // 진행이 없을 때(시작 실패)의 "나중에 하기"는 이 화면만 닫는다.
        let third = ChatStore(outbox: nil)
        third.apply(.frame(welcome(soul: "needed")))
        third.soul.later("hermes")
        #expect(!third.soul.showsOnboarding("hermes"))
    }

    /// 비밀 모양: 커넥터가 저장하지 않고 soul_secret_like → 사용자가 확인하면 같은 글을 confirmSecret: true로 새 봉투로(큐 경유) 다시 보낸다.
    /// 저절로 다시 보내지 않고, 큐에 넣지 못하면 확인을 남겨 둔다. 진행이 끝나면 확인도 지운다.
    @Test func confirmSecretResends() async throws {
        let rig = try await Rig()
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("asking", rev: 2, current: "user")))
        rig.soul.setAnswerText("hermes", "sk-abc")
        #expect(rig.soul.answer("hermes"))
        await rig.drained()
        let first = soulFrames(rig.fake)[0]
        #expect(first.body["confirmSecret"] == nil && first.body["text"] == .string("sk-abc"))
        rig.chat.apply(errorFrame("soul_secret_like", requestId: first.id))
        #expect(rig.soul.secretCheck?.message == "커넥터 문구" && rig.soul.secretCheck?.isSave == false)
        await rig.drained()
        #expect(soulFrames(rig.fake).count == 1) // 저절로 다시 보내지 않는다

        // 다른 요청이 큐에 있으면(보내는 중) 넣지 못한다: 확인은 그대로 남아 다시 누를 수 있다.
        rig.fake.replyFrames(.networkError)
        #expect(rig.soul.answer("hermes", keep: true))
        #expect(!rig.soul.confirmSecret())
        #expect(rig.soul.secretCheck != nil)
        await rig.drained()
        #expect(rig.soul.confirmSecret())
        #expect(rig.soul.secretCheck == nil)
        await rig.drained()
        let second = soulFrames(rig.fake).last!
        #expect(second.id != first.id)
        #expect(second.body["confirmSecret"] == .bool(true) && second.body["text"] == .string("sk-abc") && second.body["stepId"] == .string("user"))

        // 저장(soul.apply): 버튼 문구용 isSave. "고치기"를 고르면 다시 보내지 않는다.
        rig.chat.apply(sessionFrame(session("review", rev: 5, draft: "글")))
        #expect(rig.soul.save("hermes"))
        await rig.drained()
        rig.chat.apply(errorFrame("soul_secret_like", requestId: soulFrames(rig.fake).last!.id))
        #expect(rig.soul.secretCheck?.isSave == true)
        rig.soul.dismissSecret()
        #expect(!rig.soul.confirmSecret())
        // 확인을 기다리는 중에 진행이 끝나면 확인도 지운다.
        #expect(rig.soul.save("hermes"))
        await rig.drained()
        rig.chat.apply(errorFrame("soul_secret_like", requestId: soulFrames(rig.fake).last!.id))
        #expect(rig.soul.secretCheck != nil)
        rig.chat.apply(sessionFrame(session("cancelled", rev: 6)))
        #expect(rig.soul.secretCheck == nil && !rig.soul.confirmSecret())
        // 다른 기기·다른 요청의 오류는 이 저장소가 받지 않는다.
        #expect(!rig.soul.apply(error: Antee.Error(code: "soul_secret_like", message: "m", requestId: "someone-else")))
    }

    /// soul_changed: 알리고, 커넥터가 새 sessionId로 보낸 진행으로 처음부터. 옛 진행의 늦은 업데이트·오류는 버린다.
    /// unknown_soul_session은 가리키는 진행이 지금 진행일 때만 지운다.
    @Test func soulChangedAndUnknownSession() async throws {
        let rig = try await Rig()
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("review", rev: 5, draft: "이름: 모모")))
        #expect(rig.soul.save("hermes"))
        await rig.drained()
        let old = soulFrames(rig.fake)[0]
        rig.chat.apply(errorFrame("soul_changed", requestId: old.id))
        #expect(rig.soul.notice?.code == "soul_changed")
        rig.chat.apply(sessionFrame(session("asking", id: "s2", rev: 1, current: "name")))
        #expect(rig.soul.sessions["hermes"]?.sessionId == "s2" && rig.soul.sessions["hermes"]?.draft == nil)
        rig.chat.apply(sessionFrame(session("review", id: "s1", rev: 9, draft: "옛 초안"))) // 바뀐 진행의 늦은 업데이트
        #expect(rig.soul.sessions["hermes"]?.sessionId == "s2")
        rig.soul.setAnswerText("hermes", "루나")
        #expect(rig.soul.answer("hermes"))
        await rig.drained()
        let current = soulFrames(rig.fake).last!
        #expect(current.body["sessionId"] == .string("s2") && current.body["baseRevision"] == .integer(1))

        // 옛 진행(s1)을 가리키는 unknown_soul_session: 지금 진행(s2)을 지우지 않는다. 알림도 없다.
        rig.soul.dismissNotice()
        rig.chat.apply(errorFrame("unknown_soul_session", requestId: old.id))
        #expect(rig.soul.sessions["hermes"]?.sessionId == "s2" && rig.soul.notice == nil)
        // 커넥터 재시작으로 받아 둔 진행을 비운 사이(begin 응답 전) 온 unknown_soul_session도 지금 진행이 아니라 무시한다.
        rig.fake.replyFrames(.networkError)
        rig.chat.apply(.frame(welcome(soul: "needed", instance: "restarted")))
        rig.chat.apply(errorFrame("unknown_soul_session", requestId: current.id))
        #expect(rig.soul.notice == nil)
        rig.chat.apply(sessionFrame(session("asking", id: "s2", rev: 2, current: "name"))) // 스냅숏이 같은 진행을 다시 보냄
        // 지금 진행을 가리키면 지운다.
        #expect(rig.soul.answer("hermes", keep: true))
        await rig.drained()
        rig.chat.apply(errorFrame("unknown_soul_session", requestId: soulFrames(rig.fake).last!.id))
        #expect(rig.soul.sessions["hermes"] == nil && !rig.soul.showsOnboarding("hermes"))
    }

    /// 끝난 진행: 끝낸 봉투가 다시 처리되어 오는 unknown_soul_session과 늦게 온 옛 soul.session은 무시한다.
    @Test func finishedSessionStaysFinished() async throws {
        let rig = try await Rig()
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("confirmExisting", rev: 3)))
        #expect(rig.soul.keepExisting("hermes"))
        await rig.drained()
        let keep = soulFrames(rig.fake)[0]
        rig.chat.apply(sessionFrame(session("done", rev: 4, name: "모모")))
        rig.chat.apply(sessionFrame(session("confirmExisting", rev: 3))) // 늦게 온 옛 업데이트
        #expect(rig.soul.sessions["hermes"] == nil && !rig.soul.showsOnboarding("hermes"))
        rig.chat.apply(errorFrame("unknown_soul_session", requestId: keep.id)) // 끝낸 봉투가 다시 처리됨
        #expect(rig.soul.notice == nil && !rig.soul.showsOnboarding("hermes"))
    }

    /// 입력 중인 답·미리보기에서 고친 글은 저장소 메모리에 진행별로 남는다: 큐 대기·저장 실패(review→applying→review)·재연결에도
    /// 그대로이고, 다음 단계·새 초안이면 바뀌며, 진행이 끝나면 지운다.
    @Test func typedTextSurvives() async throws {
        let rig = try await Rig()
        rig.fake.replyFrames(.networkError)
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("asking", rev: 2, current: "user")))
        rig.soul.setAnswerText("hermes", "개발자")
        #expect(rig.soul.answer("hermes"))
        #expect(rig.soul.answerText("hermes") == "개발자" && rig.soul.sending) // 보내는 중에도 글은 남는다
        rig.chat.apply(.frame(welcome(soul: "needed"))) // 같은 커넥터에 다시 붙음(스냅숏)
        rig.chat.apply(sessionFrame(session("asking", rev: 2, current: "user")))
        #expect(rig.soul.answerText("hermes") == "개발자")
        await rig.drained()
        rig.chat.apply(sessionFrame(session("asking", rev: 3, current: "name"))) // 다음 단계
        #expect(rig.soul.answerText("hermes") == "")

        rig.chat.apply(sessionFrame(session("review", rev: 4, draft: "초안")))
        #expect(rig.soul.reviewText("hermes") == "초안")
        rig.soul.setReviewText("hermes", "고친 글")
        #expect(rig.soul.save("hermes"))
        await rig.drained()
        #expect(soulFrames(rig.fake).last?.body["content"] == .string("고친 글"))
        rig.chat.apply(sessionFrame(session("applying", rev: 5, draft: "초안")))
        rig.chat.apply(sessionFrame(session("review", rev: 6, draft: "초안"))) // 쓰기 실패로 되돌아옴
        #expect(rig.soul.reviewText("hermes") == "고친 글") // 원래 초안으로 돌아가지 않는다
        rig.chat.apply(sessionFrame(session("review", rev: 7, draft: "새 초안"))) // 다시 쓰기 결과
        #expect(rig.soul.reviewText("hermes") == "새 초안")
        rig.soul.setReviewText("hermes", "또 고침")
        rig.chat.apply(sessionFrame(session("asking", rev: 8, current: "user", draft: "새 초안")))
        rig.soul.setAnswerText("hermes", "남은 글")
        #expect(!rig.soul.answerTexts.isEmpty && !rig.soul.editedTexts.isEmpty)
        rig.chat.apply(sessionFrame(session("done", rev: 9)))
        #expect(rig.soul.answerTexts.isEmpty && rig.soul.editedTexts.isEmpty) // 끝나면 메모리에서도 지운다
    }

    /// 저장 완료(done): 온보딩을 닫고 정한 이름을 보인다. soul_refresh_failed는 알림으로 남는다.
    @Test func doneShowsDisplayName() async throws {
        let rig = try await Rig()
        rig.chat.apply(.frame(welcome(soul: "needed")))
        #expect(rig.soul.displayName(of: "hermes") == "hermes")
        rig.chat.apply(sessionFrame(session("review", rev: 5, draft: "글", name: "모모")))
        #expect(rig.soul.save("hermes"))
        await rig.drained()
        rig.chat.apply(errorFrame("soul_refresh_failed", requestId: soulFrames(rig.fake)[0].id))
        rig.chat.apply(sessionFrame(session("done", rev: 6, name: "모모")))
        #expect(!rig.soul.showsOnboarding("hermes"))
        #expect(rig.soul.displayName(of: "hermes") == "모모")
        #expect(rig.soul.notice?.code == "soul_refresh_failed")
        rig.chat.apply(.frame(welcome(soul: "done", name: "모모")))
        #expect(rig.soul.displayName(of: "hermes") == "모모")
    }

    /// 재연결(스트림 welcome): 진행은 커넥터 DB에 남으니 만료로 보지 않는다. 커넥터가 다시 시작했으면(instance 바뀜) 받아 둔 진행만 비우고,
    /// 열려 있던 온보딩은 soul.begin을 다시 불러 같은 진행을 받는다. 끊긴 사이 끝난 온보딩(welcome이 needed 아님)은 닫는다.
    @Test func reconnectResumes() async throws {
        let rig = try await Rig()
        rig.chat.apply(.frame(welcome(soul: "needed", instance: "a")))
        rig.chat.apply(sessionFrame(session("asking", rev: 2, current: "name")))
        rig.fake.replyFrames(.status(200, Data(antee(session("asking", rev: 3, current: "name")).utf8)))
        rig.chat.apply(.frame(welcome(soul: "needed", instance: "b")))
        #expect(rig.soul.notice == nil) // 만료 알림 없음
        await eventually { rig.soul.sessions["hermes"]?.revision == 3 }
        #expect(rig.soul.sessions["hermes"]?.sessionId == "s1")
        #expect(rig.fake.frames.last?.body["type"] == .string("soul.begin"))

        // 같은 커넥터에 다시 붙어도(스냅숏) 진행을 비우지 않고 begin을 다시 부른다.
        rig.fake.replyFrames(.status(200, Data(antee(session("asking", rev: 3, current: "name")).utf8)))
        let before = rig.fake.frames.count
        rig.chat.apply(.frame(welcome(soul: "needed", instance: "b")))
        #expect(rig.soul.sessions["hermes"] != nil)
        await eventually { rig.fake.frames.count == before + 1 }
        #expect(rig.fake.frames.last?.body["type"] == .string("soul.begin"))

        // 꺼진 사이 SOUL.md가 바뀌어 다시 정한 진행은 새 sessionId다. 옛 진행에 보낸 요청의 unknown_soul_session은 새 진행을 지우지 않는다.
        #expect(rig.soul.answer("hermes", keep: true))
        await rig.drained()
        let stale = soulFrames(rig.fake).last!
        rig.fake.replyFrames(.status(200, Data(antee(session("asking", id: "s9", rev: 1, current: "name")).utf8)))
        rig.chat.apply(.frame(welcome(soul: "needed", instance: "c")))
        await eventually { rig.soul.sessions["hermes"]?.sessionId == "s9" }
        rig.chat.apply(errorFrame("unknown_soul_session", requestId: stale.id))
        #expect(rig.soul.sessions["hermes"]?.sessionId == "s9" && rig.soul.notice == nil)

        // 끊긴 사이 다른 기기가 끝냄: welcome이 done이면 닫고 begin을 부르지 않는다.
        let count = rig.fake.frames.count
        rig.chat.apply(.frame(welcome(soul: "done", instance: "b")))
        #expect(rig.soul.sessions["hermes"] == nil && !rig.soul.showsOnboarding("hermes"))
        try await Task.sleep(for: .milliseconds(50))
        #expect(rig.fake.frames.count == count)
    }

    /// 앱이 다시 켜졌을 때 디스크 큐에 남은 soul.apply(A1): "보내는 중"으로 막아 새 저장(A2)이 쌓이지 않고, 미리보기는 큐의 글을 보인다.
    /// 남은 요청의 오류(비밀 확인)도 받는다.
    @Test func restoresQueuedSoulFramesAfterRelaunch() async throws {
        let outbox = try Outbox(container: FileManager.default.temporaryDirectory.appending(path: "soul-test-\(UUID().uuidString)"))
        let a1 = try Envelope(ch: Channel.antee, body: Antee.SoulApply(sessionId: "s1", content: "A1 글", baseRevision: 5), agentId: "hermes")
        try outbox.enqueue(a1)
        let fake = FakeConnector()
        fake.replyFrames(.networkError) // 스트림이 붙자마자 도는 비우기는 실패
        let chat = ChatStore(outbox: outbox, backoff: Backoff(base: .seconds(60)))
        #expect(chat.soul.sending && chat.soul.finishing)
        let stream = Task { await chat.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        chat.apply(.frame(welcome(soul: "needed")))
        chat.apply(sessionFrame(session("review", rev: 5, draft: "초안")))
        #expect(chat.soul.reviewText("hermes") == "A1 글") // 본 글 = 저장될 글
        chat.soul.setReviewText("hermes", "A2 글")
        #expect(!chat.soul.save("hermes")) // 남은 저장 뒤에 새 저장을 쌓지 않는다
        await eventually { fake.frames.count >= 1 }
        await chat.flush()
        await eventually { !chat.soul.sending }
        #expect(fake.frames.filter { $0.body["type"] == .string("soul.apply") }.allSatisfy { $0.id == a1.id })
        chat.apply(errorFrame("soul_secret_like", requestId: a1.id))
        #expect(chat.soul.secretCheck?.isSave == true) // 되살린 요청의 오류도 받는다
    }

    /// 저장·이대로 쓰기가 큐에 있으면 "나중에 하기"를 받지 않는다(저장이 먼저 되므로). 답이 큐에 있을 때는 그 뒤에 취소를 넣어 순서대로 보낸다.
    @Test func laterWhileQueued() async throws {
        let rig = try await Rig()
        rig.fake.replyFrames(.networkError)
        rig.chat.apply(.frame(welcome(soul: "needed")))
        rig.chat.apply(sessionFrame(session("review", rev: 5, draft: "초안")))
        #expect(rig.soul.save("hermes"))
        #expect(rig.soul.finishing)
        rig.soul.later("hermes")
        #expect(rig.soul.showsOnboarding("hermes") && rig.outbox.pendingCount == 1)
        await rig.drained()
        #expect(!soulFrames(rig.fake).contains { $0.body["type"] == .string("soul.cancel") })

        rig.fake.replyFrames(.networkError)
        rig.chat.apply(sessionFrame(session("asking", rev: 6, current: "user")))
        rig.soul.setAnswerText("hermes", "답")
        #expect(rig.soul.answer("hermes") && !rig.soul.finishing)
        rig.soul.later("hermes") // 보내는 중이어도 넣는다(force)
        #expect(rig.outbox.pendingCount == 2 && !rig.soul.showsOnboarding("hermes"))
        await rig.drained()
        #expect(soulFrames(rig.fake).suffix(2).map { $0.body["type"] } == [.string("soul.answer"), .string("soul.cancel")])
    }

    /// requestId 없는 store_failed(커넥터가 진행 저장에 실패해 메모리의 진행을 버림)와 다른 기기 요청의 store_failed:
    /// 받아 둔 진행을 지워 begin으로 다시 받게 하고 알린다. 대화 목록 오류로 가지 않는다.
    @Test func storeFailedWithoutRequestResets() {
        for rid in [nil, "other-device"] as [String?] {
            let chat = ChatStore(outbox: nil)
            chat.apply(.frame(welcome(soul: "needed")))
            chat.apply(sessionFrame(session("drafting", rev: 4)))
            let r = rid.map { #","requestId":"\#($0)""# } ?? ""
            chat.apply(.frame(env(antee(#"{"type":"error","code":"store_failed","message":"다시 열면 이어 갑니다"\#(r)}"#))))
            #expect(chat.soul.sessions["hermes"] == nil && chat.soul.needsBegin("hermes"))
            #expect(chat.soul.notice?.code == "store_failed" && chat.soul.notice?.message == "다시 열면 이어 갑니다")
            #expect(chat.threads.failure == nil)
        }
    }

    /// begin이 409(킬 스위치)로 거절되면 본문의 커넥터 문구를 보인다.
    @Test func beginHaltedShowsConnectorMessage() async {
        let fake = FakeConnector()
        fake.replyFrames(.status(409, Data(antee(#"{"type":"error","code":"halted","message":"정지 중이에요"}"#).utf8)))
        let chat = ChatStore(outbox: nil)
        chat.soul.transport = InMemoryTransport(connector: fake)
        chat.apply(.frame(welcome(soul: "needed")))
        await chat.soul.begin("hermes", purpose: "onboarding")
        #expect(chat.soul.screen(of: "hermes") == .unavailable("정지 중이에요"))
    }

    /// 응답 대기 120초는 soul.apply에만. 다른 프레임은 전송 기본값.
    @Test func applyOnlyGetsLongTimeout() throws {
        let apply = try Envelope(ch: Channel.antee, body: Antee.SoulApply(sessionId: "s", content: "c", baseRevision: 1))
        let keep = try Envelope(ch: Channel.antee, body: Antee.SoulKeep(sessionId: "s", baseRevision: 1))
        #expect(URLSessionTransport.timeout(for: apply) == 120)
        #expect(URLSessionTransport.timeout(for: keep) == nil)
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

    /// 온보딩 기록은 기본 채팅에 남는다(ADR-032): antee.soul 기록을 받아도 그 대화는 계속 쓸 수 있다.
    @Test func soulActivityKeepsThreadWritable() throws {
        let chat = ChatStore(outbox: nil)
        chat.apply(.frame(welcome(soul: "needed")))
        let q = #"{"type":"ACTIVITY_SNAPSHOT","messageId":"s1.name.q","activityType":"antee.soul","content":{"kind":"question","sessionId":"s1","stepId":"name","prompt":"저를 뭐라고 부를까요?"}}"#
        chat.apply(.frame(env(#"{"v":1,"id":"\#(UUID().uuidString)","ch":"agui","ts":"2026-12-22T09:00:00Z","agentId":"hermes","threadId":"main","body":\#(q)}"#)))
        #expect(chat.items(in: "main").count == 1)
        #expect(!chat.soul.isSoulThread("main") && chat.canSend(to: "hermes", in: "main"))
    }

    /// 입력칸은 커넥터가 준 defaultAnswer로 미리 채운다. 사용자가 지우거나 고친 글은 같은 단계의 새 revision에도 남고,
    /// 기본값은 다음 단계로 새지 않는다.
    @Test func answerTextStartsWithDefault() {
        let chat = ChatStore(outbox: nil)
        let steps = #"[{"id":"name","prompt":"저를 뭐라고 부를까요?","suggestions":["모모"],"defaultAnswer":"antee","maxChars":40,"keepable":false},{"id":"persona","prompt":"어떤 성격?","suggestions":[],"maxChars":2000,"keepable":false}]"#
        func body(_ rev: Int, _ current: String) -> String {
            #"{"type":"soul.session","session":{"sessionId":"s1","agentId":"hermes","purpose":"onboarding","phase":"asking","revision":\#(rev),"existing":{"exists":false,"isDefault":true,"chars":0,"tooLarge":false},"covered":[],"steps":\#(steps),"texts":\#(texts),"current":"\#(current)"}}"#
        }
        chat.apply(sessionFrame(body(1, "name")))
        #expect(chat.soul.answerText("hermes") == "antee")
        chat.soul.setAnswerText("hermes", "")
        #expect(chat.soul.answerText("hermes") == "")
        chat.soul.setAnswerText("hermes", "토리")
        chat.apply(sessionFrame(body(2, "name"))) // 같은 단계(거절·다른 기기 변경 등): 고친 글을 둔다
        #expect(chat.soul.answerText("hermes") == "토리")
        chat.apply(sessionFrame(body(3, "persona")))
        #expect(chat.soul.answerText("hermes") == "")
    }

    /// soul.begin의 locale은 기기 로캘이 아니라 대화 언어 설정이다.
    @Test func beginSendsLanguageSetting() async throws {
        let d = try #require(UserDefaults(suiteName: "soul-lang-\(UUID().uuidString)"))
        d.set("en", forKey: AgentLanguage.key)
        let rig = try await Rig(soul: SoulStore(defaults: d))
        rig.fake.replyFrames(.status(200, Data(antee(session("asking", current: "name")).utf8)))
        rig.chat.apply(.frame(welcome(soul: "needed")))
        await rig.soul.begin("hermes", purpose: "onboarding")
        #expect(rig.fake.frames.first?.body["locale"] == .string("en"))
    }

    /// 대화 언어는 기기 설정이고 기본은 한국어다(모르는 값도 한국어).
    @Test func agentLanguageDefaultsToKorean() throws {
        let d = try #require(UserDefaults(suiteName: "soul-lang-\(UUID().uuidString)"))
        #expect(AgentLanguage.current(d) == .ko)
        d.set("en", forKey: AgentLanguage.key)
        #expect(AgentLanguage.current(d) == .en)
        d.set("xx", forKey: AgentLanguage.key)
        #expect(AgentLanguage.current(d) == .ko)
    }
}

/// 응답 전에 잠시 머무는 전송. 부른 Task가 취소되면 URLSessionTransport처럼 CancellationError를 던진다.
private struct SlowTransport: ConnectorTransport {
    let inner: InMemoryTransport
    func pair(token: String) async throws { try await inner.pair(token: token) }
    func send(_ frame: Envelope) async throws -> Envelope? {
        try await Task.sleep(for: .milliseconds(200))
        return try await inner.send(frame)
    }
    func openStream(lastEventID: String?) async throws -> AsyncThrowingStream<StreamItem, any Error> { try await inner.openStream(lastEventID: lastEventID) }
}
