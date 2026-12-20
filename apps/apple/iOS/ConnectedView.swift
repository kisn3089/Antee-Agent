// 페어링 뒤 화면. 저장된 host만 믿지 않고 hello → welcome으로 실제 연결을 확인해 보인다.
// 연결되면 에이전트 목록(Shared/AgentListSection)을 보이고, 누르면 대화 화면으로 간다.
import AgentKit
import SwiftUI

struct ConnectedView: View {
    let host: String
    /// 내장 노드 세션(Tailnet.session). 노드를 다시 만들 때마다 바뀌고, 바뀔 때마다 다시 확인한다. nil이면 다시 연결 중.
    let session: URLSession?
    /// 이 기기의 StableNodeID. 커넥터 `devices.json`의 `nodeId`와 대조용으로 보인다.
    let nodeID: String?
    let onUnpair: () -> Void
    let onLogout: () -> Void
    @Environment(PairedConnector.self) private var connector
    @State private var confirming = false
    @State private var confirmingLogout = false
    @State private var check = Check.checking
    /// "다시 시도"가 올린다. 세션과 함께 .task(id:)의 키라, 바뀌면 이전 확인을 취소하고 새로 한 번만 보낸다.
    @State private var attempt = 0
    /// 대화 기록·스트림. 페어링이 유지되는 동안(이 화면이 있는 동안) 하나를 쓴다.
    @State private var chat = ChatStore()

    enum Check: Equatable {
        case checking
        case connected(version: String, agents: Int)
        case unregistered // 403: 커넥터 기기 목록에 이 노드가 없다(다른 계정으로 로그인 등)
        case unreachable // 연결 실패·시간 초과·5xx
        case incompatible // 421·404 등(주소·버전 불일치), 400·422(hello 거절), welcome이 아닌 2xx
    }

    /// .task(id:)의 키. URLSession은 NSObject라 ==가 같은 객체인지 비교한다(세션 정체성).
    private struct CheckKey: Equatable {
        let session: URLSession?
        let attempt: Int
    }

    var body: some View {
        NavigationStack {
            List {
                Section("커넥터") {
                    LabeledContent("주소", value: host)
                        .textSelection(.enabled)
                    switch check {
                    case .checking:
                        ProgressView("연결 확인 중...")
                    case .connected(let version, let agents):
                        LabeledContent("상태", value: "연결됨")
                        LabeledContent("커넥터 버전", value: version)
                        LabeledContent("에이전트", value: "\(agents)개")
                    case .unregistered:
                        Text("이 기기가 등록되지 않음").foregroundStyle(.red)
                        Text("커넥터가 이 기기를 알지 못합니다. 다른 tailnet 계정으로 로그인했거나 커넥터에서 기기가 지워졌을 수 있습니다. 같은 계정으로 다시 로그인하거나 새 QR로 다시 페어링하세요.")
                            .font(.footnote).foregroundStyle(.secondary)
                        Button("tailnet 로그아웃 (다른 계정으로 로그인)", action: onLogout)
                        // 403만으로 자동 삭제하지 않는다. 사용자가 확인 대화상자에서 고를 때만 잊는다.
                        Button("페어링 해제하고 새 QR로 페어링", role: .destructive) { confirming = true }
                    case .unreachable:
                        Text("커넥터에 닿지 못함").foregroundStyle(.red)
                        Text("맥과 커넥터가 켜져 있고 같은 tailnet에 있는지 확인하세요.")
                            .font(.footnote).foregroundStyle(.secondary)
                        Button("다시 시도") { attempt += 1 }
                    case .incompatible:
                        Text("커넥터 주소나 버전이 맞지 않습니다. 다시 페어링하거나 앱·커넥터를 업데이트하세요.")
                            .foregroundStyle(.red)
                        Button("다시 시도") { attempt += 1 }
                    }
                    if let nodeID {
                        LabeledContent("이 기기 ID", value: nodeID)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .textSelection(.enabled)
                    }
                }
                if case .connected = check { AgentListSection() }
                Section {
                    Button("페어링 해제", role: .destructive) { confirming = true }
                } footer: {
                    Text("이 기기에서만 잊습니다. 커넥터의 기기 목록에서는 지워지지 않습니다.")
                }
                Section {
                    Button("tailnet 로그아웃", role: .destructive) { confirmingLogout = true }
                } footer: {
                    Text("다시 로그인하기 전까지 커넥터에 연결하지 않습니다. 같은 계정으로 다시 로그인하면 이 기기와 페어링이 그대로 이어집니다.")
                }
            }
            .navigationTitle("Antee")
            .confirmationDialog("이 커넥터와의 페어링을 해제할까요?", isPresented: $confirming, titleVisibility: .visible) {
                Button("페어링 해제", role: .destructive, action: onUnpair)
            }
            .confirmationDialog("tailnet에서 로그아웃할까요?", isPresented: $confirmingLogout, titleVisibility: .visible) {
                Button("로그아웃", role: .destructive, action: onLogout)
            }
            // .task(id:): 화면이 뜰 때와 id(세션·시도 횟수)가 바뀔 때마다 실행하고, 바뀌거나 화면이 사라지면 이전 작업을 취소한다
            // (useEffect + 의존성 배열과 비슷). 포그라운드 복귀·노드 재생성은 세션을 새로 만들므로 여기서 함께 다시 확인된다.
            .task(id: CheckKey(session: session, attempt: attempt)) { await verify() }
            // 커넥터 스트림. 세션이 바뀌면 이전 스트림을 끊고 새 세션으로 이어 받는다(ChatStore가 SSE 순번을 기억).
            .task(id: session) {
                guard let session else { return }
                await chat.run(transport: URLSessionTransport(baseURL: URL(string: "https://\(host)/")!, session: session))
            }
        }
        .environment(chat) // 대화 화면(NavigationLink 목적지)까지 전달된다
    }

    /// 인증된 요청 하나(hello)로 실제 연결을 확인한다. 커넥터는 hello를 저장하지 않고 매번 답한다(PROTOCOL.md §2).
    private func verify() async {
        // 다시 연결 중이면 이전 결과를 그대로 둔다(아래 "재연결 중..." 오버레이와 스피너가 겹치지 않게).
        guard let session else { return }
        check = .checking
        // deviceId: 참고용. 커넥터는 WhoIs로 식별하고 이 값은 무시한다.
        let hello = Antee.Hello(appVersion: Self.appVersion, deviceId: nodeID ?? "unknown")
        do {
            let welcome = try await connector.hello(hello, session: session)
            guard !Task.isCancelled else { return } // 세션이 바뀐 뒤 도착한 옛 응답은 버린다
            check = .connected(version: welcome.connectorVersion, agents: welcome.agents.count)
        } catch {
            // 세션이 바뀌어 취소된 옛 확인이 새 결과를 덮지 않게(invalidateAndCancel은 URLError로 올 수 있어 Task 상태로 본다).
            if Task.isCancelled || error is CancellationError { return }
            // 화면 Text만 바뀌면 VoiceOver가 알리지 않아 직접 읽어 준다.
            switch error as? ConnectorError {
            case .forbidden?:
                check = .unregistered
                AccessibilityNotification.Announcement("이 기기가 커넥터에 등록되지 않았습니다.").post()
            case .misconfigured?, .rejected?, .invalidResponse?:
                check = .incompatible
                AccessibilityNotification.Announcement("커넥터 주소나 버전이 맞지 않습니다.").post()
            case .unavailable?, nil: // nil: 계약 밖 에러는 연결 실패로 본다
                check = .unreachable
                AccessibilityNotification.Announcement("커넥터에 닿지 못했습니다.").post()
            }
        }
    }

    private static var appVersion: String { Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0" }
}

#Preview("라이트") {
    ConnectedView(host: "mac-mini.tail1234.ts.net", session: nil, nodeID: "nABC123CNTRL", onUnpair: {}, onLogout: {})
        .environment(PairedConnector(defaults: UserDefaults(suiteName: "preview")!))
}
#Preview("다크") {
    ConnectedView(host: "mac-mini.tail1234.ts.net", session: nil, nodeID: "nABC123CNTRL", onUnpair: {}, onLogout: {})
        .environment(PairedConnector(defaults: UserDefaults(suiteName: "preview")!))
        .preferredColorScheme(.dark)
}
