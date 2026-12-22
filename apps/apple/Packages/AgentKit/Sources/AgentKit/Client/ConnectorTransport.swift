// 손으로 쓴 파일. 앱 ↔ 커넥터 전송 계약(PROTOCOL.md §2, DESIGN.md ADR-016).
import Foundation

/// 커넥터와 주고받는 전송. 쓰는 쪽(Connection·Outbox·페어링)이 필요한 세 가지만 둔다.
/// 구현은 지금 `URLSessionTransport`(HTTP SSE + POST) 하나다. 다른 전송(ADR-016 "다시 볼 조건"의 WebSocket 등)을
/// 붙이면 테스트의 계약 스위트(TransportContractTests)를 그대로 통과해야 한다.
/// Sendable: 여러 Task가 같은 전송을 함께 쓰므로 스레드 사이로 넘겨도 안전한 값이어야 한다(TS로 치면 불변 객체).
///
/// 던지는 에러는 `ConnectorError` 또는 `CancellationError`(부른 Task가 취소됨)뿐이다.
public protocol ConnectorTransport: Sendable {
    /// `POST /v1/pair {token}`. 돌아오면 이 기기가 커넥터 기기 목록에 들어간 것이다.
    func pair(token: String) async throws
    /// `POST /v1/frames`. 돌아오면 2xx(커넥터가 영속 저장했거나 처리함)다. 200이면 응답 봉투, 204면 nil.
    func send(_ frame: Envelope) async throws -> Envelope?
    /// `GET /v1/stream`. 응답이 열리면(200) 돌아오고, 이벤트는 돌려준 시퀀스로 온다.
    /// 시퀀스가 끝나거나 에러를 던지면 끊긴 것이다. 시퀀스를 그만 읽으면(Task 취소) 연결도 닫는다.
    func openStream(lastEventID: String?) async throws -> AsyncThrowingStream<StreamItem, any Error>
}

/// 스트림 이벤트 하나 = 봉투 하나(JSON 원문). `id`는 SSE `id:`(커넥터 순번). welcome처럼 id 없는 이벤트도 있다.
public struct StreamItem: Sendable, Equatable {
    public var id: String?
    public var data: Data

    public init(id: String?, data: Data) {
        self.id = id
        self.data = data
    }
}

/// 커넥터 응답의 의미(PROTOCOL.md §2 응답 코드). 앱이 할 일로 나눈다.
public enum ConnectorError: Error, Sendable, Equatable {
    /// 403: 페어링하지 않았거나 해제된 기기, 또는 틀리거나 만료된 페어링 토큰. 다시 보내도 같다. 재연결을 멈춘다.
    case forbidden
    /// 이 프레임(요청) 자체의 4xx: 400 invalid_frame·invalid_body, 409(halted 등 조회 거절), 413 too_large, 422 unsupported(PROTOCOL.md §2).
    /// 다시 보내도 같다. 큐는 이 프레임만 지우고 사용자에게 알린다. 커넥터가 준 `error` 봉투가 있으면 담는다.
    case rejected(status: Int, error: Antee.Error?)
    /// 프레임과 무관하게 모든 요청이 같은 답을 받는 그 밖의 4xx(421 wrong_host, 404 등): 주소·버전이 맞지 않는다.
    /// 큐는 403처럼 파일을 남기고 멈춘다(프레임 탓이 아니니 지우면 큐 전체가 사라진다). 스트림은 백오프로 계속 시도한다.
    case misconfigured(status: Int)
    /// 5xx(503 identify_failed 포함)·연결 실패(status nil): 커넥터가 저장하지 못했다. 나중에 다시 보낸다.
    case unavailable(status: Int?)
    /// 2xx지만 약속한 응답이 아님(hello에 welcome이 아닌 답 등).
    case invalidResponse

    /// HTTP 상태 코드를 계약의 의미로 바꾼다. body는 4xx일 때 `error` 봉투를 꺼내는 데만 쓴다.
    /// 다른 전송 구현·테스트 대역도 같은 규칙을 쓰도록 여기 한 곳에 둔다.
    static func check(status: Int, body: Data) throws(ConnectorError) {
        switch status {
        case 200..<300: return
        case 403: throw .forbidden
        case 400, 409, 413, 422: // 409: 킬 스위치 중 거절(soul.begin halted) 등. 본문의 커넥터 문구를 보인다(큐는 409를 지우지 않는다, Outbox.flush)
            let env = try? JSONDecoder().decode(Envelope.self, from: body)
            var error: Antee.Error?
            if case .error(let e)? = try? env?.decodeBody(Antee.Message.self) { error = e }
            throw .rejected(status: status, error: error)
        case 400..<500: throw .misconfigured(status: status)
        default: throw .unavailable(status: status) // 5xx와 예상 밖 코드(1xx·3xx)는 다시 시도
        }
    }
}

extension ConnectorTransport {
    /// `hello`를 보내고 `welcome`을 받는다(PROTOCOL.md §6). 커넥터는 hello를 저장하지 않고 매번 답한다.
    public func hello(_ hello: Antee.Hello) async throws -> Antee.Welcome {
        let reply = try await send(Envelope(ch: Channel.antee, body: hello))
        guard case .welcome(let w)? = try? reply?.decodeBody(Antee.Message.self) else {
            throw ConnectorError.invalidResponse
        }
        return w
    }
}

/// 봉투 `ch` 값(PROTOCOL.md §2). 스키마가 enum이 아니라 문자열이라 생성 상수가 없어 여기 둔다.
public enum Channel {
    public static let agui = "agui"
    public static let status = "status"
    public static let a2ui = "a2ui"
    public static let antee = "antee"
}
