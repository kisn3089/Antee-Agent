// 클라이언트 진입점(ADR-028). iOS 앱 창 전체와 macOS 앱 클라이언트 모드가 이 하나를 쓴다.
// 상태(페어링한 커넥터·내장 tailnet 노드)·노드 수명·화면 고르기가 모두 여기서 시작한다. 플랫폼 차이는 포그라운드 복귀 처리뿐이다.
import AgentKit
import SwiftUI

/// 클라이언트 한 벌의 상태. 앱 수명 동안 하나만 둔다(App의 @State): 역할 전환·창 닫기로 화면이 다시 만들어져도
/// 노드를 새로 띄우지 않고, 대화 기록과 커넥터 스트림도 끊지 않는다.
@MainActor @Observable
final class AnteeClient {
    @ObservationIgnored let connector = PairedConnector()
    @ObservationIgnored let tailnet = Tailnet()
    /// 페어링한 커넥터 하나의 대화 기록·스트림. 페어링 해제·로그아웃 때 새로 만든다(다른 커넥터·계정의 기록이 남지 않게).
    private(set) var chat = ChatStore(defaults: .standard) // 읽음 표시는 이 기기에 남긴다
    @ObservationIgnored private var stream: Task<Void, Never>?
    @ObservationIgnored private var streamSession: URLSession?

    /// 커넥터 스트림을 연다. 세션(노드 재생성마다 바뀜)이 같으면 아무것도 안 한다. 화면이 사라져도 스트림은 계속된다:
    /// 앱 수명의 Task라 역할 전환·창 닫기로 끊기지 않는다. 세션이 바뀌면 이전 스트림을 끊고 이어 받는다(ChatStore가 SSE 순번을 기억).
    func openStream(host: String, session: URLSession?) {
        guard let session, session !== streamSession else { return }
        stream?.cancel()
        streamSession = session
        let chat = chat
        stream = Task { await chat.run(transport: URLSessionTransport(baseURL: URL(string: "https://\(host)/")!, session: session)) }
    }

    func unpair() {
        // 보내지 못한 봉투(soul.apply 전문·답 포함)를 버린다: 이 커넥터를 버렸으니 다음 페어링 커넥터로 가면 안 된다. 로그아웃은 같은 커넥터로 돌아오니 남긴다.
        (try? Outbox(container: Outbox.defaultContainer()))?.removeAll()
        resetChat()
        connector.forget()
    }

    /// 로그아웃이 성공했을 때만 대화 기록을 비운다(실패하면 그대로 두고 던진다).
    func logout() async throws {
        try await tailnet.logout()
        resetChat()
    }

    private func resetChat() {
        chat.threads.forgetSeen()
        stream?.cancel()
        stream = nil
        streamSession = nil
        chat = ChatStore(defaults: .standard)
    }
}

struct ClientRoot: View {
    let client: AnteeClient
    @Environment(\.scenePhase) private var scenePhase
    @State private var wasBackground = false

    var body: some View {
        RootView()
            .environment(client)
            .environment(client.connector) // 하위 화면이 @Environment(PairedConnector.self)로 꺼내 쓴다(React Context와 비슷)
            .environment(client.tailnet)
            // 처음 보일 때 노드를 띄운다(start는 두 번째부터 아무것도 안 함). macOS에서는 클라이언트로 고른 뒤라,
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
