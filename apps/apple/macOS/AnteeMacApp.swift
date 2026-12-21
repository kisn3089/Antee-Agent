// macOS 앱 진입점(ADR-028). 한 앱에 두 역할을 두고 처음 실행 때 하나를 고른다(온보딩). 고른 역할의 흐름만 보인다:
// - 서버: 이 맥에서 커넥터를 켠다(에이전트가 이 맥에서 돈다). 맥미니에서는 에이전트 계정(antee)에서 쓴다.
// - 클라이언트: 다른 맥의 서버에 페어링해 붙는다. iOS 앱과 같은 Shared/ClientRoot를 쓴다(macOS 전용 클라이언트 코드 없음).
// 역할은 설정(⌘,)에서 바꾼다. 메뉴바 상주는 후속 작업이다(지금은 일반 창 앱).
import AgentKit
import SwiftUI

@main
struct AnteeMacApp: App {
    @State private var client = AnteeClient()
    @State private var server = ServerModel()
    @State private var roles = MacRoleStore()

    var body: some Scene {
        // 창 하나(Window): WindowGroup이면 ⌘N마다 창이 늘고 창마다 화면 상태가 생긴다. 창을 닫았다 다시 열어도 App의 상태가 남는다.
        Window("Antee", id: "main") {
            MacRootView(client: client)
                .environment(roles)
                .environment(server)
                .frame(minWidth: 640, minHeight: 560)
        }
        Settings {
            MacSettingsView()
                .environment(roles)
                .environment(server)
        }
    }
}

/// 역할로 창 내용을 고른다. 선택 전 → 온보딩, 서버 → 서버 화면, 클라이언트 → iOS 앱과 같은 클라이언트(Shared/).
private struct MacRootView: View {
    let client: AnteeClient
    @Environment(MacRoleStore.self) private var roles
    @Environment(ServerModel.self) private var server
    @State private var pending: MacRole?

    var body: some View {
        switch roles.role {
        case nil:
            // 온보딩 전 버전에서 서버를 켜 둔 맥이 "서버에 연결"을 고르면 끌지 묻는다(MacRoleStore.shouldAskToStopServer).
            OnboardingView { requestRole($0, roles: roles, server: server, pending: &pending) }
                .roleSwitchDialog(pending: $pending)
        case .server: ServerView()
        // ClientRoot가 처음 보일 때만 내장 노드를 띄우므로 서버로 고른 맥에는 클라이언트 노드가 생기지 않는다.
        case .client: ClientRoot(client: client)
        }
    }
}
