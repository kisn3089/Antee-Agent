// 손으로 쓴 파일(생성 아님). 생성 타입이 원형 JSON을 담을 때 쓴다: 봉투 body, AG-UI rawEvent·CUSTOM value, 모르는 이벤트.

/// 아무 JSON 값. 채널마다 모양이 다른 JSON을 잃지 않고 보존한다.
/// 숫자는 Int64로 읽히면 .integer, 아니면 .number(Double)다. Double은 2^53을 넘는 정수를 깎으므로
/// (9007199254740993 → …992) 정수를 먼저 시도한다. 1.0처럼 정수로 읽히는 실수는 .integer(1)이 된다(같은 JSON 숫자).
/// - Int64 범위(±2^63) 밖의 정수는 .number(Double)로 떨어져 정밀도를 잃는다.
/// - .integer(1)과 .number(1.0)은 같은 JSON 숫자지만 ==는 false다. 숫자를 비교할 때는 두 케이스를 함께 볼 것.
public enum JSONValue: Codable, Sendable, Equatable {
    case null
    case bool(Bool)
    case integer(Int64)
    case number(Double)
    case string(String)
    case array([JSONValue])
    case object([String: JSONValue])

    public init(from decoder: any Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let v = try? c.decode(Bool.self) { self = .bool(v) }
        else if let v = try? c.decode(Int64.self) { self = .integer(v) }
        else if let v = try? c.decode(Double.self) { self = .number(v) }
        else if let v = try? c.decode(String.self) { self = .string(v) }
        else if let v = try? c.decode([JSONValue].self) { self = .array(v) }
        else { self = .object(try c.decode([String: JSONValue].self)) }
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .null: try c.encodeNil()
        case .bool(let v): try c.encode(v)
        case .integer(let v): try c.encode(v)
        case .number(let v): try c.encode(v)
        case .string(let v): try c.encode(v)
        case .array(let v): try c.encode(v)
        case .object(let v): try c.encode(v)
        }
    }
}
