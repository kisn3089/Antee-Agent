// 손으로 쓴 파일. macOS 앱을 이 맥에서 서버로 쓸지 클라이언트로 쓸지 기억한다(ADR-028 온보딩).
// 앱(클라이언트, 내장 TailscaleKit 노드)과 커넥터(서버, tsnet 노드)는 tailnet의 서로 다른 노드라 로그인을 따로 해야 한다.
// 두 흐름을 한 창에 같이 두면 로그인이 두 번 보여 헷갈리므로, 처음 실행 때 하나를 고르고 그 흐름만 보인다.
#if os(macOS)
import Foundation
import Observation

public enum MacRole: String, Sendable, CaseIterable {
    /// 이 맥에서 커넥터를 켠다(에이전트가 이 맥에서 돈다).
    case server
    /// 다른 맥의 서버에 페어링해 붙는다(iOS 앱과 같은 흐름).
    case client
}

/// 고른 역할. 비밀이 아니라 UserDefaults에 둔다. 역할을 바꿔도 키·페어링·대화·커넥터 설정은 지우지 않는다(화면만 바뀐다).
@MainActor @Observable
public final class MacRoleStore {
    /// nil이면 아직 고르지 않음 → 온보딩을 보인다.
    public private(set) var role: MacRole?

    @ObservationIgnored private let defaults: UserDefaults
    static let roleKey = "antee.mac.role"

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        role = defaults.string(forKey: Self.roleKey).flatMap(MacRole.init(rawValue:)) // 모르는 값이면 선택 전으로 본다
    }

    public func choose(_ new: MacRole) {
        defaults.set(new.rawValue, forKey: Self.roleKey)
        role = new
    }

    /// 클라이언트로 바꿀 때 서버가 켜져 있으면 끌지 먼저 묻는다(LaunchAgent라 창과 무관하게 계속 돈다).
    /// 선택 전(nil)도 묻는다: 온보딩 전 버전에서 서버를 켜 둔 채 업데이트한 맥이 "서버에 연결"을 고르면 서버가 안 보이는 채로 돌기 때문이다.
    public func shouldAskToStopServer(switchingTo new: MacRole, serverOn: Bool) -> Bool {
        role != .client && new == .client && serverOn
    }

    /// "서버 끄고 바꾸기"의 끝. 서버를 끄지 못했으면 역할을 그대로 둔다(보이지 않는 서버가 남지 않게). 바꿨으면 true.
    @discardableResult
    public func finishSwitch(to new: MacRole, serverStopped: Bool) -> Bool {
        if serverStopped { choose(new) }
        return serverStopped
    }
}
#endif
