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
            // "켜 둔 채 바꾸기"를 했거나 온보딩 전 버전에서 켜 둔 서버: 서버 화면이 안 보이므로 여기서 알리고 끌 수 있게 한다.
            if roles.role == .client, server.isOn {
                Section {
                    LabeledContent("이 맥의 서버", value: "켜짐")
                    Button("서버 끄기") { server.setOn(false) }
                }
            }
            // 여기서 서버 끄기에 실패하면(역할은 그대로) 이유를 보인다.
            if let message = server.message {
                Text(message).foregroundStyle(.red)
            }
        }
        .formStyle(.grouped)
        .frame(width: 440)
        .onAppear { server.refresh() } // 클라이언트 모드에서는 서버 화면이 상태를 갱신하지 않는다
        .roleSwitchDialog(pending: $pending)
    }

    private func request(_ new: MacRole) { requestRole(new, roles: roles, server: server, pending: &pending) }
}
