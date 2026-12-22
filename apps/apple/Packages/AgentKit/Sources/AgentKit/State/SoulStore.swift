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
}

/// 에이전트별 온보딩 상태와 soul.* 전송.
///
/// soul.* 는 오프라인 큐(Outbox)를 거치지 않고 바로 보낸다. 이유:
/// - 커넥터는 진행을 메모리에만 두고 재시작하면 `expired`로 닫으며, soul.* 본문을 수신함에 남기지 않는다(PROTOCOL.md §6C).
///   큐에 오래 있다 나간 요청은 `unknown_soul_session`·`soul_conflict`(baseRevision)로 어차피 거절된다.
/// - 큐는 디스크 파일이라 SOUL.md 전문(`soul.apply`)·비밀 모양 답이 기기에 남는다. 커넥터가 디스크에 남기지 않으려 한 것을 앱이 남기게 된다.
/// 대신 잃지 않게: 보내지 못하면 알리고, 입력한 글은 화면에 그대로 있어 다시 보낼 수 있다(다음 단계로 넘어갈 때만 비워진다).
/// 같은 요청이 두 번 닿아도 커넥터가 봉투 id·baseRevision으로 한 번만 처리한다.
/// @MainActor @Observable: 화면 상태라 메인 스레드에서만 바꾸고, 읽은 속성이 바뀌면 SwiftUI가 다시 그린다.
@MainActor @Observable
public final class SoulStore {
    /// 마지막 welcome(스트림 또는 다시 묻기 hello)의 에이전트 목록.
    public private(set) var agents: [Antee.Agent] = []
    /// 에이전트별 진행 중인 SoulSession(전체 교체). 끝나면(done·cancelled) 지운다.
    public private(set) var sessions: [String: Antee.SoulSession] = [:]
    public private(set) var notice: SoulNotice?
    public private(set) var secretCheck: SoulSecretCheck?
    /// 요청을 보내는 중(버튼을 막는다).
    public private(set) var sending = false

    /// 이번 welcome 뒤에 진행이 끝난 에이전트. 다음 welcome 전에는 needed여도 다시 열지 않는다(끝난 직후 begin이 새 진행을 만들지 않게).
    private var ended: Set<String> = []
    /// 이 기기에서 `soul.begin`을 시작한 에이전트. 고치기(edit)는 시작한 기기에만 보인다(다른 기기의 대화 화면을 가리지 않게).
    private var begun: Set<String> = []
    private var beginning: Set<String> = []
    private var beginFailure: [String: String] = [:]
    /// 완료된 진행이 정한 표시 이름. 다음 welcome이 오기 전까지 쓴다.
    private var names: [String: String] = [:]
    /// 보낸 soul.* 봉투 id → 에이전트와 다시 보낼 본문(비밀 확인용). 메모리에만 두고 진행이 끝나면 지운다.
    @ObservationIgnored private var requests: [String: (agentId: String, resend: Resend?)] = [:]
    /// 이 기기가 "나중에 하기"를 보낸 진행 id(끝났다는 알림을 띄우지 않는다).
    @ObservationIgnored private var cancelledHere: Set<String> = []
    @ObservationIgnored private var instance: String?
    @ObservationIgnored var transport: (any ConnectorTransport)?
    @ObservationIgnored private let appVersion: String

    private enum Resend {
        case answer(Antee.SoulAnswer)
        case revise(Antee.SoulRevise)
        case apply(Antee.SoulApply)
    }

    public init(appVersion: String = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0") {
        self.appVersion = appVersion
    }

    // MARK: - 화면이 읽는 값

    /// 대화 화면 대신 온보딩을 보일까. 커넥터가 needed라고 했거나(첫 페어링은 커넥터가 판단) 진행이 있을 때.
    /// 고치기(edit) 진행은 이 기기에서 시작했을 때만.
    public func showsOnboarding(_ agentId: String) -> Bool {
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

    /// "에이전트 성격 정하기" 대화인가(읽기 전용). welcome의 `soulThreadId`로만 안다(제목·순서로 추측하지 않음).
    public func isSoulThread(_ threadId: String?) -> Bool {
        guard let threadId else { return false }
        return agents.contains { $0.soulThreadId == threadId }
    }

    /// 설정의 "성격 다시 정하기"를 쓸 수 있는가. 커넥터가 지원하지 않는다고 했거나(unsupported) 상태를 모르면 막는다.
    public func canEdit(_ agentId: String) -> Bool {
        guard let soul = agent(agentId)?.soul else { return false }
        return soul != "unsupported"
    }

    private func agent(_ id: String) -> Antee.Agent? { agents.first { $0.id == id } }

    // MARK: - 커넥터에서 온 것

    /// welcome. `fromStream`이면 곧 재연결 스냅숏이 진행 중인 soul.session을 다시 보내므로 받아 둔 진행을 비운다
    /// (그 사이 끝난 진행이 남지 않게). 커넥터가 다시 시작했으면(instance 바뀜) 진행은 커넥터에서 만료되었다.
    public func apply(welcome w: Antee.Welcome, fromStream: Bool = true) {
        agents = w.agents
        names = [:]
        ended = []
        guard fromStream else { return }
        if let id = w.instance, let old = instance, old != id, let lost = sessions.first {
            notice = SoulNotice(id: "expired-\(id)", agentId: lost.key, code: "expired",
                                message: "커넥터가 다시 시작되어 성격 정하기가 끝났어요. 처음부터 다시 합니다.")
        }
        instance = w.instance ?? instance
        sessions = [:]
        requests = [:]
    }

    /// `soul.session`(스트림·begin 응답). 같은 진행의 옛 revision은 버린다. 끝났으면(done·cancelled) 진행을 지우고 welcome을 다시 받는다.
    public func apply(_ update: Antee.SoulSessionUpdate) {
        let s = update.session
        if let old = sessions[s.agentId], old.sessionId == s.sessionId, old.revision > s.revision { return }
        guard s.phase == "done" || s.phase == "cancelled" else {
            sessions[s.agentId] = s
            beginFailure[s.agentId] = nil
            return
        }
        sessions[s.agentId] = nil
        ended.insert(s.agentId)
        begun.remove(s.agentId)
        requests = requests.filter { $0.value.agentId != s.agentId }
        if s.phase == "done", let name = s.displayName, !name.isEmpty { names[s.agentId] = name }
        if s.phase == "cancelled", cancelledHere.remove(s.sessionId) == nil {
            notice = SoulNotice(id: "ended-\(s.sessionId)", agentId: s.agentId, code: "expired",
                                message: "성격 정하기가 끝났어요. 설정에서 언제든 다시 시작할 수 있어요.")
        }
        if secretCheck?.agentId == s.agentId { secretCheck = nil }
        Task { await refresh() } // 상태(done·skipped)·표시 이름·soulThreadId는 커넥터 welcome으로 다시 받는다
    }

    /// 이 저장소가 보낸 요청의 `error`면 처리하고 true.
    public func apply(error e: Antee.Error) -> Bool {
        guard let rid = e.requestId, let request = requests.removeValue(forKey: rid) else { return false }
        let agentId = request.agentId
        switch e.code {
        case "soul_secret_like":
            guard let resend = request.resend else { break }
            let id = UUID().uuidString
            pendingSecret = (id, agentId, resend)
            secretCheck = SoulSecretCheck(id: id, agentId: agentId, message: e.message)
            return true
        case "unknown_soul_session":
            // 끝났거나 만료됨: 진행을 지우고 커넥터 상태를 다시 받는다(아직 needed면 다음 welcome에 다시 연다).
            sessions[agentId] = nil
            ended.insert(agentId)
            begun.remove(agentId)
            Task { await refresh() }
        default:
            break // soul_changed(새 sessionId로 처음부터), soul_refresh_failed(저장됨), store_failed 등: 커넥터 문구를 알린다
        }
        notice = SoulNotice(id: rid, agentId: agentId, code: e.code, message: e.message)
        return true
    }

    @ObservationIgnored private var pendingSecret: (id: String, agentId: String, resend: Resend)?

    public func dismissNotice() { notice = nil }

    // MARK: - 보내기

    /// 진행을 시작하거나 이어 받는다(`soul.begin`은 조회라 응답 본문에 soul.session이 온다. 다시 보내도 같은 진행).
    public func begin(_ agentId: String, purpose: String) async {
        guard let transport, !beginning.contains(agentId) else { return }
        if purpose == "edit" { begun.insert(agentId) }
        ended.remove(agentId)
        beginning.insert(agentId)
        beginFailure[agentId] = nil
        defer { beginning.remove(agentId) }
        do {
            let frame = try Envelope(ch: Channel.antee, body: Antee.SoulBegin(agentId: agentId, purpose: purpose, locale: Locale.current.identifier(.bcp47)), agentId: agentId)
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
    public func beginIfNeeded(_ agentId: String) async {
        guard needsBegin(agentId) else { return }
        await begin(agentId, purpose: begun.contains(agentId) ? "edit" : "onboarding")
    }

    /// 실패한 begin을 다시 하게 지운다.
    public func retryBegin(_ agentId: String) { beginFailure[agentId] = nil }

    /// 지금 단계에 답한다. `keep`이면 "그대로 두기"(keepable 단계만, 커넥터가 다시 확인).
    @discardableResult
    public func answer(_ agentId: String, text: String? = nil, keep: Bool = false) async -> Bool {
        guard let s = sessions[agentId], let step = s.current else { return false }
        let body = Antee.SoulAnswer(sessionId: s.sessionId, stepId: step, text: keep ? nil : text, keep: keep ? true : nil, baseRevision: s.revision)
        return await send(agentId, .answer(body))
    }

    @discardableResult
    public func revise(_ agentId: String, instruction: String) async -> Bool {
        guard let s = sessions[agentId] else { return false }
        return await send(agentId, .revise(Antee.SoulRevise(sessionId: s.sessionId, instruction: instruction, baseRevision: s.revision)))
    }

    /// 미리보기에서 확인한(고친) 전문을 저장한다. 이 버튼이 동의다(ADR-032, 고정 네이티브 화면).
    @discardableResult
    public func save(_ agentId: String, content: String) async -> Bool {
        guard let s = sessions[agentId] else { return false }
        return await send(agentId, .apply(Antee.SoulApply(sessionId: s.sessionId, content: content, baseRevision: s.revision)))
    }

    /// "이대로 쓰기". 이름을 화면에서 바꿨으면 함께 보낸다(커넥터가 다시 검증).
    @discardableResult
    public func keepExisting(_ agentId: String, displayName: String? = nil) async -> Bool {
        guard let s = sessions[agentId] else { return false }
        let name = displayName?.trimmingCharacters(in: .whitespacesAndNewlines)
        let changed = name.flatMap { $0.isEmpty || $0 == s.displayName ? nil : $0 }
        return await send(agentId, Antee.SoulKeep(sessionId: s.sessionId, displayName: changed, baseRevision: s.revision))
    }

    /// "일부 고치기".
    @discardableResult
    public func reask(_ agentId: String) async -> Bool {
        guard let s = sessions[agentId] else { return false }
        return await send(agentId, Antee.SoulReask(sessionId: s.sessionId, baseRevision: s.revision))
    }

    /// "나중에 하기". 진행이 있으면 `soul.cancel`(onboarding이면 커넥터가 skipped로). 진행이 없거나(시작 실패) 보내지 못하면
    /// 이 화면만 닫는다: 커넥터 상태는 그대로라 다음 연결 때 다시 묻는다.
    public func later(_ agentId: String) async {
        guard let s = sessions[agentId] else {
            closeLocally(agentId)
            return
        }
        cancelledHere.insert(s.sessionId)
        if await !send(agentId, Antee.SoulCancel(sessionId: s.sessionId)) {
            cancelledHere.remove(s.sessionId)
            closeLocally(agentId)
        }
    }

    private func closeLocally(_ agentId: String) {
        sessions[agentId] = nil
        ended.insert(agentId)
        begun.remove(agentId)
        beginFailure[agentId] = nil
    }

    /// 비밀 모양 경고를 확인하고 같은 글을 `confirmSecret: true`로 다시 보낸다.
    @discardableResult
    public func confirmSecret() async -> Bool {
        guard let p = pendingSecret else { return false }
        pendingSecret = nil
        secretCheck = nil
        switch p.resend {
        case .answer(var b): b.confirmSecret = true; return await send(p.agentId, .answer(b))
        case .revise(var b): b.confirmSecret = true; return await send(p.agentId, .revise(b))
        case .apply(var b): b.confirmSecret = true; return await send(p.agentId, .apply(b))
        }
    }

    /// 비밀 모양 경고에서 "고치기": 다시 보내지 않는다. 입력한 글은 화면에 남아 있다.
    public func dismissSecret() {
        pendingSecret = nil
        secretCheck = nil
    }

    private func send(_ agentId: String, _ resend: Resend) async -> Bool {
        switch resend {
        case .answer(let b): return await send(agentId, b, resend: resend)
        case .revise(let b): return await send(agentId, b, resend: resend)
        case .apply(let b): return await send(agentId, b, resend: resend)
        }
    }

    /// 바로 보낸다(위 "왜 큐를 쓰지 않나"). 2xx면 true. 결과는 스트림의 soul.session·error로 온다.
    private func send(_ agentId: String, _ body: some Encodable, resend: Resend? = nil) async -> Bool {
        guard let transport, !sending, let frame = try? Envelope(ch: Channel.antee, body: body, agentId: agentId) else { return false }
        sending = true
        defer { sending = false }
        requests[frame.id] = (agentId, resend)
        do {
            _ = try await transport.send(frame)
            return true
        } catch {
            requests[frame.id] = nil
            var message = "보내지 못했어요. 연결을 확인하고 다시 시도해 주세요."
            if case ConnectorError.rejected(_, let e?) = error { message = e.message }
            if !(error is CancellationError) { notice = SoulNotice(id: frame.id, agentId: agentId, code: "send_failed", message: message) }
            return false
        }
    }

    /// welcome을 다시 받는다(hello, PROTOCOL.md §6). 진행이 끝난 뒤 상태·표시 이름·soulThreadId를 커넥터에서 읽는다. 실패하면 다음 연결의 welcome을 기다린다.
    func refresh() async {
        guard let transport, let w = try? await transport.hello(Antee.Hello(appVersion: appVersion, deviceId: "unknown")) else { return }
        apply(welcome: w, fromStream: false)
    }
}
