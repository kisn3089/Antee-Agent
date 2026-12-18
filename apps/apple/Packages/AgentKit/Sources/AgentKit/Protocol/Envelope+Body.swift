// 손으로 쓴 파일(생성 아님).
import Foundation

extension Envelope {
    /// body를 채널에 맞는 타입으로 푼다: ch=agui → AGUI.Event, status → StatusBody, antee → Antee.Message.
    /// body는 [String: JSONValue]로 보존돼 있어서 한 번 다시 인코딩한 뒤 디코딩한다.
    public func decodeBody<T: Decodable>(_ type: T.Type) throws -> T {
        try JSONDecoder().decode(T.self, from: JSONEncoder().encode(body))
    }
}
