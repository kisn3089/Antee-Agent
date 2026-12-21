// tailnet 로그인·페어링·연결 화면 고르기. iOS 앱과 macOS 앱(클라이언트 모드)가 함께 쓴다(ADR-028).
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
            // 로그아웃해도 페어링은 잊지 않는다: 같은 계정으로 다시 로그인하면 같은 노드라 QR 없이 이어진다(ADR-025).
            if let host = connector.host {
                ConnectedView(host: host, session: tailnet.session, nodeID: tailnet.nodeID)
            } else {
                PairingView(session: tailnet.session, onLogout: logout)
                    .overlay(alignment: .bottom) { reconnecting }
                    .logoutFailedAlert(isPresented: $logoutFailed)
            }
        } else {
            TailnetLoginView(login: tailnet.login, failed: tailnet.failed, onRetry: { Task { await tailnet.restart() } })
        }
    }

    /// 페어링 화면 아래에 작게 띄운다. 연결 화면은 입력창을 가리지 않게 스스로 자리를 잡는다(ConnectedView).
    @ViewBuilder private var reconnecting: some View {
        if tailnet.session == nil {
            ReconnectingView()
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
                .background(.regularMaterial, in: Capsule())
                .padding()
        }
    }

    private func logout() {
        Task {
            do { try await client.logout() } catch { logoutFailed = true } // alert는 VoiceOver가 스스로 읽는다
        }
    }
}
