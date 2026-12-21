#if os(macOS)
import Foundation
import Testing
@testable import AgentKit

/// 테스트마다 빈 UserDefaults 도메인을 쓰고 끝나면 지운다(병렬 테스트끼리 섞이지 않고 디스크에 남지 않게).
private func withDefaults(_ body: (UserDefaults) -> Void) {
    let name = "mac-role-test-\(UUID().uuidString)"
    let d = UserDefaults(suiteName: name)!
    defer { d.removePersistentDomain(forName: name) }
    body(d)
}

/// 맥 앱 첫 실행 역할 선택(ADR-028 온보딩).
@MainActor struct MacRoleTests {
    @Test func noChoiceYetShowsOnboarding() {
        withDefaults { #expect(MacRoleStore(defaults: $0).role == nil) }
    }

    @Test func unknownStoredValueIsTreatedAsNoChoice() {
        withDefaults { d in
            d.set("both", forKey: MacRoleStore.roleKey)
            #expect(MacRoleStore(defaults: d).role == nil)
        }
    }

    @Test func choiceSurvivesRestartAndCanBeChanged() {
        withDefaults { d in
            let store = MacRoleStore(defaults: d)
            store.choose(.server)
            #expect(store.role == .server)
            #expect(MacRoleStore(defaults: d).role == .server) // 앱을 다시 켜도 남는다

            store.choose(.client)
            #expect(MacRoleStore(defaults: d).role == .client)
        }
    }

    @Test func asksToStopServerWhenLeavingRunningServerForClient() {
        withDefaults { d in
            let store = MacRoleStore(defaults: d)
            // 선택 전(온보딩 전 버전에서 서버를 켜 둔 채 업데이트)에도 묻는다
            #expect(store.shouldAskToStopServer(switchingTo: .client, serverOn: true))
            #expect(!store.shouldAskToStopServer(switchingTo: .server, serverOn: true))
            store.choose(.server)
            #expect(store.shouldAskToStopServer(switchingTo: .client, serverOn: true))
            #expect(!store.shouldAskToStopServer(switchingTo: .client, serverOn: false))
            #expect(!store.shouldAskToStopServer(switchingTo: .server, serverOn: true))
            store.choose(.client)
            #expect(!store.shouldAskToStopServer(switchingTo: .server, serverOn: true))
        }
    }

    @Test func failedServerStopKeepsRole() {
        withDefaults { d in
            let store = MacRoleStore(defaults: d)
            store.choose(.server)
            #expect(!store.finishSwitch(to: .client, serverStopped: false))
            #expect(store.role == .server)
            #expect(MacRoleStore(defaults: d).role == .server)

            #expect(store.finishSwitch(to: .client, serverStopped: true))
            #expect(MacRoleStore(defaults: d).role == .client)
        }
    }
}
#endif
