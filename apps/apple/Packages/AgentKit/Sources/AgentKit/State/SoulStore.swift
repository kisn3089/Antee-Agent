// 손으로 쓴 파일. 에이전트 성격 정하기(SOUL.md 온보딩) 화면 상태(DESIGN.md ADR-032·§8.10, PROTOCOL.md §6C).
// 진행·판단은 커넥터의 SoulSession이 원천이다. 여기서는 받은 값을 화면 단계로 옮기고 soul.* 요청을 보내기만 한다(AGENTS.md "앱에 비즈니스 로직 금지").
// 질문·버튼 문구도 커넥터가 준 것(SoulStep·SoulTexts)을 그대로 쓴다.
import Foundation
import Observation

/// 온보딩 화면이 그릴 단계. 커넥터 `SoulSession.phase`를 그대로 옮긴다.
public enum SoulScreen: Sendable, Equatable {
    /// `soul.begin` 응답 전.
    case loading
    /// `soul.begin`이 거절되거나 닿지 못함. 사람이 읽을 이유.
    case unavailable(String)
    /// 분석·초안·저장 중(analyzing·drafting·applying). 모르는 phase도 여기로(새 커넥터가 단계를 더해도 멈추지 않게).
    case working
    /// 다음에 답할 단계(`current`).
    case asking(Antee.SoulStep)
    /// 4항목이 다 있음: "이대로 쓰기 / 일부 고치기".
    case confirmExisting
    /// 초안 미리보기·고치기·저장(고정 네이티브 화면).
    case review(Antee.SoulDraft)
    /// 첫 초안을 만들지 못함. `soul.revise`로 다시 시도한다.
    case failed
}

/// 화면에 한 번 알릴 일. `code`는 커넥터 오류 코드(soul_changed, soul_refresh_failed 등), `message`는 커넥터 문구.
public struct SoulNotice: Sendable, Equatable, Identifiable {
    public let id: String
    public let agentId: String
    public let code: String
    public let message: String
}

/// 비밀 모양이라 커넥터가 저장하지 않은 요청(`soul_secret_like`). 사용자가 확인하면 같은 글을 `confirmSecret: true`로 다시 보낸다.
public struct SoulSecretCheck: Sendable, Equatable, Identifiable {
    public let id: String
    public let agentId: String
    public let message: String
    /// 저장(`soul.apply`) 요청이었는가. 확인 버튼이 결과를 드러내게 한다("그대로 저장" / "그대로 보내기").
    public let isSave: Bool
}

/// 에이전트별 온보딩 상태와 soul.* 전송.
///
/// soul.* 처리 메시지(answer·revise·apply·keep·reask·cancel)는 다른 메시지처럼 오프라인 큐(Outbox)로 보낸다(AGENTS.md "유실 금지",
/// PROTOCOL.md §6C: 진행이 커넥터 DB에 남아 재시작 뒤에도 같은 진행으로 처리되고, 봉투 id로 멱등). `soul.begin`은 조회라 큐 밖에서 바로 보낸다.
/// 커넥터는 마지막 봉투 id 하나로 중복을 막으므로 soul.* 는 한 번에 하나만 큐에 둔다(`sending` 동안 다음 요청을 받지 않는다).
/// 입력 중인 답·미리보기에서 고친 글은 이 저장소 메모리에 진행별로 두어, 큐 대기·저장 실패·재연결로 화면이 다시 만들어져도 남고 진행이 끝나면 지운다.
/// @MainActor @Observable: 화면 상태라 메인 스레드에서만 바꾸고, 읽은 속성이 바뀌면 SwiftUI가 다시 그린다.
@MainActor @Observable
public final class SoulStore {
    /// 마지막 welcome(스트림 또는 다시 묻기 hello)의 에이전트 목록.
    public private(set) var agents: [Antee.Agent] = []
    /// 에이전트별 진행 중인 SoulSession(전체 교체). 끝나면(done·cancelled) 지운다.
    public private(set) var sessions: [String: Antee.SoulSession] = [:]
    public private(set) var notice: SoulNotice?
    public private(set) var secretCheck: SoulSecretCheck?
    /// 큐에 넣었지만 커넥터가 아직 받지 않은(2xx 전) soul.* 봉투 id → type. 비어 있지 않으면 "보내는 중"이고 다음 요청을 막는다.
    /// 앱이 다시 켜지면 디스크 큐에 남은 것으로 채운다(`restore`): 남은 요청 뒤에 새 요청이 쌓여 옛 글이 저장되지 않게.
    private(set) var queued: [String: String] = [:]
    public var sending: Bool { !queued.isEmpty }
    /// 진행을 끝내는 요청(저장·이대로 쓰기)이 큐에 있다. 이때는 "나중에 하기"를 막는다(저장 뒤에 취소가 쌓여 저장이 먼저 되지 않게).
    public var finishing: Bool { queued.values.contains { $0 == "soul.apply" || $0 == "soul.keep" } }
    /// 큐에 남은 저장(`soul.apply`)의 글: sessionId → 전문. 미리보기는 이 글을 보인다(사용자가 본 글 = 저장될 글).
    private var queuedApplies: [String: (frameId: String, content: String)] = [:]

    /// 이번 welcome 뒤에 진행이 끝난 에이전트. 다음 welcome 전에는 needed여도 다시 열지 않는다(끝난 직후 begin이 새 진행을 만들지 않게).
    private var ended: Set<String> = []
    /// 이 기기에서 고치기(edit)를 시작한 에이전트. 고치기는 시작한 기기에만 보인다(다른 기기의 대화 화면을 가리지 않게).
    private var begun: Set<String> = []
    /// 이 기기가 "나중에 하기"를 큐에 넣은 에이전트. 커넥터가 끝내기 전(오프라인)에도 화면을 닫아 둔다.
    private var leaving: Set<String> = []
    private var beginning: Set<String> = []
    private var beginFailure: [String: String] = [:]
    /// 완료된 진행이 정한 표시 이름. 다음 welcome이 오기 전까지 쓴다.
    private var names: [String: String] = [:]
    /// 입력 중인 답: "<sessionId>.<stepId>" → 글.
    private(set) var answerTexts: [String: String] = [:]
    /// 미리보기에서 고친 글: sessionId → (고친 바탕 초안, 고친 글). 바탕과 다른 새 초안이 오면 새 초안을 보인다.
    private(set) var editedTexts: [String: (base: String, text: String)] = [:]
    /// 보낸 soul.* 봉투 id → 에이전트·진행과 다시 보낼 본문(비밀 확인용). 메모리에만 두고 진행이 끝나면 지운다.
    @ObservationIgnored private var requests: [String: Request] = [:]
    @ObservationIgnored private var pendingSecret: (agentId: String, resend: Resend)?
    /// 이 기기가 "나중에 하기"를 보낸 진행 id(끝났다는 알림을 띄우지 않는다).
    @ObservationIgnored private var cancelledHere: Set<String> = []
    /// 이 기기 화면에 보인 진행 id. 취소·끝남 알림은 여기 있던 진행에만 띄운다(관여하지 않은 기기에 뜨지 않게).
    @ObservationIgnored private var shownHere: Set<String> = []
    /// 끝난(또는 새 sessionId로 바뀐) 진행 id. 늦게 온 그 진행의 옛 soul.session을 버린다(끝난 진행이 다시 살아나지 않게).
    @ObservationIgnored private var finished: Set<String> = []
    @ObservationIgnored private var instance: String?
    /// soul.begin(조회)·hello를 바로 보내는 전송.
    @ObservationIgnored var transport: (any ConnectorTransport)?
    /// 처리 메시지를 큐에 넣는 길(ChatStore가 Outbox에 넣고 비우기를 시작한다). 넣었으면 true.
    @ObservationIgnored var enqueue: ((Envelope) -> Bool)?
    @ObservationIgnored private let appVersion: String
    /// 대화 언어 설정(`AgentLanguage`)을 읽는 곳.
    @ObservationIgnored private let defaults: UserDefaults

    private struct Request {
        let agentId: String
        let sessionId: String
        let resend: Resend?
    }

    private enum Resend {
        case answer(Antee.SoulAnswer)
        case revise(Antee.SoulRevise)
        case apply(Antee.SoulApply)
    }

    public init(appVersion: String = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0", defaults: UserDefaults = .standard) {
        self.appVersion = appVersion
        self.defaults = defaults
    }

    // MARK: - 화면이 읽는 값

    /// 대화 화면 대신 온보딩을 보일까. 커넥터가 needed라고 했거나(첫 페어링은 커넥터가 판단) 진행이 있을 때.
    /// 고치기(edit) 진행은 이 기기에서 시작했을 때만.
    public func showsOnboarding(_ agentId: String) -> Bool {
        if leaving.contains(agentId) { return false }
        if let s = sessions[agentId] { return s.purpose == "onboarding" || begun.contains(agentId) }
        if begun.contains(agentId) { return true }
        return agent(agentId)?.soul == "needed" && !ended.contains(agentId)
    }

    /// 온보딩을 열었는데 아직 진행이 없어 `soul.begin`을 보내야 하는가.
    public func needsBegin(_ agentId: String) -> Bool {
        showsOnboarding(agentId) && sessions[agentId] == nil && !beginning.contains(agentId) && beginFailure[agentId] == nil
    }

    public func screen(of agentId: String) -> SoulScreen {
        guard let s = sessions[agentId] else { return beginFailure[agentId].map(SoulScreen.unavailable) ?? .loading }
        switch s.phase {
        case "asking":
            guard let step = s.steps.first(where: { $0.id == s.current }) else { return .working }
            return .asking(step)
        case "confirmExisting": return .confirmExisting
        case "review": return s.draft.map(SoulScreen.review) ?? .working
        case "failed": return .failed
        default: return .working
        }
    }

    /// 앱·아바타·사이드바에 보일 이름: 방금 끝난 진행이 정한 이름 → welcome `displayName` → id.
    public func displayName(of agentId: String) -> String {
        names[agentId] ?? agent(agentId)?.displayName.flatMap { $0.isEmpty ? nil : $0 } ?? agentId
    }

    /// 옛 버전이 만든 "에이전트 성격 정하기" 대화인가(읽기 전용). welcome의 `soulThreadId`만 본다(제목·순서로 추측하지 않음).
    /// 지금 커넥터는 온보딩 기록을 기본 채팅에 남기므로(`antee.soul` 기록이 있어도) 기본 채팅은 쓸 수 있다(ADR-032).
    public func isSoulThread(_ threadId: String?) -> Bool {
        guard let threadId else { return false }
        return agents.contains { $0.soulThreadId == threadId }
    }

    /// 설정의 "성격 다시 정하기"를 쓸 수 있는가. 커넥터가 지원하지 않는다고 했거나(unsupported) 상태를 모르면 막는다.
    public func canEdit(_ agentId: String) -> Bool {
        guard let soul = agent(agentId)?.soul else { return false }
        return soul != "unsupported"
    }

    /// 지금 단계에 입력 중인 답(메모리에만). 아직 고치지 않았으면 커넥터가 준 `defaultAnswer`(예: 이름 antee).
    /// shortcut: 답을 큐에 넣은 채 앱이 다시 켜지면 입력 중이던 글이 메모리에서 사라져, 커넥터가 다음 단계로 넘어가기 전까지
    /// 큐의 답 대신 기본값이 보인다(보낸 답은 그대로 처리된다). 거슬리면 restore에서 큐의 soul.answer 글로 answerTexts를 채운다.
    public func answerText(_ agentId: String) -> String {
        guard let s = sessions[agentId], let step = s.current else { return "" }
        return answerTexts["\(s.sessionId).\(step)"] ?? s.steps.first { $0.id == step }?.defaultAnswer ?? ""
    }

    public func setAnswerText(_ agentId: String, _ text: String) {
        guard let s = sessions[agentId], let step = s.current else { return }
        answerTexts["\(s.sessionId).\(step)"] = text
    }

    /// 미리보기 편집기에 보일 글: 이 초안을 고친 글이 있으면 그것, 없으면 초안.
    public func reviewText(_ agentId: String) -> String {
        guard let s = sessions[agentId], let draft = s.draft?.content else { return "" }
        if let q = queuedApplies[s.sessionId] { return q.content } // 저장 대기 중: 큐에 있는 글이 저장된다
        return editedTexts[s.sessionId]?.text ?? draft // 새 초안이 오면 apply(_:)가 고친 글을 지운다
    }

    public func setReviewText(_ agentId: String, _ text: String) {
        guard let s = sessions[agentId], let draft = s.draft?.content else { return }
        editedTexts[s.sessionId] = (draft, text)
    }

    private func agent(_ id: String) -> Antee.Agent? { agents.first { $0.id == id } }

    // MARK: - 커넥터에서 온 것

    /// welcome. 진행은 커넥터 DB에 남으므로(재시작해도 같은 진행) 받아 둔 진행을 그대로 두고, 커넥터가 다시 시작했을 때(instance 바뀜)만 비운다.
    /// `fromStream`(재연결)이면 이 기기에 열려 있던 온보딩의 `soul.begin`을 다시 부른다: 재시작 때 멈춘 단계의 다시 정하기가 이때 돈다(PROTOCOL.md §6C).
    public func apply(welcome w: Antee.Welcome, fromStream: Bool = true) {
        agents = w.agents
        names = [:]
        ended = []
        // 온보딩 진행 중에는 커넥터가 needed로 둔다. needed가 아니면 그 사이(끊긴 동안) 끝났다.
        for (id, s) in sessions where s.purpose == "onboarding" && agent(id)?.soul != "needed" { finish(s) }
        guard fromStream else { return }
        let reopen = Set(sessions.filter { shownHere.contains($0.value.sessionId) }.keys).union(begun)
        if let id = w.instance, let old = instance, old != id { sessions = [:] }
        instance = w.instance ?? instance
        // shortcut: 끊긴 사이 다른 기기가 고치기(edit)를 끝냈으면 welcome으로는 알 수 없어 다시 부른 begin이 새 고치기를 연다.
        // 이 기기에서 연 고치기 화면이 그대로 있던 경우뿐이라 "나중에 하기"로 닫는다. 잦아지면 스냅숏 끝을 기다려 진행이 없으면 닫는다.
        for id in reopen where showsOnboarding(id) {
            Task { await begin(id, purpose: begun.contains(id) ? "edit" : "onboarding") }
        }
    }

    /// `soul.session`(스트림·begin 응답). 같은 진행의 옛 revision과 끝난 진행은 버린다. 끝났으면(done·cancelled) 진행을 지우고 welcome을 다시 받는다.
    public func apply(_ update: Antee.SoulSessionUpdate) {
        let s = update.session
        guard !finished.contains(s.sessionId) else { return }
        if let old = sessions[s.agentId] {
            if old.sessionId == s.sessionId, old.revision > s.revision { return }
            if old.sessionId != s.sessionId { forget(old.sessionId) } // 파일이 바뀌어 새 진행(soul_changed·재시작 뒤 다시 정하기)
        }
        guard s.phase == "done" || s.phase == "cancelled" else {
            sessions[s.agentId] = s
            beginFailure[s.agentId] = nil
            if showsOnboarding(s.agentId) { shownHere.insert(s.sessionId) }
            // 다음 단계로 넘어갔으면 앞 단계에 쓰던 글은 버린다(큐 대기·거절이면 같은 단계라 남는다).
            answerTexts = answerTexts.filter { !$0.key.hasPrefix("\(s.sessionId).") || $0.key == "\(s.sessionId).\(s.current ?? "")" }
            if let e = editedTexts[s.sessionId], e.base != s.draft?.content { editedTexts[s.sessionId] = nil }
            return
        }
        let wasShown = shownHere.contains(s.sessionId)
        finish(s)
        if s.phase == "done", let name = s.displayName, !name.isEmpty { names[s.agentId] = name }
        if s.phase == "cancelled", cancelledHere.remove(s.sessionId) == nil, wasShown {
            notice = SoulNotice(id: "ended-\(s.sessionId)", agentId: s.agentId, code: "ended",
                                message: "다른 기기에서 성격 정하기가 끝났어요. 설정에서 언제든 다시 시작할 수 있어요.")
        }
        Task { await refresh() } // 상태(done·skipped)·표시 이름·soulThreadId는 커넥터 welcome으로 다시 받는다
    }

    /// 진행이 끝났다: 화면·입력 글·다시 보낼 본문·비밀 확인을 지운다.
    private func finish(_ s: Antee.SoulSession) {
        sessions[s.agentId] = nil
        ended.insert(s.agentId)
        begun.remove(s.agentId)
        leaving.remove(s.agentId)
        forget(s.sessionId)
    }

    private func forget(_ sessionId: String) {
        finished.insert(sessionId)
        shownHere.remove(sessionId)
        answerTexts = answerTexts.filter { !$0.key.hasPrefix("\(sessionId).") }
        editedTexts[sessionId] = nil
        queuedApplies[sessionId] = nil
        requests = requests.filter { $0.value.sessionId != sessionId } // 다시 보낼 본문(SOUL.md 전문 포함)을 메모리에서도 지운다
        if let p = pendingSecret, sessionIdOf(p.resend) == sessionId {
            pendingSecret = nil
            secretCheck = nil
        }
    }

    private func sessionIdOf(_ r: Resend) -> String {
        switch r {
        case .answer(let b): b.sessionId
        case .revise(let b): b.sessionId
        case .apply(let b): b.sessionId
        }
    }

    /// 이 저장소가 보낸 요청의 `error`(스트림, requestId = 봉투 id)면 처리하고 true.
    public func apply(error e: Antee.Error) -> Bool {
        guard let rid = e.requestId, let request = requests.removeValue(forKey: rid) else { return false }
        let agentId = request.agentId
        switch e.code {
        case "soul_secret_like":
            guard let resend = request.resend else { break }
            pendingSecret = (agentId, resend)
            if case .apply = resend { secretCheck = SoulSecretCheck(id: rid, agentId: agentId, message: e.message, isSave: true) }
            else { secretCheck = SoulSecretCheck(id: rid, agentId: agentId, message: e.message, isSave: false) }
            return true
        case "unknown_soul_session":
            // 가리키는 진행이 지금 진행일 때만 지운다. 끝났거나 바뀐 진행(끝낸 봉투가 다시 처리되어 옴, PROTOCOL.md §6C "멱등")이면 무시한다.
            guard let s = sessions[agentId], s.sessionId == request.sessionId else { return true }
            finish(s)
            Task { await refresh() }
        default:
            break // soul_changed(새 sessionId로 처음부터), soul_refresh_failed(저장됨), store_failed(진행 그대로) 등: 커넥터 문구를 알린다
        }
        notice = SoulNotice(id: rid, agentId: agentId, code: e.code, message: e.message)
        return true
    }

    /// 큐가 비워진 뒤 남은 봉투 id. 커넥터가 받은(2xx) soul.* 는 "보내는 중"에서 뺀다.
    func outboxChanged(pending: Set<String>) {
        queued = queued.filter { pending.contains($0.key) }
        queuedApplies = queuedApplies.filter { pending.contains($0.value.frameId) }
    }

    /// 앱이 다시 켜졌을 때 디스크 큐에 남은 soul.* 봉투를 되살린다: "보내는 중"으로 막고, 오류가 오면 받을 수 있게 요청으로 기억한다.
    func restore(_ frames: [Envelope]) {
        for frame in frames {
            guard case .string(let type)? = frame.body["type"], type.hasPrefix("soul."), let agentId = frame.agentId,
                  let message = try? frame.decodeBody(Antee.Message.self) else { continue }
            let resend: Resend?
            let sessionId: String
            switch message {
            case .soulAnswer(let b): (sessionId, resend) = (b.sessionId, .answer(b))
            case .soulRevise(let b): (sessionId, resend) = (b.sessionId, .revise(b))
            case .soulApply(let b):
                (sessionId, resend) = (b.sessionId, .apply(b))
                queuedApplies[b.sessionId] = (frame.id, b.content)
            case .soulKeep(let b): (sessionId, resend) = (b.sessionId, nil)
            case .soulReask(let b): (sessionId, resend) = (b.sessionId, nil)
            case .soulCancel(let b):
                (sessionId, resend) = (b.sessionId, nil)
                cancelledHere.insert(b.sessionId)
                leaving.insert(agentId)
            default: continue
            }
            queued[frame.id] = type
            requests[frame.id] = Request(agentId: agentId, sessionId: sessionId, resend: resend)
        }
    }

    /// 이 기기 요청에 묶이지 않은 `error`(다른 기기의 요청, requestId 없는 커넥터 알림). 처리했으면 true.
    /// `store_failed`: 커넥터가 진행 저장에 실패해 메모리의 진행을 버렸다(PROTOCOL.md §6C). 받아 둔 진행을 지워 `soul.begin`으로 저장된 단계를 다시 받게 하고 알린다.
    func apply(unmatched e: Antee.Error, agentId: String?) -> Bool {
        guard e.code == "store_failed", let agentId, sessions[agentId] != nil else { return false }
        sessions[agentId] = nil // finish가 아니다: 진행은 커넥터 DB에 남아 있고 화면이 begin으로 다시 받는다
        notice = SoulNotice(id: UUID().uuidString, agentId: agentId, code: e.code, message: e.message)
        return true
    }

    /// 커넥터가 4xx로 거절해 큐에서 지운 봉투. 이 저장소가 보낸 것이면 스트림 오류와 같이 처리하고 true.
    func rejected(_ frameId: String, error: Antee.Error?) -> Bool {
        queued[frameId] = nil
        guard requests[frameId] != nil else { return false }
        _ = apply(error: Antee.Error(code: error?.code ?? "rejected", message: error?.message ?? "커넥터가 거절했어요.", requestId: frameId))
        return true
    }

    public func dismissNotice() { notice = nil }

    // MARK: - 보내기

    /// 진행을 시작하거나 이어 받는다(`soul.begin`은 조회라 응답 본문에 soul.session이 온다. 다시 보내도 같은 진행). 큐에 넣지 않는다.
    public func begin(_ agentId: String, purpose: String) async {
        guard let transport, !beginning.contains(agentId) else { return }
        if purpose == "edit" { begun.insert(agentId) }
        ended.remove(agentId)
        leaving.remove(agentId)
        beginning.insert(agentId)
        beginFailure[agentId] = nil
        defer { beginning.remove(agentId) }
        do {
            let frame = try Envelope(ch: Channel.antee, body: Antee.SoulBegin(agentId: agentId, purpose: purpose, locale: AgentLanguage.current(defaults).rawValue), agentId: agentId)
            let reply = try await transport.send(frame)
            guard case .soulSession(let u)? = try? reply?.decodeBody(Antee.Message.self) else { throw ConnectorError.invalidResponse }
            apply(u)
        } catch is CancellationError {
        } catch ConnectorError.rejected(_, let e?) {
            beginFailure[agentId] = e.message
        } catch {
            beginFailure[agentId] = "커넥터에 닿지 못했어요. 연결을 확인하고 다시 시도해 주세요."
        }
    }

    /// 온보딩 화면이 열렸는데 진행이 없으면 시작한다. 이 기기에서 고치기를 시작했으면 edit, 아니면 onboarding.
    /// 요청은 저장소가 가진 Task에서 보낸다: begin이 needsBegin을 바꿔 화면의 `.task(id:)`가 취소돼도 요청은 끝까지 간다
    /// (구조화된 Task로 부르면 취소가 URLSession 요청까지 번져 응답 없이 "불러오는 중"에 멈췄다).
    public func beginIfNeeded(_ agentId: String) async {
        guard needsBegin(agentId) else { return }
        let purpose = begun.contains(agentId) ? "edit" : "onboarding"
        await Task { await self.begin(agentId, purpose: purpose) }.value
    }

    /// 실패한 begin을 다시 하게 지운다.
    public func retryBegin(_ agentId: String) { beginFailure[agentId] = nil }

    /// 지금 단계에 답한다. `keep`이면 "그대로 두기"(keepable 단계만, 커넥터가 다시 확인). 글은 입력 중인 답(`answerText`).
    @discardableResult
    public func answer(_ agentId: String, keep: Bool = false) -> Bool {
        guard let s = sessions[agentId], let step = s.current else { return false }
        let body = Antee.SoulAnswer(sessionId: s.sessionId, stepId: step, text: keep ? nil : answerText(agentId), keep: keep ? true : nil, baseRevision: s.revision)
        return send(agentId, .answer(body))
    }

    @discardableResult
    public func revise(_ agentId: String, instruction: String) -> Bool {
        guard let s = sessions[agentId] else { return false }
        return send(agentId, .revise(Antee.SoulRevise(sessionId: s.sessionId, instruction: instruction, baseRevision: s.revision)))
    }

    /// 미리보기에서 확인한(고친) 전문(`reviewText`)을 저장한다. 이 버튼이 동의다(ADR-032, 고정 네이티브 화면).
    @discardableResult
    public func save(_ agentId: String) -> Bool {
        guard let s = sessions[agentId], s.draft != nil else { return false }
        return send(agentId, .apply(Antee.SoulApply(sessionId: s.sessionId, content: reviewText(agentId), baseRevision: s.revision)))
    }

    /// "이대로 쓰기". 이름을 화면에서 바꿨으면 함께 보낸다(커넥터가 다시 검증).
    @discardableResult
    public func keepExisting(_ agentId: String, displayName: String? = nil) -> Bool {
        guard let s = sessions[agentId] else { return false }
        let name = displayName?.trimmingCharacters(in: .whitespacesAndNewlines)
        let changed = name.flatMap { $0.isEmpty || $0 == s.displayName ? nil : $0 }
        return send(agentId, Antee.SoulKeep(sessionId: s.sessionId, displayName: changed, baseRevision: s.revision), sessionId: s.sessionId)
    }

    /// "일부 고치기".
    @discardableResult
    public func reask(_ agentId: String) -> Bool {
        guard let s = sessions[agentId] else { return false }
        return send(agentId, Antee.SoulReask(sessionId: s.sessionId, baseRevision: s.revision), sessionId: s.sessionId)
    }

    /// "나중에 하기". 진행이 있으면 `soul.cancel`을 큐에 넣고(onboarding이면 커넥터가 skipped로) 화면을 닫는다.
    /// 진행이 없으면(시작 실패) 이 화면만 닫는다: 커넥터 상태는 그대로라 다음 연결 때 다시 묻는다.
    public func later(_ agentId: String) {
        guard !finishing else { return } // 저장·이대로 쓰기가 큐에 있으면 그것이 먼저 처리된다: 취소를 뒤에 쌓지 않는다
        guard let s = sessions[agentId] else {
            ended.insert(agentId)
            begun.remove(agentId)
            beginFailure[agentId] = nil
            return
        }
        cancelledHere.insert(s.sessionId)
        if send(agentId, Antee.SoulCancel(sessionId: s.sessionId), sessionId: s.sessionId, force: true) {
            leaving.insert(agentId) // 커넥터가 cancelled를 보낼 때까지(오프라인이면 재연결 뒤) 다시 열지 않는다
        } else {
            cancelledHere.remove(s.sessionId)
        }
    }

    /// 비밀 모양 경고를 확인하고 같은 글을 `confirmSecret: true`로 다시 보낸다(큐 경유). 사용자가 누를 때만 부른다.
    @discardableResult
    public func confirmSecret() -> Bool {
        guard let p = pendingSecret else { return false }
        let sent: Bool
        switch p.resend {
        case .answer(var b): b.confirmSecret = true; sent = send(p.agentId, .answer(b))
        case .revise(var b): b.confirmSecret = true; sent = send(p.agentId, .revise(b))
        case .apply(var b): b.confirmSecret = true; sent = send(p.agentId, .apply(b))
        }
        if sent { // 넣지 못했으면 확인을 그대로 두어 다시 누를 수 있다
            pendingSecret = nil
            secretCheck = nil
        }
        return sent
    }

    /// 비밀 모양 경고에서 "고치기": 다시 보내지 않는다. 입력한 글은 남아 있다.
    public func dismissSecret() {
        pendingSecret = nil
        secretCheck = nil
    }

    private func send(_ agentId: String, _ resend: Resend) -> Bool {
        switch resend {
        case .answer(let b): send(agentId, b, sessionId: b.sessionId, resend: resend)
        case .revise(let b): send(agentId, b, sessionId: b.sessionId, resend: resend)
        case .apply(let b): send(agentId, b, sessionId: b.sessionId, resend: resend)
        }
    }

    /// 큐에 넣는다. 결과는 스트림의 soul.session·error(또는 4xx 거절)로 온다.
    /// 한 번에 하나만(`sending`): 커넥터가 마지막 봉투 id로 중복을 막고, 앞 것이 반영돼야 다음 것의 baseRevision이 맞는다.
    /// `force`: "나중에 하기"는 보내는 중이어도 넣는다(큐가 순서대로 앞 것 뒤에 보낸다).
    private func send(_ agentId: String, _ body: some Encodable, sessionId: String, resend: Resend? = nil, force: Bool = false) -> Bool {
        guard force || !sending, let enqueue, let frame = try? Envelope(ch: Channel.antee, body: body, agentId: agentId) else { return false }
        requests[frame.id] = Request(agentId: agentId, sessionId: sessionId, resend: resend)
        queued[frame.id] = frame.body["type"].flatMap { if case .string(let t) = $0 { t } else { nil } } ?? ""
        if case .apply(let b)? = resend { queuedApplies[sessionId] = (frame.id, b.content) }
        guard enqueue(frame) else {
            requests[frame.id] = nil
            queued[frame.id] = nil
            queuedApplies[sessionId] = nil
            notice = SoulNotice(id: frame.id, agentId: agentId, code: "send_failed", message: "보내지 못했어요: 기기에 저장하지 못했어요.")
            return false
        }
        return true
    }

    /// welcome을 다시 받는다(hello, PROTOCOL.md §6). 진행이 끝난 뒤 상태·표시 이름·soulThreadId를 커넥터에서 읽는다. 실패하면 다음 연결의 welcome을 기다린다.
    func refresh() async {
        guard let transport, let w = try? await transport.hello(Antee.Hello(appVersion: appVersion, deviceId: "unknown")) else { return }
        apply(welcome: w, fromStream: false)
    }
}
