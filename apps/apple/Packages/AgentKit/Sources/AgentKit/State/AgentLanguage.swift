// 손으로 쓴 파일. 에이전트와 나눌 대화 언어(이 기기 설정, DESIGN.md ADR-032). 기기 언어와 따로 정한다: 기본은 한국어.
// 앱은 이 값을 soul.begin의 locale로 보내기만 하고, 질문 문구·초안 언어는 커넥터가 정한다.
import Foundation

public enum AgentLanguage: String, Sendable, CaseIterable, Identifiable {
    case ko, en

    /// UserDefaults 키(비밀이 아니다). 설정 화면은 `@AppStorage(AgentLanguage.key)`로 같은 값을 읽고 쓴다.
    public static let key = "antee.agent.language"
    public static let `default` = AgentLanguage.ko

    public var id: String { rawValue }
    /// 설정 화면에 보일 이름(그 언어로 쓴 이름이라 번역하지 않는다).
    public var label: String {
        switch self {
        case .ko: "한국어"
        case .en: "English"
        }
    }

    /// 저장된 값. 없거나 모르는 값이면 기본(한국어).
    public static func current(_ defaults: UserDefaults = .standard) -> AgentLanguage {
        defaults.string(forKey: key).flatMap(AgentLanguage.init(rawValue:)) ?? .default
    }
}
