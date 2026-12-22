// 페어링 뒤 화면의 틀(DESIGN.md §8.1): 사이드바 + 대화. 아이폰은 서랍(SidebarDrawer), iPad·Mac은 NavigationSplitView.
// 저장된 host만 믿지 않고 hello → welcome으로 실제 연결을 확인한다. 결과와 복구 동작은 대화 화면 알림과 설정 시트에 보인다.
import AgentKit
import SwiftUI

struct ConnectedView: View {
    let host: String
    /// 내장 노드 세션(Tailnet.session). 노드를 다시 만들 때마다 바뀌고, 바뀔 때마다 다시 확인한다. nil이면 다시 연결 중.
    let session: URLSession?
    let nodeID: String?
    @Environment(PairedConnector.self) private var connector
    /// 대화 기록·스트림은 앱 수명의 AnteeClient가 갖는다(창을 닫거나 탭을 바꿔도 이어진다).
    @Environment(AnteeClient.self) private var client
    @State private var check = ConnectionCheck.checking
    /// "다시 시도"가 올린다. 세션과 함께 .task(id:)의 키라, 바뀌면 이전 확인을 취소하고 새로 한 번만 보낸다.
    @State private var attempt = 0
    /// 문제를 보이다가 다시 확인하는 중. 정상일 때의 확인(스트림이 붙을 때마다)은 대화 화면에 알리지 않는다.
    @State private var recheckingProblem = false
    @State private var selectedAgent: String?
    /// 에이전트별로 고른 대화. 없으면 기본 채팅. 화면 상태라 다른 기기의 새 대화·실행이 바꾸지 않는다(ADR-031).
    @State private var selections: [String: ChatSelection] = [:]
    /// 대화별로 쓰던 글. 대화를 바꾸거나 화면 폭이 바뀌어 ChatView가 다시 만들어져도 남게 여기에 둔다.
    @State private var drafts: [String: String] = [:]
    @State private var showingSettings = false
    @State private var columnVisibility = NavigationSplitViewVisibility.automatic
    @State private var splitWidth: CGFloat = 0
    @State private var detailWidth: CGFloat = 0
    #if os(iOS)
    @State private var sidebarOpen = false
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    #endif

    /// .task(id:)의 키. URLSession은 NSObject라 ==가 같은 객체인지 비교한다(세션 정체성).
    private struct CheckKey: Equatable {
        let session: URLSession?
        let attempt: Int
    }

    /// 고른 에이전트가 목록에서 사라졌거나 아직 고르지 않았으면 첫 에이전트.
    private var agentId: String? {
        let agents = client.chat.agents
        return (agents.first { $0.id == selectedAgent } ?? agents.first)?.id
    }

    private func selection(of agentId: String) -> ChatSelection { selections[agentId] ?? .main }

    /// 고른 것의 대화 키(ChatStore에 넘김). nil = 새 채팅, 또는 목록을 받았는데 기본 채팅이 없음(그때는 새 사이드 채팅이 생긴다).
    /// 목록을 받기 전의 기본 채팅도 nil이지만 `sendBlock`이 보내기를 막는다.
    private func conversation(of agentId: String) -> String? {
        switch selection(of: agentId) {
        case .main: if case .thread(let id) = client.chat.threads.mainChat(of: agentId) { id } else { nil }
        case .new: nil
        case .conversation(let key): key
        }
    }

    /// 보내기를 막는 이유. 어느 대화인지 모르는 지시는 오프라인 큐에도 넣지 않는다.
    private func sendBlock(of agentId: String) -> String? {
        if selection(of: agentId) == .main, client.chat.threads.mainChat(of: agentId) == .loading { return "대화 목록을 불러오는 중..." }
        if client.chat.needsReopen(conversation(of: agentId)) {
            return "연결이 끊긴 사이 이 대화가 만들어져 이어 쓸 수 없습니다. 사이드바 목록에서 이 대화를 여세요."
        }
        return nil
    }

    /// 대화 제목(내비게이션 제목·대화 머리). 목록에 아직 없으면 자리표시.
    private func title(of agentId: String) -> String {
        guard let thread = client.chat.threadId(for: conversation(of: agentId)).flatMap(client.chat.threads.thread) else {
            return selection(of: agentId) == .main && client.chat.threads.mainChat(of: agentId) == .loading ? "기본 채팅" : "새 채팅"
        }
        return thread.displayTitle
    }

    var body: some View {
        frame
            .sheet(isPresented: $showingSettings) {
                SettingsView(host: host, nodeID: nodeID, check: check, onRetry: retry)
            }
            // .task(id:): 화면이 뜰 때와 id(세션·시도 횟수)가 바뀔 때마다 실행하고, 바뀌거나 화면이 사라지면 이전 작업을 취소한다
            // (useEffect + 의존성 배열과 비슷). 포그라운드 복귀·노드 재생성은 세션을 새로 만들므로 여기서 함께 다시 확인된다.
            .task(id: CheckKey(session: session, attempt: attempt)) { await verify() }
            // 커넥터 스트림. 세션이 바뀌면 이전 스트림을 끊고 새 세션으로 이어 받는다(AnteeClient.openStream).
            .onChange(of: session, initial: true) { client.openStream(host: host, session: session) }
            // 스트림이 붙거나(잠자기 후 깨어남, 맥이 다시 켜짐 등) 쓰는 중에 기기가 해제되면(403) hello도 다시 확인한다.
            .onChange(of: client.chat.connection) { _, new in if new.needsCheck { retry() } }
            // 보고 있는 대화는 갱신돼도 읽은 것으로 둔다(사이드바 읽음 표시, ThreadStore.isUnread).
            .onChange(of: agentId.flatMap { client.chat.threadId(for: conversation(of: $0)) }, initial: true) { _, id in client.chat.threads.viewing = id }
            .environment(client.chat) // 사이드바·대화 화면까지 전달된다
            // 성격 정하기 화면이 닫힌 뒤 온 알림(저장은 됐으나 반영 실패, 다른 기기·만료로 끝남 등). 화면이 열려 있으면 그 안에 보인다.
            .alert("에이전트 성격 정하기", isPresented: .init(get: { soulNoticeOutside != nil }, set: { if !$0 { client.chat.soul.dismissNotice() } })) {
                Button("확인", role: .cancel) { client.chat.soul.dismissNotice() }
            } message: {
                Text(soulNoticeOutside?.message ?? "")
            }
    }

    private var soulNoticeOutside: SoulNotice? {
        guard let notice = client.chat.soul.notice, !client.chat.soul.showsOnboarding(notice.agentId) else { return nil }
        return notice
    }

    @ViewBuilder private var frame: some View {
        #if os(iOS)
        if horizontalSizeClass == .compact {
            SidebarDrawer(isOpen: $sidebarOpen) {
                sidebar { sidebarOpen = false }
            } content: {
                detail { sidebarOpen = true }
            }
        } else {
            split
        }
        #else
        split
        #endif
    }

    private var split: some View {
        NavigationSplitView(columnVisibility: $columnVisibility) {
            // 사이드바가 대화를 덮은 배치(iPad 세로)면 대화가 전체 폭을 그대로 쓴다. 그때만 숨기고, 나란한 배치에서는 그대로 둔다.
            sidebar { if detailWidth >= splitWidth - 1 { columnVisibility = .detailOnly } }
                .navigationSplitViewColumnWidth(min: 200, ideal: 260, max: 340)
        } detail: {
            detail(onMenu: nil) // 여닫는 버튼은 시스템 도구 막대에 있다
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { detailWidth = $0 }
                .navigationTitle(agentId.map { client.chat.soul.showsOnboarding($0) ? "" : title(of: $0) } ?? "")
                #if os(iOS)
                .navigationBarTitleDisplayMode(.inline)
                #endif
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { splitWidth = $0 }
    }

    private func sidebar(onOpenChat: @escaping () -> Void) -> some View {
        SidebarView(agentId: agentId, selectedThread: agentId.flatMap { client.chat.threadId(for: conversation(of: $0)) },
                     onSelectAgent: { selectedAgent = $0 },
                     onOpen: { picked in
                         if let agentId { selections[agentId] = picked }
                         onOpenChat()
                     },
                     onSettings: { showingSettings = true })
    }

    @ViewBuilder private func detail(onMenu: (() -> Void)?) -> some View {
        if let agentId, client.chat.soul.showsOnboarding(agentId) {
            // 대화 전에 성격 정하기(ADR-032). 띄울지는 커넥터가 정한다(welcome soul: needed, 또는 진행 중인 soul.session).
            SoulOnboardingView(agentId: agentId, onMenu: onMenu)
        } else if let agentId {
            // 고른 것(임시 키 포함)이 화면의 정체성이다: 새 채팅의 첫 메시지가 대화로 옮겨 가도 화면을 다시 만들지 않는다.
            let screen = "\(agentId)/\(selection(of: agentId))"
            ChatView(agentId: agentId, conversation: conversation(of: agentId), title: title(of: agentId), sendBlock: sendBlock(of: agentId),
                     draft: .init(get: { drafts[screen] ?? "" }, set: { drafts[screen] = $0 }), onMenu: onMenu,
                     // 새 채팅(또는 기본 채팅이 아직 없음)에서 보냈으면 그 메시지의 대화를 고른다. 커넥터가 만들면 그 대화로 풀린다.
                     onSent: { key in if conversation(of: agentId) == nil { selections[agentId] = .conversation(key) } }) { notice }
                .id(screen) // 대화를 바꾸면 스크롤 위치 등 화면 상태를 새로 시작한다
        } else {
            noAgent
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .floatingBar(edge: .top) {
                    if let onMenu {
                        MenuButton(action: onMenu)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal)
                    }
                }
        }
    }

    /// 에이전트 목록을 아직 받지 못했을 때 대화 자리에 보인다.
    @ViewBuilder private var noAgent: some View {
        if session == nil {
            ReconnectingView()
        } else if let problem = check.problem {
            ContentUnavailableView {
                Label(problem.title, systemImage: "exclamationmark.triangle")
            } description: {
                Text(problem.detail)
            } actions: {
                problemActions
            }
        } else if check == .checking {
            ProgressView("연결 확인 중...")
        } else if client.chat.connection == .connected {
            ContentUnavailableView("등록된 에이전트가 없습니다.", systemImage: "person.slash")
        } else {
            ProgressView("커넥터 스트림에 연결 중...")
        }
    }

    /// 대화 중 연결 문제. 입력창 바로 위에 보인다.
    @ViewBuilder private var notice: some View {
        if session == nil {
            ReconnectingView()
        } else if let problem = check.problem {
            VStack(alignment: .leading, spacing: 0) {
                Label(problem.title, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                HStack(spacing: 16) { problemActions }
            }
            .font(.footnote)
        } else if check == .checking, recheckingProblem {
            HStack {
                ProgressView().controlSize(.small)
                Text("연결 확인 중...")
            }
            .font(.footnote)
            .frame(minHeight: 44)
            .accessibilityElement(children: .combine)
        }
    }

    @ViewBuilder private var problemActions: some View {
        if check != .unregistered { // 403은 다시 시도해도 같다. 설정에서 계정을 바꾸거나 다시 페어링한다
            Button(action: retry) { Text("다시 시도").frame(minHeight: 44) }
        }
        Button { showingSettings = true } label: { Text("설정 열기").frame(minHeight: 44) }
    }

    private func retry() { attempt += 1 }

    /// 인증된 요청 하나(hello)로 실제 연결을 확인한다(판정은 AgentKit `PairedConnector.check`). 커넥터는 hello를 저장하지 않고 매번 답한다(PROTOCOL.md §2).
    private func verify() async {
        // 다시 연결 중이면 이전 결과를 그대로 둔다(화면은 "재연결 중..."을 대신 보인다).
        guard let session else { return }
        // 확인 중에 다시 불리면(세션 교체·재시도) 앞서 정한 값을 그대로 둔다.
        if check != .checking { recheckingProblem = check.problem != nil }
        check = .checking
        // nil: 세션이 바뀌어 취소된 옛 확인. 새 결과를 덮지 않게 버린다.
        guard let result = await connector.check(appVersion: Self.appVersion, deviceID: nodeID, session: session) else { return }
        check = result
        // 화면 Text만 바뀌면 VoiceOver가 알리지 않아 직접 읽어 준다.
        if let problem = result.problem { AccessibilityNotification.Announcement(problem.title).post() }
    }

    private static var appVersion: String { Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0" }
}

/// 내장 노드를 다시 만드는 중·실패 표시(session이 nil일 때). 페어링·대화·설정 화면이 함께 쓴다.
struct ReconnectingView: View {
    @Environment(Tailnet.self) private var tailnet

    var body: some View {
        HStack {
            if tailnet.failed {
                Text("tailnet에 다시 연결하지 못했습니다.")
                Button { Task { await tailnet.restart() } } label: { Text("다시 시도").frame(minHeight: 44) }
            } else {
                ProgressView().controlSize(.small)
                Text("재연결 중...")
            }
        }
        .accessibilityElement(children: .combine)
    }
}

#Preview("라이트") {
    ConnectedView(host: "mac-mini.tail1234.ts.net", session: nil, nodeID: "nABC123CNTRL")
        .environment(PairedConnector(defaults: UserDefaults(suiteName: "preview")!))
        .environment(AnteeClient())
        .environment(Tailnet())
}
#Preview("다크") {
    ConnectedView(host: "mac-mini.tail1234.ts.net", session: nil, nodeID: "nABC123CNTRL")
        .environment(PairedConnector(defaults: UserDefaults(suiteName: "preview")!))
        .environment(AnteeClient())
        .environment(Tailnet())
        .preferredColorScheme(.dark)
}
