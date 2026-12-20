// macOS 앱 진입점(ADR-028). 한 앱에 두 역할을 나눠 둔다:
// - 서버: 이 맥에서 커넥터를 켠다(에이전트가 이 맥에서 돈다). 맥미니에서는 에이전트 계정(antee)에서 쓴다.
// - 연결: 다른 맥의 서버에 페어링해 붙는 클라이언트. 화면은 iOS와 같은 Shared/를 쓴다.
// 메뉴바 상주는 후속 작업이다(지금은 일반 창 앱).
import AgentKit
import SwiftUI

@main
struct AnteeMacApp: App {
    @State private var connector = PairedConnector()
    @State private var tailnet = Tailnet()
    @State private var server = ServerModel()

    var body: some Scene {
        WindowGroup {
            TabView {
                ServerView()
                    .environment(server)
                    .tabItem { Label("서버", systemImage: "server.rack") }
                ClientView()
                    .environment(connector)
                    .environment(tailnet)
                    .tabItem { Label("연결", systemImage: "link") }
            }
            .frame(minWidth: 520, minHeight: 560)
        }
    }
}

/// 클라이언트 역할. 연결 탭을 처음 열 때 이 앱의 tailnet 노드를 띄운다: 서버로만 쓰는 맥(맥미니)에서는 클라이언트 노드를 만들지 않는다.
/// iOS와 달리 백그라운드에서 루프백 리스너가 회수되지 않아 노드를 다시 만들지 않는다.
private struct ClientView: View {
    @Environment(Tailnet.self) private var tailnet

    var body: some View {
        RootView().task { tailnet.start() }
    }
}
