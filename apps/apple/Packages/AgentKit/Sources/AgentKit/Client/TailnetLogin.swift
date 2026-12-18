// 손으로 쓴 파일. 앱에 내장한 tailnet 노드의 로그인 단계(ADR-025). 노드 자체(TailscaleKit)는 앱 타깃 iOS/Tailnet.swift에 있다.
import Foundation

/// 노드 상태 JSON(Tailscale `ipnstate.Status`, TailscaleKit `TailscaleNode.statusJSON()`)을 화면이 쓸 단계로 바꾼다.
/// TailscaleKit 없이 `swift test`로 검증하려고 AgentKit에 둔다(JSON만 받는다).
public enum TailnetLogin: Sendable, Equatable {
    /// 노드를 띄우는 중이거나 로그인 주소를 기다리는 중.
    case starting
    /// 이 주소를 앱 안 브라우저로 열어 로그인한다. https만 받는다(SFSafariViewController는 다른 scheme이면 죽는다).
    case needsLogin(URL)
    /// tailnet에 기기 승인이 켜져 있어 관리자가 이 기기를 승인해야 한다.
    case needsMachineAuth
    case running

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
            if let url = s.AuthURL.flatMap(URL.init(string:)), url.scheme == "https", url.host() != nil {
                self = .needsLogin(url)
            } else {
                self = .starting
            }
        default: self = .starting
        }
    }
}
