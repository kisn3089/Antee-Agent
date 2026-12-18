// 앱 진입점. 화면만 둔다: 페어링 상태 저장은 AgentKit의 PairedConnector가 한다(AGENTS.md "공용 로직은 AgentKit").
import AgentKit
import SwiftUI

@main
struct AnteeApp: App {
    // @State: 앱이 살아 있는 동안 같은 인스턴스를 유지한다(SwiftUI가 body를 다시 불러도 새로 만들지 않음).
    @State private var connector = PairedConnector()
    @State private var tailnet = Tailnet()
    @Environment(\.scenePhase) private var scenePhase
    @State private var wasBackground = false

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(connector) // 하위 화면이 @Environment(PairedConnector.self)로 꺼내 쓴다(React Context와 비슷)
                .environment(tailnet)
                .task { tailnet.start() }
        }
        // 백그라운드에서 돌아오면 노드를 다시 만든다(Tailnet.restart 주석). 로그인 전에는 다시 만들지 않는다:
        // 로그인 중 암호 관리자·인증 앱에 다녀오면 로그인 주소가 바뀌고 Safari 시트가 닫혀 처음부터 다시 해야 하기 때문이다
        // (로그인 전에는 세션을 만들지 않아 회수될 루프백 리스너도 없다).
        .onChange(of: scenePhase) { _, phase in
            if phase == .background { wasBackground = true }
            if phase == .active, wasBackground {
                wasBackground = false
                if tailnet.loggedIn { Task { await tailnet.restart() } }
            }
        }
    }
}

/// tailnet 로그인 전 → 로그인 화면, 페어링 전 → 페어링 화면, 후 → 연결 화면. 테마를 넣게 되면 `.preferredColorScheme`은 여기 한 곳에만 건다(DESIGN.md §8.9).
struct RootView: View {
    @Environment(PairedConnector.self) private var connector
    @Environment(Tailnet.self) private var tailnet
    @State private var logoutFailed = false

    var body: some View {
        // "로그인됨"과 "세션 준비됨"을 나눈다: 포그라운드 복귀로 노드를 다시 만드는 동안에도 화면(입력·진행 중 페어링)을 유지한다.
        if tailnet.loggedIn {
            Group {
                // 로그아웃해도 페어링은 잊지 않는다: 같은 계정으로 다시 로그인하면 같은 노드라 QR 없이 이어진다(ADR-025).
                if let host = connector.host {
                    ConnectedView(host: host, session: tailnet.session, nodeID: tailnet.nodeID, onUnpair: connector.forget, onLogout: logout)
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
            do { try await tailnet.logout() } catch { logoutFailed = true } // alert는 VoiceOver가 스스로 읽는다
        }
    }
}
