import Foundation
import Testing
@testable import AgentKit

/// 커넥터 골든 출력(Hermes 캡처 → 커넥터 변환 결과, `connector/adapters/hermes/testdata/golden`). 앱이 실제로 받는 봉투 순서 그대로다.
private func golden(_ name: String) throws -> [Envelope] {
    var url = URL(fileURLWithPath: #filePath)
    for _ in 0..<7 { url.deleteLastPathComponent() } // Tests/AgentKitTests/파일 → 저장소 루트
    let text = try String(contentsOf: url.appending(path: "connector/adapters/hermes/testdata/golden/\(name).jsonl"), encoding: .utf8)
    return try text.split(separator: "\n").map { try JSONDecoder().decode(Envelope.self, from: Data($0.utf8)) }
}

private func tempOutbox() throws -> Outbox {
    try Outbox(container: FileManager.default.temporaryDirectory.appending(path: "chat-test-\(UUID().uuidString)"))
}

private func env(_ json: String) -> Envelope { try! JSONDecoder().decode(Envelope.self, from: Data(json.utf8)) }

/// 조건이 참이 될 때까지 잠깐씩 기다린다(스트림·보내기는 다른 Task에서 돈다).
@MainActor private func eventually(_ cond: () -> Bool) async {
    for _ in 0..<300 where !cond() { try? await Task.sleep(for: .milliseconds(10)) }
}

private func tool(_ item: ChatItem) -> ToolActivity? { if case .tool(let t) = item.kind { t } else { nil } }
private func message(_ item: ChatItem) -> ChatMessage? { if case .message(let m) = item.kind { m } else { nil } }

@MainActor @Suite(.timeLimit(.minutes(1))) struct ChatStoreTests {
    @Test func buildsTranscriptFromGoldenRun() throws {
        let frames = try golden("run-basic")
        let store = ChatStore(outbox: nil)
        for f in frames { store.apply(.frame(f)) }

        let items = store.items(in: frames[0].threadId)
        #expect(items.compactMap(tool).map(\.name) == ["read_file", "terminal"])
        #expect(items.compactMap(tool).map(\.summary) == ["파일 읽는 중...", "명령어 실행 중..."])
        #expect(items.compactMap(tool).allSatisfy { $0.phase == .done }) // RUN_FINISHED가 닫는다(TOOL_CALL_END만으로는 아님)
        let messages = items.compactMap(message)
        #expect(messages.count == 1)
        let deltas = frames.compactMap { f -> String? in
            if case .textMessageContent(let e)? = try? f.decodeBody(AGUI.Event.self) { e.delta } else { nil }
        }
        #expect(messages[0].text == deltas.joined())
        #expect(messages[0].role == .assistant && !messages[0].isStreaming)
        #expect(store.items(in: "other").isEmpty)
    }

    @Test func toolStaysRunningAfterEndUntilRunCloses() throws {
        let frames = try golden("run-basic")
        let store = ChatStore(outbox: nil)
        // 첫 TOOL_CALL_END까지만
        let firstEnd = frames.firstIndex { $0.body["type"] == .string("TOOL_CALL_END") }!
        for f in frames[...firstEnd] { store.apply(.frame(f)) }
        #expect(store.items(in: frames[0].threadId).compactMap(tool).first?.phase == .running)
    }

    @Test func cancelledAndFailedRuns() throws {
        let stop = ChatStore(outbox: nil)
        for f in try golden("run-stop") { stop.apply(.frame(f)) }
        let items = stop.items(in: "fixture-run-stop-150102")
        #expect(items.compactMap(tool).map(\.phase) == [.cancelled])
        #expect(items.last.map { $0.kind == .notice("실행을 취소했습니다.", isError: false) } == true)

        let bogus = ChatStore(outbox: nil)
        for f in try golden("model-bogus") { bogus.apply(.frame(f)) }
        guard case .notice(let text, let isError)? = bogus.items(in: "fixture-model-bogus-150102").last?.kind else { Issue.record("오류 알림 없음"); return }
        #expect(isError && text.contains("no-such-model"))
    }

    /// 같은 봉투를 다시 받거나(이어받기 겹침) 재연결 때 welcome + 상태 스냅숏을 받아도 대화가 늘지 않는다.
    @Test func replayAndSnapshotDoNotDuplicate() throws {
        let frames = try golden("run-basic")
        let store = ChatStore(outbox: nil)
        for f in frames { store.apply(.frame(f)) }
        let before = store.items(in: frames[0].threadId)

        store.apply(.state(.waiting(retryIn: .seconds(1))))
        store.apply(.state(.connecting))
        store.apply(.state(.connected))
        store.apply(.frame(try JSONDecoder().decode(Envelope.self, from: welcomeData)))
        store.apply(.frame(env(#"{"v":1,"id":"s","ch":"status","ts":"2026-12-17T09:00:00Z","body":{"op":"snapshot","records":[{"agentId":"hermes","id":null,"state":"idle"}]}}"#)))
        for f in frames { store.apply(.frame(f)) }

        #expect(store.items(in: frames[0].threadId) == before)
        #expect(store.agents == [Antee.Agent(id: "hermes", kind: "hermes")])
        #expect(store.status.root(of: "hermes")?.state == "idle") // 상태는 StatusStore가 스냅숏으로 교체
        #expect(store.connection == .connected)
    }

    /// 세션이 바뀌어 `run`을 새 전송으로 다시 불러도 SSE 순번을 이어 `Last-Event-ID`로 보낸다(그 사이 이벤트를 놓치지 않게).
    @Test func resumesAcrossRunCalls() async throws {
        let frames = try golden("run-basic")
        let fake = FakeConnector()
        let items = try frames.prefix(3).enumerated().map { StreamItem(id: "\($0.offset + 1)", data: try JSONEncoder().encode($0.element)) }
        fake.replyStream(.events([StreamItem(id: nil, data: welcomeData)] + items))
        let store = ChatStore(outbox: nil)

        let first = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        await eventually { store.items(in: frames[0].threadId).count == 1 }
        first.cancel()
        await first.value

        let second = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        await eventually { fake.lastEventIDs.count == 2 }
        second.cancel()
        #expect(fake.lastEventIDs == [nil, "3"])
        #expect(store.agents.map(\.id) == ["hermes"])
    }

    @Test func sendEnqueuesRunStartAndFlushes() async throws {
        let fake = FakeConnector()
        let outbox = try tempOutbox()
        let store = ChatStore(outbox: outbox)
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }

        // 새 채팅(키 없음): 봉투 id가 임시 대화 키다.
        let key = try #require(store.send("  안녕  ", to: "hermes", in: nil))
        await eventually { fake.frames.count == 1 && store.pendingCount == 0 }
        let sent = try #require(fake.frames.first)
        #expect(sent.ch == Channel.antee)
        #expect(sent.agentId == "hermes") // 커넥터 error가 봉투 agentId를 복사한다
        #expect(try sent.decodeBody(Antee.Message.self) == .runStart(Antee.RunStart(agentId: "hermes", threadId: nil, input: "안녕")))
        #expect(outbox.pendingCount == 0) // 2xx를 받은 파일은 지운다
        #expect(key == sent.id)
        #expect(store.items(in: key).map(\.id) == [sent.id]) // 사용자 메시지 = 봉투 id
        #expect(store.threadId(for: key) == nil) // 커넥터가 대화를 만들기 전
        #expect(store.send("   ", to: "hermes", in: key) == nil)

        // 커넥터가 되보낸 내 메시지는 글을 두 번 쌓지 않고, 다른 기기가 보낸 메시지는 새로 붙는다(PROTOCOL.md §6B).
        for (id, text) in [(sent.id, "안녕"), ("other-device", "나도")] {
            for (n, body) in [#"{"type":"TEXT_MESSAGE_START","messageId":"\#(id)","role":"user"}"#,
                              #"{"type":"TEXT_MESSAGE_CONTENT","messageId":"\#(id)","delta":"\#(text)"}"#,
                              #"{"type":"TEXT_MESSAGE_END","messageId":"\#(id)"}"#].enumerated() {
                store.apply(.frame(env(#"{"v":1,"id":"\#(id).e\#(n)","ch":"agui","ts":"2026-12-17T09:00:00Z","agentId":"hermes","threadId":"t1","body":\#(body)}"#)))
            }
        }
        // 되보낸 내 메시지로 새 채팅이 커넥터가 만든 대화(t1)로 바뀐다(ADR-031: threadId 없이 보내 커넥터가 만든 대화로 전환).
        #expect(store.resolve(key) == "t1" && store.threadId(for: key) == "t1")
        #expect(store.items(in: key) == store.items(in: "t1"))
        let texts = store.items(in: key).map { if case .message(let m) = $0.kind { "\(m.role) \(m.text) \(m.isStreaming)" } else { "" } }
        #expect(texts == ["user 안녕 false", "user 나도 false"])

        // 다른 기기가 시작한 새 대화(t2)는 이 화면의 대화를 옮기지 않는다.
        store.apply(.frame(env(#"{"v":1,"id":"o.0","ch":"agui","ts":"2026-12-17T09:00:00Z","agentId":"hermes","threadId":"t2","body":{"type":"TEXT_MESSAGE_START","messageId":"o","role":"user"}}"#)))
        #expect(store.resolve(key) == "t1")
        // 고른 대화의 threadId로 다음 메시지를 보낸다("마지막 대화" 지름길 없음).
        store.apply(.frame(env(#"{"v":1,"id":"r.0","ch":"agui","ts":"2026-12-17T09:00:00Z","agentId":"hermes","threadId":"t1","runId":"r","body":{"type":"RUN_STARTED","threadId":"t1","runId":"r"}}"#)))
        #expect(store.send("또", to: "hermes", in: key) == "t1")
        await eventually { fake.frames.count == 2 }
        guard case .runStart(let next)? = try fake.frames.last?.decodeBody(Antee.Message.self) else { Issue.record("run.start 아님"); return }
        #expect(next.threadId == "t1")
        #expect(fake.frames[0].id != fake.frames[1].id) // 봉투마다 새 id(멱등 키)
    }

    @Test func failedSendStaysQueuedRejectedIsMarked() async throws {
        let fake = FakeConnector()
        fake.replyFrames(.status(503), .status(400, errorData("invalid_body")))
        let outbox = try tempOutbox()
        let store = ChatStore(outbox: outbox)
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }

        let key = try #require(store.send("하나", to: "hermes", in: nil))
        await eventually { fake.frames.count == 1 }
        await store.flush() // 첫 시도 결과가 반영될 때까지(겹친 비우기는 다음 응답 400을 받는다)
        await eventually { outbox.pendingCount == 0 }
        // 503은 남겼다가 다음 비우기에서 400으로 거절되어 지워지고, 메시지는 실패로 표시된다.
        #expect(fake.frames.count == 2 && fake.frames[0].id == fake.frames[1].id) // 같은 봉투를 다시 보냄
        await eventually { store.items(in: key).first.flatMap(message)?.failure != nil }
        #expect(store.items(in: key).first.flatMap(message)?.failure == "m")
    }

    @Test func unavailableKeepsFrame() async throws {
        let fake = FakeConnector()
        fake.replyFrames(.networkError, .networkError, .networkError)
        let outbox = try tempOutbox()
        let store = ChatStore(outbox: outbox, backoff: Backoff(base: .seconds(60))) // 자동 재시도가 끼지 않게
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        let key = store.send("하나", to: "hermes", in: nil)
        await store.flush()
        #expect(outbox.pendingCount == 1)
        #expect(store.pendingCount == 1)
        #expect(store.items(in: key).first.flatMap(message)?.failure == nil) // 실패가 아니라 "보내는 중"
    }

    @Test func errorWithRequestIdMarksMessage() throws {
        let store = ChatStore(outbox: try tempOutbox())
        let key = store.send("하나", to: "hermes", in: nil)
        let id = try #require(store.items(in: key).first?.id)
        store.apply(.frame(try JSONDecoder().decode(Envelope.self, from: errorData("halted", requestId: id))))
        #expect(store.items(in: key).count == 1)
        #expect(store.items(in: key).first.flatMap(message)?.failure == "m")
    }

    /// 취소할 실행은 AG-UI가 아니라 상태 레코드(run/<runId>)에서 찾는다.
    @Test func cancelUsesRunRecord() async throws {
        let fake = FakeConnector()
        let store = ChatStore(outbox: try tempOutbox())
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }

        #expect(!store.cancel(agentId: "hermes", in: "t1")) // 진행 중인 실행 없음
        store.apply(.frame(try JSONDecoder().decode(Envelope.self, from: statusData("working", id: "run/r1"))))
        // 어느 대화의 실행인지 모르면(기록·목록을 못 읽음) 모든 대화에서 멈출 수 있다.
        #expect(store.activeRunId(of: "hermes", in: "t1") == "r1")
        #expect(store.activeRunId(of: "hermes", in: nil) == "r1")
        #expect(store.cancel(agentId: "hermes", in: "t1"))
        await eventually { fake.frames.count == 1 }
        #expect(try fake.frames.first?.decodeBody(Antee.Message.self) == .runCancel(Antee.RunCancel(runId: "r1")))
    }

    /// 스트림은 붙어 있는데 POST가 503이면 다음 재연결을 기다리지 않고 백오프로 다시 보낸다.
    @Test func unavailableRetriesWithBackoff() async throws {
        let fake = FakeConnector()
        fake.replyFrames(.status(503), .status(503))
        let outbox = try tempOutbox()
        let store = ChatStore(outbox: outbox, backoff: Backoff(base: .milliseconds(10)))
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        store.send("하나", to: "hermes", in: nil)
        await eventually { outbox.pendingCount == 0 && store.pendingCount == 0 }
        #expect(fake.frames.count == 3) // 503, 503, 204
        #expect(Set(fake.frames.map(\.id)).count == 1)
    }

    /// 커넥터가 재시작하면 RUN_FINISHED 없이 상태 스냅숏만 온다. 실행 레코드가 사라지면 열린 메시지·도구를 닫는다.
    @Test func snapshotWithoutRunRecordClosesOpenItems() throws {
        let frames = try golden("run-basic")
        let store = ChatStore(outbox: nil)
        let firstText = frames.firstIndex { $0.body["type"] == .string("TEXT_MESSAGE_CONTENT") }!
        for f in frames[...firstText] { store.apply(.frame(f)) }
        #expect(store.items(in: frames[0].threadId).compactMap(message).first?.isStreaming == true)

        store.apply(.frame(env(#"{"v":1,"id":"s","ch":"status","ts":"2026-12-17T09:00:00Z","body":{"op":"snapshot","records":[{"agentId":"hermes","id":null,"state":"idle"}]}}"#)))
        let items = store.items(in: frames[0].threadId)
        #expect(items.compactMap(message).allSatisfy { !$0.isStreaming })
        #expect(items.compactMap(tool).allSatisfy { $0.phase == .cancelled })
    }

    /// 실행 레코드가 아직 working이면 닫지 않는다.
    @Test func workingRunRecordKeepsItemsOpen() throws {
        let frames = try golden("run-basic")
        let store = ChatStore(outbox: nil)
        let firstTool = frames.firstIndex { $0.body["type"] == .string("TOOL_CALL_START") }!
        for f in frames[...(firstTool + 2)] { store.apply(.frame(f)) } // START, ACTIVITY_SNAPSHOT, 상태 upsert(working)
        #expect(store.items(in: frames[0].threadId).compactMap(tool).first?.phase == .running)
    }

    /// "답하는 중" 점: 일하는 중(상태 레코드)이고 자라나는 글자·도구 줄이 없을 때만 보인다.
    @Test func awaitingOutputFollowsRunRecordAndTranscript() {
        let store = ChatStore(outbox: nil)
        func run(_ state: String) {
            store.apply(.frame(env(#"{"v":1,"id":"\#(UUID().uuidString)","ch":"status","ts":"2026-12-17T09:00:00Z","agentId":"hermes","body":{"op":"upsert","record":{"agentId":"hermes","id":"run/r1","state":"\#(state)"}}}"#)))
        }
        func event(_ body: String) {
            store.apply(.frame(env(#"{"v":1,"id":"\#(UUID().uuidString)","ch":"agui","ts":"2026-12-17T09:00:00Z","agentId":"hermes","threadId":"t1","runId":"r1","body":\#(body)}"#)))
        }
        run("working")
        #expect(!store.isAwaitingOutput(from: "hermes", in: "t1")) // 아직 연결 전
        store.apply(.state(.connected))
        #expect(store.isAwaitingOutput(from: "hermes", in: "t1"))
        event(#"{"type":"TEXT_MESSAGE_START","messageId":"m1","role":"assistant"}"#)
        #expect(store.isAwaitingOutput(from: "hermes", in: "t1")) // 빈 말풍선 대신 점
        event(#"{"type":"TEXT_MESSAGE_CONTENT","messageId":"m1","delta":"안녕"}"#)
        #expect(!store.isAwaitingOutput(from: "hermes", in: "t1"))
        event(#"{"type":"TEXT_MESSAGE_END","messageId":"m1"}"#)
        #expect(store.isAwaitingOutput(from: "hermes", in: "t1")) // 실행은 계속된다
        event(#"{"type":"TOOL_CALL_START","toolCallId":"t1","toolCallName":"terminal"}"#)
        #expect(!store.isAwaitingOutput(from: "hermes", in: "t1")) // 도구 줄이 진행 중을 보인다
        event(#"{"type":"TOOL_CALL_RESULT","messageId":"m2","toolCallId":"t1","content":""}"#)
        #expect(store.isAwaitingOutput(from: "hermes", in: "t1"))
        run("blocked")
        #expect(!store.isAwaitingOutput(from: "hermes", in: "t1")) // 사람을 기다린다
        run("done")
        #expect(!store.isAwaitingOutput(from: "hermes", in: "t1"))
    }

    /// 보내면 RUN_STARTED(실행 연결)까지, 실행 중에는 상태 레코드가 끝날 때까지 다음 메시지를 막는다.
    @Test func canSendWaitsForRun() async throws {
        let fake = FakeConnector()
        let store = ChatStore(outbox: try tempOutbox())
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        #expect(store.canSend(to: "hermes", in: nil))
        let key = store.send("하나", to: "hermes", in: nil)
        await eventually { store.pendingCount == 0 }
        #expect(!store.canSend(to: "hermes", in: key)) // 큐는 비었지만 아직 RUN_STARTED 전
        #expect(store.canSend(to: "hermes", in: "other")) // 다른 대화는 막지 않는다
        store.apply(.frame(env(#"{"v":1,"id":"e.0","ch":"agui","ts":"2026-12-17T09:00:00Z","agentId":"hermes","threadId":"t1","body":{"type":"TEXT_MESSAGE_START","messageId":"\#(key!)","role":"user"}}"#)))
        #expect(!store.canSend(to: "hermes", in: key)) // 에코만 받음

        store.apply(.frame(env(#"{"v":1,"id":"r.0","ch":"agui","ts":"2026-12-17T09:00:00Z","agentId":"hermes","threadId":"t1","runId":"r","body":{"type":"RUN_STARTED","threadId":"t1","runId":"r"}}"#)))
        store.apply(.frame(try JSONDecoder().decode(Envelope.self, from: statusData("working", id: "run/r"))))
        #expect(!store.canSend(to: "hermes", in: key)) // 실행 중
        store.apply(.frame(try JSONDecoder().decode(Envelope.self, from: statusData("done", id: "run/r"))))
        #expect(store.canSend(to: "hermes", in: key))
    }

    /// RUN_STARTED 전에 커넥터가 다시 시작하면(welcome instance가 바뀜) 실행 전 메시지의 막힘을 푼다. 같은 커넥터면 풀지 않는다.
    @Test func connectorRestartReleasesUnstartedMessage() {
        let store = ChatStore(outbox: nil)
        func welcome(_ instance: String) {
            store.apply(.frame(env(#"{"v":1,"id":"w\#(instance)","ch":"antee","ts":"2026-12-17T09:00:00Z","body":{"type":"welcome","connectorVersion":"1","agui":"1.0","status":"s","agents":[],"instance":"\#(instance)"}}"#)))
        }
        welcome("A")
        for (n, body) in [#"{"type":"TEXT_MESSAGE_START","messageId":"m1","role":"user"}"#, #"{"type":"TEXT_MESSAGE_END","messageId":"m1"}"#].enumerated() {
            store.apply(.frame(env(#"{"v":1,"id":"m1.\#(n)","ch":"agui","ts":"2026-12-17T09:00:00Z","agentId":"hermes","threadId":"t1","body":\#(body)}"#)))
        }
        #expect(!store.canSend(to: "hermes", in: "t1")) // 에코만 받고 아직 RUN_STARTED 전
        welcome("A")
        #expect(!store.canSend(to: "hermes", in: "t1")) // 같은 커넥터에 다시 붙음: 아직 접수 중일 수 있다
        welcome("B")
        #expect(store.canSend(to: "hermes", in: "t1"))
    }

    /// 커넥터가 다시 시작해도 아직 큐에 있는(커넥터가 받기 전인) 메시지는 풀지 않는다: 큐가 비면 곧 실행될 메시지다.
    @Test func restartKeepsQueuedMessageBlocked() async throws {
        let fake = FakeConnector()
        fake.replyFrames(.status(503))
        let store = ChatStore(outbox: try tempOutbox(), backoff: Backoff(base: .milliseconds(20), cap: .milliseconds(20)))
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        func welcome(_ instance: String) {
            store.apply(.frame(env(#"{"v":1,"id":"w\#(instance)","ch":"antee","ts":"2026-12-17T09:00:00Z","body":{"type":"welcome","connectorVersion":"1","agui":"1.0","status":"s","agents":[],"instance":"\#(instance)"}}"#)))
        }
        welcome("A")
        let key = store.send("하나", to: "hermes", in: nil)
        welcome("B") // 아직 503으로 큐에 있다
        await eventually { store.pendingCount == 0 } // 백오프로 다시 보내 2xx
        #expect(fake.frames.count == 2)
        #expect(!store.canSend(to: "hermes", in: key)) // 커넥터가 이제 받았으니 RUN_STARTED를 기다린다
    }
}
