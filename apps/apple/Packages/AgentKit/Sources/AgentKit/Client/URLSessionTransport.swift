// 손으로 쓴 파일. ConnectorTransport의 HTTP 구현: SSE 내려받기 + POST 올려보내기(ADR-016). 서버: connector/server.
import Foundation

public struct URLSessionTransport: ConnectorTransport {
    /// 커넥터 주소 `https://<MagicDNS 이름>/`(PairingLink.connectorURL).
    public let baseURL: URL
    let session: URLSession
    /// POST(pair·frames)에만 거는 요청 시간 제한(초). nil이면 세션 기본값(60초). 스트림(GET)에는 걸지 않는다.
    /// 세션 설정을 바꾸지 않고 이 전송 인스턴스에서만 쓴다(같은 세션을 쓰는 SSE·큐에 영향 없음).
    let postTimeout: TimeInterval?

    public init(baseURL: URL, session: URLSession = .shared, postTimeout: TimeInterval? = nil) {
        self.baseURL = baseURL
        self.session = session
        self.postTimeout = postTimeout
    }

    public func pair(token: String) async throws {
        _ = try await post("v1/pair", body: JSONEncoder().encode(PairRequest(token: token)))
    }

    public func send(_ frame: Envelope) async throws -> Envelope? {
        let data = try await post("v1/frames", body: JSONEncoder().encode(frame), timeout: Self.timeout(for: frame) ?? postTimeout)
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

        // 당기는(pull) 방식: 소비자가 다음 이벤트를 달라고 할 때만 소켓에서 그 이벤트까지 읽는다.
        // 소비자가 느리면 읽기가 멈춰 TCP 배압이 걸리고, 커넥터는 그 기기를 보관 범위 밖으로 밀어 스냅숏으로 복귀시킨다(server.stream).
        // produce는 소비자 Task 안에서 돌아서, 그 Task가 취소되면 바이트 읽기가 취소되고 HTTP 요청도 닫힌다.
        let reader = SSEReader(bytes.makeAsyncIterator())
        return AsyncThrowingStream { try await reader.next() }
    }

    /// `soul.apply`의 응답 대기(초). 커넥터가 응답 전에 SOUL.md 쓰기(최대 30초)와 refresh-prompts(최대 30초)를 기다려(PROTOCOL.md §6C)
    /// 기본 60초보다 길 수 있다. 끊겨도 큐가 같은 봉투를 다시 보내고 커넥터가 처리 중인 같은 봉투를 기다려 한 번만 처리한다.
    static let applyTimeout: TimeInterval = 120

    /// 프레임 종류별 응답 대기. nil이면 이 전송의 기본값. 다른 프레임은 오래 기다리지 않는다(끊긴 연결을 빨리 알아챈다).
    static func timeout(for frame: Envelope) -> TimeInterval? {
        frame.body["type"] == .string("soul.apply") ? applyTimeout : nil
    }

    private func post(_ path: String, body: Data, timeout: TimeInterval? = nil) async throws -> Data {
        var req = URLRequest(url: baseURL.appending(path: path))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = body
        if let t = timeout ?? postTimeout { req.timeoutInterval = t }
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
    fileprivate static func map(_ error: any Error) -> any Error {
        if error is ConnectorError || error is CancellationError { return error }
        if Task.isCancelled { return CancellationError() }
        return ConnectorError.unavailable(status: nil)
    }
}

/// 바이트 iterator에서 SSE 이벤트를 하나씩 당긴다.
/// @unchecked Sendable: iterator는 Sendable이 아니지만 AsyncThrowingStream(unfolding:)은 produce를 한 번에 하나씩만 부르므로
/// (동시 소비자 없음) 이 상자 안의 상태를 두 곳에서 동시에 만지지 않는다.
private final class SSEReader: @unchecked Sendable {
    private var bytes: URLSession.AsyncBytes.Iterator
    private var parser = SSEParser()
    private var line = Data()

    init(_ bytes: URLSession.AsyncBytes.Iterator) { self.bytes = bytes }

    /// 다음 이벤트. 연결이 끝나면 nil.
    func next() async throws -> StreamItem? {
        do {
            // URLSession.AsyncBytes.lines는 빈 줄(이벤트 경계)을 건너뛰어 SSE에 맞지 않아 바이트로 직접 나눈다.
            while let byte = try await bytes.next() {
                if byte == UInt8(ascii: "\n") {
                    defer { line.removeAll(keepingCapacity: true) }
                    if let item = try parser.feed(line) { return item }
                } else {
                    line.append(byte)
                    if line.count > SSEParser.maxEventBytes { throw ConnectorError.unavailable(status: nil) }
                }
            }
            return nil
        } catch {
            throw URLSessionTransport.map(error)
        }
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
