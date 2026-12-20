// tailnet 로그인·페어링·연결 화면 고르기. iOS 앱과 macOS 앱(연결 탭)이 함께 쓴다(ADR-028).
import AgentKit
import SwiftUI

/// tailnet 로그인 전 → 로그인 화면, 페어링 전 → 페어링 화면, 후 → 연결 화면. 테마를 넣게 되면 `.preferredColorScheme`은 여기 한 곳에만 건다(DESIGN.md §8.9).
struct RootView: View {
    @Environment(AnteeClient.self) private var client
    @Environment(PairedConnector.self) private var connector
    @Environment(Tailnet.self) private var tailnet
    @State private var logoutFailed = false

    var body: some View {
        // "로그인됨"과 "세션 준비됨"을 나눈다: 포그라운드 복귀로 노드를 다시 만드는 동안에도 화면(입력·진행 중 페어링)을 유지한다.
        if tailnet.loggedIn {
            Group {
                // 로그아웃해도 페어링은 잊지 않는다: 같은 계정으로 다시 로그인하면 같은 노드라 QR 없이 이어진다(ADR-025).
                if let host = connector.host {
                    ConnectedView(host: host, session: tailnet.session, nodeID: tailnet.nodeID, onUnpair: client.unpair, onLogout: logout)
                } else {
                    PairingView(session: tailnet.session, onLogout: logout)
                }
            }
            .overlay(alignment: .bottom) { reconnecting }
            .alert("tailnet에서 로그아웃하지 못했습니다", isPresented: $logoutFailed) {
                Button("확인", role: .cancel) {}
            } message: {
                Text("tailnet에 연결된 상태에서 다시 시도하세요.")
            }
        } else {
            TailnetLoginView(login: tailnet.login, failed: tailnet.failed, onRetry: { Task { await tailnet.restart() } })
        }
    }

    /// 노드를 다시 만드는 중·실패 표시. 화면 아래에 작게 띄운다.
    @ViewBuilder private var reconnecting: some View {
        if tailnet.session == nil {
            HStack {
                if tailnet.failed {
                    Text("tailnet에 다시 연결하지 못했습니다.")
                    Button("다시 시도") { Task { await tailnet.restart() } }
                } else {
                    ProgressView()
                    Text("재연결 중...")
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            .background(.regularMaterial, in: Capsule())
            .padding()
            .accessibilityElement(children: .combine)
        }
    }

    private func logout() {
        Task {
            do { try await client.logout() } catch { logoutFailed = true } // alert는 VoiceOver가 스스로 읽는다
        }
    }
}
