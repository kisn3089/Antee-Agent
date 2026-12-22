// 에이전트 성격 정하기(SOUL.md 온보딩) 화면(DESIGN.md ADR-032·§8.10, PROTOCOL.md §6C). iOS·macOS 클라이언트 공용(ADR-028).
// 커넥터의 SoulSession을 그대로 그린다(SoulStore.screen): 질문·도움말·보기·버튼 이름·동의·경고 문구는 모두 커넥터가 준 것이다.
// 초안 미리보기·저장은 고정 네이티브 화면이다(생성형 UI 금지, GENERATIVE-UI.md §1-4). "저장"이 SOUL.md를 바꾸는 동의다.
// 답·SOUL.md 전문은 화면 상태에만 두고 로그에 남기지 않는다.
import AgentKit
import SwiftUI

struct SoulOnboardingView: View {
    let agentId: String
    /// 사이드바 열기. nil이면 메뉴 버튼이 없다(iPad·Mac).
    let onMenu: (() -> Void)?
    @Environment(ChatStore.self) private var chat

    private var soul: SoulStore { chat.soul }
    private var session: Antee.SoulSession? { soul.sessions[agentId] }
    /// 보낼 수 있는가. 끊겼거나 보내는 중이면 버튼을 막는다(soul.*는 큐에 넣지 않고 바로 보낸다, SoulStore).
    private var canAct: Bool { chat.connection == .connected && !soul.sending }

    var body: some View {
        content
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .floatingBar(edge: .top) { header }
            // 진행이 없으면 시작한다(soul.begin은 조회라 다시 보내도 같은 진행). 스트림이 붙을 때마다 다시 본다.
            .task(id: soul.needsBegin(agentId) && chat.connection == .connected) {
                if soul.needsBegin(agentId), chat.connection == .connected { await soul.beginIfNeeded(agentId) }
            }
            .alert("민감한 정보일 수 있어요", isPresented: .init(get: { soul.secretCheck?.agentId == agentId }, set: { if !$0 { soul.dismissSecret() } })) {
                Button("그대로 보내기") { Task { await soul.confirmSecret() } }
                Button("고치기", role: .cancel) { soul.dismissSecret() }
            } message: {
                Text(soul.secretCheck?.message ?? "")
            }
    }

    @ViewBuilder private var content: some View {
        switch soul.screen(of: agentId) {
        case .loading:
            ProgressView("불러오는 중...")
        case .unavailable(let reason):
            ContentUnavailableView {
                Label("성격 정하기를 시작하지 못했어요", systemImage: "exclamationmark.triangle")
            } description: {
                Text(reason)
            } actions: {
                Button { soul.retryBegin(agentId) } label: { Text("다시 시도").frame(minHeight: 44) }
                    .disabled(chat.connection != .connected)
            }
        case .working:
            VStack(spacing: 12) {
                ProgressView()
                // 진행 문구는 커넥터 상태 레코드 `soul`의 msg(분석·초안 중). 아바타·워치도 같은 레코드를 본다.
                if let msg = chat.status.children(of: agentId).first(where: { $0.id == "soul" })?.msg { Text(msg).foregroundStyle(.secondary) }
                notices
            }
            .padding()
            .accessibilityElement(children: .combine)
        case .asking(let step):
            if let session { SoulAskingView(session: session, step: step, canAct: canAct, agentId: agentId) { notices } }
        case .confirmExisting:
            if let session { SoulConfirmView(session: session, canAct: canAct, agentId: agentId) { notices } }
        case .review(let draft):
            if let session { SoulReviewView(session: session, draft: draft, canAct: canAct, agentId: agentId) { notices } }
        case .failed:
            if let session { SoulReviewView(session: session, draft: nil, canAct: canAct, agentId: agentId) { notices } }
        }
    }

    /// 커넥터가 알린 오류(soul_changed, soul_refresh_failed, store_failed 등)와 진행 안의 오류(soul_tool_refused, soul_draft_failed).
    @ViewBuilder private var notices: some View {
        if let error = session?.error {
            Label(error.message, systemImage: "exclamationmark.triangle")
                .foregroundStyle(.red)
                .font(.footnote)
        }
        if let notice = soul.notice, notice.agentId == agentId {
            HStack(alignment: .firstTextBaseline) {
                Label(notice.message, systemImage: notice.code == "soul_refresh_failed" ? "info.circle" : "exclamationmark.triangle")
                    .foregroundStyle(notice.code == "soul_refresh_failed" ? AnyShapeStyle(.secondary) : AnyShapeStyle(.red))
                Spacer(minLength: 8)
                Button { soul.dismissNotice() } label: {
                    Image(systemName: "xmark").frame(width: 44, height: 44).contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("알림 닫기")
            }
            .font(.footnote)
            .onAppear { AccessibilityNotification.Announcement(notice.message).post() } // 화면 Text만 바뀌면 VoiceOver가 읽지 않는다
        }
    }

    private var header: some View {
        HStack(spacing: 8) {
            if let onMenu { MenuButton(action: onMenu) }
            AvatarView(state: chat.status.avatar(for: agentId), size: 40)
            VStack(alignment: .leading, spacing: 0) {
                Text(soul.displayName(of: agentId)).font(.subheadline.weight(.semibold)).lineLimit(1)
                Text("에이전트 성격 정하기").font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
            Spacer()
            // "나중에 하기"는 늘 있다(ADR-032). 저장 중에는 커넥터가 취소를 받지 않는다.
            Button { Task { await soul.later(agentId) } } label: {
                Text(session?.texts.later ?? "나중에 하기").frame(minHeight: 44)
            }
            .buttonStyle(.bordered)
            .disabled(soul.sending || session?.phase == "applying")
        }
        .padding(.horizontal)
        .padding(.vertical, 6)
    }
}

/// 질문 단계(채팅 모양). 앞 단계의 질문·답과 지금 질문을 말풍선으로, 아래에 보기 칩·입력·"그대로 두기".
private struct SoulAskingView<Notices: View>: View {
    let session: Antee.SoulSession
    let step: Antee.SoulStep
    let canAct: Bool
    let agentId: String
    @ViewBuilder let notices: Notices
    @Environment(ChatStore.self) private var chat
    @State private var text = ""
    @FocusState private var focused: Bool

    var body: some View {
        let shown = session.steps.prefix { $0.id != step.id } + [step]
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                ForEach(shown, id: \.id) { s in
                    Bubble(text: s.prompt, isUser: false)
                        .accessibilityLabel("\(chat.soul.displayName(of: agentId)): \(s.prompt)")
                    if s.id == step.id {
                        if let hint = s.hint, !hint.isEmpty { Text(hint).font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 14) }
                    } else if s.kept == true {
                        Label("그대로 두기", systemImage: "checkmark.circle").font(.footnote).foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .trailing)
                    } else if let answer = s.answer {
                        Bubble(text: answer, isUser: true).accessibilityLabel("나: \(answer)")
                    }
                }
                notices
            }
            .padding()
            .frame(maxWidth: 680)
            .frame(maxWidth: .infinity)
        }
        .defaultScrollAnchor(.bottom)
        .floatingBar(edge: .bottom) { inputBar }
        .id(step.id) // 다음 단계로 넘어가면 입력을 비운다(답이 거절되면 그대로 남아 다시 보낼 수 있다)
    }

    private var tooLong: Bool { text.count > step.maxChars }

    private var inputBar: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !step.suggestions.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack {
                        ForEach(step.suggestions, id: \.self) { s in
                            Button { text = s } label: { Text(s).frame(minHeight: 44) }
                                .buttonStyle(.bordered)
                                .accessibilityHint("입력란에 넣습니다.")
                        }
                    }
                }
            }
            HStack(alignment: .bottom, spacing: 8) {
                TextField("답", text: $text, axis: .vertical)
                    .lineLimit(1...5)
                    .textFieldStyle(.plain)
                    .focused($focused)
                    .onSubmit(send)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 8)
                    .frame(minHeight: 44)
                    .floatingSurface(in: RoundedRectangle(cornerRadius: 22))
                    .accessibilityLabel(step.prompt)
                Button(action: send) {
                    Image(systemName: "arrow.up.circle.fill").font(.system(size: 28)).frame(width: 44, height: 44)
                }
                .buttonStyle(.borderless)
                .disabled(!canSend)
                .accessibilityLabel("보내기")
            }
            HStack {
                if step.keepable {
                    Button { Task { await chat.soul.answer(agentId, keep: true) } } label: { Text("그대로 두기").frame(minHeight: 44) }
                        .buttonStyle(.bordered)
                        .disabled(!canAct)
                }
                Spacer()
                Text("\(text.count)/\(step.maxChars)")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(tooLong ? AnyShapeStyle(.red) : AnyShapeStyle(.secondary))
                    .accessibilityLabel("\(text.count)자, 최대 \(step.maxChars)자")
            }
        }
        .padding(.horizontal)
        .padding(.vertical, 8)
        .frame(maxWidth: 680)
        .frame(maxWidth: .infinity)
    }

    private var canSend: Bool { canAct && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !tooLong }

    private func send() {
        guard canSend else { return }
        Task { await chat.soul.answer(agentId, text: text) }
    }
}

/// 4항목이 다 있을 때: 커넥터 안내와 "이대로 쓰기 / 일부 고치기". 에이전트가 터미널로 고쳤을 수 있어 전문 보기를 둔다(ADR-032).
private struct SoulConfirmView<Notices: View>: View {
    let session: Antee.SoulSession
    let canAct: Bool
    let agentId: String
    @ViewBuilder let notices: Notices
    @Environment(ChatStore.self) private var chat
    @State private var name = ""

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Bubble(text: session.texts.confirmExisting, isUser: false)
                if session.existing.tooLarge { Text(session.texts.tooLarge).font(.footnote).foregroundStyle(.secondary) }
                SoulExistingView(existing: session.existing)
                // 이름 후보(커넥터가 SOUL.md에서 찾음)를 화면에서 바꿀 수 있다. 커넥터가 다시 검증한다.
                TextField("이름", text: $name, prompt: Text("앱과 아바타에 보이는 이름"))
                    .textFieldStyle(.roundedBorder)
                    .frame(minHeight: 44)
                notices
                VStack(spacing: 8) {
                    Button { Task { await chat.soul.keepExisting(agentId, displayName: name) } } label: {
                        Text(session.texts.keep).frame(maxWidth: .infinity, minHeight: 44)
                    }
                    .buttonStyle(.borderedProminent)
                    Button { Task { await chat.soul.reask(agentId) } } label: {
                        Text(session.texts.reask).frame(maxWidth: .infinity, minHeight: 44)
                    }
                    .buttonStyle(.bordered)
                }
                .disabled(!canAct)
            }
            .padding()
            .frame(maxWidth: 680)
            .frame(maxWidth: .infinity)
        }
        .task(id: session.sessionId) { name = session.displayName ?? "" }
    }
}

/// 초안 미리보기·고치기·저장(고정 네이티브 화면). draft가 nil이면 첫 초안 실패(failed): 다시 쓰기 요청만 보인다.
private struct SoulReviewView<Notices: View>: View {
    let session: Antee.SoulSession
    let draft: Antee.SoulDraft?
    let canAct: Bool
    let agentId: String
    @ViewBuilder let notices: Notices
    @Environment(ChatStore.self) private var chat
    @State private var edited = ""
    @State private var instruction = ""

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                notices
                if let draft {
                    if draft.warnings.contains("secret_like") {
                        Label(session.texts.secretWarning, systemImage: "exclamationmark.shield")
                            .foregroundStyle(.orange)
                            .font(.footnote)
                    }
                    Text("미리보기").font(.headline).accessibilityAddTraits(.isHeader)
                    TextEditor(text: $edited)
                        .frame(minHeight: 260)
                        .scrollContentBackground(.hidden)
                        .padding(8)
                        .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 12))
                        .accessibilityLabel("SOUL.md 초안. 직접 고칠 수 있습니다.")
                }
                SoulExistingView(existing: session.existing)
                revise(left: draft?.revisesLeft)
                if draft != nil {
                    Text(session.texts.consent).font(.footnote).foregroundStyle(.secondary)
                    Button { Task { await chat.soul.save(agentId, content: edited) } } label: {
                        Text("저장").frame(maxWidth: .infinity, minHeight: 44)
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(!canAct || edited.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) // Return 키 단축키는 두지 않는다: 입력란의 Return이 저장(동의)이 되지 않게
                }
            }
            .padding()
            .frame(maxWidth: 680)
            .frame(maxWidth: .infinity)
        }
        // 새 초안이 오면 고친 글을 그 초안으로 바꾼다. 같은 초안이면(다른 필드만 바뀜) 고친 글을 그대로 둔다.
        .task(id: draft?.content) { edited = draft?.content ?? "" }
    }

    /// "더 짧게" 같은 다시 쓰기 요청(soul.revise). 첫 초안 실패 뒤 다시 시도도 이것으로 한다.
    private func revise(left: Int64?) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .bottom, spacing: 8) {
                TextField("다시 쓰기 요청", text: $instruction, prompt: Text("예: 더 짧게"), axis: .vertical)
                    .lineLimit(1...3)
                    .textFieldStyle(.roundedBorder)
                    .frame(minHeight: 44)
                Button { Task { await chat.soul.revise(agentId, instruction: instruction) } } label: {
                    Text("다시 쓰기").frame(minHeight: 44)
                }
                .buttonStyle(.bordered)
                .disabled(!canAct || instruction.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || instruction.count > 500 || left == 0)
            }
            if let left { Text("다시 쓰기 \(left)번 남음").font(.caption).foregroundStyle(.secondary) }
        }
    }
}

/// 지금 SOUL.md 전문 보기(커넥터가 확인·미리보기 단계에서만 보낸다).
private struct SoulExistingView: View {
    let existing: Antee.SoulExisting
    @State private var expanded = false

    var body: some View {
        if let content = existing.content, !content.isEmpty {
            DisclosureGroup("지금 SOUL.md 보기 (\(existing.chars)자)", isExpanded: $expanded) {
                Text(content)
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
                    .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 8))
            }
            .frame(minHeight: 44)
        }
    }
}
