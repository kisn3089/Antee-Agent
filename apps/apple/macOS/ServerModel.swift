// 서버 화면의 상태(ADR-028). 설정 만들기·로컬 소켓은 AgentKit(ServerSetup·LocalConnector), 여기는 LaunchAgent 등록과 화면 상태만 둔다.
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
    /// QR을 띄운 뒤 새 기기가 페어링되면 true. QR 대신 "다음 할 일"을 보인다.
    private(set) var justPaired = false
    /// QR을 만들 때의 페어링 기기 수. 이보다 늘면 그 QR로 페어링된 것으로 본다.
    /// shortcut: 이미 페어링한 기기가 다시 페어링하면 수가 그대로라 알아채지 못한다(QR은 남고 토큰은 이미 쓰임). 필요해지면 로컬 소켓 state에 마지막 페어링 시각을 넣는다.
    @ObservationIgnored private var devicesAtLink: Int?
    private(set) var message: String?
    /// 커넥터가 응답하지 않을 때 보이는 connector.log 끝부분(시작 실패 이유).
    private(set) var logTail = ""
    /// 새 버전 커넥터로 다시 띄우는 중(해제를 기다리는 몇 초). 그동안 토글·폴링이 끼어들지 않게 막는다.
    private(set) var restarting = false

    @ObservationIgnored let setup = ServerSetup()
    /// 앱 번들 Contents/Library/LaunchAgents/com.antee.connector.plist. 등록하면 launchd가 앱 창과 무관하게 띄운다.
    @ObservationIgnored private let agent = SMAppService.agent(plistName: "com.antee.connector.plist")
    @ObservationIgnored private let stamp = ConnectorStamp()
    @ObservationIgnored private let binary = Bundle.main.url(forAuxiliaryExecutable: "connector")

    init() {
        check = setup.check()
        service = agent.status
        Task { await restartIfUpdated() }
    }

    /// 앱을 새로 설치해 번들 커넥터가 바뀌었으면 LaunchAgent를 해제·재등록해 새 바이너리로 다시 띄운다(다시 register만 하면 옛 프로세스가 남는다).
    private func restartIfUpdated() async {
        let current = binary.flatMap(ConnectorStamp.of)
        guard stamp.needsRestart(enabled: agent.status == .enabled, current: current) else { return }
        restarting = true
        defer { restarting = false; refresh() }
        do {
            try await agent.unregister() // async 판: 해제가 끝난 뒤 돌아온다(동기 판은 끝나기 전에 돌아와 register와 겹칠 수 있다)
        } catch {
            message = "새 버전 커넥터로 다시 시작하지 못했습니다. 서버를 껐다 켜 보세요."
            return
        }
        do {
            try agent.register()
            stamp.save(current)
            message = nil
        } catch {
            message = "새 버전 커넥터를 켜지 못해 서버가 꺼졌습니다. 서버 켜기를 다시 눌러 주세요." // 해제는 됐으니 토글은 꺼짐으로 보인다
        }
    }

    var isOn: Bool { service == .enabled || service == .requiresApproval }

    /// 화면이 뜰 때와 "다시 확인"·설정·토글 뒤에만 부른다(.env를 읽으므로 2초 폴링에는 넣지 않는다).
    func refresh() {
        check = setup.check()
        if !restarting { service = agent.status } // 재시작 중에는 잠깐 해제된 상태를 보이지 않는다
    }

    /// 사용자가 동의 버튼을 누른 뒤에만 부른다. 실패 문구에 경로·키를 넣지 않는다.
    func createConfig() {
        do {
            try setup.writeConfig()
            message = nil
        } catch ServerSetup.SetupError.keyFileExists {
            message = "~/.antee/secrets/hermes.key가 이미 있고 지금 Hermes 키와 다릅니다. 덮어쓰지 않았습니다. 그 파일을 확인한 뒤 다시 시도하세요."
        } catch ServerSetup.SetupError.alreadyConfigured {
            message = nil // 다른 쪽이 먼저 만들었다. 아래 refresh가 "설정됨"으로 바꾼다
        } catch {
            message = "설정을 만들지 못했습니다. 아래 상태를 확인하고 다시 시도하세요."
        }
        refresh()
    }

    /// 성공하면 true. 결과는 register/unregister가 던졌는지로만 본다: 직후 `agent.status`는 늦게 반영될 수 있어 성공을 실패로 볼 수 있다.
    @discardableResult
    func setOn(_ on: Bool) -> Bool {
        guard !restarting else {
            message = "새 버전 커넥터로 다시 시작하는 중입니다. 잠시 뒤 다시 시도하세요."
            return false
        }
        defer { refresh() }
        do {
            if on {
                try agent.register()
                stamp.save(binary.flatMap(ConnectorStamp.of))
            } else {
                try agent.unregister()
                state = nil
                link = nil
                justPaired = false
                devicesAtLink = nil
            }
            message = nil
            return true
        } catch {
            message = on ? "서버를 켜지 못했습니다. Xcode에서 개인 팀으로 서명해 실행했는지 확인하세요." : "서버를 끄지 못했습니다."
            return false
        }
    }

    func openLoginItems() { SMAppService.openSystemSettingsLoginItems() }

    /// 화면이 보이는 동안 2초마다 커넥터 상태를 묻는다(.task가 화면이 사라지면 취소한다).
    func poll() async {
        refresh()
        while !Task.isCancelled {
            if !restarting { service = agent.status }
            if service == .enabled {
                do {
                    state = ServerState(try await LocalConnector.ask("state", socketPath: setup.socketPath))
                    logTail = ""
                    if case .running(_, let devices)? = state, let before = devicesAtLink, devices > before {
                        link = nil // 1회용 토큰은 이미 쓰였다
                        devicesAtLink = nil
                        justPaired = true
                    }
                } catch {
                    state = nil
                    logTail = await Self.tail(of: setup.logURL)
                }
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    func makePairingLink() async {
        do {
            // 기준 기기 수는 토큰을 받기 전에 새로 묻는다(2초 폴링 값은 방금 끝난 페어링을 아직 모를 수 있다).
            let before = try? await LocalConnector.ask("state", socketPath: setup.socketPath)
            link = try await LocalConnector.ask("pair", socketPath: setup.socketPath).link
            if let before, case .running(_, let devices) = ServerState(before) { devicesAtLink = devices } else { devicesAtLink = nil }
            justPaired = false
            message = nil
        } catch LocalConnectorError.rejected(let reason) {
            message = reason
        } catch {
            message = "커넥터에서 페어링 링크를 받지 못했습니다."
        }
    }

    /// 로그 끝 8KB 안의 마지막 20줄. 파일 읽기는 메인 스레드 밖(detached)에서 한다.
    /// 로그는 커넥터가 0600으로 쓰고 키를 넣지 않는다(tailnet 로그인 주소는 들어갈 수 있다).
    private static func tail(of url: URL) async -> String {
        await Task.detached {
            guard let h = try? FileHandle(forReadingFrom: url) else { return "" }
            defer { try? h.close() }
            guard let end = try? h.seekToEnd() else { return "" }
            try? h.seek(toOffset: end > 8192 ? end - 8192 : 0)
            let text = String(decoding: (try? h.readToEnd()) ?? Data(), as: UTF8.self)
            return text.split(separator: "\n", omittingEmptySubsequences: true).suffix(20).joined(separator: "\n")
        }.value
    }
}
