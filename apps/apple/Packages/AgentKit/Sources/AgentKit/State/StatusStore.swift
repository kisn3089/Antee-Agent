// 손으로 쓴 파일. 상태 레코드 저장소(PROTOCOL.md §4)와 아바타 표현 상태 합성(§4.6, DESIGN.md §8.2).
import Foundation
import Observation

/// 아바타 표현 상태. 영상·겹쳐 그리기 선택은 앱 몫(DESIGN.md §8.2 표). 문구·진행률·blocked kind는 `root(of:)` 레코드에서 읽는다.
public enum AvatarState: String, Sendable {
    case idle, working, thinking, speaking, blocked, done, error, offline
}

/// 커넥터가 보낸 상태 레코드를 에이전트별로 들고, 아바타 표현 상태를 합성한다.
/// 아바타·알림·위젯·워치는 이 저장소만 보고 상태를 판단한다(AGENTS.md). AG-UI 이벤트는 여기서만, 그리고
/// thinking·speaking 표현에 필요한 만큼(REASONING_*·TEXT_MESSAGE_*·RUN_FINISHED/ERROR의 type)만 본다.
///
/// @MainActor: SwiftUI가 읽는 상태라 메인 스레드에서만 바꾼다. @Observable: 읽은 속성이 바뀌면 화면이 다시 그려진다(TS의 상태 스토어).
@MainActor @Observable
public final class StatusStore {
    /// 에이전트당 레코드 상한(PROTOCOL.md §4.3). 넘으면 가장 오래 갱신되지 않은 레코드부터 지운다.
    public static let recordLimit = 256

    private struct Entry {
        var record: StatusRecord
        var tick: UInt64 // 갱신 순서(상한 초과 시 가장 오래된 것을 고르는 데 씀)
    }

    /// agentId → (레코드 id, nil = 루트) → 레코드
    private var entries: [String: [String?: Entry]] = [:]
    /// agentId → 진행 중인 runId들. 실행 둘이 동시에 돌아도 한쪽이 끝났다고 다른 쪽 표현이 꺼지지 않게 실행별로 센다.
    private var thinking: [String: Set<String>] = [:]
    private var speaking: [String: Set<String>] = [:]
    @ObservationIgnored private var tick: UInt64 = 0

    /// 커넥터 스트림이 열려 있는가. false면 아바타는 offline(레코드와 무관한 앱 로컬 판단, §4.6).
    public private(set) var isOnline = false

    private static let states: Set<String> = ["idle", "working", "blocked", "done", "error"]

    public init() {}

    /// `Connection.events()`를 그대로 넣는다.
    public func apply(_ event: ConnectionEvent) {
        switch event {
        case .state(let state):
            let online = state == .connected
            if isOnline != online { isOnline = online } // 같은 값을 다시 쓰면 @Observable이 화면을 또 그린다
            if !online { resetExpression() } // 끊긴 동안 END를 놓칠 수 있다. 다시 붙으면 이어받기나 스냅숏이 맞춰 준다
        case .frame(let env):
            apply(env)
        }
    }

    public func apply(_ env: Envelope) {
        switch env.ch {
        case Channel.status: applyStatus(env)
        case Channel.agui: applyAGUI(env)
        default: break
        }
    }

    /// 에이전트 전체 상태(루트 레코드). 커넥터가 실행 레코드들로 요약해 보낸다(§4.4).
    public func root(of agentId: String) -> StatusRecord? { entries[agentId]?[nil]?.record }

    /// 루트 밖의 레코드(하위 작업·실행 `run/<runId>`), id순.
    public func children(of agentId: String) -> [StatusRecord] {
        (entries[agentId] ?? [:]).compactMap { $0.key == nil ? nil : $0.value.record }
            .sorted { ($0.id ?? "") < ($1.id ?? "") }
    }

    /// 자식 중 blocked인 첫 레코드(id순). 있으면 루트 아바타에 배지를 단다(§4.4).
    public func blockedChild(of agentId: String) -> StatusRecord? {
        children(of: agentId).first { $0.state == "blocked" }
    }

    /// 아바타 표현 상태(§4.6). offline > 루트 레코드 state. 루트가 working일 때만 speaking > thinking > working.
    public func avatar(for agentId: String) -> AvatarState {
        guard isOnline else { return .offline }
        switch root(of: agentId)?.state {
        case "working":
            if !(speaking[agentId] ?? []).isEmpty { return .speaking }
            if !(thinking[agentId] ?? []).isEmpty { return .thinking }
            return .working
        case "blocked": return .blocked
        case "done": return .done
        case "error": return .error
        default: return .idle // idle 또는 아직 레코드 없음
        }
    }

    private func applyStatus(_ env: Envelope) {
        guard let body = try? env.decodeBody(StatusBody.self) else { return }
        switch body.op {
        case "upsert":
            guard let r = body.record, let agent = r.agentId ?? env.agentId else { return }
            insert(r, agent: agent, into: &entries)
        case "clear":
            guard let r = body.record, let agent = r.agentId ?? env.agentId else { return }
            guard let id = r.id else { entries[agent] = nil; return } // 루트의 자식 = 그 에이전트 전부
            entries[agent] = entries[agent]?.filter { key, _ in
                guard let key else { return true }
                return key != id && !key.hasPrefix(id + "/")
            }
        case "snapshot":
            // 재연결 때 전체 교체. 스냅숏 봉투에는 agentId가 없고 레코드마다 agentId가 있다(connector/server Hub.snapshot).
            var fresh: [String: [String?: Entry]] = [:]
            for r in body.records ?? [] {
                if let agent = r.agentId ?? env.agentId { insert(r, agent: agent, into: &fresh) }
            }
            entries = fresh
            resetExpression()
        default:
            break
        }
    }

    private func insert(_ r: StatusRecord, agent: String, into map: inout [String: [String?: Entry]]) {
        guard Self.states.contains(r.state) else { return } // 모르는 state는 보고 전체를 무시(§4.3)
        tick += 1
        map[agent, default: [:]][r.id] = Entry(record: r, tick: tick)
        // 루트(key nil)는 퇴출하지 않는다: 지우면 아바타가 갑자기 idle로 떨어진다. 그래서 자식끼리만 비교한다.
        // (min(...)?.key로 쓰면 String??가 평평해져 루트가 가장 오래됐을 때 아무것도 지우지 않는 버그가 있었다.)
        if let records = map[agent], records.count > Self.recordLimit,
           let oldest = records.filter({ $0.key != nil }).min(by: { $0.value.tick < $1.value.tick }) {
            map[agent]?.removeValue(forKey: oldest.key)
        }
    }

    private func applyAGUI(_ env: Envelope) {
        guard let agent = env.agentId, case .string(let type)? = env.body["type"] else { return }
        let run = env.runId ?? ""
        switch type {
        case "REASONING_START", "REASONING_MESSAGE_START", "REASONING_MESSAGE_CONTENT", "REASONING_MESSAGE_CHUNK":
            mark(\.thinking, agent, run, on: true)
        case "REASONING_END":
            mark(\.thinking, agent, run, on: false)
        case "TEXT_MESSAGE_CONTENT", "TEXT_MESSAGE_CHUNK":
            mark(\.speaking, agent, run, on: true)
        case "TEXT_MESSAGE_END":
            mark(\.speaking, agent, run, on: false)
        case "RUN_FINISHED", "RUN_ERROR":
            mark(\.thinking, agent, run, on: false)
            mark(\.speaking, agent, run, on: false)
        default:
            break
        }
    }

    /// 값이 실제로 바뀔 때만 쓴다. 토큰마다 오는 TEXT_MESSAGE_CONTENT가 매번 화면을 다시 그리게 하지 않으려고.
    /// inout(&thinking)으로 넘기면 바꾸지 않아도 @Observable이 변경으로 알리므로, 키 경로로 읽고 필요할 때만 쓴다.
    private func mark(_ path: ReferenceWritableKeyPath<StatusStore, [String: Set<String>]>, _ agent: String, _ run: String, on: Bool) {
        guard (self[keyPath: path][agent]?.contains(run) ?? false) != on else { return }
        if on { self[keyPath: path][agent, default: []].insert(run) } else { self[keyPath: path][agent]?.remove(run) }
    }

    private func resetExpression() {
        if !thinking.isEmpty { thinking = [:] }
        if !speaking.isEmpty { speaking = [:] }
    }
}
