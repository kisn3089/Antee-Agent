// 사이드바 내용(DESIGN.md §8.1, ADR-031). 아이폰 서랍(SidebarDrawer)과 iPad·Mac NavigationSplitView가 같은 화면을 쓴다.
// 위: 검색칸과 "…" 메뉴(보관함 보기), 에이전트 이름(둘 이상이면 고르기)과 기본 채팅, 가운데: 사이드 채팅 목록(머리말 "+"로 새 채팅),
// 메뉴로 연 보관함, 아래: 설정·새 채팅. 줄은 제목만 보이고, 이 기기에서 본 뒤 갱신된 대화는 굵은 제목과 강조색 점(ThreadStore.isUnread).
// 목록은 커넥터가 보낸 그대로(ThreadStore) 그린다. 이름 바꾸기·보관은 줄의 맥락 메뉴·스와이프로 보내고, 결과는 thread.upserted로 보인다.
// 삭제는 없다(ADR-031: 보관은 숨기기만 한다).
import AgentKit
import SwiftUI

/// 대화 화면에서 고른 것. 화면 상태라 커넥터에 보내지 않는다(ADR-031 "지금 보고 있는 대화는 화면 상태").
enum ChatSelection: Hashable {
    /// 이 에이전트의 기본 채팅(커넥터 `main`). 아직 없으면 새 채팅처럼 보인다.
    case main
    /// 새 채팅: 화면만 비우고, 첫 메시지를 보낼 때 커넥터가 대화를 만든다.
    case new
    /// 대화 키(threadId, 또는 새 채팅에서 보낸 첫 메시지의 키. ChatStore.resolve가 대화 id로 푼다).
    case conversation(String)
}

extension Antee.Thread {
    /// 목록·제목 표시. 기본 채팅은 늘 "기본 채팅"(§6B), 제목이 없으면 자리표시(에이전트가 요약한 제목이 나중에 채운다).
    var displayTitle: String {
        if main { return "기본 채팅" }
        let title = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return title.isEmpty ? "새 채팅" : title
    }
}

struct SidebarView: View {
    /// 보고 있는 에이전트. nil = 아직 커넥터에서 목록을 받지 못함.
    let agentId: String?
    /// 지금 보는 대화의 커넥터 threadId. nil = 새 채팅이거나 아직 대화가 생기기 전.
    let selectedThread: String?
    let onSelectAgent: (String) -> Void
    /// 대화를 골랐을 때. 아이폰에서는 사이드바를 닫는다.
    let onOpen: (ChatSelection) -> Void
    let onSettings: () -> Void
    @Environment(ChatStore.self) private var chat
    @State private var showArchived = false
    @State private var renaming: Antee.Thread?
    @State private var newTitle = ""
    /// 받아 둔 대화 제목을 이 화면에서만 거른다(커넥터 검색 아님).
    @State private var query = ""

    var body: some View {
        List {
            if let agentId {
                searchRow
                Section {
                    if let main = chat.threads.main(of: agentId), matches(main) {
                        row(main)
                    }
                } header: {
                    agentHeader(agentId)
                }
                sideChats(agentId)
                if noMatch(chat.threads.main(of: agentId).map { [$0] } ?? [], chat.threads.sideChats(of: agentId)) { noMatchText }
                if showArchived { archive(agentId) }
                if let failure = chat.threads.failure {
                    Label(failure, systemImage: "exclamationmark.triangle")
                        .font(.footnote)
                        .foregroundStyle(.red)
                }
            }
        }
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .safeAreaInset(edge: .bottom) { bottomBar }
        .onChange(of: showArchived) { _, open in
            if open, let agentId { Task { await chat.loadThreads(of: agentId, archived: true, more: false) } }
        }
        .alert("이름 바꾸기", isPresented: .init(get: { renaming != nil }, set: { if !$0 { renaming = nil } }), presenting: renaming) { thread in
            TextField("제목", text: $newTitle)
            Button("저장") { chat.rename(thread.threadId, to: newTitle) }
                .disabled(newTitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            Button("취소", role: .cancel) {}
        }
    }

    private func matches(_ thread: Antee.Thread) -> Bool {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        return q.isEmpty || thread.displayTitle.localizedStandardContains(q)
    }

    /// 검색어가 있는데 받아 둔 대화 중 맞는 것이 하나도 없는가.
    private func noMatch(_ lists: [Antee.Thread]...) -> Bool {
        !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !lists.joined().contains(where: matches) && lists.contains { !$0.isEmpty }
    }

    private var noMatchText: some View {
        Text("일치하는 대화 없음").font(.subheadline).foregroundStyle(.secondary) // 보이는 Text라 VoiceOver가 그대로 읽는다
    }

    /// 둥근 검색칸 + "…" 메뉴.
    private var searchRow: some View {
        HStack(spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary).accessibilityHidden(true)
                TextField("검색", text: $query)
                    .textFieldStyle(.plain)
                    .autocorrectionDisabled()
                if !query.isEmpty {
                    Button { query = "" } label: {
                        Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("검색어 지우기")
                }
            }
            .padding(.horizontal, 12)
            .frame(minHeight: 36)
            .background(.fill.tertiary, in: Capsule())
            Menu {
                Toggle(isOn: $showArchived) { Label("보관함 보기", systemImage: "archivebox") }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.body.weight(.semibold))
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .menuStyle(.button)
            .buttonStyle(.plain) // macOS에서 테두리 있는 팝업 버튼으로 보이지 않게
            .menuIndicator(.hidden)
            .accessibilityLabel("사이드바 옵션")
        }
        .listRowInsets(EdgeInsets(top: 0, leading: 12, bottom: 0, trailing: 4))
        .listRowBackground(Color.clear)
        .listRowSeparator(.hidden)
    }

    /// 사이드 채팅: 머리말의 "+"는 아래 막대의 새 채팅과 같다. 검색 중이면 맞는 제목만.
    private func sideChats(_ agentId: String) -> some View {
        Section {
            ForEach(chat.threads.sideChats(of: agentId).filter(matches), id: \.threadId) { row($0) }
            if chat.threads.hasMore(of: agentId, archived: false) {
                moreButton { await chat.loadThreads(of: agentId, more: true) }
            }
        } header: {
            HStack {
                Text("사이드 채팅").font(.subheadline).foregroundStyle(.secondary).accessibilityAddTraits(.isHeader)
                Spacer()
                Button { onOpen(.new) } label: {
                    Image(systemName: "plus")
                        .font(.body.weight(.medium))
                        .frame(width: 44, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .foregroundStyle(.secondary)
                .accessibilityLabel("새 사이드 채팅")
            }
            .textCase(nil)
        }
    }

    /// 보관한 대화. "…" 메뉴로 열 때 커넥터에서 받는다.
    private func archive(_ agentId: String) -> some View {
        Section {
            let threads = chat.threads.archived(of: agentId)
            if chat.threads.archivedLoaded.contains(agentId), threads.isEmpty {
                Text("보관한 대화가 없습니다.").foregroundStyle(.secondary)
            }
            ForEach(threads.filter(matches), id: \.threadId) { row($0) }
            if noMatch(threads) { noMatchText }
            if chat.threads.hasMore(of: agentId, archived: true) {
                moreButton { await chat.loadThreads(of: agentId, archived: true, more: true) }
            }
        } header: {
            Text("보관함").font(.subheadline).foregroundStyle(.secondary).textCase(nil).accessibilityAddTraits(.isHeader)
        }
    }

    private func moreButton(_ load: @escaping @MainActor () async -> Void) -> some View {
        Button { Task { await load() } } label: {
            Text("더 보기").frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        }
        .buttonStyle(.borderless)
    }

    /// 대화 한 줄: 제목과 오른쪽 표시 하나(상태 레코드의 승인 대기·오류·실행 중이 먼저, 없으면 읽지 않음 점).
    private func row(_ thread: Antee.Thread) -> some View {
        let selected = thread.threadId == selectedThread
        let state = chat.runState(of: thread)
        let unread = chat.threads.isUnread(thread)
        return Button { onOpen(thread.main ? .main : .conversation(thread.threadId)) } label: {
            HStack(spacing: 8) {
                if thread.main {
                    Image(systemName: "bubble.left").foregroundStyle(.secondary).accessibilityHidden(true)
                }
                Text(thread.displayTitle).fontWeight(unread ? .semibold : .regular).lineLimit(1)
                Spacer(minLength: 4)
                indicator(state: state, unread: unread).accessibilityHidden(true)
            }
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .listRowBackground(selected ? RoundedRectangle(cornerRadius: 12).fill(.fill.secondary) : nil)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilityText(thread, state: state, unread: unread))
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
        .contextMenu { actions(thread) }
        .accessibilityActions { actions(thread) } // VoiceOver 동작 회전자로 이름 바꾸기·보관
        .swipeActions(edge: .trailing) { if !thread.main { archiveButton(thread) } }
    }

    /// 승인 대기 systemOrange·오류 systemRed 점, 실행 중은 작은 진행 표시(§8.1). 읽지 않음 점(강조색)과 겹치지 않게 실행 중은 점으로 그리지 않는다.
    @ViewBuilder private func indicator(state: String?, unread: Bool) -> some View {
        switch state {
        case "blocked": dot(.orange)
        case "error": dot(.red)
        case "working": ProgressView().controlSize(.mini)
        default: if unread { dot(.tint) }
        }
    }

    private func dot(_ style: some ShapeStyle) -> some View {
        Circle().fill(style).frame(width: 8, height: 8)
    }
    /// 이름 바꾸기·보관. 기본 채팅은 늘 "기본 채팅"으로 보이고 보관할 수 없어(§6B) 메뉴가 없다.
    @ViewBuilder private func actions(_ thread: Antee.Thread) -> some View {
        if !thread.main {
            Button {
                newTitle = thread.displayTitle == "새 채팅" ? "" : thread.title
                renaming = thread
            } label: {
                Label("이름 바꾸기", systemImage: "pencil")
            }
            archiveButton(thread)
        }
    }

    private func archiveButton(_ thread: Antee.Thread) -> some View {
        Button { chat.setArchived(thread.threadId, !thread.archived) } label: {
            thread.archived ? Label("보관 해제", systemImage: "tray.and.arrow.up") : Label("보관", systemImage: "archivebox")
        }
        .tint(.orange)
    }

    private func accessibilityText(_ thread: Antee.Thread, state: String?, unread: Bool) -> String {
        var parts = [thread.displayTitle]
        switch state {
        case "working": parts.append("실행 중")
        case "blocked": parts.append("승인 대기")
        case "error": parts.append("오류")
        default: break
        }
        if unread { parts.append("읽지 않음") }
        if thread.archived { parts.append("보관됨") }
        return parts.joined(separator: ", ")
    }

    private func agentHeader(_ agentId: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            if chat.agents.count > 1 {
                Menu {
                    Picker("에이전트", selection: .init(get: { agentId }, set: { onSelectAgent($0) })) {
                        ForEach(chat.agents, id: \.id) { agent in
                            // 고르지 않은 에이전트의 상태(승인 대기 등)도 여기서 보인다.
                            Text("\(chat.soul.displayName(of: agent.id)) · \(AgentStatusView.text(for: agent.id, in: chat.status))").tag(agent.id)
                        }
                    }
                    .pickerStyle(.inline)
                } label: {
                    HStack(spacing: 6) {
                        name(agentId)
                        Image(systemName: "chevron.down").font(.footnote.weight(.semibold)).accessibilityHidden(true)
                    }
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("에이전트: \(chat.soul.displayName(of: agentId))")
                .accessibilityHint("다른 에이전트를 고릅니다.")
            } else {
                name(agentId).accessibilityAddTraits(.isHeader)
            }
            AgentStatusView(agentId: agentId)
        }
        .textCase(nil) // 목록 머리글의 대문자 변환 끄기(에이전트 이름은 그대로)
        .padding(.bottom, 12)
    }

    private func name(_ agentId: String) -> some View {
        Text(chat.soul.displayName(of: agentId)).font(.title2.bold()).foregroundStyle(.primary) // 성격 정하기에서 정한 이름(없으면 id)
    }

    /// 설정·새 채팅. 대화 화면 입력창(높이 44, 아래 여백 8)과 같은 줄에 오도록 높이·여백을 맞춘다(ChatView.inputBar).
    private var bottomBar: some View {
        HStack {
            circleButton("gearshape", label: "설정", action: onSettings)
            Spacer()
            if agentId != nil {
                circleButton("square.and.pencil", label: "새 채팅") { onOpen(.new) }
                    .keyboardShortcut("n", modifiers: .command) // Mac·iPad 외장 키보드 ⌘N
            }
        }
        .padding(.horizontal)
        .padding(.vertical, 8)
    }

    /// 아이콘만 있는 둥근 버튼(44pt, MenuButton과 같은 모양).
    private func circleButton(_ symbol: String, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 17, weight: .medium)) // 고정 44pt 원 안의 아이콘이라 글자 크기를 따라 키우지 않는다
                .frame(width: 44, height: 44)
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .floatingSurface(in: Circle())
        .accessibilityLabel(label)
        .accessibilityShowsLargeContentViewer { Label(label, systemImage: symbol) }
        .help(label)
    }
}
