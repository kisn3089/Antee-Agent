// 손으로 쓴 파일. 대화 목록 상태(PROTOCOL.md §6B, DESIGN.md ADR-031).
// 커넥터가 보낸 `thread.list.result`·`thread.upserted`를 그대로 담는다. 목록의 진실의 원천은 커넥터다:
// 기본 채팅은 `main`으로만 알고(시각·제목·순서로 추측하지 않음), 보관·제목도 받은 값만 보인다. 요청은 ChatStore가 보낸다.
import Foundation
import Observation

@MainActor @Observable
public final class ThreadStore {
    /// threadId → 커넥터가 마지막으로 보낸 Thread. `thread.upserted`는 레코드처럼 전체 교체한다.
    public private(set) var byId: [String: Antee.Thread] = [:]
    /// 보관하지 않은 목록의 다음 쪽 커서. nil = 끝(또는 아직 첫 쪽을 받지 못함).
    public private(set) var nextBefore: String?
    /// 보관함 목록의 다음 쪽 커서. 보관함은 열 때 받는다(`archivedLoaded`).
    public private(set) var archivedNextBefore: String?
    public private(set) var archivedLoaded = false
    /// 목록을 읽거나 제목·보관을 바꾸지 못함(store_failed·거절). 사람이 읽을 이유. 다음 목록 응답이 오면 지운다.
    public private(set) var failure: String?

    public init() {}

    public func thread(_ id: String) -> Antee.Thread? { byId[id] }

    /// 이 에이전트의 기본 채팅. 커넥터가 만들지 못했으면 nil이다(PROTOCOL.md §6B "찾는 법").
    public func main(of agentId: String) -> Antee.Thread? {
        sorted { $0.agentId == agentId && $0.main }.first
    }

    /// 사이드 채팅(기본 채팅이 아니고 보관하지 않은 것), 최근 활동 순.
    public func sideChats(of agentId: String) -> [Antee.Thread] {
        sorted { $0.agentId == agentId && !$0.main && !$0.archived }
    }

    /// 보관한 대화, 최근 활동 순. 기본 채팅은 보관할 수 없지만 커넥터가 그렇게 보내도 그대로 보인다(판단하지 않음).
    public func archived(of agentId: String) -> [Antee.Thread] {
        sorted { $0.agentId == agentId && $0.archived }
    }

    /// 목록 한 쪽. `before`가 없던 요청(재연결 스냅숏 포함)이면 첫 쪽이라 커서를 새로 정한다.
    /// shortcut: 첫 쪽에 없는 옛 줄을 지우지 않는다(다음 쪽에 있을 수 있다). 끊긴 동안 다른 기기가 보관한 대화는
    /// 그 대화의 다음 `thread.upserted`까지 옛 상태로 남는다. 어긋남이 보이면 첫 쪽 범위 안의 빠진 줄을 지우는 규칙을 넣는다.
    func apply(_ page: Antee.ThreadListResult, archived: Bool) {
        for t in page.threads { byId[t.threadId] = t }
        if archived {
            archivedNextBefore = page.nextBefore
            archivedLoaded = true
        } else {
            nextBefore = page.nextBefore
        }
        failure = nil
    }

    func upsert(_ t: Antee.Thread) { byId[t.threadId] = t }

    func fail(_ reason: String) { failure = reason }

    /// 정렬 키 `updatedAt`은 커넥터가 고정 폭 UTC(`…:05.000Z`)로 보내 문자열 비교가 시각 비교와 같다.
    private func sorted(_ include: (Antee.Thread) -> Bool) -> [Antee.Thread] {
        byId.values.filter(include).sorted { ($0.updatedAt, $0.threadId) > ($1.updatedAt, $1.threadId) }
    }
}
