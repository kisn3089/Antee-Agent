// 역할 바꾸기(ADR-028): 온보딩과 설정 창이 함께 쓴다. 클라이언트로 갈 때 이 맥의 서버가 켜져 있으면 끌지 묻는다.
// 판정(묻기·끄기 실패 시 역할 유지)은 AgentKit MacRoleStore, 여기는 대화상자와 SMAppService 호출(ServerModel)만.
import AgentKit
import SwiftUI

private struct RoleSwitch: ViewModifier {
    @Binding var pending: MacRole?
    @Environment(MacRoleStore.self) private var roles
    @Environment(ServerModel.self) private var server

    func body(content: Content) -> some View {
        content.confirmationDialog("이 맥의 서버가 켜져 있습니다", isPresented: .init(get: { pending != nil }, set: { if !$0 { pending = nil } }), titleVisibility: .visible, presenting: pending) { new in
            Button("서버 끄고 바꾸기", role: .destructive) {
                // 끄지 못하면 역할을 그대로 둔다(실패 문구는 ServerModel.message로 보인다).
                roles.finishSwitch(to: new, serverStopped: server.setOn(false))
                pending = nil
            }
            Button("켜 둔 채 바꾸기") {
                roles.choose(new)
                pending = nil
            }
        } message: { _ in
            Text("서버는 창과 무관하게 계속 돕니다. 이 맥의 클라이언트는 같은 맥의 서버에 연결할 수 없습니다.")
        }
    }
}

extension View {
    func roleSwitchDialog(pending: Binding<MacRole?>) -> some View { modifier(RoleSwitch(pending: pending)) }
}

/// 역할 바꾸기 요청. 물어야 하면 pending에 넣어 대화상자를 띄우고, 아니면 바로 바꾼다.
@MainActor func requestRole(_ new: MacRole, roles: MacRoleStore, server: ServerModel, pending: inout MacRole?) {
    server.refresh() // 클라이언트 모드·온보딩에서는 서버 화면이 상태를 갱신하지 않으므로 묻기 전에 새로 본다
    if roles.shouldAskToStopServer(switchingTo: new, serverOn: server.isOn) { pending = new } else { roles.choose(new) }
}
