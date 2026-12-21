// 페어링 화면: QR 스캔 또는 링크 붙여넣기 → host 확인 → POST /v1/pair (PROTOCOL.md §2 "페어링").
// macOS(ADR-028)는 카메라 스캔 없이 링크 붙여넣기만 한다. 서버 맥 화면에서 링크를 복사해 온다.
import AgentKit
import SwiftUI
#if os(iOS)
import AVFoundation
import VisionKit
#endif

struct PairingView: View {
    /// 내장 tailnet 노드를 거치는 세션(Tailnet.session). 시스템 Tailscale이 켜져 있어도 그쪽으로 보내지 않는다. nil이면 다시 연결 중.
    let session: URLSession?
    /// 다른 계정으로 로그인해 403을 받았을 때 계정을 바꿀 길(연결 화면은 페어링 뒤에야 보인다).
    let onLogout: () -> Void
    @Environment(PairedConnector.self) private var connector
    @Environment(\.openURL) private var openURL
    @State private var pasted = ""
    #if os(iOS)
    /// 사용자가 "카메라로 스캔"을 누른 뒤에만 스캐너를 띄운다(권한도 그때 묻는다).
    @State private var scanning = false
    /// 설정 앱에서 카메라 권한을 바꾸면 iOS가 앱을 종료하므로, 시작할 때 한 번 읽은 값이 계속 맞다.
    @State private var camera = AVCaptureDevice.authorizationStatus(for: .video)
    #endif
    /// 확인을 기다리는 링크. PairingLink는 토큰을 description·dump에서 가리므로 화면 상태에 두어도 로그로 새지 않는다.
    @State private var pending: PairingLink?
    @State private var pairing = false
    @State private var message: String?

    var body: some View {
        NavigationStack {
            Form {
                #if os(iOS)
                Section {
                    if !DataScannerViewController.isSupported { // A12 미만 기기·시뮬레이터
                        Text("이 기기에서는 카메라로 QR을 읽을 수 없습니다. 아래에 링크를 붙여 넣으세요.")
                            .foregroundStyle(.secondary)
                    } else if camera == .denied || camera == .restricted {
                        Text("카메라 권한이 꺼져 있습니다. 설정에서 허용하거나 아래에 링크를 붙여 넣으세요.")
                            .foregroundStyle(.secondary)
                        Button("설정에서 카메라 허용") { openURL(URL(string: UIApplication.openSettingsURLString)!) }
                    } else if scanning && DataScannerViewController.isAvailable {
                        QRScannerView(onScan: accept)
                            .frame(height: 280)
                            .listRowInsets(EdgeInsets())
                            .accessibilityLabel("페어링 QR 스캐너")
                    } else {
                        Button("카메라로 스캔") { Task { await startCamera() } }
                    }
                } header: {
                    Text("QR 스캔")
                } footer: {
                    Text("서버 맥의 Antee 앱(서버 → 페어링 QR 만들기)이나 `connector pair`가 보여 주는 QR을 비춥니다. 10분 동안 한 번만 쓸 수 있습니다.")
                }
                #endif

                Section {
                    TextField("antee://pair?…", text: $pasted, axis: .vertical)
                        // 키보드가 토큰을 학습·자동 수정하지 않게 한다.
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        .keyboardType(.URL)
                        #endif
                        .autocorrectionDisabled()
                        // 고친 글자에 지난 시도의 오류를 남기지 않는다. 비울 때는 그대로: 페어링 실패가 칸을 비우며 띄운 오류를 지우지 않게
                        .onChange(of: pasted) { _, new in if !new.isEmpty { message = nil } }
                    Button("다음") { accept(pasted) }
                        .disabled(pasted.isEmpty)
                } header: {
                    #if os(iOS)
                    Text("또는 링크 붙여넣기")
                    #else
                    Text("페어링 링크 붙여넣기")
                    #endif
                } footer: {
                    #if os(macOS)
                    Text("서버 맥의 Antee 앱에서 서버 → 페어링 QR 만들기 → 링크 복사. 10분 동안 한 번만 쓸 수 있습니다.")
                    #endif
                }

                if pairing {
                    ProgressView("페어링 중...")
                }
                if let message {
                    Text(message).foregroundStyle(.red)
                }
            }
            .formStyle(.grouped) // macOS 기본(columns)은 라벨을 왼쪽 칸에 따로 둬 링크 칸·문구가 어긋난다
            .navigationTitle("커넥터 연결")
            .toolbar {
                Button("tailnet 로그아웃", action: onLogout)
            }
            .disabled(pairing)
            .alert("이 커넥터와 페어링할까요?", isPresented: .init(get: { pending != nil }, set: { if !$0 { pending = nil } }), presenting: pending) { link in
                Button("페어링") { pair(link) }
                Button("취소", role: .cancel) {}
            } message: { link in
                // 내가 띄운 커넥터가 맞는지 사용자가 확인한다(PairingLink 주석의 요구).
                Text(link.host)
            }
        }
    }

    /// QR·붙여넣기 공용. 모양 검사는 PairingLink가 한다(`*.ts.net`만, 토큰 글자 제한).
    private func accept(_ text: String) {
        guard pending == nil, !pairing else { return } // 스캐너는 같은 QR을 계속 알려 오므로 확인 중에는 무시
        guard let link = PairingLink(pasted: text) else {
            show("Antee 페어링 링크가 아닙니다.")
            return
        }
        message = nil
        pending = link
    }

    private func pair(_ link: PairingLink) {
        guard let session else { return show("tailnet에 다시 연결하는 중입니다. 잠시 뒤 다시 시도하세요.") }
        pairing = true
        // Task { }: 버튼 동작(동기)에서 비동기 작업을 시작한다. 이 뷰가 @MainActor라 Task 안도 메인 스레드에서 상태를 바꾼다.
        Task {
            defer { pairing = false }
            do {
                try await connector.pair(link, session: session) // 성공하면 RootView가 연결 화면으로 바뀐다
            } catch {
                pasted = ""
                show(Self.describe(error))
            }
        }
    }

    /// 오류 문구를 화면에 두고 VoiceOver에도 읽어 준다(화면의 Text만 바뀌면 VoiceOver는 알리지 않는다).
    private func show(_ text: String) {
        message = text
        AccessibilityNotification.Announcement(text).post()
    }

    #if os(iOS)
    private func startCamera() async {
        if camera == .notDetermined {
            _ = await AVCaptureDevice.requestAccess(for: .video)
            camera = AVCaptureDevice.authorizationStatus(for: .video)
        }
        scanning = camera == .authorized
    }
    #endif

    /// 페어링(POST /v1/pair) 오류 문구. 분류는 ConnectionCheck(helloError:)와 비슷하지만 문구·안내가 달라 따로 둔다.
    private static func describe(_ error: any Error) -> String {
        switch error as? ConnectorError {
        case .forbidden?: "커넥터가 거절했습니다. QR이 만료됐거나 이미 썼거나, 이 앱에 로그인한 tailnet 계정이 커넥터에서 허용되지 않았습니다. 맥에서 새 QR을 만들거나 커넥터의 허용 사용자를 확인하세요."
        case .unavailable?: "커넥터에 닿지 못했습니다. 맥과 커넥터가 켜져 있고 같은 tailnet에 있는지 확인하고 다시 시도하세요."
        default: "페어링하지 못했습니다. 새 QR로 다시 시도하세요."
        }
    }
}

#if os(iOS)
/// VisionKit의 데이터 스캐너를 SwiftUI에 끼운다. 카메라 미리보기·초점·QR 인식을 시스템이 해 주어 AVFoundation 직접 구성보다 코드가 적다.
/// UIViewControllerRepresentable: UIKit 화면을 SwiftUI 뷰로 감싸는 공식 어댑터.
private struct QRScannerView: UIViewControllerRepresentable {
    let onScan: (String) -> Void

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let vc = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])], isHighlightingEnabled: true)
        vc.delegate = context.coordinator
        return vc
    }

    /// 화면에 붙은 뒤 불리는 여기서 시작한다(makeUIViewController 시점엔 아직 창에 없어 시작이 실패할 수 있다).
    func updateUIViewController(_ vc: DataScannerViewController, context: Context) {
        context.coordinator.onScan = onScan
        if !vc.isScanning { try? vc.startScanning() } // 실패해도 붙여넣기 경로가 남는다
    }

    static func dismantleUIViewController(_ vc: DataScannerViewController, coordinator: Coordinator) {
        vc.stopScanning()
    }

    func makeCoordinator() -> Coordinator { Coordinator(onScan: onScan) }

    /// UIKit 델리게이트를 받는 객체(SwiftUI 구조체는 델리게이트가 될 수 없어 클래스로 둔다).
    @MainActor final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        var onScan: (String) -> Void
        init(onScan: @escaping (String) -> Void) { self.onScan = onScan }

        func dataScanner(_ dataScanner: DataScannerViewController, didAdd addedItems: [RecognizedItem], allItems: [RecognizedItem]) {
            report(addedItems)
        }

        /// didAdd는 새로 보인 QR에만 온다. 확인 알림을 취소한 뒤 같은 QR을 계속 비추면 여기로 와서 다시 확인을 띄운다
        /// (확인·페어링 중 중복은 PairingView.accept가 막는다).
        func dataScanner(_ dataScanner: DataScannerViewController, didUpdate updatedItems: [RecognizedItem], allItems: [RecognizedItem]) {
            report(updatedItems)
        }

        private func report(_ items: [RecognizedItem]) {
            for case .barcode(let code) in items {
                if let text = code.payloadStringValue { onScan(text) }
            }
        }
    }
}

#endif

#Preview("라이트") { PairingView(session: nil, onLogout: {}).environment(PairedConnector(defaults: UserDefaults(suiteName: "preview")!)) }
#Preview("다크") { PairingView(session: nil, onLogout: {}).environment(PairedConnector(defaults: UserDefaults(suiteName: "preview")!)).preferredColorScheme(.dark) }
