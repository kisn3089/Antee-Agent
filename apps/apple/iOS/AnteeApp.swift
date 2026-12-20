// iOS 앱 진입점. iOS 앱은 클라이언트 전용이라 공용 클라이언트(Shared/ClientRoot) 하나만 띄운다(ADR-028).
import SwiftUI

@main
struct AnteeApp: App {
    // @State: 앱이 살아 있는 동안 같은 인스턴스를 유지한다(SwiftUI가 body를 다시 불러도 새로 만들지 않음).
    @State private var client = AnteeClient()

    var body: some Scene {
        WindowGroup { ClientRoot(client: client) }
    }
}
