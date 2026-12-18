// 손으로 쓴 파일. 페어링한 커넥터를 기억한다(PROTOCOL.md §2 "페어링"·"인가").
import Foundation
import Observation

/// 페어링한 커넥터의 MagicDNS 이름. 앱 화면은 이 값 하나로 "페어링 전/후"를 가른다.
///
/// 저장하는 것은 `host`뿐이고 비밀이 아니라서 UserDefaults에 둔다. 키체인에 둘 것이 없는 이유:
/// `POST /v1/pair`는 204(본문 없음)이고, 이후 요청의 인가는 tailnet 노드 신원(커넥터의 `WhoIs`)으로 하므로 앱이 들고 다닐 자격 증명이 없다.
/// 1회용 페어링 토큰은 쓰고 나면 커넥터가 버리므로 저장하지 않는다.
///
/// @MainActor: 화면 상태라 메인 스레드에서만 읽고 쓴다. @Observable: 값이 바뀌면 이 값을 읽은 SwiftUI 화면이 다시 그려진다(TS로 치면 구독되는 상태 스토어).
@MainActor @Observable
public final class PairedConnector {
    /// nil이면 페어링 전.
    public private(set) var host: String?

    // @ObservationIgnored: 화면이 구독할 값이 아니어서 관찰 대상에서 뺀다.
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let session: URLSession
    static let hostKey = "antee.connector.host"

    /// defaults: App Group이 생기면(서명 설정 후) 위젯·확장과 나누려고 `UserDefaults(suiteName:)`으로 바꿔 넣는다.
    public init(defaults: UserDefaults = .standard, session: URLSession = .shared) {
        self.defaults = defaults
        self.session = session
        // 저장값도 링크와 같은 규칙으로 다시 검사한다(다른 코드가 같은 키에 엉뚱한 값을 써도 그 주소로 요청하지 않게).
        host = defaults.string(forKey: Self.hostKey).flatMap { PairingLink.isHostName($0) ? $0 : nil }
    }

    /// 커넥터에 이 기기를 등록하고, 성공(2xx)했을 때만 host를 저장한다. 에러는 `PairingLink.pair`와 같다.
    public func pair(_ link: PairingLink) async throws {
        _ = try await link.pair(session: session)
        defaults.set(link.host, forKey: Self.hostKey)
        host = link.host
    }

    /// 이 기기에서만 잊는다. 커넥터 기기 목록(`devices.json`)에서 지우는 API는 아직 없다(PROTOCOL.md §2 "기기 해제").
    public func forget() {
        defaults.removeObject(forKey: Self.hostKey)
        host = nil
    }
}
