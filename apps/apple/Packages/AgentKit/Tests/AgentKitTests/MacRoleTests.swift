#if os(macOS)
import Foundation
import Testing
@testable import AgentKit

private func freshDefaults() -> UserDefaults { UserDefaults(suiteName: "mac-role-test-\(UUID().uuidString)")! }

/// 맥 앱 첫 실행 역할 선택(ADR-028 온보딩).
@MainActor struct MacRoleTests {
    @Test func noChoiceYetShowsOnboarding() {
        #expect(MacRoleStore(defaults: freshDefaults()).role == nil)
    }

    @Test func unknownStoredValueIsTreatedAsNoChoice() {
        let d = freshDefaults()
        d.set("both", forKey: MacRoleStore.roleKey)
        #expect(MacRoleStore(defaults: d).role == nil)
    }

    @Test func choiceSurvivesRestartAndCanBeChanged() {
        let d = freshDefaults()
        let store = MacRoleStore(defaults: d)
        store.choose(.server)
        #expect(store.role == .server)
        #expect(MacRoleStore(defaults: d).role == .server) // 앱을 다시 켜도 남는다

        store.choose(.client)
        #expect(MacRoleStore(defaults: d).role == .client)
    }

    @Test func asksToStopServerOnlyWhenLeavingRunningServer() {
        let store = MacRoleStore(defaults: freshDefaults())
        #expect(!store.shouldAskToStopServer(switchingTo: .client, serverOn: true)) // 선택 전(온보딩)에는 묻지 않는다
        store.choose(.server)
        #expect(store.shouldAskToStopServer(switchingTo: .client, serverOn: true))
        #expect(!store.shouldAskToStopServer(switchingTo: .client, serverOn: false))
        #expect(!store.shouldAskToStopServer(switchingTo: .server, serverOn: true))
        store.choose(.client)
        #expect(!store.shouldAskToStopServer(switchingTo: .server, serverOn: true))
    }
}
#endif
