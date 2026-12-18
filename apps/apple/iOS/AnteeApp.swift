// 앱 진입점. 화면만 둔다: 페어링 상태 저장은 AgentKit의 PairedConnector가 한다(AGENTS.md "공용 로직은 AgentKit").
import AgentKit
import SwiftUI

@main
struct AnteeApp: App {
    // @State: 앱이 살아 있는 동안 같은 인스턴스를 유지한다(SwiftUI가 body를 다시 불러도 새로 만들지 않음).
    @State private var connector = PairedConnector()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(connector) // 하위 화면이 @Environment(PairedConnector.self)로 꺼내 쓴다(React Context와 비슷)
        }
    }
}

/// 페어링 전 → 페어링 화면, 후 → 연결 화면. 테마를 넣게 되면 `.preferredColorScheme`은 여기 한 곳에만 건다(DESIGN.md §8.9).
struct RootView: View {
    @Environment(PairedConnector.self) private var connector

    var body: some View {
        if let host = connector.host {
            ConnectedView(host: host, onUnpair: connector.forget)
        } else {
            PairingView()
        }
    }
}
