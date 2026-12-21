// macOS 설정 창(⌘,): 이 맥의 역할(서버·클라이언트) 바꾸기(ADR-028 온보딩). 바꿔도 키·페어링·대화 기록·커넥터 설정은 지우지 않는다.
import AgentKit
import SwiftUI

struct MacSettingsView: View {
    @Environment(MacRoleStore.self) private var roles
    @Environment(ServerModel.self) private var server
    @State private var pending: MacRole?

    var body: some View {
        Form {
            Section {
                Picker("이 맥의 역할", selection: .init(get: { roles.role }, set: { $0.map(request) })) {
                    Text("서버").tag(MacRole?.some(.server))
                    Text("클라이언트 (서버에 연결)").tag(MacRole?.some(.client))
                }
                .pickerStyle(.radioGroup)
            } footer: {
                Text("바꿔도 Hermes 키·커넥터 설정·페어링·대화 기록은 지우지 않습니다. 화면만 바뀝니다.")
            }
        }
        .formStyle(.grouped)
        .frame(width: 440)
        .onAppear { server.refresh() } // 클라이언트 모드에서는 서버 화면이 상태를 갱신하지 않는다
        .confirmationDialog("이 맥의 서버가 켜져 있습니다", isPresented: .init(get: { pending != nil }, set: { if !$0 { pending = nil } }), titleVisibility: .visible) {
            Button("서버 끄고 바꾸기", role: .destructive) {
                server.setOn(false)
                // 끄지 못하면 역할을 그대로 둔다(실패 문구는 서버 화면에 보인다).
                if server.isOn { pending = nil } else { switchTo(.client) }
            }
            Button("켜 둔 채 바꾸기") { switchTo(.client) }
        } message: {
            Text("서버는 창과 무관하게 계속 돕니다. 이 맥의 클라이언트는 같은 맥의 서버에 연결할 수 없습니다.")
        }
    }

    private func request(_ new: MacRole) {
        if roles.shouldAskToStopServer(switchingTo: new, serverOn: server.isOn) { pending = new } else { switchTo(new) }
    }

    private func switchTo(_ new: MacRole) {
        pending = nil
        roles.choose(new)
    }
}
