// 클라이언트 진입점(ADR-028). iOS 앱 창 전체와 macOS 앱 "연결" 탭이 이 하나를 쓴다.
// 상태(페어링한 커넥터·내장 tailnet 노드)·노드 수명·화면 고르기가 모두 여기서 시작한다. 플랫폼 차이는 포그라운드 복귀 처리뿐이다.
import AgentKit
import SwiftUI

/// 클라이언트 한 벌의 상태. 앱 수명 동안 하나만 둔다(App의 @State): 탭 전환 등으로 화면이 다시 만들어져도 노드를 새로 띄우지 않게.
@MainActor
final class AnteeClient {
    let connector = PairedConnector()
    let tailnet = Tailnet()
}

struct ClientRoot: View {
    let client: AnteeClient
    @Environment(\.scenePhase) private var scenePhase
    @State private var wasBackground = false

    var body: some View {
        RootView()
            .environment(client.connector) // 하위 화면이 @Environment(PairedConnector.self)로 꺼내 쓴다(React Context와 비슷)
            .environment(client.tailnet)
            // 처음 보일 때 노드를 띄운다(start는 두 번째부터 아무것도 안 함). macOS에서는 연결 탭을 처음 열 때라,
            // 서버로만 쓰는 맥에는 클라이언트 노드가 생기지 않는다.
            .task { client.tailnet.start() }
            #if os(iOS)
            // 백그라운드에서 돌아오면 노드를 다시 만든다(Tailnet.restart 주석: iOS가 일시정지된 앱의 루프백 리스너를 회수한다).
            // 로그인 전에는 다시 만들지 않는다: 로그인 중 암호 관리자·인증 앱에 다녀오면 로그인 주소가 바뀌고 Safari 시트가 닫혀
            // 처음부터 다시 해야 하기 때문이다(로그인 전에는 세션을 만들지 않아 회수될 루프백 리스너도 없다).
            // macOS 앱은 일시정지되지 않아 리스너가 회수되지 않으므로 다시 만들지 않는다.
            .onChange(of: scenePhase) { _, phase in
                if phase == .background { wasBackground = true }
                if phase == .active, wasBackground {
                    wasBackground = false
                    if client.tailnet.loggedIn { Task { await client.tailnet.restart() } }
                }
            }
            #endif
    }
}
