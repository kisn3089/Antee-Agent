// 손으로 쓴 파일. 앱 번들 안 커넥터가 바뀌었는지 본다(ADR-028 "커넥터 번들 + LaunchAgent").
// SMAppService는 이미 도는 LaunchAgent를 다시 등록해도 재시작하지 않는다. 앱을 새로 빌드·설치해도 옛 커넥터가 계속 돌아
// 새 프로토콜에 답하지 못했다(2026-12-23 맥미니). 그래서 등록할 때 바이너리 지문을 남기고, 앱이 켜질 때 다르면 다시 띄운다.
#if os(macOS)
import Foundation

public struct ConnectorStamp {
    private let defaults: UserDefaults
    static let key = "antee.mac.connectorStamp"

    public init(defaults: UserDefaults = .standard) { self.defaults = defaults }

    /// 바이너리 지문: 크기 + 수정 시각. 새로 빌드하면 재서명으로 수정 시각이 바뀐다. 파일이 없으면 nil.
    public static func of(_ url: URL) -> String? {
        guard let a = try? FileManager.default.attributesOfItem(atPath: url.path(percentEncoded: false)),
              let size = a[.size] as? Int, let date = a[.modificationDate] as? Date else { return nil }
        return "\(size)-\(date.timeIntervalSince1970)"
    }

    /// 켜져 있는데 지난 등록 때와 지문이 다르면 true. 꺼져 있으면(사용자가 끔) 다시 띄우지 않는다.
    /// 저장된 지문이 없으면(이 확인이 생기기 전 등록) 다른 것으로 본다. 지금 지문을 못 읽으면 건드리지 않는다.
    public func needsRestart(enabled: Bool, current: String?) -> Bool {
        enabled && current != nil && defaults.string(forKey: Self.key) != current
    }

    public func save(_ current: String?) { defaults.set(current, forKey: Self.key) }
}
#endif
