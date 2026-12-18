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
        // 백그라운드에서 돌아오면 노드를 다시 만든다(Tailnet.restart 주석). 앱 안 Safari로 로그인하는 동안은 inactive라 해당 없다.
        .onChange(of: scenePhase) { _, phase in
            if phase == .background { wasBackground = true }
            if phase == .active, wasBackground {
                wasBackground = false
                Task { await tailnet.restart() }
            }
        }
    }
}

/// tailnet 로그인 전 → 로그인 화면, 페어링 전 → 페어링 화면, 후 → 연결 화면. 테마를 넣게 되면 `.preferredColorScheme`은 여기 한 곳에만 건다(DESIGN.md §8.9).
struct RootView: View {
    @Environment(PairedConnector.self) private var connector
    @Environment(Tailnet.self) private var tailnet

    var body: some View {
        if let session = tailnet.session {
            if let host = connector.host {
                // 로그아웃하면 노드가 새로 생겨 StableNodeID가 바뀌므로 커넥터의 페어링 기록과 맞지 않는다. 페어링도 함께 잊는다.
                ConnectedView(host: host, onUnpair: connector.forget, onLogout: {
                    connector.forget()
                    Task { await tailnet.logout() }
                })
            } else {
                PairingView(session: session)
            }
        } else {
            TailnetLoginView(login: tailnet.login, failed: tailnet.failed, onRetry: { Task { await tailnet.restart() } })
        }
    }
}
