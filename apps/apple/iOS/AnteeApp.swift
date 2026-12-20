// iOS 앱 진입점. 화면만 둔다: 페어링 상태 저장은 AgentKit의 PairedConnector가 한다(AGENTS.md "공용 로직은 AgentKit").
// 화면(RootView 아래)은 macOS 앱과 함께 쓰는 Shared/에 있다(ADR-028).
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
