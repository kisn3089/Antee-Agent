// 손으로 쓴 파일. ConnectorTransport의 HTTP 구현: SSE 내려받기 + POST 올려보내기(ADR-016). 서버: connector/server.
import Foundation

public struct URLSessionTransport: ConnectorTransport {
    /// 커넥터 주소 `https://<MagicDNS 이름>/`(PairingLink.connectorURL).
    public let baseURL: URL
    let session: URLSession

    public init(baseURL: URL, session: URLSession = .shared) {
        self.baseURL = baseURL
        self.session = session
    }

    public func pair(token: String) async throws {
        _ = try await post("v1/pair", body: JSONEncoder().encode(PairRequest(token: token)))
    }

    public func send(_ frame: Envelope) async throws -> Envelope? {
        let data = try await post("v1/frames", body: JSONEncoder().encode(frame))
        // 204는 본문이 없다. 2xx면 이미 저장된 것이라, 본문을 못 읽어도 실패로 돌리지 않는다(큐에서 지워야 함).
        return data.isEmpty ? nil : try? JSONDecoder().decode(Envelope.self, from: data)
    }

    public func openStream(lastEventID: String?) async throws -> AsyncThrowingStream<StreamItem, any Error> {
        var req = URLRequest(url: baseURL.appending(path: "v1/stream"))
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        if let lastEventID { req.setValue(lastEventID, forHTTPHeaderField: "Last-Event-ID") }
        // 커넥터가 15초마다 heartbeat(`:`)를 보내므로, 이 시간 동안 아무 바이트도 없으면 죽은 연결로 보고 끊는다.
        req.timeoutInterval = 45
        let (bytes, response) = try await call { try await session.bytes(for: req) }
        try Self.check(response, body: Data()) // 스트림 응답의 4xx 본문은 읽지 않는다(재연결 판단에는 코드만 필요)

        // AsyncThrowingStream: 콜백·루프에서 값을 밀어 넣는 비동기 시퀀스(TS의 ReadableStream과 비슷).
        // 바이트를 읽는 Task를 따로 두고, 소비자가 그만 읽으면(onTermination) 그 Task를 취소해 HTTP 연결을 닫는다.
        return AsyncThrowingStream { continuation in
            let reader = Task {
                var parser = SSEParser()
                var line = Data()
                do {
                    // URLSession.AsyncBytes.lines는 빈 줄(이벤트 경계)을 건너뛰어 SSE에 맞지 않아 바이트로 직접 나눈다.
                    for try await byte in bytes {
                        if byte == UInt8(ascii: "\n") {
                            if let item = try parser.feed(line) { continuation.yield(item) }
                            line.removeAll(keepingCapacity: true)
                        } else {
                            line.append(byte)
                            if line.count > SSEParser.maxEventBytes { throw ConnectorError.unavailable(status: nil) }
                        }
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: Self.map(error))
                }
            }
            continuation.onTermination = { _ in reader.cancel() }
        }
    }

    private func post(_ path: String, body: Data) async throws -> Data {
        var req = URLRequest(url: baseURL.appending(path: path))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = body
        let (data, response) = try await call { try await session.data(for: req) }
        try Self.check(response, body: data)
        return data
    }

    private func call<T>(_ work: () async throws -> T) async throws -> T {
        do { return try await work() } catch { throw Self.map(error) }
    }

    private static func check(_ response: URLResponse, body: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw ConnectorError.unavailable(status: nil) }
        try ConnectorError.check(status: http.statusCode, body: body)
    }

    /// URLSession 에러를 계약 에러로. Task 취소로 끊긴 요청은 CancellationError로 돌려 호출한 쪽이 조용히 끝나게 한다.
    private static func map(_ error: any Error) -> any Error {
        if error is ConnectorError || error is CancellationError { return error }
        if Task.isCancelled { return CancellationError() }
        return ConnectorError.unavailable(status: nil)
    }
}

/// SSE 줄 파서(WHATWG HTML "Server-sent events" 해석 규칙 중 커넥터가 쓰는 부분).
/// 줄을 하나씩 넣으면 빈 줄에서 이벤트 하나를 돌려준다. `:` 주석(heartbeat)과 모르는 필드는 무시한다.
struct SSEParser {
    /// 이벤트 하나의 상한. 상태 스냅숏(레코드 256개 × msg 4 KiB)보다 넉넉하게. 넘으면 끊고 다시 붙는다.
    static let maxEventBytes = 8 << 20

    private var id: String?
    private var data: Data?

    mutating func feed(_ rawLine: Data) throws -> StreamItem? {
        var line = rawLine
        if line.last == UInt8(ascii: "\r") { line.removeLast() } // CRLF 줄 끝
        if line.isEmpty {
            defer { id = nil; data = nil }
            guard let data else { return nil } // data 없는 이벤트는 내보내지 않는다(스펙)
            return StreamItem(id: id, data: data)
        }
        if line.first == UInt8(ascii: ":") { return nil } // 주석(커넥터 heartbeat)
        let colon = line.firstIndex(of: UInt8(ascii: ":"))
        let field = String(decoding: line[..<(colon ?? line.endIndex)], as: UTF8.self)
        var value = colon.map { line[line.index(after: $0)...] } ?? Data()
        if value.first == UInt8(ascii: " ") { value = value.dropFirst() }
        switch field {
        case "data":
            if data == nil { data = Data(value) } else { data!.append(UInt8(ascii: "\n")); data!.append(value) }
            if data!.count > Self.maxEventBytes { throw ConnectorError.unavailable(status: nil) }
        case "id":
            if !value.contains(0) { id = String(decoding: value, as: UTF8.self) } // NUL이 든 id는 무시(스펙)
        default:
            break // event·retry 등: 커넥터가 보내지 않는다
        }
        return nil
    }
}
