// 에이전트 상태 표시(점 + 문구). 상태 레코드(StatusStore 루트 레코드)로만 판단한다: AG-UI 이벤트를 해석하지 않는다(AGENTS.md).
// 상태 색은 DESIGN.md §8.9: working 파랑, blocked 주황, done 초록, error 빨강, idle·offline 회색.
import AgentKit
import SwiftUI

struct AgentStatusView: View {
    let agentId: String
    /// false면 점만 그린다(목록 행 등 좁은 자리).
    var showsText = true
    @Environment(ChatStore.self) private var chat

    var body: some View {
        let state = chat.status.avatar(for: agentId)
        HStack(spacing: 6) {
            Circle().fill(Self.color(state)).frame(width: 8, height: 8)
            if showsText {
                Text(text(state)).lineLimit(1)
            }
        }
        .font(.footnote)
        .foregroundStyle(.secondary)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("상태: \(text(state))")
    }

    /// 루트 레코드의 msg(커넥터가 만든 문구: 도구 진행·승인 요약)가 있으면 그것, 없으면 상태 이름.
    private func text(_ state: AvatarState) -> String {
        if state != .offline, let msg = chat.status.root(of: agentId)?.msg, !msg.isEmpty { return msg }
        return Self.label(state)
    }

    static func label(_ state: AvatarState) -> String {
        switch state {
        case .idle: "대기 중"
        case .working: "작업 중"
        case .thinking: "생각 중"
        case .speaking: "답하는 중"
        case .blocked: "확인 필요"
        case .done: "완료"
        case .error: "오류"
        case .offline: "오프라인"
        }
    }

    static func color(_ state: AvatarState) -> Color {
        switch state {
        case .working, .thinking, .speaking: .blue
        case .blocked: .orange
        case .done: .green
        case .error: .red
        case .idle, .offline: .gray
        }
    }
}
