// 사이드바 내용(DESIGN.md §8.1, ADR-031). 아이폰 서랍(SidebarDrawer)과 iPad·Mac NavigationSplitView가 같은 화면을 쓴다.
// 위: 에이전트 이름(둘 이상이면 고르기)과 기본 채팅, 가운데: 사이드 채팅 목록과 접힌 보관함, 아래: 설정·새 채팅.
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

    var body: some View {
        List {
            if let agentId {
                Section {
                    if let main = chat.threads.main(of: agentId) {
                        row(main)
                    }
                } header: {
                    agentHeader(agentId)
                }
                sideChats(agentId)
                archive(agentId)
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
        .alert("이름 바꾸기", isPresented: .init(get: { renaming != nil }, set: { if !$0 { renaming = nil } }), presenting: renaming) { thread in
            TextField("제목", text: $newTitle)
            Button("저장") { chat.rename(thread.threadId, to: newTitle) }
                .disabled(newTitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            Button("취소", role: .cancel) {}
        }
    }

    @ViewBuilder private func sideChats(_ agentId: String) -> some View {
        let threads = chat.threads.sideChats(of: agentId)
        let more = chat.threads.hasMore(of: agentId, archived: false)
        if !threads.isEmpty || more {
            Section("사이드 채팅") {
                ForEach(threads, id: \.threadId) { row($0) }
                if more {
                    Button { Task { await chat.loadThreads(of: agentId, more: true) } } label: {
                        Text("더 보기").frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    }
                    .buttonStyle(.borderless)
                }
            }
        }
    }

    /// 보관한 대화. 접혀 있다가 열 때 커넥터에서 받는다.
    private func archive(_ agentId: String) -> some View {
        Section {
            DisclosureGroup(isExpanded: $showArchived) {
                let threads = chat.threads.archived(of: agentId)
                if chat.threads.archivedLoaded.contains(agentId), threads.isEmpty {
                    Text("보관한 대화가 없습니다.").foregroundStyle(.secondary)
                }
                ForEach(threads, id: \.threadId) { row($0) }
                if chat.threads.hasMore(of: agentId, archived: true) {
                    Button { Task { await chat.loadThreads(of: agentId, archived: true, more: true) } } label: {
                        Text("더 보기").frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    }
                    .buttonStyle(.borderless)
                }
            } label: {
                Label("보관함", systemImage: "archivebox").frame(minHeight: 44)
            }
            .onChange(of: showArchived) { _, open in
                if open { Task { await chat.loadThreads(of: agentId, archived: true, more: false) } }
            }
        }
    }

    /// 대화 한 줄: 제목, 마지막 메시지 미리보기, 갱신 시각, 상태 점(상태 레코드에서만).
    private func row(_ thread: Antee.Thread) -> some View {
        let selected = thread.threadId == selectedThread
        let state = chat.runState(of: thread)
        let updated = try? Date(thread.updatedAt, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true))
        return Button { onOpen(thread.main ? .main : .conversation(thread.threadId)) } label: {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(systemName: thread.main ? "bubble.left" : "text.bubble").foregroundStyle(.secondary).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(thread.displayTitle).lineLimit(1)
                        Spacer(minLength: 4)
                        if let dot = Self.dotColor(state) {
                            Circle().fill(dot).frame(width: 8, height: 8).accessibilityHidden(true)
                        }
                        if let updated, !thread.main {
                            Text(updated, format: .relative(presentation: .named, unitsStyle: .narrow))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    if let preview = thread.preview, !preview.isEmpty, !thread.main {
                        Text(preview).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
            }
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .listRowBackground(selected ? RoundedRectangle(cornerRadius: 12).fill(.fill.secondary) : nil)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilityText(thread, state: state))
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
        .contextMenu { actions(thread) }
        .accessibilityActions { actions(thread) } // VoiceOver 동작 회전자로 이름 바꾸기·보관
        .swipeActions(edge: .trailing) { if !thread.main { archiveButton(thread) } }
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

    private func accessibilityText(_ thread: Antee.Thread, state: String?) -> String {
        var parts = [thread.displayTitle]
        switch state {
        case "working": parts.append("실행 중")
        case "blocked": parts.append("승인 대기")
        case "error": parts.append("오류")
        default: break
        }
        if let preview = thread.preview, !preview.isEmpty, !thread.main { parts.append(preview) }
        if thread.archived { parts.append("보관됨") }
        return parts.joined(separator: ", ")
    }

    /// 실행 중 systemBlue, 승인 대기 systemOrange, 오류 systemRed(§8.1). 그 밖에는 점이 없다.
    private static func dotColor(_ state: String?) -> Color? {
        switch state {
        case "working": .blue
        case "blocked": .orange
        case "error": .red
        default: nil
        }
    }

    private func agentHeader(_ agentId: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            if chat.agents.count > 1 {
                Menu {
                    Picker("에이전트", selection: .init(get: { agentId }, set: { onSelectAgent($0) })) {
                        ForEach(chat.agents, id: \.id) { agent in
                            // 고르지 않은 에이전트의 상태(승인 대기 등)도 여기서 보인다.
                            Text("\(agent.id) · \(AgentStatusView.text(for: agent.id, in: chat.status))").tag(agent.id)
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
                .accessibilityLabel("에이전트: \(agentId)")
                .accessibilityHint("다른 에이전트를 고릅니다.")
            } else {
                name(agentId).accessibilityAddTraits(.isHeader)
            }
            AgentStatusView(agentId: agentId)
        }
        .textCase(nil) // 목록 머리글의 대문자 변환 끄기(에이전트 id는 그대로)
        .padding(.bottom, 12)
    }

    private func name(_ agentId: String) -> some View {
        Text(agentId).font(.title2.bold()).foregroundStyle(.primary)
    }

    private var bottomBar: some View {
        HStack {
            Button(action: onSettings) {
                Label("설정", systemImage: "gearshape")
                    .padding(.horizontal, 16)
                    .frame(minHeight: 44)
                    .contentShape(Capsule())
            }
            .buttonStyle(.plain)
            .floatingSurface(in: Capsule())
            Spacer()
            if agentId != nil {
                Button { onOpen(.new) } label: {
                    Label("새 채팅", systemImage: "square.and.pencil")
                        .padding(.horizontal, 16)
                        .frame(minHeight: 44)
                        .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .floatingSurface(in: Capsule())
                .keyboardShortcut("n", modifiers: .command) // Mac·iPad 외장 키보드 ⌘N
            }
        }
        .padding()
    }
}
