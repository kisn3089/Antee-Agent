// 손으로 쓴 파일. 대화 화면 상태(DESIGN.md §8.1, PROTOCOL.md §3·§6·§6B).
// 커넥터 스트림의 AG-UI 이벤트와 `thread.messages` 기록을 대화(threadId)별 기록(메시지·도구 작업 로그)으로 쌓고,
// 보낼 프레임은 오프라인 큐(Outbox)로 보낸다. 표시·전송 배관만 한다: 실행·세션·대화 목록의 진실의 원천은 커넥터다(AGENTS.md).
// 에이전트 상태 판단은 하지 않고 StatusStore에, 대화 목록은 ThreadStore에 맡긴다.
import Foundation
import Observation

public struct ChatMessage: Sendable, Equatable {
    public enum Role: Sendable, Equatable { case user, assistant }
    public var role: Role
    public var text: String
    /// TEXT_MESSAGE_START 뒤 END(또는 실행 종료) 전. 화면이 커서·스피너를 그린다.
    public var isStreaming: Bool
    /// 사용자 메시지를 커넥터가 거절함(4xx, 또는 이 봉투 id를 requestId로 단 `error`: halted 등). 사람이 읽을 이유.
    public var failure: String?
}

public struct ToolActivity: Sendable, Equatable {
    public enum Phase: Sendable, Equatable { case running, done, failed, cancelled }
    public var name: String
    /// 커넥터 진행 문구(`ACTIVITY_SNAPSHOT antee.tool.summary`, PROTOCOL.md §3.3 "도구 진행 문구"). 없으면 화면은 도구 이름.
    public var summary: String?
    public var args: String
    public var result: String?
    /// AG-UI에서 TOOL_CALL_END는 "인자 전송 끝"이지 "도구 끝"이 아니다(PROTOCOL.md §3.3 차이 2).
    /// 그래서 결과(TOOL_CALL_RESULT)나 실행 종료(RUN_FINISHED·RUN_ERROR)에만 끝난 것으로 바꾼다.
    public var phase: Phase
}

public struct ChatItem: Identifiable, Sendable, Equatable {
    public enum Kind: Sendable, Equatable {
        case message(ChatMessage)
        case tool(ToolActivity)
        /// 실행 오류·취소, 끝난 승인·되묻기 기록(읽기 전용) 같은 한 줄 알림.
        case notice(String, isError: Bool)
    }
    /// 메시지 = AG-UI messageId(사용자 메시지는 보낸 봉투 id), 도구 = toolCallId, 승인 기록 = `<approvalId>.approval`, 알림 = 받은 봉투 id.
    public let id: String
    public var runId: String?
    public var kind: Kind
}

/// 대화 하나의 기록 받기 상태(`thread.messages`, PROTOCOL.md §6B).
public struct ChatHistory: Sendable, Equatable {
    /// 최신 쪽을 한 번이라도 받았는가.
    public var loaded = false
    public var loading = false
    /// 더 오래된 쪽 커서. nil = 처음까지 받음.
    public var nextBefore: String?
    /// 기록을 읽지 못함(store_failed 등). 대화·승인·정지는 그대로 쓸 수 있다.
    public var failure: String?
}

/// 대화별 기록과 전송. 스트림 하나(`run(transport:)`)를 읽어 `StatusStore`·`ThreadStore`에도 넘긴다.
///
/// 대화 키: 커넥터 threadId. 예외로 새 채팅에서 첫 메시지를 보낸 뒤 커넥터가 대화를 만들기 전까지는 그 메시지의 봉투 id를
/// 임시 키로 쓴다. 커넥터가 되보낸 그 메시지(같은 messageId)가 오면 기록을 그 대화로 옮기고, 임시 키는 `resolve`로 대화 id가 된다.
/// 지금 보고 있는 대화는 화면 상태다(DESIGN.md ADR-031): 다른 기기의 새 대화·실행은 목록과 그 대화 기록만 바꾸고 화면을 옮기지 않는다.
/// @MainActor @Observable: 화면 상태라 메인 스레드에서만 바꾸고, 읽은 속성이 바뀌면 SwiftUI가 다시 그린다(TS의 상태 스토어).
@MainActor @Observable
public final class ChatStore {
    /// 에이전트 상태(아바타·상태 표시). 상태는 여기 레코드로만 판단한다(AGENTS.md).
    public let status: StatusStore
    /// 대화 목록(`thread.list.result`·`thread.upserted`).
    public let threads: ThreadStore
    /// 에이전트 성격 정하기(SOUL.md 온보딩) 진행·표시 이름(PROTOCOL.md §6C).
    public let soul: SoulStore
    /// 마지막 `welcome`의 에이전트 목록(PROTOCOL.md §6). 진행이 끝난 뒤 다시 받은 welcome도 반영된다(SoulStore).
    public var agents: [Antee.Agent] { soul.agents }
    public private(set) var connection: ConnectionState = .connecting
    /// 아직 커넥터가 받지 않은(2xx 전) 큐 프레임 수. 화면의 "보내는 중 n개".
    public private(set) var pendingCount = 0

    private struct Transcript {
        let agent: String
        var items: [ChatItem] = []
        var index: [String: Int] = [:] // item id → items 위치. 토큰마다 오는 델타를 O(1)로 찾는다
        var history = ChatHistory()
        /// 기록 응답으로 받은 완성본 메시지 id. 같은 id의 스트림 조각을 덧붙이지 않는다(§6B 합치기 2).
        var complete: Set<String> = []
        /// START 없이 CONTENT부터 받은(앞이 잘린) 메시지 id. END 뒤 기록을 다시 받아 완성본으로 바꾼다(§6B 합치기 3).
        var startless: Set<String> = []
        /// 기록을 받을 때 진행 중이던 실행. 끝나면 기록을 다시 받는다(그 실행의 메시지는 끝날 때 저장된다).
        var refetchAfter: Set<String> = []
        /// 받는 중에 다시 받기가 요청됨.
        var loadAgain = false

        mutating func reindex() { index = Dictionary(items.enumerated().map { ($1.id, $0) }, uniquingKeysWith: { a, _ in a }) }
    }
    private var transcripts: [String: Transcript] = [:]
    /// 새 채팅에서 보낸 run.start 봉투 id → 그 메시지가 든 임시 대화 키(아직 커넥터 대화로 옮기지 않음).
    @ObservationIgnored private var newChats: [String: String] = [:]
    /// 임시 대화 키 → 커넥터가 만든 threadId. 화면이 고른 임시 키를 대화 id로 풀 때 쓴다.
    private var adopted: [String: String] = [:]
    /// 에코를 놓친 임시 키(커넥터가 받았는데 재연결·재시작으로 되보낸 메시지가 오지 않음). 어느 대화인지 알 수 없어
    /// 이 키로는 더 보내지 않고, 화면은 목록에서 그 대화를 열라고 안내한다. 늦게라도 에코가 오면 풀린다.
    private var orphaned: Set<String> = []
    /// 지금 화면에 보이는 대화 키(`openHistory`가 정한다). 화면에 없는 대화의 기록은 비워 두고 열 때 다시 받는다.
    @ObservationIgnored private var shown: String?
    /// 실행 id → 대화 id. 봉투의 runId·threadId에서 배운다(목록의 lastRunId와 함께 "이 대화의 실행"을 찾는다).
    @ObservationIgnored private var runThreads: [String: String] = [:]
    /// 마지막 welcome의 커넥터 `instance`.
    @ObservationIgnored private var instance: String?
    /// 더 기다리지 않는 "실행 전" 사용자 메시지 id(canSend): 커넥터가 다시 시작함, 또는 기록에서 받음(이미 접수됨). 화면이 다시 그려지도록 관찰한다.
    private var released: Set<String> = []

    @ObservationIgnored private let outbox: Outbox?
    @ObservationIgnored private var transport: (any ConnectorTransport)?
    /// 여러 `run` 호출(세션이 바뀔 때마다 새 전송)이 이어 받도록 SSE 순번을 함께 쓴다.
    @ObservationIgnored private let cursor = StreamCursor()
    /// 최근 받은 AG-UI 봉투 id. 같은 봉투를 다시 받으면(재전송·이어받기 겹침) 델타가 두 번 붙지 않게 버린다.
    @ObservationIgnored private var seen: Set<String> = []
    @ObservationIgnored private var seenOrder: [String] = []
    static let seenLimit = 4096
    /// 큐 비우기 재시도 Task(503·연결 실패면 백오프로 다시). 스트림(`run`)이 끝나면 함께 취소한다.
    @ObservationIgnored private var flushTask: Task<Void, Never>?
    /// 지금 도는 `run` 호출의 번호. 세션이 바뀌어 겹친 옛 `run`이 끝나면서 새 `run`의 재시도를 취소하지 않게 한다.
    @ObservationIgnored private var runGeneration = 0
    @ObservationIgnored private let backoff: Backoff

    /// outbox: nil이면(큐 폴더를 만들지 못함) 보내기는 실패로 보인다. 기본은 `Outbox.defaultContainer()`.
    /// defaults: 대화 읽음 표시를 남기는 곳(ThreadStore). nil이면 메모리에만.
    public init(outbox: Outbox? = try? Outbox(container: Outbox.defaultContainer()), status: StatusStore = StatusStore(), backoff: Backoff = Backoff(),
                defaults: UserDefaults? = nil, soul: SoulStore = SoulStore()) {
        self.outbox = outbox
        self.soul = soul
        self.backoff = backoff
        self.status = status
        self.threads = ThreadStore(defaults: defaults)
        pendingCount = outbox?.pendingCount ?? 0
        soul.enqueue = { [weak self] frame in self?.enqueue(frame) ?? false } // soul.* 처리 메시지도 같은 큐로(유실 금지, §6C)
        soul.restore(outbox?.pendingFrames() ?? []) // 앱이 다시 켜지기 전에 넣은 soul.*: 다 보낼 때까지 다음 요청을 막는다
    }

    // MARK: - 화면이 읽는 값

    /// 대화 키(threadId 또는 새 채팅의 임시 키)를 커넥터 대화 id로 푼다. 아직 대화가 생기기 전이면 그대로.
    public func resolve(_ key: String) -> String { adopted[key] ?? key }

    /// 커넥터에 있는 대화 id. nil = 새 채팅(키 없음) 또는 커넥터가 아직 대화를 만들기 전.
    public func threadId(for key: String?) -> String? {
        guard let key = key.map(resolve), !isLocal(key) else { return nil }
        return key
    }

    public func items(in key: String?) -> [ChatItem] { key.flatMap { transcripts[resolve($0)]?.items } ?? [] }

    public func history(in key: String?) -> ChatHistory { key.flatMap { transcripts[resolve($0)]?.history } ?? ChatHistory() }

    /// 이 새 채팅은 에코를 놓쳐 어느 대화가 되었는지 모른다. 화면은 "대화 목록에서 이 대화를 여세요"를 보인다.
    public func needsReopen(_ key: String?) -> Bool { key.map { orphaned.contains(resolve($0)) } ?? false }

    /// 이 대화에서 진행 중인 실행 id. AG-UI가 아니라 상태 레코드(`run/<runId>`, PROTOCOL.md §4.4)에서 찾는다. 취소 버튼에 쓴다.
    /// 실행이 어느 대화인지는 봉투에서 배운 값과 목록의 `lastRunId`로 안다. 어느 대화인지 모르는 실행은 모든 대화에 보인다:
    /// 기록·목록을 못 읽어도 정지 버튼이 사라지지 않게(PROTOCOL.md §6B "큐 앞지르기"와 같은 이유).
    /// 그 대가로 어느 대화인지 모르는 실행이 도는 동안은 모든 대화의 보내기가 막힌다(canSend). 실행이 끝나거나(상태 레코드)
    /// 목록·봉투로 대화를 알게 되면 풀린다. 막는 쪽이 같은 대화에 실행을 겹쳐 시작하는 것보다 안전하다.
    public func activeRunId(of agentId: String, in key: String?) -> String? {
        let thread = threadId(for: key)
        return activeRuns(of: agentId).first { run in
            let owner = runThreads[run] ?? threads.byId.values.first { $0.lastRunId == run }?.threadId
            return owner == nil || owner == thread
        }
    }

    /// 대화 목록 줄의 상태 점: 그 대화 마지막 실행의 레코드 state(PROTOCOL.md §6B "진행 상태는 Thread에 넣지 않는다").
    public func runState(of thread: Antee.Thread) -> String? {
        guard let run = thread.lastRunId else { return nil }
        return status.children(of: thread.agentId).first { $0.id == "run/" + run }?.state
    }

    /// 에이전트가 이 대화에서 일하고 있는데 화면에 자라나는 것(글자·진행 중 도구 줄)이 없는가. 화면의 "답하는 중" 점에 쓴다.
    /// 일하는 중인지는 상태 레코드(`run/<runId>` working)로만 보고, 끊긴 동안과 사람을 기다리는 동안(blocked)은 false.
    public func isAwaitingOutput(from agentId: String, in key: String?) -> Bool {
        guard status.isOnline, status.blockedChild(of: agentId) == nil, activeRunId(of: agentId, in: key) != nil else { return false }
        switch items(in: key).last?.kind {
        case .message(let m): return !m.isStreaming || m.text.allSatisfy(\.isWhitespace)
        case .tool(let t): return t.phase != .running
        case .notice, nil: return true
        }
    }

    /// 이 대화에 새 메시지를 보낼 수 있는가: 보내는 중인 프레임이 없고, 이 대화에 진행 중인 실행(상태 레코드)이 없고,
    /// 마지막 사용자 메시지가 아직 실행으로 이어지지 않은(RUN_STARTED 전) 상태가 아닐 때. 같은 대화에 실행이 겹쳐 시작되지 않게 막는다.
    /// 커넥터가 다시 시작했으면(welcome `instance`가 바뀜) 그 전의 "실행 전" 메시지는 더 기다리지 않는다: 그 실행 id를 받을 길이 없다.
    /// 같은 커넥터에 다시 붙은 것이면 풀지 않는다(아직 접수 중일 수 있음).
    public func canSend(to agentId: String, in key: String?) -> Bool {
        guard pendingCount == 0, activeRunId(of: agentId, in: key) == nil, !soul.isSoulThread(threadId(for: key)) else { return false }
        if let key, isLocal(resolve(key)) { return acceptsMore(resolve(key)) }
        if let last = items(in: key).last(where: { if case .message(let m) = $0.kind { m.role == .user } else { false } }),
           case .message(let m) = last.kind, m.failure == nil, last.runId == nil, !released.contains(last.id) { return false }
        return true
    }

    /// 커넥터가 대화를 만들기 전의 새 채팅(임시 키)에 더 보낼 수 있는가: 모든 내 메시지가 실패했을 때만.
    /// 하나라도 접수됐으면 에코로 대화 id를 알기 전에는 보내지 않는다: threadId 없이 나가 대화가 하나 더 생기고
    /// 에이전트는 앞 지시를 모르는데 화면은 한 대화처럼 보이게 된다.
    private func acceptsMore(_ local: String) -> Bool {
        items(in: local).allSatisfy { if case .message(let m) = $0.kind, m.role == .user { m.failure != nil } else { true } }
    }

    /// 재연결 스냅숏·커넥터 재시작 뒤에도 에코를 받지 못한 임시 키를 표시한다. 큐에 남은(커넥터가 아직 받지 않은) 메시지는 아니다.
    private func markOrphans() {
        let queued = outbox?.pendingIDs ?? []
        for local in Set(newChats.values) where adopted[local] == nil && !acceptsMore(local) {
            let waiting = items(in: local).contains { item in
                if case .message(let m) = item.kind { m.role == .user && m.failure == nil && !queued.contains(item.id) } else { false }
            }
            if waiting { orphaned.insert(local) }
        }
    }

    // MARK: - 스트림

    /// 커넥터 스트림을 읽는다. 부른 Task가 취소되거나(화면 이탈·세션 교체) 기기가 해제(403)될 때까지 돌아오지 않는다.
    /// 세션이 바뀌면 새 전송으로 다시 부른다: 대화 기록·SSE 순번은 이 객체에 남아 끊긴 지점부터 이어 받는다.
    public func run(transport: any ConnectorTransport) async {
        self.transport = transport
        soul.transport = transport
        runGeneration += 1
        let generation = runGeneration
        for await event in Connection(transport: transport, backoff: backoff, cursor: cursor).events() {
            apply(event)
            if event == .state(.connected) { startFlush() } // 재연결 = 큐 비우기(ADR-021). 스트림 읽기를 막지 않게 따로
        }
        if generation == runGeneration { // 아직 새 run이 시작되지 않았을 때만(세션 교체 중 겹침)
            flushTask?.cancel()
            flushTask = nil
        }
    }

    public func apply(_ event: ConnectionEvent) {
        status.apply(event)
        switch event {
        case .state(let s): connection = s
        case .frame(let env): apply(env)
        }
    }

    private func apply(_ env: Envelope) {
        if let run = env.runId, let thread = env.threadId { runThreads[run] = thread }
        switch env.ch {
        case Channel.agui:
            guard firstTime(env.id), let agent = env.agentId, let event = try? env.decodeBody(AGUI.Event.self) else { return }
            // shortcut: 커넥터는 모든 실행 봉투에 threadId를 단다(§6B). 없는 봉투는 어느 대화에도 넣지 않는다.
            guard let thread = env.threadId else { return }
            adoptIfEcho(event, thread: thread)
            applyAGUI(event, env: env, agent: agent, thread: thread)
        case Channel.status:
            closeStaleRuns() // StatusStore가 이미 받았다
        case Channel.antee:
            switch try? env.decodeBody(Antee.Message.self) {
            case .welcome(let w)?:
                soul.apply(welcome: w)
                if let id = w.instance {
                    if let old = instance, old != id {
                        releaseUnstarted()
                        markOrphans()
                    }
                    instance = id
                }
                closeStaleRuns()
            case .threadListResult(let r)?:
                // 재연결 스냅숏(§2, §6B 합치기 4): 보관 범위 밖에서 다시 붙었다. 보고 있는 대화 기록은 빠진 것이 있을 수 있어 다시 받고,
                // 나머지는 열 때 받는다(refetch). 그 사이 되보낸 내 메시지를 놓쳤을 수 있는 새 채팅은 안내로 바꾼다.
                threads.apply(r, agentId: nil, archived: false, firstPage: true)
                for (key, t) in transcripts where t.history.loaded { refetch(key) }
                markOrphans()
            case .threadUpserted(let u)?:
                threads.upsert(u.thread)
            case .soulSession(let u)?:
                soul.apply(u)
            case .error(let e)?:
                guard firstTime(env.id) else { return }
                if soul.apply(error: e) { return }
                if env.threadId == nil, env.runId == nil, soul.apply(unmatched: e, agentId: env.agentId) { return } // 진행 저장 실패(§6C)
                if let rid = e.requestId, markFailed(rid, reason: e.message) { return }
                if let thread = env.threadId, let agent = env.agentId ?? transcripts[thread]?.agent {
                    // 실행 도중의 저장 실패(store_failed) 등 대화가 적힌 오류는 그 대화에 남긴다. 다시 보내기는 없다(실행이 한 번 더 시작된다).
                    append(ChatItem(id: env.id, runId: env.runId, kind: .notice(e.message, isError: true)), to: thread, agent: agent)
                } else if e.code == "store_failed", env.runId == nil {
                    threads.fail(e.message) // 스냅숏의 목록 자리에 온 오류(§6B "저장이 실패하면")
                }
                // 그 밖(킬 스위치 halted 등)은 상태 레코드가 보여 준다.
            default: break
            }
        default: break
        }
    }

    /// 새 채팅에서 보낸 내 메시지를 커넥터가 되보냈으면(같은 messageId, §6B "에코") 임시 키의 기록을 그 대화로 옮긴다.
    private func adoptIfEcho(_ event: AGUI.Event, thread: String) {
        let messageId: String? = switch event {
        case .textMessageStart(let e): e.messageId
        case .textMessageContent(let e): e.messageId
        case .textMessageEnd(let e): e.messageId
        default: nil
        }
        // 그 임시 키에 든 내 메시지와 messageId가 정확히 같을 때만 옮긴다.
        guard let messageId, let local = newChats[messageId], transcripts[local]?.index[messageId] != nil else { return }
        newChats = newChats.filter { $0.value != local }
        adopted[local] = thread
        orphaned.remove(local)
        guard let moved = transcripts.removeValue(forKey: local) else { return }
        if transcripts[thread] == nil {
            transcripts[thread] = moved
        } else {
            for item in moved.items { append(item, to: thread, agent: moved.agent) }
        }
    }

    /// 아직 큐에 있는 메시지는 풀지 않는다: 커넥터가 받기 전이라 곧 실행될 수 있고, 풀면 같은 대화에 run.start가 겹쳐 나간다.
    private func releaseUnstarted() {
        let queued = outbox?.pendingIDs ?? []
        for t in transcripts.values {
            for item in t.items where item.runId == nil && !queued.contains(item.id) {
                if case .message(let m) = item.kind, m.role == .user, m.failure == nil { released.insert(item.id) }
            }
        }
    }

    /// 상태 레코드로 보아 끝난 실행의 열린 메시지·도구를 닫는다. 커넥터 재시작이나 보관 범위 밖 재연결이면
    /// RUN_FINISHED·RUN_ERROR가 오지 않고(실행이 다시 붙지 않음) 상태 스냅숏만 오기 때문이다. 판단은 레코드로만 한다(AGENTS.md).
    /// 기록을 받을 때 진행 중이던 실행이 끝났으면 그 대화 기록을 다시 받는다.
    private func closeStaleRuns() {
        for (key, t) in transcripts {
            var open = t.refetchAfter
            for item in t.items {
                guard let run = item.runId else { continue }
                switch item.kind {
                case .message(let m) where m.isStreaming: open.insert(run)
                case .tool(let tool) where tool.phase == .running: open.insert(run)
                default: break
                }
            }
            guard !open.isEmpty else { continue }
            let records = Dictionary(status.children(of: t.agent).compactMap { r in r.id.map { ($0, r.state) } }, uniquingKeysWith: { a, _ in a })
            for run in open {
                switch records["run/" + run] {
                case "working", "blocked": continue
                case "done": runEnded(run, in: key, tools: .done)
                case "error": runEnded(run, in: key, tools: .failed)
                default: runEnded(run, in: key, tools: .cancelled) // idle(취소) 또는 레코드 없음(커넥터 재시작으로 사라짐)
                }
            }
        }
    }

    private func applyAGUI(_ event: AGUI.Event, env: Envelope, agent: String, thread: String) {
        switch event {
        case .textMessageStart(let e):
            ensureMessage(e.messageId, role: e.role, run: env.runId, in: thread, agent: agent)
        case .textMessageContent(let e):
            if ensureMessage(e.messageId, role: nil, run: env.runId, in: thread, agent: agent) { transcripts[thread]?.startless.insert(e.messageId) }
            guard transcripts[thread]?.complete.contains(e.messageId) != true else { return } // 기록에서 받은 완성본
            updateMessage(e.messageId, in: thread) {
                // 커넥터는 사용자 메시지를 모든 기기에 되보낸다(PROTOCOL.md §6B). 이 기기에서 보낸 것은 글이 이미 있다.
                if $0.role == .user, !$0.isStreaming { return }
                $0.text += e.delta
            }
        case .textMessageChunk(let e):
            guard let id = e.messageId else { return }
            if ensureMessage(id, role: e.role, run: env.runId, in: thread, agent: agent), e.role != "user" { transcripts[thread]?.startless.insert(id) }
            guard transcripts[thread]?.complete.contains(id) != true else { return }
            if let d = e.delta { updateMessage(id, in: thread) { $0.text += d } }
        case .textMessageEnd(let e):
            updateMessage(e.messageId, in: thread) { $0.isStreaming = false }
            // 앞이 잘린 메시지는 저장된 완성본으로 바꾼다. 커넥터는 END에 저장한 뒤 보내므로 지금 받으면 들어 있다.
            if transcripts[thread]?.startless.remove(e.messageId) != nil { refetch(thread) }
        case .toolCallStart(let e):
            ensureTool(e.toolCallId, name: e.toolCallName, run: env.runId, in: thread, agent: agent)
        case .toolCallChunk(let e):
            guard let id = e.toolCallId else { return }
            ensureTool(id, name: e.toolCallName ?? "", run: env.runId, in: thread, agent: agent)
            if let d = e.delta { updateTool(id, in: thread) { $0.args += d } }
        case .toolCallArgs(let e):
            updateTool(e.toolCallId, in: thread) { $0.args += e.delta }
        case .toolCallResult(let e):
            updateTool(e.toolCallId, in: thread) {
                $0.result = Self.text(e.content)
                $0.phase = .done
            }
        case .activitySnapshot(let e) where e.activityType == "antee.tool.summary":
            guard let s = Self.decode(ToolSummary.self, e.content) else { return }
            updateTool(s.toolCallId, in: thread) { $0.summary = s.summary }
        case .activitySnapshot(let e) where e.activityType == "antee.soul":
            // 성격 정하기 기록(읽기 전용, §6C). 같은 id의 스냅숏은 교체다.
            guard let a = Self.decode(SoulActivity.self, e.content) else { return }
            soul.noteSoulThread(thread)
            upsert(ChatItem(id: e.messageId, runId: nil, kind: Self.soulKind(a)), in: thread, agent: agent)
        case .activitySnapshot(let e) where e.activityType == "antee.approval":
            // 승인·되묻기 기록(읽기 전용, §6B). 같은 id의 스냅숏은 교체다. 버튼은 그리지 않는다: 승인은 고정 네이티브 화면에서만.
            guard let a = Self.decode(ApprovalActivity.self, e.content) else { return }
            upsert(ChatItem(id: e.messageId, runId: a.runId, kind: .notice(Self.approvalText(a), isError: false)), in: thread, agent: agent)
        case .runStarted(let e):
            runThreads[e.runId] = e.threadId
            // 이 대화의 마지막 사용자 메시지가 아직 실행 전이면 이 실행으로 잇는다(run.start는 runId를 모르고, canSend가 한 번에 하나만 보내게 한다).
            if let i = transcripts[thread]?.items.lastIndex(where: { if case .message(let m) = $0.kind { m.role == .user } else { false } }),
               transcripts[thread]?.items[i].runId == nil {
                transcripts[thread]?.items[i].runId = e.runId
            }
        case .runFinished(let e):
            let cancelled = if case .cancelled? = e.outcome { true } else { false }
            runEnded(e.runId, in: thread, tools: cancelled ? .cancelled : .done)
            if cancelled { append(ChatItem(id: env.id, runId: e.runId, kind: .notice("실행을 취소했습니다.", isError: false)), to: thread, agent: agent) }
        case .runError(let e):
            if let run = env.runId { runEnded(run, in: thread, tools: .failed) }
            append(ChatItem(id: env.id, runId: env.runId, kind: .notice(e.message, isError: true)), to: thread, agent: agent)
        default:
            // MESSAGES_SNAPSHOT: 기록 전달에 쓰지 않는다(PROTOCOL.md §6B). 기록은 thread.messages로 받는다.
            // REASONING_*: 표현 상태는 StatusStore가 본다. 본문 표시는 설정이 생길 때.
            break
        }
    }

    // MARK: - 대화 기록 받기 (thread.messages)

    /// 대화를 열 때 부른다. 최신 쪽을 아직 받지 않았으면 받는다. 새 채팅(키 없음·대화 생성 전)이나 스트림 전에는 아무것도 하지 않는다.
    public func openHistory(of agentId: String, in key: String?) async {
        show(key)
        guard let thread = threadId(for: key), transcripts[thread]?.history.loaded != true else { return }
        await fetch(thread, agent: agentId, before: nil)
    }

    /// 더 오래된 쪽을 받는다(위로 스크롤).
    public func loadOlderHistory(of agentId: String, in key: String?) async {
        guard let thread = threadId(for: key), let before = transcripts[thread]?.history.nextBefore else { return }
        await fetch(thread, agent: agentId, before: before)
    }

    /// 실패했던 기록 받기를 다시 한다(최신 쪽. 이전 쪽은 "이전 메시지" 버튼이 다시 받는다).
    public func retryHistory(of agentId: String, in key: String?) async {
        guard let thread = threadId(for: key) else { return }
        await fetch(thread, agent: agentId, before: nil)
    }

    /// 화면에 보이는 대화를 바꾼다. 앞서 보던 대화의 기록은 비운다(다시 열 때 받는다): 열어 본 대화가 메모리에 쌓이지 않게.
    private func show(_ key: String?) {
        let previous = shown.map(resolve)
        shown = key
        if let previous, previous != key.map(resolve) { discard(previous) }
    }

    private func isShown(_ thread: String) -> Bool { shown.map(resolve) == thread }

    /// 받아 둔 기록을 버리고 저장 전인 줄(실패·접수 전 내 메시지)만 남긴다.
    private func discard(_ thread: String) {
        guard var t = transcripts[thread] else { return }
        t.items = t.items.filter(isUnsaved)
        t.reindex()
        t.history = ChatHistory()
        t.complete = []
        t.startless = []
        t.refetchAfter = []
        transcripts[thread] = t
    }

    /// 커넥터 저장소에 아직 없을 수 있는 줄: 실패한 내 메시지, 실행으로 이어지기 전의 내 메시지.
    private func isUnsaved(_ item: ChatItem) -> Bool {
        guard case .message(let m) = item.kind, m.role == .user else { return false }
        return m.failure != nil || (item.runId == nil && !released.contains(item.id))
    }

    /// 다시 받기. 화면에 없는 대화는 받지 않고 열 때 받게 둔다(재연결 때 받아 둔 대화를 모두 한꺼번에 받지 않게).
    private func refetch(_ thread: String) {
        guard let agent = transcripts[thread]?.agent else { return }
        guard isShown(thread) else {
            discard(thread)
            return
        }
        Task { await fetch(thread, agent: agent, before: nil) } // 이 Task도 @MainActor(ChatStore)에서 돈다
    }

    /// `thread.messages`는 읽기 요청이라 오프라인 큐를 거치지 않고 바로 보낸다(잃어도 다시 받으면 된다). 응답 본문(200)이 결과다.
    private func fetch(_ thread: String, agent: String, before: String?) async {
        guard let transport else { return }
        if transcripts[thread] == nil { transcripts[thread] = Transcript(agent: agent) }
        guard transcripts[thread]?.history.loading == false else {
            if before == nil { transcripts[thread]?.loadAgain = true } // 받는 중이면 끝난 뒤 최신 쪽을 한 번 더
            return
        }
        transcripts[thread]?.history.loading = true
        transcripts[thread]?.history.failure = nil
        var cursor = before
        repeat {
            transcripts[thread]?.loadAgain = false
            do {
                let request = try Envelope(ch: Channel.antee, body: Antee.ThreadMessages(threadId: thread, before: cursor), agentId: agent)
                let reply = try await transport.send(request)
                guard case .threadMessagesResult(let r)? = try? reply?.decodeBody(Antee.Message.self), r.threadId == thread else {
                    throw ConnectorError.invalidResponse
                }
                merge(r, older: cursor != nil)
            } catch is CancellationError {
                break
            } catch {
                transcripts[thread]?.history.failure = "대화 기록을 불러오지 못했습니다."
                break
            }
            cursor = nil
        } while transcripts[thread]?.loadAgain == true
        transcripts[thread]?.history.loading = false
        if !isShown(thread) { discard(thread) } // 받는 사이 다른 대화로 옮겨 감
    }

    /// 기록 한 쪽을 id로 합친다(§6B 합치기 2): 순번(seq)으로 버리지 않는다. 같은 id면 기록의 완성본을 쓰되 이 기기가 아는 실행 id는 남기고,
    /// 도구 줄은 스트림이 아는 진행 상태를 남긴다. 기록에 없는 항목(아직 저장 전인 진행 중 메시지, 실패한 내 메시지)은 기록 뒤에 둔다.
    private func merge(_ page: Antee.ThreadMessagesResult, older: Bool) {
        let thread = page.threadId
        guard var t = transcripts[thread] else { return }
        let active = activeRunId(of: t.agent, in: thread)
        var fetched: [ChatItem] = []
        var at: [String: Int] = [:]
        func add(_ item: ChatItem) {
            at[item.id] = fetched.count
            fetched.append(item)
        }
        for raw in page.messages {
            guard let message = Self.decode(AGUI.Message.self, raw) else { continue }
            switch message {
            case .user(let u):
                add(ChatItem(id: u.id, runId: nil, kind: .message(ChatMessage(role: .user, text: Self.text(u.content), isStreaming: false))))
                released.insert(u.id) // 기록에 있으면 커넥터가 이미 접수했다(RUN_STARTED를 기다리지 않음)
            case .assistant(let a):
                if let text = a.content, !text.isEmpty {
                    add(ChatItem(id: a.id, runId: nil, kind: .message(ChatMessage(role: .assistant, text: text, isStreaming: false))))
                    t.complete.insert(a.id)
                    t.startless.remove(a.id)
                }
                for call in a.toolCalls ?? [] {
                    add(ChatItem(id: call.id, runId: nil, kind: .tool(ToolActivity(name: call.function.name, args: "", phase: .done))))
                }
            case .activity(let a) where a.activityType == "antee.tool.summary":
                guard let s = Self.decode(ToolSummary.self, a.content), let i = at[s.toolCallId], case .tool(var tool) = fetched[i].kind else { continue }
                tool.summary = s.summary
                fetched[i].kind = .tool(tool)
            case .activity(let a) where a.activityType == "antee.soul":
                guard let content = Self.decode(SoulActivity.self, a.content) else { continue }
                soul.noteSoulThread(thread)
                add(ChatItem(id: a.id, runId: nil, kind: Self.soulKind(content)))
            case .activity(let a) where a.activityType == "antee.approval":
                guard let content = Self.decode(ApprovalActivity.self, a.content) else { continue }
                add(ChatItem(id: a.id, runId: content.runId, kind: .notice(Self.approvalText(content), isError: false)))
            default:
                break // 도구 결과(ToolMessage)는 §3.3 확장안이 구현되면 생긴다
            }
        }
        // 기록에는 도구가 끝났는지가 없다(§6B 식별자). 진행 중인 실행이 있으면 마지막 내 메시지 뒤의 도구는 그 실행의 것으로 보고 열어 둔다.
        if let active {
            let lastUser = fetched.lastIndex { if case .message(let m) = $0.kind { m.role == .user } else { false } } ?? -1
            for i in fetched.indices where i > lastUser {
                if case .tool(var tool) = fetched[i].kind {
                    tool.phase = .running
                    fetched[i].kind = .tool(tool)
                    fetched[i].runId = active
                }
            }
            t.refetchAfter.insert(active)
        }
        for i in fetched.indices {
            guard let old = t.index[fetched[i].id].map({ t.items[$0] }) else { continue }
            if case .tool(var tool) = old.kind {
                if tool.summary == nil, case .tool(let f) = fetched[i].kind { tool.summary = f.summary }
                fetched[i].kind = .tool(tool)
            }
            fetched[i].runId = fetched[i].runId ?? old.runId
        }
        let ids = Set(fetched.map(\.id))
        var resetCursor = older || !t.history.loaded
        if older {
            t.items = fetched + t.items.filter { !ids.contains($0.id) }
        } else if t.items.contains(where: { ids.contains($0.id) }) {
            // 기록에 없는 줄(취소·실행 오류·저장 실패 알림, 저장 전 메시지)은 원래 바로 앞 항목 뒤에 둔다. 다시 받을 때마다 아래로 밀리지 않게.
            var merged = fetched
            var previous: String?
            for item in t.items {
                if !ids.contains(item.id) {
                    let at = previous.flatMap { p in merged.firstIndex { $0.id == p } }.map { $0 + 1 } ?? 0
                    merged.insert(item, at: at)
                }
                previous = item.id
            }
            t.items = merged
        } else if t.history.loaded {
            // 다시 받은 최신 쪽이 받아 둔 기록과 겹치지 않음(그 사이 한 쪽보다 많이 쌓임): 옛 기록을 이어 붙이면 빈 구간이 생기므로 버리고,
            // 저장 전인 줄과 진행 중인 줄만 남긴 뒤 커서를 이 쪽 기준으로 다시 정한다. 옛 부분은 "이전 메시지"로 다시 받는다.
            t.items = fetched + t.items.filter { item in
                switch item.kind {
                case .message(let m): isUnsaved(item) || m.isStreaming
                case .tool(let tool): tool.phase == .running
                case .notice: false
                }
            }
            t.complete = t.complete.intersection(ids)
            resetCursor = true
        } else {
            t.items = fetched + t.items // 처음 받음: 스트림으로만 받은 줄은 이 쪽보다 새것이다
        }
        t.reindex()
        if resetCursor { t.history.nextBefore = page.nextBefore }
        t.history.loaded = true
        transcripts[thread] = t
    }

    // MARK: - 대화 목록 (thread.list·thread.update)

    /// 이 에이전트의 목록 한 쪽을 받는다(`thread.list {agentId}`). `more`: 다음 쪽(없으면 아무것도 안 함). 아니면 첫 쪽(보관함을 열 때).
    /// 보관하지 않은 모든 에이전트의 첫 쪽은 재연결 스냅숏으로 온다.
    public func loadThreads(of agentId: String, archived: Bool = false, more: Bool) async {
        guard let transport else { return }
        if more, !threads.hasMore(of: agentId, archived: archived) { return }
        let before = more ? threads.cursor(of: agentId, archived: archived) : nil
        let mark = threads.mark()
        do {
            let request = try Envelope(ch: Channel.antee, body: Antee.ThreadList(agentId: agentId, archived: archived ? true : nil, before: before), agentId: agentId)
            let reply = try await transport.send(request)
            guard case .threadListResult(let r)? = try? reply?.decodeBody(Antee.Message.self) else {
                throw ConnectorError.invalidResponse
            }
            threads.apply(r, agentId: agentId, archived: archived, firstPage: before == nil, since: mark)
        } catch is CancellationError {
        } catch {
            threads.fail("대화 목록을 불러오지 못했습니다.")
        }
    }

    /// 제목을 바꾼다(`thread.update`). 쓰기라 오프라인 큐로 보내고, 결과는 모든 기기에 오는 `thread.upserted`로 보인다.
    /// 길이·제어 문자는 커넥터가 다시 검증한다. 여기서는 빈 제목만 막는다.
    @discardableResult
    public func rename(_ threadId: String, to title: String) -> Bool {
        let title = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !title.isEmpty, let agent = threads.thread(threadId)?.agentId else { return false }
        return update(Antee.ThreadUpdate(threadId: threadId, title: title), agent: agent)
    }

    /// 보관하거나 꺼낸다(숨기기만 한다. 삭제는 없다, ADR-031). 기본 채팅은 커넥터가 거절한다.
    @discardableResult
    public func setArchived(_ threadId: String, _ archived: Bool) -> Bool {
        guard let agent = threads.thread(threadId)?.agentId else { return false }
        return update(Antee.ThreadUpdate(threadId: threadId, archived: archived), agent: agent)
    }

    private func update(_ body: Antee.ThreadUpdate, agent: String) -> Bool {
        guard let frame = try? Envelope(ch: Channel.antee, body: body, agentId: agent, threadId: body.threadId) else { return false }
        return enqueue(frame)
    }

    // MARK: - 보내기

    /// 사용자 메시지 → `run.start` 봉투 → 큐에 저장 → 보내기. 메시지를 넣은 대화 키를 돌려준다(nil = 빈 글).
    /// key가 커넥터 대화면 그 threadId로, nil(새 채팅)이거나 아직 대화가 생기기 전이면 threadId 없이 보낸다: 커넥터가 대화를 만든다.
    /// 새 채팅이면 돌려준 키(이 봉투 id)를 화면이 고른다. 대화가 생기면 `resolve`가 그 대화 id를 돌려준다.
    /// 큐에 넣지 못했으면 메시지가 실패로 보인다.
    @discardableResult
    public func send(_ text: String, to agentId: String, in key: String?) -> String? {
        let input = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !input.isEmpty else { return nil }
        let conversation = key.map(resolve)
        if let conversation, isLocal(conversation), !acceptsMore(conversation) { return nil } // 에코 전 새 채팅(acceptsMore)
        let threadId = threadId(for: conversation)
        guard !soul.isSoulThread(threadId) else { return nil } // 성격 정하기 대화는 읽기 전용(커넥터도 run.start를 거절한다)
        let frame: Envelope
        do { frame = try Envelope(ch: Channel.antee, body: Antee.RunStart(agentId: agentId, threadId: threadId, input: input), agentId: agentId) } catch { return nil }
        let target = conversation ?? frame.id
        if threadId == nil { newChats[frame.id] = target }
        var message = ChatMessage(role: .user, text: input, isStreaming: false)
        if !enqueue(frame) { message.failure = "보낼 수 없습니다: 기기에 저장하지 못했습니다." }
        append(ChatItem(id: frame.id, runId: nil, kind: .message(message)), to: target, agent: agentId)
        return target
    }

    /// 실패한 내 메시지를 같은 대화에 새 메시지로 다시 보낸다(새 봉투 id). 실패한 줄은 지운다.
    /// 일반 `run.start`와 같은 길이라 정지·승인 규칙을 커넥터가 그대로 적용한다.
    @discardableResult
    public func retry(_ itemId: String, to agentId: String, in key: String?) -> String? {
        guard let key, canSend(to: agentId, in: key) else { return nil }
        let conversation = resolve(key)
        guard var t = transcripts[conversation], let i = t.index[itemId],
              case .message(let m) = t.items[i].kind, m.role == .user, m.failure != nil else { return nil }
        t.items.remove(at: i)
        t.reindex()
        transcripts[conversation] = t
        return send(m.text, to: agentId, in: conversation)
    }

    /// 이 대화에서 진행 중인 실행을 중단한다(`run.cancel`). 결과는 스트림의 RUN_FINISHED(cancelled)와 상태 레코드로 온다.
    @discardableResult
    public func cancel(agentId: String, in key: String?) -> Bool {
        guard let runId = activeRunId(of: agentId, in: key),
              let frame = try? Envelope(ch: Channel.antee, body: Antee.RunCancel(runId: runId), agentId: agentId, runId: runId) else { return false }
        return enqueue(frame)
    }

    private func enqueue(_ frame: Envelope) -> Bool {
        guard let outbox, (try? outbox.enqueue(frame)) != nil else { return false }
        pendingCount = outbox.pendingCount
        startFlush()
        return true
    }

    /// 큐 비우기를 (다시) 시작한다. 503·연결 실패로 멈추면 백오프로 다시 시도하고, 스트림이 끝나면(`run` 종료) 취소된다.
    /// 스트림이 없을 때(transport nil)는 아무것도 하지 않는다: 다음 `.connected`에서 비운다.
    private func startFlush() {
        guard transport != nil else { return }
        flushTask?.cancel()
        flushTask = Task { [backoff] in
            var attempt = 0
            while !Task.isCancelled, case .unavailable? = await flushOnce() {
                do { try await Task.sleep(for: backoff.delay(attempt: attempt)) } catch { return } // 취소되면 sleep이 바로 던진다
                attempt += 1
            }
        }
    }

    /// 큐를 한 번 보낸다. 커넥터가 거절한(4xx) 사용자 메시지는 실패로 표시한다. 겹쳐 불러도 된다(Outbox.flush).
    public func flush() async { _ = await flushOnce() }

    /// 멈춘 이유를 돌려준다(nil = 끝까지 보냄).
    private func flushOnce() async -> ConnectorError? {
        guard let outbox, let transport else { return nil }
        let result = await outbox.flush(via: transport)
        for r in result.rejected {
            guard let frame = r.frame else { continue }
            var reason = "커넥터가 거절했습니다."
            if case .rejected(_, let e?)? = r.error { reason = e.message }
            if case .rejected(_, let e)? = r.error, soul.rejected(frame.id, error: e) { continue }
            if frame.body["type"] == .string("thread.update") { threads.fail(reason) } else { markFailed(frame.id, reason: reason) }
        }
        pendingCount = outbox.pendingCount
        soul.outboxChanged(pending: outbox.pendingIDs)
        return result.stopped
    }

    // MARK: - 대화 기록 다루기

    private func isLocal(_ key: String) -> Bool { adopted[key] == nil && newChats.values.contains(key) }

    private func firstTime(_ id: String) -> Bool {
        guard seen.insert(id).inserted else { return false }
        seenOrder.append(id)
        if seenOrder.count > Self.seenLimit { // 상한에서 오래된 절반을 한 번에 버린다(이벤트마다 배열 앞을 지우지 않게)
            let drop = seenOrder.count / 2
            seen.subtract(seenOrder[..<drop])
            seenOrder.removeFirst(drop)
        }
        return true
    }

    /// 없을 때만 붙인다. 붙였으면 true.
    @discardableResult
    private func append(_ item: ChatItem, to key: String, agent: String) -> Bool {
        if transcripts[key] == nil { transcripts[key] = Transcript(agent: agent) }
        guard transcripts[key]?.index[item.id] == nil else { return false }
        let position = transcripts[key]?.items.count ?? 0 // 오른쪽에서 transcripts를 읽으며 왼쪽에서 고치면 배타 접근 위반이다
        transcripts[key]?.index[item.id] = position
        transcripts[key]?.items.append(item)
        return true
    }

    private func upsert(_ item: ChatItem, in key: String, agent: String) {
        if !append(item, to: key, agent: agent) { update(item.id, in: key) { $0 = item } }
    }

    private func update(_ id: String, in key: String, _ change: (inout ChatItem) -> Void) {
        guard let i = transcripts[key]?.index[id] else { return }
        change(&transcripts[key]!.items[i])
    }

    /// START를 놓쳤어도(이어받기 범위 밖에서 스냅숏으로 다시 붙음) CONTENT가 오면 그 자리에서 메시지를 연다. 새로 열었으면 true.
    @discardableResult
    private func ensureMessage(_ id: String, role: String?, run: String?, in key: String, agent: String) -> Bool {
        let r: ChatMessage.Role = role == "user" ? .user : .assistant
        return append(ChatItem(id: id, runId: run, kind: .message(ChatMessage(role: r, text: "", isStreaming: true))), to: key, agent: agent)
    }

    private func updateMessage(_ id: String, in key: String, _ change: (inout ChatMessage) -> Void) {
        update(id, in: key) { item in
            guard case .message(var m) = item.kind else { return }
            change(&m)
            item.kind = .message(m)
        }
    }

    private func ensureTool(_ id: String, name: String, run: String?, in key: String, agent: String) {
        append(ChatItem(id: id, runId: run, kind: .tool(ToolActivity(name: name, args: "", phase: .running))), to: key, agent: agent)
    }

    private func updateTool(_ id: String, in key: String, _ change: (inout ToolActivity) -> Void) {
        update(id, in: key) { item in
            guard case .tool(var t) = item.kind else { return }
            change(&t)
            item.kind = .tool(t)
        }
    }

    /// 실행이 끝나면 그 실행의 열린 메시지·도구를 닫고(스펙: 실행 종료 전에 모두 닫힌다), 실행 도중 기록을 받았으면 다시 받는다.
    private func runEnded(_ run: String, in key: String, tools phase: ToolActivity.Phase) {
        guard var t = transcripts[key] else { return }
        for i in t.items.indices where t.items[i].runId == run {
            switch t.items[i].kind {
            case .message(var m) where m.isStreaming:
                m.isStreaming = false
                t.items[i].kind = .message(m)
            case .tool(var tool) where tool.phase == .running:
                tool.phase = phase
                t.items[i].kind = .tool(tool)
            default: break
            }
        }
        let again = t.refetchAfter.remove(run) != nil
        transcripts[key] = t
        if again { refetch(key) }
    }

    /// 보낸 봉투 id가 어느 대화의 사용자 메시지면 실패로 표시하고 true.
    @discardableResult
    private func markFailed(_ frameId: String, reason: String) -> Bool {
        guard let key = transcripts.first(where: { $0.value.index[frameId] != nil })?.key else { return false }
        updateMessage(frameId, in: key) { $0.failure = reason }
        return true
    }

    private func activeRuns(of agentId: String) -> [String] {
        let prefix = "run/"
        return status.children(of: agentId)
            .filter { ($0.state == "working" || $0.state == "blocked") && ($0.id?.hasPrefix(prefix) ?? false) }
            .compactMap { $0.id.map { String($0.dropFirst(prefix.count)) } }
    }

    /// JSONValue 사전(생성 타입의 열린 필드)을 아는 타입으로. 한 번 다시 인코딩한다(Envelope.decodeBody와 같은 방식).
    private static func decode<T: Decodable>(_ type: T.Type, _ value: [String: JSONValue]) -> T? {
        try? JSONDecoder().decode(T.self, from: JSONEncoder().encode(value))
    }

    /// 승인·되묻기 기록 한 줄. 명령 원문은 커넥터가 넣지 않는다(msg는 상태 레코드와 같은 글).
    static func approvalText(_ a: ApprovalActivity) -> String {
        let what = a.kind == "question" ? "질문" : "승인 요청"
        let outcome: String = switch (a.outcome, a.kind) {
        case ("answered", "question"): a.answer.map { $0.isEmpty ? "건너뜀" : "답: \($0)" } ?? "답함"
        case ("answered", _):
            switch a.decision {
            case "once": "이번만 허용"
            case "session": "이 세션 동안 허용"
            case "deny": "거절"
            default: "답함"
            }
        case ("pending", _): "대기 중"
        case ("expired", _): "답 없이 끝남"
        case ("cancelled", _): "실행이 끝나 취소됨"
        default: a.outcome
        }
        return "\(what): \(a.msg) — \(outcome)"
    }

    /// 성격 정하기 기록 한 줄. 질문은 커넥터 문구 그대로 왼쪽 말풍선으로(§6C "앱은 왼쪽 말풍선으로 그린다"), 나머지는 알림 줄.
    /// 초안 전문은 기록에 없다(글자 수만).
    static func soulKind(_ a: SoulActivity) -> ChatItem.Kind {
        switch a.kind {
        case "question":
            return .message(ChatMessage(role: .assistant, text: a.prompt ?? "", isStreaming: false))
        case "kept": return .notice("이 항목은 그대로 둡니다.", isError: false)
        case "confirmExisting": return .notice("기존 SOUL.md를 확인했습니다.", isError: false)
        case "draft": return .notice("초안 \(a.n ?? 0)번째 (\(a.chars ?? 0)자)", isError: false)
        case "result":
            let name = a.displayName.map { " 이름: \($0)" } ?? ""
            switch a.outcome {
            case "applied": return .notice("SOUL.md를 저장했습니다(\(a.chars ?? 0)자).\(name)", isError: false)
            case "kept": return .notice("기존 SOUL.md를 그대로 씁니다.\(name)", isError: false)
            case "skipped": return .notice("나중에 하기로 건너뛰었습니다.", isError: false)
            case "expired": return .notice("시간이 지나 끝났습니다.", isError: false)
            default: return .notice("끝내지 못했습니다.", isError: true)
            }
        default: return .notice(a.kind, isError: false)
        }
    }

    private static func text(_ content: AGUI.UserMessageContent) -> String {
        switch content {
        case .string(let s): return s
        case .array(let parts): return parts.compactMap { if case .text(let t) = $0 { t.text } else { nil } }.joined(separator: "\n")
        }
    }

    private static func text(_ content: AGUI.ToolCallResultEventContent) -> String {
        switch content {
        case .string(let s): return s
        case .array(let parts):
            return parts.compactMap { if case .text(let t) = $0 { t.text } else { nil } }.joined(separator: "\n")
        }
    }
}
