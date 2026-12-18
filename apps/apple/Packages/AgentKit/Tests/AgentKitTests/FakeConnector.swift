import Foundation
import os
@testable import AgentKit

/// 테스트용 커넥터. 응답을 미리 적어 두고 받은 요청을 기록한다. 모양은 connector/server·connector/auth 실제 동작을 따른다.
/// 같은 커넥터를 두 전송 구현(InMemoryTransport, URLSessionTransport + StubURLProtocol)에 물려 계약 테스트를 돌린다.
/// @unchecked Sendable: 모든 상태를 lock 안에서만 만지므로 여러 스레드에서 불러도 안전하다(컴파일러가 확인할 수 없어 직접 보증).
final class FakeConnector: @unchecked Sendable {
    enum Reply: Sendable {
        case status(Int, Data = Data())
        case networkError
    }
    enum StreamScript: Sendable {
        case events([StreamItem]) // 200으로 열고 이벤트를 보낸 뒤 끊는다
        case status(Int)
        case networkError
    }

    private let lock = NSLock()
    private var frameReplies: [Reply] = []
    private var pairReplies: [Reply] = []
    private var streamScripts: [StreamScript] = []
    private var _frames: [Envelope] = []
    private var _tokens: [String] = []
    private var _lastEventIDs: [String?] = []
    private var _closedOpen = 0
    private var _pulled = 0

    /// 각 요청에 차례로 줄 응답. 다 쓰면 frames·pair는 204, stream은 열린 채로 아무것도 보내지 않는다.
    func replyFrames(_ r: Reply...) { lock.withLock { frameReplies += r } }
    func replyPair(_ r: Reply...) { lock.withLock { pairReplies += r } }
    func replyStream(_ s: StreamScript...) { lock.withLock { streamScripts += s } }

    var frames: [Envelope] { lock.withLock { _frames } }
    var tokens: [String] { lock.withLock { _tokens } }
    var lastEventIDs: [String?] { lock.withLock { _lastEventIDs } }
    /// 열어 두기만 한 스트림(스크립트 소진)이 소비자 쪽에서 닫힌 횟수(URLProtocol이면 stopLoading).
    var closedOpenStreams: Int { lock.withLock { _closedOpen } }
    /// 인메모리 스트림에서 소비자가 이벤트를 당겨 간 횟수(배압 확인용).
    var pulled: Int { lock.withLock { _pulled } }
    func markClosed() { lock.withLock { _closedOpen += 1 } }
    func markPulled() { lock.withLock { _pulled += 1 } }

    func frame(_ env: Envelope) -> Reply {
        lock.withLock {
            _frames.append(env)
            return frameReplies.isEmpty ? .status(204) : frameReplies.removeFirst()
        }
    }

    func pair(_ token: String) -> Reply {
        lock.withLock {
            _tokens.append(token)
            return pairReplies.isEmpty ? .status(204) : pairReplies.removeFirst()
        }
    }

    /// nil = 열어 두고 아무것도 보내지 않는다(끊기지 않은 연결).
    func stream(lastEventID: String?) -> StreamScript? {
        lock.withLock {
            _lastEventIDs.append(lastEventID)
            return streamScripts.isEmpty ? nil : streamScripts.removeFirst()
        }
    }
}

// MARK: - 커넥터가 보내는 모양

let welcomeData = Data(#"{"v":1,"id":"w","ch":"antee","ts":"2026-12-17T09:00:00Z","body":{"type":"welcome","connectorVersion":"test","agui":"1.0","status":"osc7501-0.4","agents":[{"id":"hermes","kind":"hermes"}]}}"#.utf8)

/// server.fail과 같은 error 봉투.
func errorData(_ code: String, requestId: String? = nil) -> Data {
    let rid = requestId.map { #","requestId":"\#($0)""# } ?? ""
    return Data(#"{"v":1,"id":"e","ch":"antee","ts":"2026-12-17T09:00:00Z","body":{"type":"error","code":"\#(code)","message":"m"\#(rid)}}"#.utf8)
}

/// ch=status upsert 봉투(JSON). id nil = 루트 레코드.
func statusData(_ state: String, id: String? = nil, agent: String = "hermes", envID: String = UUID().uuidString) -> Data {
    let rid = id.map { #""\#($0)""# } ?? "null"
    return Data(#"{"v":1,"id":"\#(envID)","ch":"status","ts":"2026-12-17T09:00:00Z","agentId":"\#(agent)","body":{"op":"upsert","record":{"agentId":"\#(agent)","id":\#(rid),"state":"\#(state)"}}}"#.utf8)
}

// MARK: - 테스트 대역 전송: HTTP 없이 FakeConnector를 바로 부른다

struct InMemoryTransport: ConnectorTransport {
    let connector: FakeConnector

    func pair(token: String) async throws { _ = try Self.result(connector.pair(token)) }

    func send(_ frame: Envelope) async throws -> Envelope? {
        let body = try Self.result(connector.frame(frame))
        return body.isEmpty ? nil : try? JSONDecoder().decode(Envelope.self, from: body)
    }

    func openStream(lastEventID: String?) async throws -> AsyncThrowingStream<StreamItem, any Error> {
        switch connector.stream(lastEventID: lastEventID) {
        case .events(let items):
            // 당기는 방식: 소비자가 달라고 할 때만 하나씩(URLSessionTransport와 같은 배압 모양)
            let rest = OSAllocatedUnfairLock(initialState: items[...])
            let c = connector
            return AsyncThrowingStream {
                rest.withLock { r in
                    guard let item = r.popFirst() else { return nil }
                    c.markPulled()
                    return item
                }
            }
        case .status(let code):
            try ConnectorError.check(status: code, body: Data())
            return AsyncThrowingStream { $0.finish() }
        case .networkError:
            throw ConnectorError.unavailable(status: nil)
        case nil:
            let c = connector
            // 끝나지 않음. 소비자 Task가 취소되면 시퀀스가 끝나고 onTermination이 불린다
            return AsyncThrowingStream { $0.onTermination = { _ in c.markClosed() } }
        }
    }

    private static func result(_ r: FakeConnector.Reply) throws -> Data {
        switch r {
        case .status(let code, let body):
            try ConnectorError.check(status: code, body: body)
            return body
        case .networkError:
            throw ConnectorError.unavailable(status: nil)
        }
    }
}

// MARK: - URLProtocol 대역: URLSession 요청을 네트워크 대신 FakeConnector로 보낸다

/// URLProtocol: URLSession이 요청을 실제로 보내는 부분을 갈아 끼우는 Foundation 공식 확장점(TS의 fetch 목과 비슷).
/// 테스트마다 다른 host를 써서 병렬 테스트끼리 섞이지 않게 host → 커넥터로 찾는다.
/// @unchecked Sendable: URLProtocol은 Sendable이 아니지만 URLSession이 한 요청을 한 스레드 흐름에서만 다룬다.
final class StubURLProtocol: URLProtocol, @unchecked Sendable {
    private static let connectors = OSAllocatedUnfairLock(initialState: [String: FakeConnector]())

    /// 이 커넥터로 가는 URLSessionTransport를 만든다.
    static func transport(for connector: FakeConnector) -> URLSessionTransport {
        let host = "c-\(UUID().uuidString.lowercased()).example.ts.net"
        connectors.withLock { $0[host] = connector }
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [StubURLProtocol.self]
        return URLSessionTransport(baseURL: URL(string: "https://\(host)/")!, session: URLSession(configuration: config))
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    private var hanging = false
    private var connector: FakeConnector?
    override func stopLoading() {
        if hanging { connector?.markClosed() } // 열어 둔 스트림이 취소로 닫힘
    }

    override func startLoading() {
        guard let url = request.url, let host = url.host(),
              let connector = Self.connectors.withLock({ $0[host] }) else {
            return client!.urlProtocol(self, didFailWithError: URLError(.cannotFindHost))
        }
        switch (request.httpMethod ?? "GET", url.path()) {
        case ("POST", "/v1/frames"):
            guard let env = try? JSONDecoder().decode(Envelope.self, from: body()) else { return respond(.status(400, errorData("invalid_frame"))) }
            respond(connector.frame(env))
        case ("POST", "/v1/pair"):
            guard let req = try? JSONDecoder().decode(PairRequest.self, from: body()) else { return respond(.status(400, errorData("invalid_body"))) }
            respond(connector.pair(req.token))
        case ("GET", "/v1/stream"):
            switch connector.stream(lastEventID: request.value(forHTTPHeaderField: "Last-Event-ID")) {
            case .events(let items):
                head(200, contentType: "text/event-stream")
                // server.stream과 같은 모양: 이벤트마다 id:(있으면) + data: 한 줄 + 빈 줄, 사이사이 heartbeat ":".
                var text = ":\n\n"
                for item in items {
                    if let id = item.id { text += "id: \(id)\n" }
                    text += "data: \(String(decoding: item.data, as: UTF8.self))\n\n:\n\n"
                }
                client!.urlProtocol(self, didLoad: Data(text.utf8))
                client!.urlProtocolDidFinishLoading(self)
            case .status(let code):
                respond(.status(code, errorData(code == 403 ? "forbidden" : "identify_failed")))
            case .networkError:
                respond(.networkError)
            case nil:
                hanging = true
                self.connector = connector
                head(200, contentType: "text/event-stream") // 열어 두기만 한다. 취소되면 stopLoading
            }
        default:
            respond(.status(404, errorData("not_found")))
        }
    }

    private func respond(_ reply: FakeConnector.Reply) {
        switch reply {
        case .status(let code, let body):
            head(code, contentType: "application/json")
            if !body.isEmpty { client!.urlProtocol(self, didLoad: body) }
            client!.urlProtocolDidFinishLoading(self)
        case .networkError:
            client!.urlProtocol(self, didFailWithError: URLError(.networkConnectionLost))
        }
    }

    private func head(_ code: Int, contentType: String) {
        let resp = HTTPURLResponse(url: request.url!, statusCode: code, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": contentType])!
        client!.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
    }

    /// URLSession은 httpBody를 스트림으로 바꿔 넘기므로 스트림에서 읽는다.
    private func body() -> Data {
        if let b = request.httpBody { return b }
        guard let s = request.httpBodyStream else { return Data() }
        s.open()
        defer { s.close() }
        var data = Data()
        var buf = [UInt8](repeating: 0, count: 4096)
        while s.hasBytesAvailable {
            let n = s.read(&buf, maxLength: buf.count)
            if n <= 0 { break }
            data.append(buf, count: n)
        }
        return data
    }
}
