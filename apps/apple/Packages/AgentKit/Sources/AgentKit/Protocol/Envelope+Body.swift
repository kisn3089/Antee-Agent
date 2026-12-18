// 손으로 쓴 파일(생성 아님).
import Foundation

extension Envelope {
    /// body를 채널에 맞는 타입으로 푼다: ch=agui → AGUI.Event, status → StatusBody, antee → Antee.Message.
    /// body는 [String: JSONValue]로 보존돼 있어서 한 번 다시 인코딩한 뒤 디코딩한다.
    /// JSONValue가 정수를 Int64로 담으므로 이 왕복에서 Int64 필드(timestamp 등)가 깎이지 않는다.
    public func decodeBody<T: Decodable>(_ type: T.Type) throws -> T {
        try JSONDecoder().decode(T.self, from: JSONEncoder().encode(body))
    }
}

extension Envelope {
    /// 앱이 보낼 봉투를 만든다. `id`는 새 UUID(커넥터의 멱등 키, 오프라인 큐 파일 이름), `ts`는 지금(RFC 3339 UTC).
    /// body는 생성 타입(Antee.RunStart 등)을 그대로 넘긴다. 판별 값(type)은 생성 타입의 상수라 다른 type으로 나갈 수 없다.
    public init(ch: String, body: some Encodable, agentId: String? = nil, threadId: String? = nil, runId: String? = nil) throws {
        let object = try JSONDecoder().decode([String: JSONValue].self, from: JSONEncoder().encode(body))
        self.init(id: UUID().uuidString.lowercased(), ch: ch, ts: Date.now.formatted(.iso8601),
                  agentId: agentId, threadId: threadId, runId: runId, body: object)
    }
}
