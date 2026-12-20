// 에이전트 목록(welcome의 에이전트 목록, PROTOCOL.md §6). 누르면 그 에이전트와의 대화 화면으로 간다.
// List 안의 Section이라 연결 화면 등 기존 목록에 그대로 끼워 넣는다. NavigationStack 안에서 쓴다.
import AgentKit
import SwiftUI

struct AgentListSection: View {
    @Environment(ChatStore.self) private var chat

    var body: some View {
        Section("에이전트") {
            if chat.agents.isEmpty {
                Text(chat.connection == .connected ? "등록된 에이전트가 없습니다." : "커넥터 스트림에 연결 중...")
                    .foregroundStyle(.secondary)
            }
            ForEach(chat.agents, id: \.id) { agent in
                NavigationLink {
                    ChatView(agentId: agent.id)
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(agent.id)
                        AgentStatusView(agentId: agent.id)
                    }
                }
            }
        }
    }
}
