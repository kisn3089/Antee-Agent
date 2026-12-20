// 손으로 쓴 파일. 앱에 내장한 tailnet 노드의 로그인 단계(ADR-025). 노드 자체(TailscaleKit)는 앱 타깃 iOS/Tailnet.swift에 있다.
import Foundation

/// 노드 상태 JSON(Tailscale `ipnstate.Status`, TailscaleKit `TailscaleNode.statusJSON()`)을 화면이 쓸 단계로 바꾼다.
/// TailscaleKit 없이 `swift test`로 검증하려고 AgentKit에 둔다(JSON만 받는다).
public enum TailnetLogin: Sendable, Equatable {
    /// 노드를 띄우는 중이거나 로그인 주소를 기다리는 중.
    case starting
    /// 이 주소를 앱 안 브라우저로 열어 로그인한다. `https://login.tailscale.com/...`만 받는다(SFSafariViewController는 다른 scheme이면 죽는다).
    case needsLogin(URL)
    /// tailnet에 기기 승인이 켜져 있어 관리자가 이 기기를 승인해야 한다.
    case needsMachineAuth
    case running

    /// 로그인 주소를 받는 호스트. 앱 노드는 기본 제어 서버(TailscaleKit `kDefaultControlURL`)만 쓰고, 그 로그인 주소는 이 호스트다.
    /// 다른 곳을 가리키는 주소는 앱 안 브라우저로 열지 않는다.
    /// shortcut: Headscale 같은 자체 제어 서버는 지원하지 않는다. 지원하게 되면 제어 서버 설정에서 이 값을 받는다.
    static let loginHost = "login.tailscale.com"

    /// 모르는 BackendState(NoState·Starting·Stopped 등)는 `.starting`으로 두고 다음 조회를 기다린다.
    public init(statusJSON: Data) throws {
        struct Status: Decodable {
            let BackendState: String // ipnstate.Status의 JSON 키가 대문자로 시작해 그대로 쓴다
            let AuthURL: String?
        }
        let s = try JSONDecoder().decode(Status.self, from: statusJSON)
        switch s.BackendState {
        case "Running": self = .running
        case "NeedsMachineAuth": self = .needsMachineAuth
        case "NeedsLogin":
            if let url = s.AuthURL.flatMap(URL.init(string:)), url.scheme == "https", url.host() == Self.loginHost {
                self = .needsLogin(url)
            } else {
                self = .starting
            }
        default: self = .starting
        }
    }

    /// 이 노드의 StableNodeID(`Self.ID`, 예: `nXXXXCNTRL`). 커넥터 `devices.json`의 `nodeId`와 같은 값이라
    /// "로그아웃 → 같은 계정 재로그인 → 같은 기기"를 눈으로 대조하는 데 쓴다. 로그인 전이거나 없으면 nil.
    public static func nodeID(statusJSON: Data) -> String? {
        struct Status: Decodable {
            struct Node: Decodable { let ID: String? }
            let `Self`: Node? // Swift 예약어라 백틱으로 감싼다(JSON 키 "Self" 그대로)
        }
        guard let id = (try? JSONDecoder().decode(Status.self, from: statusJSON))?.Self?.ID, !id.isEmpty else { return nil }
        return id
    }
}
