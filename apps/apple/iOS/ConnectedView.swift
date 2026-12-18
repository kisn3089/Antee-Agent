// 페어링 뒤 자리 표시 화면. 스트리밍 대화·에이전트 목록은 P1의 다음 PR에서 이 자리를 채운다.
import SwiftUI

struct ConnectedView: View {
    let host: String
    let onUnpair: () -> Void
    let onLogout: () -> Void
    @State private var confirming = false
    @State private var confirmingLogout = false

    var body: some View {
        NavigationStack {
            List {
                Section("커넥터") {
                    LabeledContent("주소", value: host)
                        .textSelection(.enabled)
                }
                Section {
                    Button("페어링 해제", role: .destructive) { confirming = true }
                } footer: {
                    Text("이 기기에서만 잊습니다. 커넥터의 기기 목록에서는 지워지지 않습니다.")
                }
                Section {
                    Button("tailnet 로그아웃", role: .destructive) { confirmingLogout = true }
                } footer: {
                    Text("이 기기의 tailnet 노드 키를 지우고 페어링도 해제합니다. 다시 쓰려면 tailnet 로그인과 페어링을 다시 합니다. Tailscale 관리 콘솔의 기기 목록에서는 따로 지워야 합니다.")
                }
            }
            .navigationTitle("Antee")
            .confirmationDialog("이 커넥터와의 페어링을 해제할까요?", isPresented: $confirming, titleVisibility: .visible) {
                Button("페어링 해제", role: .destructive, action: onUnpair)
            }
            .confirmationDialog("tailnet에서 로그아웃할까요?", isPresented: $confirmingLogout, titleVisibility: .visible) {
                Button("로그아웃", role: .destructive, action: onLogout)
            }
        }
    }
}

#Preview("라이트") { ConnectedView(host: "mac-mini.tail1234.ts.net", onUnpair: {}, onLogout: {}) }
#Preview("다크") { ConnectedView(host: "mac-mini.tail1234.ts.net", onUnpair: {}, onLogout: {}).preferredColorScheme(.dark) }
