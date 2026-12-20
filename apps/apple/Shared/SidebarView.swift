// 사이드바 내용(DESIGN.md §8.1). 아이폰 서랍(SidebarDrawer)과 iPad·Mac NavigationSplitView가 같은 화면을 쓴다.
// 위: 에이전트 이름(둘 이상이면 고르기), 가운데: 대화, 아래: 설정.
// 대화 목록(ADR-031, thread.*)이 들어오면: "기본 채팅" Section 아래에 "사이드 채팅" Section(이름 바꾸기·보관은 줄의 스와이프·맥락 메뉴),
// 아래 막대 오른쪽에 새 채팅 버튼을 더하고, 고른 대화를 agentId 옆에 threadId로 받는다. 그 전에는 동작하지 않는 자리를 보이지 않는다.
import AgentKit
import SwiftUI

struct SidebarView: View {
    /// 보고 있는 에이전트. nil = 아직 커넥터에서 목록을 받지 못함.
    let agentId: String?
    let onSelectAgent: (String) -> Void
    /// "기본 채팅"을 눌렀을 때. 아이폰에서는 사이드바를 닫는다.
    let onOpenChat: () -> Void
    let onSettings: () -> Void
    @Environment(ChatStore.self) private var chat

    var body: some View {
        List {
            if let agentId {
                Section {
                    Button(action: onOpenChat) {
                        Label("기본 채팅", systemImage: "bubble.left")
                            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .listRowBackground(RoundedRectangle(cornerRadius: 12).fill(.fill.secondary))
                    .accessibilityAddTraits(.isSelected) // 대화가 하나뿐이라 늘 고른 상태다
                } header: {
                    agentHeader(agentId)
                }
            }
        }
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .safeAreaInset(edge: .bottom) { bottomBar }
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
        }
        .padding()
    }
}
