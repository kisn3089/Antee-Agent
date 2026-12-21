// 손으로 쓴 파일. 대화 화면 상태(DESIGN.md §8.1, PROTOCOL.md §3·§6).
// 커넥터 스트림의 AG-UI 이벤트를 대화 기록(메시지·도구 작업 로그)으로 쌓고, 보낼 프레임은 오프라인 큐(Outbox)로 보낸다.
// 표시·전송 배관만 한다: 실행·세션의 진실의 원천은 커넥터다(AGENTS.md). 에이전트 상태 판단은 하지 않고 StatusStore에 맡긴다.
import Foundation
import Observation

public struct ChatMessage: Sendable, Equatable {
    public enum Role: Sendable, Equatable { case user, assistant }
    public var role: Role
    public var text: String
    /// TEXT_MESSAGE_START 뒤 END(또는 실행 종료) 전. 화면이 커서·스피너를 그린다.
    public var isStreaming: Bool
    /// 사용자 메시지를 커넥터가 거절함(4xx, 또는 이 봉투 id를 requestId로 단 `error`). 사람이 읽을 이유.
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
        /// 실행 오류·취소 같은 한 줄 알림.
        case notice(String, isError: Bool)
    }
    /// 메시지 = AG-UI messageId(사용자 메시지는 보낸 봉투 id), 도구 = toolCallId, 알림 = 받은 봉투 id.
    public let id: String
    public var runId: String?
    public var kind: Kind
}

/// 에이전트별 대화 기록과 전송. 스트림 하나(`run(transport:)`)를 읽어 `StatusStore`에도 그대로 넘긴다.
/// @MainActor @Observable: 화면 상태라 메인 스레드에서만 바꾸고, 읽은 속성이 바뀌면 SwiftUI가 다시 그린다(TS의 상태 스토어).
@MainActor @Observable
public final class ChatStore {
    /// 에이전트 상태(아바타·상태 표시). 상태는 여기 레코드로만 판단한다(AGENTS.md).
    public let status: StatusStore
    /// 마지막 `welcome`의 에이전트 목록(PROTOCOL.md §6).
    public private(set) var agents: [Antee.Agent] = []
    public private(set) var connection: ConnectionState = .connecting
    /// 아직 커넥터가 받지 않은(2xx 전) 큐 프레임 수. 화면의 "보내는 중 n개".
    public private(set) var pendingCount = 0

    private struct Transcript {
        var items: [ChatItem] = []
        var index: [String: Int] = [:] // item id → items 위치. 토큰마다 오는 델타를 O(1)로 찾는다
    }
    private var transcripts: [String: Transcript] = [:]
    /// 에이전트별로 이어 쓸 대화(Hermes session_id). 마지막 RUN_STARTED의 threadId.
    /// shortcut: 다른 기기가 같은 에이전트에 새 대화를 시작하면 그쪽 thread로 넘어간다. 대화 목록(세션 화면, §8.1)을 만들 때 thread를 고르게 한다.
    @ObservationIgnored private var threads: [String: String] = [:]
    /// 마지막 welcome의 커넥터 `instance`.
    @ObservationIgnored private var instance: String?
    /// 커넥터가 다시 시작해 더 기다리지 않는 "실행 전" 사용자 메시지 id(canSend). 화면이 다시 그려지도록 관찰한다.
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
    public init(outbox: Outbox? = try? Outbox(container: Outbox.defaultContainer()), status: StatusStore = StatusStore(), backoff: Backoff = Backoff()) {
        self.outbox = outbox
        self.backoff = backoff
        self.status = status
        pendingCount = outbox?.pendingCount ?? 0
    }

    public func items(for agentId: String) -> [ChatItem] { transcripts[agentId]?.items ?? [] }

    /// 진행 중인 실행 id. AG-UI가 아니라 상태 레코드(`run/<runId>`, PROTOCOL.md §4.4)에서 찾는다. 취소 버튼에 쓴다.
    public func activeRunId(of agentId: String) -> String? {
        let prefix = "run/"
        return status.children(of: agentId)
            .first { ($0.state == "working" || $0.state == "blocked") && ($0.id?.hasPrefix(prefix) ?? false) }?
            .id.map { String($0.dropFirst(prefix.count)) }
    }

    /// 에이전트가 일하고 있는데 화면에 자라나는 것(글자·진행 중 도구 줄)이 없는가. 화면의 "답하는 중" 점에 쓴다.
    /// 일하는 중인지는 상태 레코드(`run/<runId>` working)로만 보고, 끊긴 동안과 사람을 기다리는 동안(blocked)은 false.
    public func isAwaitingOutput(from agentId: String) -> Bool {
        guard status.isOnline, status.blockedChild(of: agentId) == nil, activeRunId(of: agentId) != nil else { return false }
        switch transcripts[agentId]?.items.last?.kind {
        case .message(let m): return !m.isStreaming || m.text.allSatisfy(\.isWhitespace)
        case .tool(let t): return t.phase != .running
        case .notice, nil: return true
        }
    }

    /// 새 메시지를 보낼 수 있는가: 보내는 중인 프레임이 없고, 진행 중인 실행(상태 레코드)이 없고,
    /// 마지막 사용자 메시지가 아직 실행으로 이어지지 않은(RUN_STARTED 전) 상태가 아닐 때. 같은 대화에 실행이 겹쳐 시작되지 않게 막는다.
    /// 커넥터가 다시 시작했으면(welcome `instance`가 바뀜) 그 전의 "실행 전" 메시지는 더 기다리지 않는다: 그 실행 id를 받을 길이 없다.
    /// 같은 커넥터에 다시 붙은 것이면 풀지 않는다(아직 접수 중일 수 있음).
    public func canSend(to agentId: String) -> Bool {
        guard pendingCount == 0, activeRunId(of: agentId) == nil else { return false }
        if let last = transcripts[agentId]?.items.last(where: { if case .message(let m) = $0.kind { m.role == .user } else { false } }),
           case .message(let m) = last.kind, m.failure == nil, last.runId == nil, !released.contains(last.id) { return false }
        return true
    }

    // MARK: - 스트림

    /// 커넥터 스트림을 읽는다. 부른 Task가 취소되거나(화면 이탈·세션 교체) 기기가 해제(403)될 때까지 돌아오지 않는다.
    /// 세션이 바뀌면 새 전송으로 다시 부른다: 대화 기록·SSE 순번은 이 객체에 남아 끊긴 지점부터 이어 받는다.
    public func run(transport: any ConnectorTransport) async {
        self.transport = transport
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
        switch env.ch {
        case Channel.agui:
            guard firstTime(env.id), let agent = env.agentId, let event = try? env.decodeBody(AGUI.Event.self) else { return }
            applyAGUI(event, env: env, agent: agent)
        case Channel.status:
            closeStaleRuns() // StatusStore가 이미 받았다
        case Channel.antee:
            switch try? env.decodeBody(Antee.Message.self) {
            case .welcome(let w)?:
                agents = w.agents
                if let id = w.instance {
                    if let old = instance, old != id { releaseUnstarted() }
                    instance = id
                }
                closeStaleRuns()
            case .error(let e)?:
                guard firstTime(env.id) else { return }
                if let rid = e.requestId, markFailed(rid, reason: e.message) { return }
                // 원 요청이 없는 오류(킬 스위치 halted 등)는 상태 레코드가 보여 준다. 에이전트가 적힌 것만 대화에 남긴다.
                if let agent = env.agentId { append(ChatItem(id: env.id, runId: env.runId, kind: .notice(e.message, isError: true)), to: agent) }
            default: break
            }
        default: break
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
    private func closeStaleRuns() {
        for (agent, t) in transcripts {
            var open: Set<String> = []
            for item in t.items {
                guard let run = item.runId else { continue }
                switch item.kind {
                case .message(let m) where m.isStreaming: open.insert(run)
                case .tool(let tool) where tool.phase == .running: open.insert(run)
                default: break
                }
            }
            guard !open.isEmpty else { continue }
            let records = Dictionary(status.children(of: agent).compactMap { r in r.id.map { ($0, r.state) } }, uniquingKeysWith: { a, _ in a })
            for run in open {
                switch records["run/" + run] {
                case "working", "blocked": continue
                case "done": close(run: run, agent: agent, tools: .done)
                case "error": close(run: run, agent: agent, tools: .failed)
                default: close(run: run, agent: agent, tools: .cancelled) // idle(취소) 또는 레코드 없음(커넥터 재시작으로 사라짐)
                }
            }
        }
    }

    private func applyAGUI(_ event: AGUI.Event, env: Envelope, agent: String) {
        switch event {
        case .textMessageStart(let e):
            ensureMessage(e.messageId, role: e.role, run: env.runId, agent: agent)
        case .textMessageContent(let e):
            ensureMessage(e.messageId, role: nil, run: env.runId, agent: agent)
            updateMessage(e.messageId, agent: agent) {
                // 커넥터는 사용자 메시지를 모든 기기에 되보낸다(PROTOCOL.md §6B). 이 기기에서 보낸 것은 글이 이미 있다.
                if $0.role == .user, !$0.isStreaming { return }
                $0.text += e.delta
            }
        case .textMessageChunk(let e):
            guard let id = e.messageId else { return }
            ensureMessage(id, role: e.role, run: env.runId, agent: agent)
            if let d = e.delta { updateMessage(id, agent: agent) { $0.text += d } }
        case .textMessageEnd(let e):
            updateMessage(e.messageId, agent: agent) { $0.isStreaming = false }
        case .toolCallStart(let e):
            ensureTool(e.toolCallId, name: e.toolCallName, run: env.runId, agent: agent)
        case .toolCallChunk(let e):
            guard let id = e.toolCallId else { return }
            ensureTool(id, name: e.toolCallName ?? "", run: env.runId, agent: agent)
            if let d = e.delta { updateTool(id, agent: agent) { $0.args += d } }
        case .toolCallArgs(let e):
            updateTool(e.toolCallId, agent: agent) { $0.args += e.delta }
        case .toolCallResult(let e):
            updateTool(e.toolCallId, agent: agent) {
                $0.result = Self.text(e.content)
                $0.phase = .done
            }
        case .activitySnapshot(let e) where e.activityType == "antee.tool.summary":
            guard let s = try? JSONDecoder().decode(ToolSummary.self, from: JSONEncoder().encode(e.content)) else { return }
            updateTool(s.toolCallId, agent: agent) { $0.summary = s.summary }
        case .runStarted(let e):
            threads[agent] = e.threadId
            // 이 대화의 마지막 사용자 메시지가 아직 실행 전이면 이 실행으로 잇는다(run.start는 runId를 모르고, canSend가 한 번에 하나만 보내게 한다).
            if let i = transcripts[agent]?.items.lastIndex(where: { if case .message(let m) = $0.kind { m.role == .user } else { false } }),
               transcripts[agent]?.items[i].runId == nil {
                transcripts[agent]?.items[i].runId = e.runId
            }
        case .runFinished(let e):
            let cancelled = if case .cancelled? = e.outcome { true } else { false }
            close(run: e.runId, agent: agent, tools: cancelled ? .cancelled : .done)
            if cancelled { append(ChatItem(id: env.id, runId: e.runId, kind: .notice("실행을 취소했습니다.", isError: false)), to: agent) }
        case .runError(let e):
            if let run = env.runId { close(run: run, agent: agent, tools: .failed) }
            append(ChatItem(id: env.id, runId: env.runId, kind: .notice(e.message, isError: true)), to: agent)
        default:
            // MESSAGES_SNAPSHOT: 커넥터가 아직 보내지 않는다(세션 저장과 함께, PROTOCOL.md §2). 생기면 messageId로 덮어쓰게 넣는다.
            // REASONING_*: 표현 상태는 StatusStore가 본다. 본문 표시는 설정이 생길 때.
            break
        }
    }

    // MARK: - 보내기

    /// 사용자 메시지 → `run.start` 봉투 → 큐에 저장 → 보내기. 큐에 넣었으면 true(오프라인이어도 다시 붙을 때 보낸다).
    @discardableResult
    public func send(_ text: String, to agentId: String) -> Bool {
        let input = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !input.isEmpty else { return false }
        let frame: Envelope
        do { frame = try Envelope(ch: Channel.antee, body: Antee.RunStart(agentId: agentId, threadId: threads[agentId], input: input), agentId: agentId) } catch { return false }
        var message = ChatMessage(role: .user, text: input, isStreaming: false)
        let queued = enqueue(frame)
        if !queued { message.failure = "보낼 수 없습니다: 기기에 저장하지 못했습니다." }
        append(ChatItem(id: frame.id, runId: nil, kind: .message(message)), to: agentId)
        return queued
    }

    /// 진행 중인 실행을 중단한다(`run.cancel`). 결과는 스트림의 RUN_FINISHED(cancelled)와 상태 레코드로 온다.
    @discardableResult
    public func cancel(agentId: String) -> Bool {
        guard let runId = activeRunId(of: agentId),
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
            markFailed(frame.id, reason: reason)
        }
        pendingCount = outbox.pendingCount
        return result.stopped
    }

    // MARK: - 대화 기록 다루기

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

    private func append(_ item: ChatItem, to agent: String) {
        guard transcripts[agent]?.index[item.id] == nil else { return }
        transcripts[agent, default: Transcript()].index[item.id] = transcripts[agent]?.items.count ?? 0
        transcripts[agent]?.items.append(item)
    }

    private func update(_ id: String, agent: String, _ change: (inout ChatItem) -> Void) {
        guard let i = transcripts[agent]?.index[id] else { return }
        change(&transcripts[agent]!.items[i])
    }

    /// START를 놓쳤어도(이어받기 범위 밖에서 스냅숏으로 다시 붙음) CONTENT가 오면 그 자리에서 메시지를 연다.
    private func ensureMessage(_ id: String, role: String?, run: String?, agent: String) {
        let r: ChatMessage.Role = role == "user" ? .user : .assistant
        append(ChatItem(id: id, runId: run, kind: .message(ChatMessage(role: r, text: "", isStreaming: true))), to: agent)
    }

    private func updateMessage(_ id: String, agent: String, _ change: (inout ChatMessage) -> Void) {
        update(id, agent: agent) { item in
            guard case .message(var m) = item.kind else { return }
            change(&m)
            item.kind = .message(m)
        }
    }

    private func ensureTool(_ id: String, name: String, run: String?, agent: String) {
        append(ChatItem(id: id, runId: run, kind: .tool(ToolActivity(name: name, args: "", phase: .running))), to: agent)
    }

    private func updateTool(_ id: String, agent: String, _ change: (inout ToolActivity) -> Void) {
        update(id, agent: agent) { item in
            guard case .tool(var t) = item.kind else { return }
            change(&t)
            item.kind = .tool(t)
        }
    }

    /// 실행이 끝나면 그 실행의 열린 메시지·도구를 닫는다(스펙: 실행 종료 전에 모두 닫힌다).
    private func close(run: String, agent: String, tools phase: ToolActivity.Phase) {
        guard var t = transcripts[agent] else { return }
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
        transcripts[agent] = t
    }

    /// 보낸 봉투 id가 어느 대화의 사용자 메시지면 실패로 표시하고 true.
    @discardableResult
    private func markFailed(_ frameId: String, reason: String) -> Bool {
        guard let agent = transcripts.first(where: { $0.value.index[frameId] != nil })?.key else { return false }
        updateMessage(frameId, agent: agent) { $0.failure = reason }
        return true
    }

    private static func text(_ content: AGUI.ToolCallResultEventContent) -> String {
        switch content {
        case .string(let s): return s
        case .array(let parts):
            return parts.compactMap { if case .text(let t) = $0 { t.text } else { nil } }.joined(separator: "\n")
        }
    }
}
