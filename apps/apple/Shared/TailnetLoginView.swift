// tailnet 로그인 화면(ADR-025). 앱에 내장한 노드로 Tailscale에 로그인한다. 시스템 Tailscale 앱은 필요 없다.
import AgentKit
import SwiftUI
#if os(iOS)
import SafariServices
#endif

struct TailnetLoginView: View {
    let login: TailnetLogin
    let failed: Bool
    let onRetry: () -> Void
    @State private var browsing = false
    @Environment(\.openURL) private var openURL

    private var loginURL: URL? { if case .needsLogin(let url) = login { url } else { nil } }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text("Antee는 커넥터가 있는 맥과 tailnet으로 직접 연결합니다. 맥의 커넥터에 쓰는 Tailscale 계정으로 로그인하세요. Tailscale 앱은 설치하지 않아도 됩니다.")
                }
                Section {
                    switch login {
                    #if os(iOS)
                    case .needsLogin:
                        Button("tailnet에 로그인") { browsing = true }
                    #else
                    case .needsLogin(let url):
                        // macOS는 기본 브라우저로 연다: 맥 앱은 브라우저로 나가도 일시정지되지 않아 노드가 로그인을 계속 기다린다.
                        Button("브라우저에서 tailnet에 로그인") { openURL(url) }
                    #endif
                    case .needsMachineAuth:
                        Text("tailnet 관리자가 이 기기를 승인해야 합니다. Tailscale 관리 콘솔에서 승인하면 자동으로 이어집니다.")
                            .foregroundStyle(.secondary)
                    case .starting, .running:
                        ProgressView("tailnet 준비 중...")
                    }
                    if failed {
                        Text("tailnet을 시작하지 못했습니다.").foregroundStyle(.red)
                        Button("다시 시도", action: onRetry)
                    }
                }
            }
            .formStyle(.grouped) // macOS 기본(columns)은 라벨을 왼쪽 칸에 따로 둬 어긋난다
            .navigationTitle("tailnet 로그인")
            #if os(iOS)
            // 로그인을 마치면(login이 needsLogin이 아니게 되면) 브라우저를 스스로 닫는다.
            .sheet(isPresented: .init(get: { browsing && loginURL != nil }, set: { browsing = $0 })) {
                if let loginURL { SafariView(url: loginURL).ignoresSafeArea() }
            }
            #endif
            .onChange(of: login) { _, new in
                if new == .needsMachineAuth { AccessibilityNotification.Announcement("tailnet 관리자의 기기 승인을 기다립니다.").post() }
            }
            .onChange(of: failed) { _, new in
                // 화면의 Text만 바뀌면 VoiceOver가 알리지 않는다(PairingView.show와 같은 이유).
                if new { AccessibilityNotification.Announcement("tailnet을 시작하지 못했습니다.").post() }
            }
        }
    }
}

#if os(iOS)
/// 앱 안 Safari. Tailscale 로그인은 앱으로 돌아오는 콜백 주소가 없어 ASWebAuthenticationSession이 끝낼 시점을 모르고,
/// 시스템 Safari로 나가면 앱이 일시정지돼 로그인 대기 중인 노드가 끊긴다. 그래서 앱 안에 띄우고 연결되면 닫는다.
private struct SafariView: UIViewControllerRepresentable {
    let url: URL
    func makeUIViewController(context: Context) -> SFSafariViewController { SFSafariViewController(url: url) }
    func updateUIViewController(_ vc: SFSafariViewController, context: Context) {}
}
#endif

#Preview("로그인 전") { TailnetLoginView(login: .needsLogin(URL(string: "https://login.tailscale.com/a/x")!), failed: false, onRetry: {}) }
#Preview("기기 승인 대기·다크") { TailnetLoginView(login: .needsMachineAuth, failed: false, onRetry: {}).preferredColorScheme(.dark) }
