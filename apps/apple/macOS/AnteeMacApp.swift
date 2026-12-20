// macOS 앱 진입점(ADR-028). 한 앱에 두 역할을 나눠 둔다:
// - 서버: 이 맥에서 커넥터를 켠다(에이전트가 이 맥에서 돈다). 맥미니에서는 에이전트 계정(antee)에서 쓴다.
// - 연결: 다른 맥의 서버에 페어링해 붙는 클라이언트. iOS 앱과 같은 Shared/ClientRoot를 쓴다(macOS 전용 클라이언트 코드 없음).
// 메뉴바 상주는 후속 작업이다(지금은 일반 창 앱).
import SwiftUI

@main
struct AnteeMacApp: App {
    @State private var client = AnteeClient()
    @State private var server = ServerModel()

    var body: some Scene {
        WindowGroup {
            TabView {
                ServerView()
                    .environment(server)
                    .tabItem { Label("서버", systemImage: "server.rack") }
                ClientRoot(client: client) // iOS 앱과 같은 클라이언트(Shared/)
                    .tabItem { Label("연결", systemImage: "link") }
            }
            .frame(minWidth: 520, minHeight: 560)
        }
    }
}
