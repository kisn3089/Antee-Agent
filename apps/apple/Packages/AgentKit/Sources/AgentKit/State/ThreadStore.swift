// 손으로 쓴 파일. 대화 목록 상태(PROTOCOL.md §6B, DESIGN.md ADR-031).
// 커넥터가 보낸 `thread.list.result`·`thread.upserted`를 그대로 담는다. 목록의 진실의 원천은 커넥터다:
// 기본 채팅은 `main`으로만 알고(시각·제목·순서로 추측하지 않음), 보관·제목도 받은 값만 보인다. 요청은 ChatStore가 보낸다.
// 예외는 읽음 표시 하나: 이 기기의 화면 상태라 커넥터에 보내지 않고 이 기기에만 둔다(`isUnread`).
import Foundation
import Observation

@MainActor @Observable
public final class ThreadStore {
    /// 기본 채팅 찾기 결과. 목록을 받기 전에는 기본 채팅이 있는지 모른다.
    public enum MainChat: Equatable, Sendable {
        /// 아직 첫 목록을 받지 못함: 어느 대화인지 모르므로 보내지 않는다.
        case loading
        /// 목록을 받았는데 기본 채팅이 없음(커넥터가 만들지 못함, §6B). 새 채팅처럼 보낸다.
        case missing
        case thread(String)
    }

    /// threadId → 커넥터가 마지막으로 보낸 Thread. `thread.upserted`는 레코드처럼 전체 교체한다.
    public private(set) var byId: [String: Antee.Thread] = [:]
    /// 보관하지 않은 첫 목록(재연결 스냅숏 또는 요청)을 한 번이라도 받았는가.
    public private(set) var listLoaded = false
    /// 보관함 첫 쪽을 받은 에이전트.
    public private(set) var archivedLoaded: Set<String> = []
    /// 목록을 읽거나 제목·보관을 바꾸지 못함(store_failed·거절). 사람이 읽을 이유. 다음 목록 응답이 오면 지운다.
    public private(set) var failure: String?

    /// 에이전트별 다음 쪽 커서(`thread.list {agentId}`). 스냅숏은 모든 에이전트가 섞인 첫 쪽이라 커서를 에이전트에 붙일 수 없어,
    /// 스냅숏에 다음 쪽이 있었으면(`snapshotHasMore`) 그 에이전트의 첫 쪽부터 다시 받아 에이전트 커서를 얻는다.
    private var cursors: [String: String] = [:]
    private var archivedCursors: [String: String] = [:]
    private var agentPaged: Set<String> = []
    private var snapshotHasMore = false
    /// upsert 순번. 요청을 보낸 뒤 `thread.upserted`로 바뀐 줄을 그 요청의 (더 오래된) 응답이 덮지 않게 한다.
    @ObservationIgnored private var clock = 0
    @ObservationIgnored private var changedAt: [String: Int] = [:]

    /// threadId → 이 기기에서 마지막으로 본 `updatedAt`. 화면 상태라 커넥터에 보내지 않는다(ADR-031).
    private var seen: [String: String]
    @ObservationIgnored private let defaults: UserDefaults?
    static let seenKey = "antee.threads.seen"

    /// 지금 이 기기 화면에 열린 대화. 열려 있는 동안 바뀌어도 읽은 것으로 본다.
    public var viewing: String? {
        didSet { if let viewing { markSeen(viewing) } }
    }

    /// defaults: 읽음 표시를 앱을 다시 켜도 남기는 곳. nil이면 메모리에만(테스트).
    public init(defaults: UserDefaults? = nil) {
        self.defaults = defaults
        seen = defaults?.dictionary(forKey: Self.seenKey) as? [String: String] ?? [:]
    }

    /// 이 기기에서 마지막으로 본 뒤 갱신됐는가(읽지 않은 새 응답). 처음 받은 대화는 그때를 본 것으로 친다:
    /// 앱을 처음 켜거나 다른 기기에서 시작한 대화가 전부 굵게 보이지 않게.
    public func isUnread(_ t: Antee.Thread) -> Bool {
        guard t.threadId != viewing, let last = seen[t.threadId] else { return false }
        return t.updatedAt > last // 고정 폭 UTC 문자열이라 문자열 비교가 시각 비교와 같다(sorted 주석)
    }

    /// 받은 줄의 읽음 기준을 정한다. 처음 보는 대화이거나 지금 열린 대화면 그 시각까지 읽은 것으로. 바뀌었으면 true(저장은 부른 쪽이 한 번).
    private func noteSeen(_ t: Antee.Thread) -> Bool {
        guard seen[t.threadId] == nil || t.threadId == viewing, seen[t.threadId] != t.updatedAt else { return false }
        seen[t.threadId] = t.updatedAt
        return true
    }

    private func markSeen(_ id: String) {
        guard let t = byId[id], seen[id] != t.updatedAt else { return }
        seen[id] = t.updatedAt
        save()
    }

    /// 페어링 해제·로그아웃: 이 기기에 남긴 읽음 기록을 지운다(다른 커넥터·계정의 대화 id가 남지 않게).
    public func forgetSeen() {
        seen = [:]
        defaults?.removeObject(forKey: Self.seenKey)
    }

    // shortcut: 지운 대화의 id는 다음번 다음 쪽 없는 스냅숏(apply)에서야 정리된다. 대화가 많아 스냅숏이 늘 잘리면 남는다.
    private func save() { defaults?.set(seen, forKey: Self.seenKey) }

    public func thread(_ id: String) -> Antee.Thread? { byId[id] }

    /// 이 에이전트의 기본 채팅. 커넥터가 만들지 못했으면 nil이다(PROTOCOL.md §6B "찾는 법").
    public func main(of agentId: String) -> Antee.Thread? {
        sorted { $0.agentId == agentId && $0.main }.first
    }

    public func mainChat(of agentId: String) -> MainChat {
        if let main = main(of: agentId) { return .thread(main.threadId) }
        return listLoaded ? .missing : .loading
    }

    /// 사이드 채팅(기본 채팅이 아니고 보관하지 않은 것), 최근 활동 순.
    public func sideChats(of agentId: String) -> [Antee.Thread] {
        sorted { $0.agentId == agentId && !$0.main && !$0.archived }
    }

    /// 보관한 대화, 최근 활동 순. 기본 채팅은 보관할 수 없지만 커넥터가 그렇게 보내도 그대로 보인다(판단하지 않음).
    public func archived(of agentId: String) -> [Antee.Thread] {
        sorted { $0.agentId == agentId && $0.archived }
    }

    /// 다음 쪽이 있는가("더 보기").
    public func hasMore(of agentId: String, archived: Bool) -> Bool {
        if archived { return archivedCursors[agentId] != nil }
        return cursors[agentId] != nil || (snapshotHasMore && !agentPaged.contains(agentId))
    }

    /// 다음 쪽 요청의 커서. nil이면 그 에이전트의 첫 쪽부터(스냅숏 뒤 처음 넘길 때).
    func cursor(of agentId: String, archived: Bool) -> String? {
        archived ? archivedCursors[agentId] : cursors[agentId]
    }

    /// 요청을 보내기 직전의 순번. 응답을 `apply(_:…since:)`에 함께 넘긴다.
    func mark() -> Int { clock }

    /// 목록 한 쪽. agentId nil = 재연결 스냅숏(모든 에이전트의 첫 쪽). `firstPage`: before 없이 받은 쪽.
    /// 첫 쪽이면 그 쪽이 덮는 범위(가장 오래된 갱신 시각 이후, 다음 쪽이 없으면 전부)에서 쪽에 없는 줄을 지운다:
    /// 끊긴 동안 다른 기기가 보관한 대화가 옛 상태로 남지 않게. 기본 채팅은 늘 첫 쪽 맨 앞이라 범위 계산에서 빼고 지우지 않는다.
    func apply(_ page: Antee.ThreadListResult, agentId: String?, archived: Bool, firstPage: Bool, since: Int? = nil) {
        let fresh = page.threads.filter { t in since.map { (changedAt[t.threadId] ?? -1) <= $0 } ?? true }
        if firstPage {
            let ids = Set(page.threads.map(\.threadId))
            let oldest = page.threads.filter { !$0.main }.map(\.updatedAt).min()
            for t in byId.values where !ids.contains(t.threadId) && !t.main && t.archived == archived
                && (agentId == nil || t.agentId == agentId) && since.map({ (changedAt[t.threadId] ?? -1) <= $0 }) ?? true {
                if page.nextBefore == nil || oldest.map({ t.updatedAt >= $0 }) == true { byId[t.threadId] = nil }
            }
        }
        var seenChanged = false
        for t in fresh {
            byId[t.threadId] = t
            if noteSeen(t) { seenChanged = true }
        }
        // 다음 쪽 없는 스냅숏은 모든 대화를 덮으므로, 이제 없는 대화의 읽음 기록을 지운다(무한히 쌓이지 않게).
        if agentId == nil, !archived, firstPage, page.nextBefore == nil {
            let stale = seen.keys.filter { byId[$0] == nil }
            for id in stale { seen[id] = nil }
            if !stale.isEmpty { seenChanged = true }
        }
        if seenChanged { save() }
        switch (agentId, archived) {
        case (nil, _):
            snapshotHasMore = page.nextBefore != nil
            cursors = [:]
            agentPaged = []
            listLoaded = true
        case (let agent?, true):
            archivedCursors[agent] = page.nextBefore
            archivedLoaded.insert(agent)
        case (let agent?, false):
            cursors[agent] = page.nextBefore
            agentPaged.insert(agent)
            listLoaded = true
        }
        failure = nil
    }

    func upsert(_ t: Antee.Thread) {
        clock += 1
        changedAt[t.threadId] = clock
        byId[t.threadId] = t
        if noteSeen(t) { save() }
    }

    func fail(_ reason: String) { failure = reason }

    /// 정렬 키 `updatedAt`은 커넥터가 고정 폭 UTC(`…:05.000Z`)로 보내 문자열 비교가 시각 비교와 같다.
    private func sorted(_ include: (Antee.Thread) -> Bool) -> [Antee.Thread] {
        byId.values.filter(include).sorted { ($0.updatedAt, $0.threadId) > ($1.updatedAt, $1.threadId) }
    }
}
