// 페어링 뒤 자리 표시 화면. 스트리밍 대화·에이전트 목록은 P1의 다음 PR에서 이 자리를 채운다.
import SwiftUI

struct ConnectedView: View {
    let host: String
    let onUnpair: () -> Void
    @State private var confirming = false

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
            }
            .navigationTitle("Antee")
            .confirmationDialog("이 커넥터와의 페어링을 해제할까요?", isPresented: $confirming, titleVisibility: .visible) {
                Button("페어링 해제", role: .destructive, action: onUnpair)
            }
        }
    }
}

#Preview("라이트") { ConnectedView(host: "mac-mini.tail1234.ts.net", onUnpair: {}) }
#Preview("다크") { ConnectedView(host: "mac-mini.tail1234.ts.net", onUnpair: {}).preferredColorScheme(.dark) }
