// 손으로 쓴 파일. 연결 화면의 "실제로 닿는가" 확인 결과(ADR-025). hello 하나로 판정하고, 화면(iOS·macOS 공용)은 이 값만 그린다.
import Foundation

public enum ConnectionCheck: Sendable, Equatable {
    case checking
    case connected(version: String, agents: Int)
    /// 403: 커넥터 기기 목록에 이 노드가 없다(다른 계정으로 로그인 등).
    case unregistered
    /// 연결 실패·시간 초과·5xx.
    case unreachable
    /// 421·404 등(주소·버전 불일치), 400·422(hello 거절), welcome이 아닌 2xx.
    case incompatible

    /// hello 실패를 단계로 바꾼다. 계약 밖 에러(ConnectorError가 아님)는 연결 실패로 본다.
    public init(helloError error: any Error) {
        switch error as? ConnectorError {
        case .forbidden?: self = .unregistered
        case .misconfigured?, .rejected?, .invalidResponse?: self = .incompatible
        case .unavailable?, nil: self = .unreachable
        }
    }
}

extension PairedConnector {
    /// 페어링한 커넥터에 hello를 보내 연결 단계를 돌려준다. 취소됐으면(세션이 바뀌어 이전 확인을 버림) nil:
    /// invalidateAndCancel은 URLError로 올 수 있어 에러 종류가 아니라 작업 취소 여부로 본다.
    public func check(appVersion: String, deviceID: String?, session: URLSession) async -> ConnectionCheck? {
        // deviceId: 참고용. 커넥터는 WhoIs로 식별하고 이 값은 무시한다.
        let hello = Antee.Hello(appVersion: appVersion, deviceId: deviceID ?? "unknown")
        do {
            let welcome = try await self.hello(hello, session: session)
            return Task.isCancelled ? nil : .connected(version: welcome.connectorVersion, agents: welcome.agents.count)
        } catch {
            return Task.isCancelled || error is CancellationError ? nil : ConnectionCheck(helloError: error)
        }
    }
}
