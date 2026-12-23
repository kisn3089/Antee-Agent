// 서버 화면(ADR-028, 서버로 고른 맥): 처음 설정 → 서버 켜기 → tailnet 로그인 → 페어링 QR. 터미널 명령 없이 커넥터를 띄운다.
import AgentKit
import AppKit
import CoreImage.CIFilterBuiltins
import SwiftUI

struct ServerView: View {
    @Environment(ServerModel.self) private var model
    @Environment(\.openURL) private var openURL

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    // 처음 설정(동의 버튼·Hermes 준비 안내)을 토글 바로 위에 둔다: 설정이 끝나야 토글이 켜진다.
                    if model.check != .configured { setupSection }
                    Toggle("이 맥에서 서버 켜기", isOn: .init(get: { model.isOn }, set: { model.setOn($0) }))
                        .disabled((model.check != .configured && !model.isOn) || model.restarting)
                    serviceStatus
                } header: {
                    Text("서버")
                } footer: {
                    Text("켜면 이 맥에서 커넥터가 돌고 에이전트(Hermes)가 이 맥에서 일합니다. 앱 창을 닫아도 계속 돌고 로그인하면 다시 켜집니다. 맥미니에서는 에이전트 계정(antee)으로 로그인해 켜세요.")
                }

                if model.service == .enabled {
                    Section("커넥터") { connectorSection }
                }

                if case .running = model.state {
                    Section {
                        pairingSection
                    } header: {
                        Text("기기 페어링")
                    } footer: {
                        Text("아이폰 앱으로 QR을 찍거나, 다른 맥 Antee 앱(서버에 연결)에 링크를 붙여 넣으세요. 10분 동안 한 번만 쓸 수 있습니다.")
                    }
                }

                if let message = model.message {
                    Text(message).foregroundStyle(.red)
                }
            }
            .formStyle(.grouped)
            .navigationTitle("서버")
            .task { await model.poll() }
        }
    }

    @ViewBuilder private var serviceStatus: some View {
        switch model.service {
        case .enabled: LabeledContent("상태", value: "켜짐")
        case .requiresApproval:
            Text("시스템 설정 → 일반 → 로그인 항목에서 Antee 백그라운드 실행을 허용해야 합니다.").foregroundStyle(.secondary)
            Button("로그인 항목 열기") { model.openLoginItems() }
        // .notFound는 한 번도 등록하지 않은 에이전트에도 나온다(번들에 plist가 있어도). 꺼짐으로 보이고, 정말 없으면 켤 때 register()가 실패해 알린다.
        default: LabeledContent("상태", value: "꺼짐")
        }
    }

    @ViewBuilder private var setupSection: some View {
        switch model.check {
        case .ready(let port):
            // 2026-12-21 실기기 피드백: 만들 파일 설명은 지우고 버튼만 둔다. 누르기 전에는 키를 복사하지 않는다(동의 = 이 버튼).
            let about = "Hermes API 키를 이 맥의 커넥터 설정 폴더에 0600 파일로 복사하고 커넥터 설정(127.0.0.1:\(port))을 만듭니다."
            Button("동의하고 설정 만들기") { model.createConfig() }
                .accessibilityHint(about)
                .help(about) // 화면 문구 대신 마우스를 올리면 보이는 툴팁
        case .hermesNotFound:
            Text("이 계정에서 Hermes를 찾지 못했습니다(~/.hermes/.env). Hermes를 설치한 계정에서 앱을 여세요.")
            Button("다시 확인") { model.refresh() }
        case .apiServerOff:
            Text("Hermes API 서버가 꺼져 있습니다. ~/.hermes/.env에 API_SERVER_ENABLED=true와 API_SERVER_KEY를 넣고 Hermes 게이트웨이를 다시 시작한 뒤 다시 확인하세요(SETUP-MACMINI.md §4).")
            Button("다시 확인") { model.refresh() }
        case .notLoopback(let host):
            Text("Hermes API 서버가 \(host)에 열려 있습니다. 127.0.0.1로 되돌린 뒤 다시 확인하세요. Antee는 루프백 Hermes에만 연결합니다.")
                .foregroundStyle(.red)
            Button("다시 확인") { model.refresh() }
        case .hermesCLIMissing(let path):
            Text("hermes 명령을 찾지 못했습니다(\(path)). 커넥터의 킬 스위치가 이 명령으로 게이트웨이를 멈춥니다.")
            Button("다시 확인") { model.refresh() }
        case .configured:
            EmptyView()
        }
    }

    @ViewBuilder private var connectorSection: some View {
        switch model.state {
        case nil:
            Text("커넥터가 응답하지 않습니다. 막 켰다면 잠시 기다리세요.").foregroundStyle(.secondary)
            if !model.logTail.isEmpty {
                ScrollView {
                    Text(model.logTail)
                        .font(.caption.monospaced())
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: 160)
                .accessibilityLabel("커넥터 로그")
            }
        case .starting?:
            ProgressView("tailnet 준비 중...")
        case .needsLogin(let url)?:
            Text("이 맥의 서버(커넥터)를 tailnet에 로그인하세요. 아이폰 앱과 같은 Tailscale 계정을 쓰세요.")
            Button("브라우저에서 tailnet 로그인") { openURL(url) }
        case .needsMachineAuth?:
            Text("tailnet 관리자가 이 커넥터를 승인해야 합니다. Tailscale 관리 콘솔에서 승인하면 이어집니다.").foregroundStyle(.secondary)
        case .running(let host, let devices)?:
            LabeledContent("주소", value: host).textSelection(.enabled)
            LabeledContent("페어링한 기기", value: "\(devices)대")
        }
    }

    @ViewBuilder private var pairingSection: some View {
        if model.justPaired {
            Label("기기가 페어링되었습니다", systemImage: "checkmark.circle.fill")
                .foregroundStyle(.green)
            Text("이제 그 기기의 Antee 앱에서 에이전트(hermes)를 눌러 대화를 시작하세요.")
                .foregroundStyle(.secondary)
            Button("다른 기기 페어링") { Task { await model.makePairingLink() } }
        } else if let link = model.link, let qr = QRCode.image(link) {
            HStack {
                Spacer()
                // QR은 스캐너가 읽도록 흰 바탕·검은 칸 그대로 둔다(다크 모드에서도 반전하지 않음). 확대 시 흐려지지 않게 보간을 끈다.
                Image(qr, scale: 1, label: Text("페어링 QR 코드"))
                    .interpolation(.none)
                    .resizable()
                    .frame(width: 220, height: 220)
                Spacer()
            }
            HStack {
                Button("링크 복사") {
                    let pb = NSPasteboard.general
                    pb.clearContents()
                    pb.setString(link, forType: .string)
                    // 1회용 토큰이 든 링크: 클립보드 관리자에게 기록하지 말라고 알린다(nspasteboard.org 관례)
                    pb.setData(Data(), forType: NSPasteboard.PasteboardType("org.nspasteboard.ConcealedType"))
                    AccessibilityNotification.Announcement("링크를 복사했습니다").post()
                }
                Button("새 QR 만들기") { Task { await model.makePairingLink() } }
            }
        } else {
            Button("페어링 QR 만들기") { Task { await model.makePairingLink() } }
        }
    }
}

/// CoreImage 내장 QR 생성기. 1칸 = 1픽셀로 나와서 정수배로 키우고, 다크 모드 배경에서도 읽히게 둘레에 흰 여백 4칸을 이미지에 넣는다.
private enum QRCode {
    static func image(_ text: String) -> CGImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(text.utf8)
        filter.correctionLevel = "M"
        guard let code = filter.outputImage?.transformed(by: CGAffineTransform(scaleX: 8, y: 8)) else { return nil }
        let extent = code.extent.insetBy(dx: -32, dy: -32)
        let output = code.composited(over: CIImage(color: .white).cropped(to: extent))
        return CIContext().createCGImage(output, from: extent)
    }
}

#Preview { ServerView().environment(ServerModel()) }
