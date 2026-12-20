// 대화 화면(DESIGN.md §8.1): 메시지 사이에 도구 작업 로그, 아래 입력 줄. iOS·macOS 공용이라 UIKit 전용 API를 쓰지 않는다.
// 화면은 ChatStore의 대화 기록과 StatusStore의 상태 레코드를 그리기만 한다.
import AgentKit
import SwiftUI

struct ChatView: View {
    let agentId: String
    @Environment(ChatStore.self) private var chat
    @State private var draft = ""

    var body: some View {
        let items = chat.items(for: agentId)
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 12) {
                    if items.isEmpty {
                        Text("메시지를 보내 대화를 시작하세요.")
                            .foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity)
                            .padding(.top, 40)
                    }
                    ForEach(items) { item in
                        ChatItemRow(item: item, agentId: agentId)
                    }
                    // 승인 화면은 다음 단계(P2). 지금은 상태 레코드의 blocked만 알린다.
                    if let blocked = chat.status.blockedChild(of: agentId) {
                        Label(blocked.msg.map { "승인 필요 — 다음 단계: \($0)" } ?? "승인 필요 — 다음 단계", systemImage: "hand.raised")
                            .font(.footnote)
                            .foregroundStyle(.orange)
                    }
                    Color.clear.frame(height: 1).id(Self.bottom)
                }
                .padding()
            }
            .defaultScrollAnchor(.bottom)
            // 새 항목·스트리밍 글자가 붙으면 맨 아래로. 마지막 항목 내용까지 키로 써서 델타마다 따라간다.
            .onChange(of: items.last) { proxy.scrollTo(Self.bottom, anchor: .bottom) }
        }
        .safeAreaInset(edge: .bottom) { inputBar }
        .navigationTitle(agentId)
        .toolbar {
            ToolbarItem(placement: .principal) {
                VStack(spacing: 0) {
                    Text(agentId).font(.headline)
                    AgentStatusView(agentId: agentId)
                }
            }
        }
    }

    private static let bottom = "bottom"

    private var inputBar: some View {
        let running = chat.activeRunId(of: agentId) != nil
        return VStack(alignment: .leading, spacing: 4) {
            if chat.pendingCount > 0 {
                Label("보내는 중 \(chat.pendingCount)개", systemImage: "arrow.up.circle")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            HStack(alignment: .bottom, spacing: 8) {
                TextField("메시지", text: $draft, axis: .vertical)
                    .lineLimit(1...5)
                    .textFieldStyle(.roundedBorder)
                    .onSubmit(send)
                if running {
                    Button(action: { chat.cancel(agentId: agentId) }) {
                        Image(systemName: "stop.circle.fill").font(.title2)
                    }
                    .accessibilityLabel("실행 중단")
                } else {
                    Button(action: send) {
                        Image(systemName: "arrow.up.circle.fill").font(.title2)
                    }
                    // 보내는 중이거나 앞 메시지가 아직 실행으로 이어지기 전이면 막는다(같은 대화에 실행이 겹치지 않게, ChatStore.canSend).
                    .disabled(draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !chat.canSend(to: agentId))
                    .accessibilityLabel("보내기")
                }
            }
        }
        .padding(.horizontal)
        .padding(.vertical, 8)
        .background(.bar)
    }

    private func send() {
        guard chat.canSend(to: agentId) else { return }
        if chat.send(draft, to: agentId) { draft = "" }
    }
}

/// 대화 항목 하나. 사용자 메시지는 오른쪽 말풍선, 에이전트 답은 왼쪽 본문, 도구는 접힌 작업 로그 줄.
struct ChatItemRow: View {
    let item: ChatItem
    let agentId: String

    var body: some View {
        switch item.kind {
        case .message(let m) where m.role == .user:
            VStack(alignment: .trailing, spacing: 4) {
                Text(m.text)
                    .textSelection(.enabled)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .background(.fill.secondary, in: RoundedRectangle(cornerRadius: 16))
                if let failure = m.failure {
                    Label(failure, systemImage: "exclamationmark.circle")
                        .font(.caption)
                        .foregroundStyle(.red)
                }
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("나: \(m.text)\(m.failure.map { ", 실패: \($0)" } ?? "")")
        case .message(let m):
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                // 앞 빈 줄(Hermes 첫 델타가 "\n\n"로 시작)은 보이지 않게 다듬는다. 원문은 그대로 둔다.
                Text(m.text.trimmingCharacters(in: .whitespacesAndNewlines))
                    .textSelection(.enabled)
                if m.isStreaming { ProgressView().controlSize(.small).accessibilityLabel("답하는 중") }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("\(agentId): \(m.text.trimmingCharacters(in: .whitespacesAndNewlines))\(m.isStreaming ? ", 답하는 중" : "")")
        case .tool(let t):
            ToolActivityRow(tool: t)
        case .notice(let text, let isError):
            Label(text, systemImage: isError ? "exclamationmark.triangle" : "info.circle")
                .font(.footnote)
                .foregroundStyle(isError ? .red : .secondary)
                .textSelection(.enabled)
        }
    }
}

/// 도구 작업 로그 한 줄: 진행 문구(없으면 도구 이름) + 진행 중/끝남/실패/취소. 누르면 인자·결과를 펼친다.
struct ToolActivityRow: View {
    let tool: ToolActivity
    @State private var expanded = false

    var body: some View {
        DisclosureGroup(isExpanded: $expanded) {
            VStack(alignment: .leading, spacing: 6) {
                LabeledContent("도구", value: tool.name)
                if !tool.args.isEmpty { code(tool.args) }
                if let result = tool.result, !result.isEmpty { code(result) }
            }
            .font(.caption)
            .padding(.top, 4)
        } label: {
            HStack(spacing: 8) {
                phaseIcon
                Text(tool.summary ?? tool.name).lineLimit(1)
            }
            .font(.footnote)
            .foregroundStyle(.secondary)
        }
        .accessibilityLabel("\(tool.summary ?? tool.name), \(phaseText)")
    }

    @ViewBuilder private var phaseIcon: some View {
        switch tool.phase {
        case .running: ProgressView().controlSize(.small)
        case .done: Image(systemName: "checkmark.circle").foregroundStyle(.green)
        case .failed: Image(systemName: "xmark.circle").foregroundStyle(.red)
        case .cancelled: Image(systemName: "minus.circle").foregroundStyle(.gray)
        }
    }

    private var phaseText: String {
        switch tool.phase {
        case .running: "진행 중"
        case .done: "끝남"
        case .failed: "실패"
        case .cancelled: "취소됨"
        }
    }

    /// 원문 블록: 검은 상자 대신 옅은 채움 + 보조 글씨 고정폭(DESIGN.md §8.9).
    private func code(_ text: String) -> some View {
        Text(text)
            .font(.caption.monospaced())
            .foregroundStyle(.secondary)
            .textSelection(.enabled)
            .padding(8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 8))
    }
}
