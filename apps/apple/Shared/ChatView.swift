// 대화 화면(DESIGN.md §8.1): 위에 아바타와 이름·상태, 가운데 말풍선과 도구 작업 로그, 아래 둥근 입력창. 메시지는 위·아래 막대 밑으로 지나간다.
// iOS·macOS 공용이라 UIKit 전용 API를 쓰지 않는다. ChatStore의 대화 기록과 StatusStore의 상태 레코드를 그리기만 한다.
import AgentKit
import SwiftUI

struct ChatView<Notice: View>: View {
    let agentId: String
    /// 대화 키(ChatStore). nil = 새 채팅: 첫 메시지를 보내면 커넥터가 대화를 만든다.
    let conversation: String?
    /// 대화 제목(머리에 보인다).
    let title: String
    /// 보내기를 막는 이유(목록을 받기 전의 기본 채팅, 에코를 놓친 새 채팅). 입력창 위에 보인다.
    let sendBlock: String?
    @Binding var draft: String
    /// 사이드바 열기. nil이면 메뉴 버튼이 없다(iPad·Mac).
    let onMenu: (() -> Void)?
    /// 메시지를 넣은 대화 키. 새 채팅이었으면 화면이 이 키를 고른다.
    let onSent: (String) -> Void
    /// 연결 문제 알림. 입력창 위에 보인다.
    @ViewBuilder let notice: Notice
    @Environment(ChatStore.self) private var chat
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.verticalSizeClass) private var verticalSizeClass
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @FocusState private var composing: Bool
    /// 새 글자를 따라 내려갈지. 위로 올려 읽거나 글자를 선택하는 동안은 화면을 움직이지 않는다.
    @State private var follow = ScrollFollow()
    /// 아래 막대의 위쪽 끝(전역 좌표). 내용이 여기까지 보인다.
    @State private var barTop: CGFloat = 0

    /// 기록 받기 .task(id:)의 키: 대화가 바뀌거나 스트림이 붙을 때(전송이 생김) 다시 시도한다.
    private struct HistoryKey: Equatable {
        let conversation: String?
        let connected: Bool
    }

    var body: some View {
        let items = chat.items(in: conversation)
        let history = chat.history(in: conversation)
        let awaiting = chat.isAwaitingOutput(from: agentId, in: conversation)
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 12) {
                    historyHeader(history, isEmpty: items.isEmpty)
                    ForEach(items) { item in
                        ChatItemRow(item: item, agentName: chat.soul.displayName(of: agentId), onRetry: retryAction(item))
                    }
                    if awaiting { TypingIndicator(agentName: chat.soul.displayName(of: agentId)) }
                    // 승인 화면은 다음 단계(P2). 지금은 상태 레코드의 blocked만 알린다.
                    if let blocked = chat.status.blockedChild(of: agentId) {
                        Label(blocked.msg.map { "승인 필요 — 다음 단계: \($0)" } ?? "승인 필요 — 다음 단계", systemImage: "hand.raised")
                            .font(.footnote)
                            .foregroundStyle(.orange)
                    }
                    // 아래 여백을 겸한다: 여기로 스크롤하면 내용의 진짜 끝이라, 따라가기 판단(ScrollFollow)이 어긋나지 않는다.
                    Color.clear.frame(height: 16).id(Self.bottom)
                }
                .padding([.horizontal, .top])
                // onScrollGeometryChange는 iOS 18부터라, 내용 전체의 위치로 스크롤을 안다.
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: {
                    follow.moved(top: $0.minY, distanceToEnd: $0.maxY - barTop)
                }
            }
            .defaultScrollAnchor(.bottom)
            .scrollDismissesKeyboard(.interactively)
            // 새 항목·스트리밍 글자가 붙으면 맨 아래로(맨 아래를 보고 있을 때만). 마지막 항목 내용까지 키로 써서 델타마다 따라간다.
            .onChange(of: items.last) { if follow.isFollowing { proxy.scrollTo(Self.bottom, anchor: .bottom) } }
            .onChange(of: awaiting) { if follow.isFollowing { proxy.scrollTo(Self.bottom, anchor: .bottom) } }
        }
        .floatingBar(edge: .top) { header }
        .floatingBar(edge: .bottom) {
            inputBar.onGeometryChange(for: CGFloat.self) { $0.frame(in: .global).minY } action: { barTop = $0 }
        }
        // 사이드바가 열리면(SidebarDrawer가 disabled로 바꿈) 키보드를 내린다.
        .onChange(of: isEnabled) { if !isEnabled { composing = false } }
        // 지난 기록(thread.messages)을 받는다. 이미 받았으면 아무것도 하지 않는다. 화면이 사라지면 취소된다.
        .task(id: HistoryKey(conversation: conversation, connected: chat.connection == .connected)) {
            await chat.openHistory(of: agentId, in: conversation)
        }
    }

    /// 기록 위쪽: 이전 쪽 받기 버튼, 받는 중·실패 표시, 빈 대화 안내. 기록을 못 읽어도 보내기·정지·승인은 그대로 된다.
    @ViewBuilder private func historyHeader(_ history: ChatHistory, isEmpty: Bool) -> some View {
        if let failure = history.failure {
            HStack {
                Label(failure, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                Button { Task { await chat.retryHistory(of: agentId, in: conversation) } } label: { Text("다시 시도").frame(minHeight: 44) }
            }
            .font(.footnote)
            .frame(maxWidth: .infinity)
        }
        if history.loading {
            ProgressView().frame(maxWidth: .infinity).accessibilityLabel("대화 기록을 불러오는 중")
        } else if history.nextBefore != nil {
            Button { Task { await chat.loadOlderHistory(of: agentId, in: conversation) } } label: {
                Text("이전 메시지 불러오기").font(.footnote).frame(maxWidth: .infinity, minHeight: 44)
            }
            .buttonStyle(.borderless)
        } else if isEmpty, history.failure == nil {
            Text("메시지를 보내 대화를 시작하세요.")
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity)
                .padding(.top, 40)
        }
    }

    /// 실패한 내 메시지만 다시 보낼 수 있다. 같은 대화에 새 메시지로 보낸다(정지·승인 규칙은 커넥터가 그대로 적용).
    private func retryAction(_ item: ChatItem) -> (() -> Void)? {
        guard case .message(let m) = item.kind, m.role == .user, m.failure != nil, sendBlock == nil, chat.canSend(to: agentId, in: conversation) else { return nil }
        return {
            follow.isFollowing = true
            if let key = chat.retry(item.id, to: agentId, in: conversation) { onSent(key) }
        }
    }

    private static var bottom: String { "bottom" } // 제네릭 타입에는 저장 static을 둘 수 없다

    private var header: some View {
        // 가로로 든 아이폰은 높이가 낮아 아바타와 이름표를 옆으로 놓는다.
        let short = verticalSizeClass == .compact
        let layout = short ? AnyLayout(HStackLayout(spacing: 8)) : AnyLayout(VStackLayout(spacing: 4))
        return ZStack(alignment: .topLeading) {
            if let onMenu { MenuButton(action: onMenu) }
            layout {
                AvatarView(state: chat.status.avatar(for: agentId), size: short ? 40 : 60)
                VStack(spacing: 0) {
                    Text(chat.soul.displayName(of: agentId)).font(.subheadline.weight(.semibold)).lineLimit(1)
                    Text(title).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    AgentStatusView(agentId: agentId)
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 6)
                .floatingSurface(in: RoundedRectangle(cornerRadius: 16))
                .accessibilityElement(children: .combine)
                .accessibilityAddTraits(.isHeader)
            }
            .frame(maxWidth: .infinity)
            .padding(.horizontal, 52) // 긴 상태 문구가 메뉴 버튼(44pt)을 덮지 않게
        }
        .padding(.horizontal)
        .padding(.vertical, 6)
    }

    private var inputBar: some View {
        let running = chat.activeRunId(of: agentId, in: conversation) != nil
        // 보내는 중이거나 앞 메시지가 아직 실행으로 이어지기 전이면 막는다(같은 대화에 실행이 겹치지 않게, ChatStore.canSend).
        let canSend = !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && sendBlock == nil && chat.canSend(to: agentId, in: conversation)
        return VStack(alignment: .leading, spacing: 4) {
            notice.padding(.horizontal, 8)
            if let sendBlock {
                Label(sendBlock, systemImage: "info.circle")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 8)
            }
            if chat.pendingCount > 0 {
                Label("보내는 중 \(chat.pendingCount)개", systemImage: "arrow.up.circle")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 8)
            }
            if chat.soul.isSoulThread(chat.threadId(for: conversation)) {
                editSoulButton
            } else {
                composer(running: running, canSend: canSend)
            }
        }
        .padding(.horizontal)
        .padding(.vertical, 8)
    }

    /// "에이전트 성격 정하기" 대화는 읽기 전용이다(커넥터의 질문 기록). 입력창 대신 다시 정하기(soul.begin edit)를 둔다.
    private var editSoulButton: some View {
        Button {
            Task { await chat.soul.begin(agentId, purpose: "edit") }
        } label: {
            Label("성격 다시 정하기", systemImage: "person.crop.circle.badge.questionmark")
                .frame(maxWidth: .infinity, minHeight: 44)
        }
        .buttonStyle(.borderedProminent)
        .disabled(!chat.soul.canEdit(agentId) || chat.connection != .connected)
    }

    private func composer(running: Bool, canSend: Bool) -> some View {
        HStack(alignment: .bottom, spacing: 0) {
            TextField("메시지", text: $draft, axis: .vertical)
                .lineLimit(1...5)
                .textFieldStyle(.plain)
                .focused($composing)
                .onSubmit(send)
                .padding(.leading, 16)
                .padding(.vertical, 8)
                // 한 줄일 때 버튼 높이(44) 안에서 세로 가운데. 플랫폼마다 줄 높이가 달라 여백만으로는 맞지 않는다. 여러 줄이면 그대로 늘어난다.
                .frame(minHeight: 44)
            if running {
                inputButton("stop.circle.fill", label: "실행 중단") { chat.cancel(agentId: agentId, in: conversation) }
                    .foregroundStyle(.blue) // 보내기와 같은 파랑
            } else {
                // 보낼 수 있을 때만 시스템 파랑으로 채운다. 기본 흐림이 없는 IconButtonStyle이라 회색↔파랑을 직접 칠해 부드럽게 바꾼다.
                // .tint가 아닌 .blue: macOS 강조색이 그래파이트면 .tint가 회색이라 보낼 수 있는지 구분되지 않는다.
                inputButton("arrow.up.circle.fill", label: "보내기", action: send)
                    .foregroundStyle(canSend ? AnyShapeStyle(.blue) : AnyShapeStyle(.tertiary))
                    .disabled(!canSend)
                    .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: canSend)
            }
        }
        // 입력란 여백·빈 곳을 눌러도 포커스가 가게 한다. 버튼은 자기 제스처가 먼저라 그대로 동작한다.
        .contentShape(RoundedRectangle(cornerRadius: 22))
        .onTapGesture { composing = true }
        #if os(macOS)
        .pointerStyle(.horizontalText) // 캡슐 어디에 올려도 글자 입력 커서(I-beam). 버튼 위는 버튼 커서가 우선
        #endif
        .floatingSurface(in: RoundedRectangle(cornerRadius: 22))
    }

    private func inputButton(_ symbol: String, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: 28)) // 44pt 안의 아이콘이라 글자 크기를 따라 키우지 않는다
                .frame(width: 44, height: 44)
                .contentShape(Circle())
        }
        .buttonStyle(IconButtonStyle())
        .accessibilityLabel(label)
    }

    private func send() {
        guard sendBlock == nil, chat.canSend(to: agentId, in: conversation) else { return }
        follow.isFollowing = true // 위를 보고 있었어도 방금 보낸 내 메시지로 내려간다
        if let key = chat.send(draft, to: agentId, in: conversation) {
            draft = ""
            onSent(key)
        }
    }
}

/// 말풍선 하나. 에이전트는 왼쪽 회색, 나는 오른쪽 옅은 강조색. 넓은 창에서도 한 줄이 너무 길어지지 않게 폭을 제한한다.
/// 성격 정하기 화면(SoulOnboardingView)도 같은 말풍선을 쓴다.
struct Bubble: View {
    let text: String
    let isUser: Bool

    var body: some View {
        let side: Alignment = isUser ? .trailing : .leading
        Text(text)
            .textSelection(.enabled)
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .background(
                isUser ? AnyShapeStyle(.tint.opacity(0.18)) : AnyShapeStyle(.fill.tertiary),
                in: UnevenRoundedRectangle(topLeadingRadius: 20, bottomLeadingRadius: isUser ? 20 : 6, bottomTrailingRadius: isUser ? 6 : 20, topTrailingRadius: 20)
            )
            .frame(maxWidth: 560, alignment: side)
            .frame(maxWidth: .infinity, alignment: side)
            .padding(isUser ? .leading : .trailing, 40)
    }
}

/// 답을 기다리는 동안의 점 세 개. "동작 줄이기"가 켜져 있으면 움직이지 않는다.
private struct TypingIndicator: View {
    let agentName: String
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Image(systemName: "ellipsis")
            .font(.title2)
            .foregroundStyle(.secondary)
            .symbolEffect(.variableColor.iterative, isActive: !reduceMotion)
            .frame(minHeight: 24)
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .background(.fill.tertiary, in: Capsule())
            .accessibilityElement()
            .accessibilityLabel("\(agentName): 답하는 중")
    }
}

/// 대화 항목 하나. 사용자 메시지는 오른쪽, 에이전트 답은 왼쪽 말풍선, 도구는 접힌 작업 로그 줄.
struct ChatItemRow: View {
    let item: ChatItem
    /// 표시 이름(SoulStore.displayName). VoiceOver가 누구의 말인지 읽는다.
    let agentName: String
    /// 실패한 내 메시지 다시 보내기. nil이면 버튼이 없다.
    var onRetry: (() -> Void)? = nil

    var body: some View {
        switch item.kind {
        case .message(let m) where m.role == .user:
            VStack(alignment: .trailing, spacing: 4) {
                Bubble(text: m.text, isUser: true)
                if let failure = m.failure {
                    Label(failure, systemImage: "exclamationmark.circle")
                        .font(.caption)
                        .foregroundStyle(.red)
                }
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("나: \(m.text)\(m.failure.map { ", 실패: \($0)" } ?? "")")
            if let onRetry {
                Button(action: onRetry) {
                    Label("다시 보내기", systemImage: "arrow.clockwise").font(.caption).frame(minHeight: 44)
                }
                .buttonStyle(.borderless)
                .frame(maxWidth: .infinity, alignment: .trailing)
            }
        case .message(let m):
            // 앞 빈 줄(Hermes 첫 델타가 "\n\n"로 시작)은 보이지 않게 다듬는다. 원문은 그대로 둔다.
            // 아직 글자가 없으면 빈 말풍선 대신 TypingIndicator가 보인다.
            let text = m.text.trimmingCharacters(in: .whitespacesAndNewlines)
            if !text.isEmpty {
                Bubble(text: text, isUser: false)
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("\(agentName): \(text)\(m.isStreaming ? ", 답하는 중" : "")")
            }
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

/// 입력창 아이콘 버튼. 시스템 스타일(.borderless)은 비활성일 때 스스로 흐리게 덮어 색 전환이 보이지 않으므로,
/// 비활성 표시는 부르는 쪽이 색으로 직접 칠하고 여기서는 누름만 보인다(사용자 지정 ButtonStyle은 isEnabled를 자동으로 그리지 않는다).
private struct IconButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.opacity(configuration.isPressed ? 0.6 : 1)
    }
}
