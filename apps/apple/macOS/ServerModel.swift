// 서버 탭의 상태(ADR-028). 설정 만들기·로컬 소켓은 AgentKit(ServerSetup·LocalConnector), 여기는 LaunchAgent 등록과 화면 상태만 둔다.
import AgentKit
import Foundation
import Observation
import ServiceManagement

@MainActor @Observable
final class ServerModel {
    private(set) var check: ServerSetup.Check
    private(set) var service: SMAppService.Status
    /// 커넥터 상태. nil = 소켓이 응답하지 않음(꺼짐·시작 실패·시작 직후).
    private(set) var state: ServerState?
    /// 마지막으로 만든 페어링 링크(10분·1회용). 화면에만 두고 저장하지 않는다.
    private(set) var link: String?
    private(set) var message: String?
    /// 커넥터가 응답하지 않을 때 보이는 connector.log 끝부분(시작 실패 이유).
    private(set) var logTail = ""

    @ObservationIgnored let setup = ServerSetup()
    /// 앱 번들 Contents/Library/LaunchAgents/com.antee.connector.plist. 등록하면 launchd가 앱 창과 무관하게 띄운다.
    @ObservationIgnored private let agent = SMAppService.agent(plistName: "com.antee.connector.plist")

    init() {
        check = setup.check()
        service = agent.status
    }

    var isOn: Bool { service == .enabled || service == .requiresApproval }

    func refresh() {
        check = setup.check()
        service = agent.status
    }

    /// 사용자가 동의 버튼을 누른 뒤에만 부른다. 실패 문구에 경로·키를 넣지 않는다.
    func createConfig() {
        do {
            try setup.writeConfig()
            message = nil
        } catch {
            message = "설정을 만들지 못했습니다. 아래 상태를 확인하고 다시 시도하세요."
        }
        refresh()
    }

    func setOn(_ on: Bool) {
        do {
            if on {
                try agent.register()
            } else {
                try agent.unregister()
                state = nil
                link = nil
            }
            message = nil
        } catch {
            message = on ? "서버를 켜지 못했습니다. Xcode에서 개인 팀으로 서명해 실행했는지 확인하세요." : "서버를 끄지 못했습니다."
        }
        refresh()
    }

    func openLoginItems() { SMAppService.openSystemSettingsLoginItems() }

    /// 화면이 보이는 동안 2초마다 커넥터 상태를 묻는다(.task가 화면이 사라지면 취소한다).
    func poll() async {
        while !Task.isCancelled {
            refresh()
            if service == .enabled {
                do {
                    state = ServerState(try await LocalConnector.ask("state", socketPath: setup.socketPath))
                    logTail = ""
                } catch {
                    state = nil
                    logTail = Self.tail(of: setup.logURL)
                }
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    func makePairingLink() async {
        do {
            link = try await LocalConnector.ask("pair", socketPath: setup.socketPath).link
            message = nil
        } catch LocalConnectorError.rejected(let reason) {
            message = reason
        } catch {
            message = "커넥터에서 페어링 링크를 받지 못했습니다."
        }
    }

    /// 로그 끝 20줄. 로그는 커넥터가 0600으로 쓰고 키를 넣지 않는다(tailnet 로그인 주소는 들어갈 수 있다).
    private static func tail(of url: URL) -> String {
        guard let text = try? String(contentsOf: url, encoding: .utf8) else { return "" }
        return text.split(separator: "\n", omittingEmptySubsequences: true).suffix(20).joined(separator: "\n")
    }
}
