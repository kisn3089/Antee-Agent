// 페어링 화면: QR 스캔 또는 링크 붙여넣기 → host 확인 → POST /v1/pair (PROTOCOL.md §2 "페어링").
import AgentKit
import AVFoundation
import SwiftUI
import VisionKit

struct PairingView: View {
    @Environment(PairedConnector.self) private var connector
    @State private var pasted = ""
    @State private var cameraReady = false
    /// 확인을 기다리는 링크. PairingLink는 토큰을 description·dump에서 가리므로 화면 상태에 두어도 로그로 새지 않는다.
    @State private var pending: PairingLink?
    @State private var pairing = false
    @State private var message: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    if cameraReady {
                        QRScannerView(onScan: accept)
                            .frame(height: 280)
                            .listRowInsets(EdgeInsets())
                            .accessibilityLabel("페어링 QR 스캐너")
                    } else {
                        Text("이 기기에서는 카메라로 QR을 읽을 수 없습니다. 아래에 링크를 붙여 넣으세요.")
                            .foregroundStyle(.secondary)
                    }
                } header: {
                    Text("QR 스캔")
                } footer: {
                    Text("맥에서 `connector pair`를 실행하면 나오는 QR을 비춥니다. 10분 동안 한 번만 쓸 수 있습니다.")
                }

                Section("또는 링크 붙여넣기") {
                    TextField("antee://pair?…", text: $pasted, axis: .vertical)
                        // 키보드가 토큰을 학습·자동 수정하지 않게 한다.
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)
                    Button("다음") { accept(pasted) }
                        .disabled(pasted.isEmpty)
                }

                if pairing {
                    ProgressView("페어링 중…")
                }
                if let message {
                    Text(message).foregroundStyle(.red)
                }
            }
            .navigationTitle("커넥터 연결")
            .disabled(pairing)
            .alert("이 커넥터와 페어링할까요?", isPresented: .init(get: { pending != nil }, set: { if !$0 { pending = nil } }), presenting: pending) { link in
                Button("페어링") { pair(link) }
                Button("취소", role: .cancel) {}
            } message: { link in
                // 내가 띄운 커넥터가 맞는지 사용자가 확인한다(PairingLink 주석의 요구).
                Text(link.host)
            }
            .task { await prepareCamera() }
        }
    }

    /// QR·붙여넣기 공용. 모양 검사는 PairingLink가 한다(`*.ts.net`만, 토큰 글자 제한).
    private func accept(_ text: String) {
        guard pending == nil, !pairing else { return } // 스캐너는 같은 QR을 계속 알려 오므로 확인 중에는 무시
        guard let url = URL(string: text.trimmingCharacters(in: .whitespacesAndNewlines)), let link = PairingLink(url) else {
            message = "Antee 페어링 링크가 아닙니다."
            return
        }
        message = nil
        pending = link
    }

    private func pair(_ link: PairingLink) {
        pairing = true
        // Task { }: 버튼 동작(동기)에서 비동기 작업을 시작한다. 이 뷰가 @MainActor라 Task 안도 메인 스레드에서 상태를 바꾼다.
        Task {
            defer { pairing = false }
            do {
                try await connector.pair(link) // 성공하면 RootView가 연결 화면으로 바뀐다
            } catch {
                pasted = ""
                message = Self.describe(error)
            }
        }
    }

    private func prepareCamera() async {
        guard DataScannerViewController.isSupported else { return } // A12 미만 기기·시뮬레이터
        if AVCaptureDevice.authorizationStatus(for: .video) == .notDetermined {
            _ = await AVCaptureDevice.requestAccess(for: .video)
        }
        cameraReady = DataScannerViewController.isAvailable // 권한 거부·제한이면 false
    }

    private static func describe(_ error: any Error) -> String {
        switch error as? ConnectorError {
        case .forbidden?: "커넥터가 거절했습니다. QR이 만료됐거나 이미 썼거나, 이 기기의 Tailscale 사용자가 허용되지 않았습니다. 맥에서 새 QR을 만드세요."
        case .unavailable?: "커넥터에 닿지 못했습니다. 이 기기의 Tailscale이 켜져 있는지 확인하고 다시 시도하세요."
        default: "페어링하지 못했습니다. 새 QR로 다시 시도하세요."
        }
    }
}

/// VisionKit의 데이터 스캐너를 SwiftUI에 끼운다. 카메라 미리보기·초점·QR 인식을 시스템이 해 주어 AVFoundation 직접 구성보다 코드가 적다.
/// UIViewControllerRepresentable: UIKit 화면을 SwiftUI 뷰로 감싸는 공식 어댑터.
private struct QRScannerView: UIViewControllerRepresentable {
    let onScan: (String) -> Void

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let vc = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])], isHighlightingEnabled: true)
        vc.delegate = context.coordinator
        try? vc.startScanning() // 실패(권한 없음 등)하면 미리보기만 비고, 붙여넣기 경로가 남는다
        return vc
    }

    func updateUIViewController(_ vc: DataScannerViewController, context: Context) {
        context.coordinator.onScan = onScan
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
            for case .barcode(let code) in addedItems {
                if let text = code.payloadStringValue { onScan(text) }
            }
        }
    }
}

#Preview("라이트") { PairingView().environment(PairedConnector(defaults: UserDefaults(suiteName: "preview")!)) }
#Preview("다크") { PairingView().environment(PairedConnector(defaults: UserDefaults(suiteName: "preview")!)).preferredColorScheme(.dark) }
