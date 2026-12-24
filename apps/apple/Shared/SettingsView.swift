// 설정 시트: 연결 상태와 복구 동작, 커넥터 버전, 이 기기 ID, 페어링 해제, tailnet 로그아웃.
// 연결 확인 결과(check)는 ConnectedView가 갖고 여기서는 그리기만 한다.
import AgentKit
import SwiftUI

struct SettingsView: View {
    let host: String
    /// 이 기기의 StableNodeID. 커넥터 `devices.json`의 `nodeId`와 대조용으로 보인다.
    let nodeID: String?
    let check: ConnectionCheck
    let onRetry: () -> Void
    @Environment(AnteeClient.self) private var client
    @Environment(Tailnet.self) private var tailnet
    @Environment(\.dismiss) private var dismiss
    @State private var confirming = false
    @State private var confirmingLogout = false
    @State private var logoutFailed = false
    /// 로그아웃 요청 중. 시트가 닫히면 실패 알림을 띄울 곳이 없어지므로 끝날 때까지 조작과 닫기를 막는다.
    @State private var loggingOut = false
    /// 에이전트와 나눌 대화 언어(이 기기 설정, 기본 한국어). soul.begin의 locale로 간다.
    @AppStorage(AgentLanguage.key) private var language = AgentLanguage.default.rawValue

    var body: some View {
        NavigationStack {
            Form {
                Section("커넥터") {
                    LabeledContent("주소", value: host)
                        .textSelection(.enabled)
                    if tailnet.session == nil { ReconnectingView() } else { status }
                    if let nodeID {
                        LabeledContent("이 기기 ID", value: nodeID)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .textSelection(.enabled)
                    }
                }
                Section {
                    Picker("대화 언어", selection: $language) {
                        ForEach(AgentLanguage.allCases) { Text($0.label).tag($0.rawValue) }
                    }
                } footer: {
                    Text("성격 정하기 질문과 에이전트의 대답 언어입니다. 이미 정한 성격에는 다시 정할 때 반영됩니다.")
                }
                soulSection
                Section {
                    Button("페어링 해제", role: .destructive) { confirming = true }
                } footer: {
                    Text("이 기기에서만 잊습니다. 커넥터의 기기 목록에서는 지워지지 않습니다.")
                }
                Section {
                    if loggingOut {
                        ProgressView("로그아웃 중...")
                    } else {
                        Button("tailnet 로그아웃", role: .destructive) { confirmingLogout = true }
                    }
                } footer: {
                    Text("다시 로그인하기 전까지 커넥터에 연결하지 않습니다. 같은 계정으로 다시 로그인하면 이 기기와 페어링이 그대로 이어집니다.")
                }
            }
            .formStyle(.grouped)
            .disabled(loggingOut)
            .navigationTitle("설정")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("완료") { dismiss() }.disabled(loggingOut) }
            }
            .confirmationDialog("이 커넥터와의 페어링을 해제할까요?", isPresented: $confirming, titleVisibility: .visible) {
                Button("페어링 해제", role: .destructive) {
                    dismiss() // 해제하면 시트를 띄운 화면이 사라지므로 시트부터 닫는다
                    client.unpair()
                }
            }
            .confirmationDialog("tailnet에서 로그아웃할까요?", isPresented: $confirmingLogout, titleVisibility: .visible) {
                Button("로그아웃", role: .destructive, action: logout)
            }
            // 시트가 떠 있는 동안 뒤 화면(RootView)의 alert는 뜨지 못하므로 여기에 따로 단다.
            .logoutFailedAlert(isPresented: $logoutFailed)
        }
        .interactiveDismissDisabled(loggingOut)
        #if os(macOS)
        .frame(minWidth: 440, minHeight: 460) // macOS 시트는 내용 크기를 스스로 잡지 못한다
        #endif
    }

    /// 에이전트 성격(SOUL.md) 다시 정하기. 누르면 시트를 닫고 대화 자리에 성격 정하기 화면이 열린다(soul.begin edit).
    @ViewBuilder private var soulSection: some View {
        let soul = client.chat.soul
        if !client.chat.agents.isEmpty {
            Section {
                ForEach(client.chat.agents, id: \.id) { agent in
                    Button {
                        dismiss()
                        Task { await soul.begin(agent.id, purpose: "edit") }
                    } label: {
                        LabeledContent("성격 다시 정하기", value: soul.displayName(of: agent.id))
                            .frame(minHeight: 44)
                            .contentShape(Rectangle())
                    }
                    .disabled(!soul.canEdit(agent.id) || client.chat.connection != .connected)
                }
            } header: {
                Text("에이전트")
            } footer: {
                Text(client.chat.agents.contains { $0.soul == "unsupported" }
                     ? "이 에이전트는 성격 정하기를 지원하지 않습니다."
                     : "이름·성격·사용자 정보·규칙을 다시 정해 맥미니 Hermes의 SOUL.md를 바꿉니다. 저장 전에 미리 보고 고칠 수 있습니다.")
            }
        }
    }

    @ViewBuilder private var status: some View {
        switch check {
        case .checking:
            ProgressView("연결 확인 중...")
        case .connected(let version, let agents):
            // check는 마지막 hello 결과라, 그 뒤 스트림이 끊겼는지는 스트림 상태로 본다.
            LabeledContent("상태", value: client.chat.connection == .connected ? "연결됨" : "재연결 중...")
            LabeledContent("커넥터 버전", value: version)
            LabeledContent("에이전트", value: "\(agents)개")
        case .unregistered, .unreachable, .incompatible:
            if let problem = check.problem {
                Text(problem.title).foregroundStyle(.red)
                Text(problem.detail).font(.footnote).foregroundStyle(.secondary)
            }
            if check == .unregistered {
                Button("tailnet 로그아웃 (다른 계정으로 로그인)", action: logout)
                // 403만으로 자동 삭제하지 않는다. 사용자가 확인 대화상자에서 고를 때만 잊는다.
                Button("페어링 해제하고 새 QR로 페어링", role: .destructive) { confirming = true }
            } else {
                Button("다시 시도", action: onRetry)
            }
        }
    }

    private func logout() {
        loggingOut = true
        Task {
            do { try await client.logout() } catch { logoutFailed = true } // alert는 VoiceOver가 스스로 읽는다
            loggingOut = false
        }
    }
}

extension ConnectionCheck {
    /// 사용자에게 보일 문제와 해결 방법. 문제가 아니면 nil. 설정·대화 화면·VoiceOver 안내가 같은 문구를 쓴다.
    var problem: (title: String, detail: String)? {
        switch self {
        case .checking, .connected: nil
        case .unregistered:
            ("이 기기가 등록되지 않음", "커넥터가 이 기기를 알지 못합니다. 다른 tailnet 계정으로 로그인했거나 커넥터에서 기기가 지워졌을 수 있습니다. 설정에서 같은 계정으로 다시 로그인하거나 새 QR로 다시 페어링하세요.")
        case .unreachable:
            ("커넥터에 닿지 못함", "맥과 커넥터가 켜져 있고 같은 tailnet에 있는지 확인하세요.")
        case .incompatible:
            ("커넥터 주소나 버전이 맞지 않음", "설정에서 다시 페어링하거나 앱·커넥터를 업데이트하세요.")
        }
    }
}

extension View {
    func logoutFailedAlert(isPresented: Binding<Bool>) -> some View {
        alert("tailnet에서 로그아웃하지 못했습니다", isPresented: isPresented) {
            Button("확인", role: .cancel) {}
        } message: {
            Text("tailnet에 연결된 상태에서 다시 시도하세요.")
        }
    }
}
