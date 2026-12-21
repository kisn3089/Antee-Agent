import Foundation
import Testing
@testable import AgentKit

// 대화 목록(ThreadStore)과 대화별 기록(ChatStore + thread.messages) 합치기. PROTOCOL.md §6B.

private func env(_ json: String) -> Envelope { try! JSONDecoder().decode(Envelope.self, from: Data(json.utf8)) }

/// ch=antee 봉투 하나(스트림 또는 응답 본문).
private func antee(_ body: String, id: String = UUID().uuidString, extra: String = "") -> String {
    #"{"v":1,"id":"\#(id)","ch":"antee","ts":"2026-12-21T09:00:00Z"\#(extra),"body":\#(body)}"#
}

/// 응답 본문(200)으로 줄 봉투.
private func reply(_ body: String) -> FakeConnector.Reply { .status(200, Data(antee(body).utf8)) }

private func thread(_ id: String, main: Bool = false, updated: String, archived: Bool = false, title: String = "제목", lastRun: String? = nil) -> String {
    let run = lastRun.map { #","lastRunId":"\#($0)""# } ?? ""
    return #"{"threadId":"\#(id)","agentId":"hermes","main":\#(main),"title":"\#(title)","titleSource":"auto","createdAt":"2026-12-21T08:00:00.000Z","updatedAt":"2026-12-21T\#(updated).000Z","archived":\#(archived)\#(run)}"#
}

/// AG-UI 이벤트 봉투(대화 t1).
private func agui(_ body: String, thread: String = "t1", run: String? = nil) -> ConnectionEvent {
    let r = run.map { #","runId":"\#($0)""# } ?? ""
    return .frame(env(#"{"v":1,"id":"\#(UUID().uuidString)","ch":"agui","ts":"2026-12-21T09:00:00Z","agentId":"hermes","threadId":"\#(thread)"\#(r),"body":\#(body)}"#))
}

private func messages(_ thread: String, _ list: [String], next: String? = nil, seq: Int = 0) -> String {
    let n = next.map { #","nextBefore":"\#($0)""# } ?? ""
    return #"{"type":"thread.messages.result","threadId":"\#(thread)","messages":[\#(list.joined(separator: ","))],"seq":\#(seq)\#(n)}"#
}

private func user(_ id: String, _ text: String) -> String { #"{"id":"\#(id)","role":"user","content":"\#(text)"}"# }
private func assistant(_ id: String, _ text: String) -> String { #"{"id":"\#(id)","role":"assistant","content":"\#(text)"}"# }

@MainActor private func eventually(_ cond: () -> Bool) async {
    for _ in 0..<300 where !cond() { try? await Task.sleep(for: .milliseconds(10)) }
}

private func texts(_ items: [ChatItem]) -> [String] {
    items.map {
        switch $0.kind {
        case .message(let m): m.text
        case .tool(let t): "tool:\(t.name):\(t.summary ?? "")"
        case .notice(let n, _): n
        }
    }
}

private func tempOutbox() throws -> Outbox {
    try Outbox(container: FileManager.default.temporaryDirectory.appending(path: "thread-test-\(UUID().uuidString)"))
}

@MainActor @Suite(.timeLimit(.minutes(1))) struct ThreadTests {
    /// 목록: 스냅숏 첫 쪽 + 쪽 넘김, upserted는 전체 교체, 기본 채팅은 main으로만, 보관 상태 유지.
    @Test func listMergesAndReplaces() {
        let store = ChatStore(outbox: nil)
        store.apply(.frame(env(antee(#"{"type":"thread.list.result","threads":[\#(thread("m", main: true, updated: "08:00:00")),\#(thread("a", updated: "10:00:00")),\#(thread("b", updated: "09:00:00"))],"nextBefore":"c1"}"#))))
        let threads = store.threads
        #expect(threads.main(of: "hermes")?.threadId == "m") // 가장 오래되었어도 main이 기본 채팅
        #expect(threads.sideChats(of: "hermes").map(\.threadId) == ["a", "b"])
        #expect(threads.hasMore(of: "hermes", archived: false))

        // 전체 교체: 새 레코드에 없는 필드(lastRunId)는 남지 않는다. 보관하면 사이드 채팅에서 빠지고 보관함에 남는다.
        store.apply(.frame(env(antee(#"{"type":"thread.upserted","thread":\#(thread("b", updated: "11:00:00", lastRun: "r9"))}"#))))
        #expect(threads.sideChats(of: "hermes").map(\.threadId) == ["b", "a"]) // 최근 활동 순
        #expect(threads.thread("b")?.lastRunId == "r9")
        store.apply(.frame(env(antee(#"{"type":"thread.upserted","thread":\#(thread("b", updated: "11:00:01", archived: true, title: "새 이름"))}"#))))
        #expect(threads.thread("b")?.lastRunId == nil && threads.thread("b")?.title == "새 이름")
        #expect(threads.sideChats(of: "hermes").map(\.threadId) == ["a"])
        #expect(threads.archived(of: "hermes").map(\.threadId) == ["b"])

        // 다음 쪽이 없는 스냅숏: 쪽에 없는 비보관 줄은 지운다(끊긴 동안 다른 기기가 보관했을 수 있다). 보관함 줄은 그대로.
        store.apply(.frame(env(antee(#"{"type":"thread.list.result","threads":[\#(thread("c", updated: "07:00:00"))]}"#))))
        #expect(!threads.hasMore(of: "hermes", archived: false))
        #expect(threads.sideChats(of: "hermes").map(\.threadId) == ["c"])
        #expect(threads.archived(of: "hermes").map(\.threadId) == ["b"])
    }

    /// 기본 채팅을 만들지 못한 목록(main 없음)도 받는다.
    @Test func listWithoutMain() {
        let store = ChatStore(outbox: nil)
        store.apply(.frame(env(antee(#"{"type":"thread.list.result","threads":[\#(thread("a", updated: "10:00:00"))]}"#))))
        #expect(store.threads.main(of: "hermes") == nil)
        #expect(store.threads.sideChats(of: "hermes").map(\.threadId) == ["a"])
        // 스냅숏 자리의 store_failed(대화·실행 없음)는 목록 오류로 보인다.
        store.apply(.frame(env(antee(#"{"type":"error","code":"store_failed","message":"대화 목록을 읽지 못했습니다"}"#))))
        #expect(store.threads.failure == "대화 목록을 읽지 못했습니다")
    }

    /// 보관함은 archived: true로 첫 쪽을 받고, 다음 쪽은 커서로.
    @Test func archivedListPages() async throws {
        let fake = FakeConnector()
        let store = ChatStore(outbox: nil)
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        fake.replyFrames(reply(#"{"type":"thread.list.result","threads":[\#(thread("x", updated: "10:00:00", archived: true))],"nextBefore":"z"}"#),
                         reply(#"{"type":"thread.list.result","threads":[\#(thread("y", updated: "09:00:00", archived: true))]}"#))
        await store.loadThreads(of: "hermes", archived: true, more: false)
        await store.loadThreads(of: "hermes", archived: true, more: true)
        await store.loadThreads(of: "hermes", archived: true, more: true) // 끝이라 보내지 않는다
        #expect(store.threads.archived(of: "hermes").map(\.threadId) == ["x", "y"])
        let sent = try fake.frames.map { try $0.decodeBody(Antee.Message.self) }
        #expect(sent == [.threadList(Antee.ThreadList(agentId: "hermes", archived: true)), .threadList(Antee.ThreadList(agentId: "hermes", archived: true, before: "z"))])
    }

    /// 기록: id로 합치고(완성본이 스트림 조각을 대신함), 이전 쪽은 앞에 붙인다. 승인 기록·도구 요약도 기록에서 보인다.
    @Test func historyMergesByIdAndPages() async throws {
        let fake = FakeConnector()
        let store = ChatStore(outbox: nil)
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }

        // 기록을 받기 전에 스트림으로 앞부분만 받은 답(START 있음).
        store.apply(agui(#"{"type":"TEXT_MESSAGE_START","messageId":"r1.m0","role":"assistant"}"#, run: "r1"))
        store.apply(agui(#"{"type":"TEXT_MESSAGE_CONTENT","messageId":"r1.m0","delta":"부분"}"#, run: "r1"))
        store.apply(agui(#"{"type":"TOOL_CALL_START","toolCallId":"tc","toolCallName":"terminal"}"#, run: "r1"))

        let approval = #"{"id":"ap.approval","role":"activity","activityType":"antee.approval","content":{"approvalId":"ap","runId":"r1","kind":"permission","msg":"터미널 명령 실행 승인 요청","requestedAt":"2026-12-21T09:00:00.000Z","outcome":"answered","decision":"once"}}"#
        let call = #"{"id":"tc.call","role":"assistant","toolCalls":[{"id":"tc","type":"function","function":{"name":"terminal","arguments":""}}]}"#
        let summary = #"{"id":"tc.summary","role":"activity","activityType":"antee.tool.summary","content":{"toolCallId":"tc","summary":"명령어 실행 중..."}}"#
        fake.replyFrames(reply(messages("t1", [user("u1", "질문"), call, summary, approval, assistant("r1.m0", "부분과 나머지")], next: "p2", seq: 1)),
                         reply(messages("t1", [user("u0", "처음"), assistant("r0.m0", "처음 답")])))
        await store.openHistory(of: "hermes", in: "t1")
        #expect(texts(store.items(in: "t1")) == ["질문", "tool:terminal:명령어 실행 중...", "승인 요청: 터미널 명령 실행 승인 요청 — 이번만 허용", "부분과 나머지"])
        #expect(store.history(in: "t1").nextBefore == "p2")

        // 응답에 이미 있는 메시지에는 스트림 조각을 덧붙이지 않는다(seq 뒤에 와도 id로 판단).
        store.apply(agui(#"{"type":"TEXT_MESSAGE_CONTENT","messageId":"r1.m0","delta":"부분과"}"#, run: "r1"))
        store.apply(agui(#"{"type":"TEXT_MESSAGE_END","messageId":"r1.m0"}"#, run: "r1"))
        #expect(texts(store.items(in: "t1")).last == "부분과 나머지")
        // 스트림으로 받은 도구 줄은 기록과 합쳐도 실행 id를 지켜, 실행이 끝나면 닫힌다.
        store.apply(agui(#"{"type":"RUN_FINISHED","threadId":"t1","runId":"r1"}"#, run: "r1"))
        #expect(store.items(in: "t1").contains { $0.kind == .tool(ToolActivity(name: "terminal", summary: "명령어 실행 중...", args: "", phase: .done)) })

        await store.openHistory(of: "hermes", in: "t1") // 이미 받았으면 다시 보내지 않는다
        await store.loadOlderHistory(of: "hermes", in: "t1")
        #expect(texts(store.items(in: "t1")).prefix(3) == ["처음", "처음 답", "질문"])
        #expect(store.history(in: "t1").nextBefore == nil)
        await store.loadOlderHistory(of: "hermes", in: "t1") // 처음까지 받았다
        let sent = try fake.frames.map { try $0.decodeBody(Antee.Message.self) }
        #expect(sent == [.threadMessages(Antee.ThreadMessages(threadId: "t1")), .threadMessages(Antee.ThreadMessages(threadId: "t1", before: "p2"))])
        // 기록에 있는 내 메시지는 이미 접수된 것이라 다음 메시지를 막지 않는다.
        #expect(store.canSend(to: "hermes", in: "t1"))
    }

    /// START를 못 받은 메시지(앞이 잘림)는 END 뒤 기록을 다시 받아 같은 id의 완성본으로 바꾼다.
    @Test func startlessMessageIsReplacedAfterEnd() async throws {
        let fake = FakeConnector()
        let store = ChatStore(outbox: nil)
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        fake.replyFrames(reply(messages("t1", [user("u1", "질문")])), reply(messages("t1", [user("u1", "질문"), assistant("r1.m0", "처음부터 끝까지")])))
        await store.openHistory(of: "hermes", in: "t1")

        store.apply(agui(#"{"type":"TEXT_MESSAGE_CONTENT","messageId":"r1.m0","delta":"끝까지"}"#, run: "r1"))
        #expect(texts(store.items(in: "t1")) == ["질문", "끝까지"])
        #expect(fake.frames.count == 1) // END 전에는 다시 받지 않는다(아직 저장 전)
        store.apply(agui(#"{"type":"TEXT_MESSAGE_END","messageId":"r1.m0"}"#, run: "r1"))
        await eventually { texts(store.items(in: "t1")) == ["질문", "처음부터 끝까지"] }
        #expect(texts(store.items(in: "t1")) == ["질문", "처음부터 끝까지"])
        #expect(fake.frames.count == 2)
    }

    /// 실행 도중 대화를 열었으면(그 실행의 메시지는 끝날 때 저장된다) 끝난 뒤 다시 받는다.
    @Test func refetchesAfterRunOpenedMidway() async throws {
        let fake = FakeConnector()
        let store = ChatStore(outbox: nil)
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        store.apply(.frame(try JSONDecoder().decode(Envelope.self, from: statusData("working", id: "run/r1"))))
        store.apply(agui(#"{"type":"RUN_STARTED","threadId":"t1","runId":"r1"}"#, run: "r1"))
        let call = #"{"id":"tc.call","role":"assistant","toolCalls":[{"id":"tc","type":"function","function":{"name":"terminal","arguments":""}}]}"#
        fake.replyFrames(reply(messages("t1", [user("u1", "질문"), call])), reply(messages("t1", [user("u1", "질문"), call, assistant("r1.m0", "끝")])))

        await store.openHistory(of: "hermes", in: "t1")
        #expect(store.items(in: "t1").last.map { $0.kind == .tool(ToolActivity(name: "terminal", args: "", phase: .running)) } == true) // 진행 중 실행의 도구
        #expect(fake.frames.count == 1)

        store.apply(agui(#"{"type":"RUN_FINISHED","threadId":"t1","runId":"r1"}"#, run: "r1"))
        await eventually { fake.frames.count == 2 && texts(store.items(in: "t1")).last == "끝" }
        #expect(texts(store.items(in: "t1")) == ["질문", "tool:terminal:", "끝"])
        #expect(store.items(in: "t1").compactMap { item -> ToolActivity.Phase? in if case .tool(let t) = item.kind { t.phase } else { nil } } == [.done])
    }

    /// 기록을 못 읽어도(store_failed 500) 화면에 오류만 보이고 정지(취소)는 그대로 된다.
    @Test func historyFailureKeepsStopWorking() async throws {
        let fake = FakeConnector()
        fake.replyFrames(.status(500, errorData("store_failed")))
        let store = ChatStore(outbox: try tempOutbox())
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        store.apply(.frame(try JSONDecoder().decode(Envelope.self, from: statusData("working", id: "run/r1"))))

        await store.openHistory(of: "hermes", in: "t1")
        #expect(store.history(in: "t1").failure != nil)
        #expect(store.cancel(agentId: "hermes", in: "t1"))
        await eventually { fake.frames.count == 2 }
        #expect(try fake.frames.last?.decodeBody(Antee.Message.self) == .runCancel(Antee.RunCancel(runId: "r1")))
    }

    /// 실행 도중의 저장 실패(requestId 없음, 봉투에 대화·실행)는 그 대화에 오류 줄로 남는다.
    @Test func storeFailedDuringRunGoesToThread() {
        let store = ChatStore(outbox: nil)
        store.apply(.frame(env(antee(#"{"type":"error","code":"store_failed","message":"저장 못 함"}"#, extra: #","agentId":"hermes","threadId":"t1","runId":"r1""#))))
        #expect(store.items(in: "t1").map(\.kind) == [.notice("저장 못 함", isError: true)])
        #expect(store.threads.failure == nil)
    }

    /// 정지 등으로 거절된 내 메시지는 다시 보내기로 같은 대화에 새 봉투로 보낸다.
    @Test func retrySendsFailedMessageAgain() async throws {
        let fake = FakeConnector()
        let store = ChatStore(outbox: try tempOutbox())
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        let key = try #require(store.send("하나", to: "hermes", in: "t1"))
        await eventually { fake.frames.count == 1 && store.pendingCount == 0 }
        let first = try #require(fake.frames.first)
        store.apply(.frame(try JSONDecoder().decode(Envelope.self, from: errorData("halted", requestId: first.id))))
        #expect(store.retry(first.id, to: "hermes", in: key) == "t1")
        await eventually { fake.frames.count == 2 }
        let second = try #require(fake.frames.last)
        #expect(second.id != first.id)
        #expect(try second.decodeBody(Antee.Message.self) == .runStart(Antee.RunStart(agentId: "hermes", threadId: "t1", input: "하나")))
        #expect(store.items(in: "t1").map(\.id) == [second.id]) // 실패한 줄은 지운다
        #expect(store.retry(second.id, to: "hermes", in: key) == nil) // 실패하지 않은 메시지는 아니다
    }

    /// 오프라인 큐: 새 채팅에서 보낸 메시지는 다시 보내도 threadId 없이(같은 봉투 id) 가고, 대화에서 보낸 것은 그 threadId를 지킨다.
    @Test func queuedRetransmitKeepsThread() async throws {
        let fake = FakeConnector()
        fake.replyFrames(.networkError, .networkError)
        let outbox = try tempOutbox()
        let store = ChatStore(outbox: outbox, backoff: Backoff(base: .seconds(60)))
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }

        let key = try #require(store.send("새 대화", to: "hermes", in: nil))
        await eventually { fake.frames.count == 1 }
        await store.flush() // 두 번째 연결 실패
        await store.flush() // 204
        #expect(outbox.pendingCount == 0)
        #expect(fake.frames.count == 3 && Set(fake.frames.map(\.id)) == [key])
        #expect(fake.frames.allSatisfy { (try? $0.decodeBody(Antee.Message.self)) == .runStart(Antee.RunStart(agentId: "hermes", input: "새 대화")) })

        // 커넥터가 만든 대화로 옮긴 뒤에는 그 대화로 보낸다. 재전송해도 같다.
        store.apply(agui(#"{"type":"TEXT_MESSAGE_START","messageId":"\#(key)","role":"user"}"#, thread: "t9"))
        store.apply(agui(#"{"type":"RUN_STARTED","threadId":"t9","runId":"r"}"#, thread: "t9", run: "r"))
        fake.replyFrames(.status(503))
        let next = try #require(store.send("이어서", to: "hermes", in: key))
        #expect(next == "t9")
        await eventually { fake.frames.count == 4 }
        await store.flush()
        #expect(outbox.pendingCount == 0)
        let retried = fake.frames.suffix(2)
        #expect(retried.count == 2 && Set(retried.map(\.id)).count == 1)
        #expect(retried.allSatisfy { (try? $0.decodeBody(Antee.Message.self)) == .runStart(Antee.RunStart(agentId: "hermes", threadId: "t9", input: "이어서")) })
    }

    /// 제목·보관은 thread.update로 보내고, 목록은 커넥터의 thread.upserted가 올 때만 바뀐다.
    @Test func renameAndArchiveSendUpdate() async throws {
        let fake = FakeConnector()
        let store = ChatStore(outbox: try tempOutbox())
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        defer { stream.cancel() }
        await eventually { store.connection == .connected }
        store.apply(.frame(env(antee(#"{"type":"thread.list.result","threads":[\#(thread("a", updated: "10:00:00"))]}"#))))

        #expect(!store.rename("a", to: "   "))
        #expect(store.rename("a", to: " 회의록 "))
        #expect(store.setArchived("a", true))
        await eventually { fake.frames.count == 2 }
        #expect(try fake.frames.map { try $0.decodeBody(Antee.Message.self) } == [
            .threadUpdate(Antee.ThreadUpdate(threadId: "a", title: "회의록")), .threadUpdate(Antee.ThreadUpdate(threadId: "a", archived: true)),
        ])
        #expect(store.threads.thread("a")?.title == "제목") // 커넥터가 알리기 전에는 그대로
    }

    // MARK: - 리뷰 반영 (PR #39)

    private func connected(_ fake: FakeConnector, outbox: Outbox? = nil) async -> (ChatStore, Task<Void, Never>) {
        let store = ChatStore(outbox: outbox, backoff: Backoff(base: .seconds(60)))
        let stream = Task { await store.run(transport: InMemoryTransport(connector: fake)) }
        await eventually { store.connection == .connected }
        return (store, stream)
    }

    private func snapshot(_ threads: String = "", next: String? = nil) -> ConnectionEvent {
        let n = next.map { #","nextBefore":"\#($0)""# } ?? ""
        return .frame(env(antee(#"{"type":"thread.list.result","threads":[\#(threads)]\#(n)}"#)))
    }

    /// 1. 새 채팅의 첫 메시지 에코 전에는 두 번째를 보내지 않는다. 에코를 놓친 채 스냅숏·커넥터 재시작을 받으면 안내로 바꾸고, 늦은 에코는 받아들인다.
    @Test func newChatWaitsForEchoAndOrphans() async throws {
        let fake = FakeConnector()
        let (store, stream) = await connected(fake, outbox: try tempOutbox())
        defer { stream.cancel() }
        let key = try #require(store.send("첫 지시", to: "hermes", in: nil))
        await eventually { store.pendingCount == 0 }
        #expect(!store.canSend(to: "hermes", in: key))
        #expect(store.send("두 번째", to: "hermes", in: key) == nil) // threadId 없이 나가 대화가 갈라지지 않게
        #expect(fake.frames.count == 1)
        #expect(!store.needsReopen(key))

        store.apply(snapshot(thread("t1", updated: "10:00:00")))
        #expect(store.needsReopen(key))
        #expect(!store.canSend(to: "hermes", in: key))

        store.apply(agui(#"{"type":"TEXT_MESSAGE_START","messageId":"\#(key)","role":"user"}"#))
        #expect(!store.needsReopen(key) && store.resolve(key) == "t1")
    }

    /// 1. 커넥터가 다시 시작해(instance 바뀜) 실행 전 막힘이 풀려도 새 채팅에는 보내지 않고 안내한다.
    @Test func restartOrphansNewChat() async throws {
        let fake = FakeConnector()
        let (store, stream) = await connected(fake, outbox: try tempOutbox())
        defer { stream.cancel() }
        func welcome(_ i: String) { store.apply(.frame(env(antee(#"{"type":"welcome","connectorVersion":"1","agui":"1.0","status":"s","agents":[],"instance":"\#(i)"}"#)))) }
        welcome("A")
        let key = try #require(store.send("첫 지시", to: "hermes", in: nil))
        await eventually { store.pendingCount == 0 }
        welcome("B")
        #expect(store.needsReopen(key))
        #expect(!store.canSend(to: "hermes", in: key))
    }

    /// 1. 실패한 첫 메시지만 있는 새 채팅은 다시 보낼 수 있고, 지워진 옛 메시지 id의 에코로는 옮기지 않는다.
    @Test func adoptsOnlyExactEcho() async throws {
        let fake = FakeConnector()
        fake.replyFrames(.status(400, errorData("invalid_body")))
        let (store, stream) = await connected(fake, outbox: try tempOutbox())
        defer { stream.cancel() }
        let key = try #require(store.send("하나", to: "hermes", in: nil))
        await eventually { store.items(in: key).first.map { if case .message(let m) = $0.kind { m.failure != nil } else { false } } == true }
        #expect(store.canSend(to: "hermes", in: key))
        #expect(store.retry(key, to: "hermes", in: key) == key)
        store.apply(agui(#"{"type":"TEXT_MESSAGE_START","messageId":"\#(key)","role":"user"}"#, thread: "tx"))
        #expect(store.resolve(key) == key) // 지운 메시지의 id라 옮기지 않는다
    }

    /// 2. 다시 받은 최신 쪽이 받아 둔 기록과 겹치지 않으면 옛 기록을 버리고 커서를 새로 정한다.
    @Test func nonOverlappingRefetchResets() async throws {
        let fake = FakeConnector()
        let (store, stream) = await connected(fake)
        defer { stream.cancel() }
        fake.replyFrames(reply(messages("t1", [user("u1", "옛"), assistant("a1", "옛 답")], next: "p2")),
                         reply(messages("t1", [user("u5", "새"), assistant("a5", "새 답")], next: "p9")))
        await store.openHistory(of: "hermes", in: "t1")
        store.apply(snapshot())
        await eventually { texts(store.items(in: "t1")) == ["새", "새 답"] }
        #expect(texts(store.items(in: "t1")) == ["새", "새 답"])
        #expect(store.history(in: "t1").nextBefore == "p9")
    }

    /// 3. 기록에 없는 알림 줄은 다시 받아도 원래 자리(바로 앞 항목 뒤)에 남는다.
    @Test func noticeKeepsPositionOnRefetch() async throws {
        let fake = FakeConnector()
        let (store, stream) = await connected(fake)
        defer { stream.cancel() }
        fake.replyFrames(reply(messages("t1", [user("u1", "질문"), assistant("a1", "답")])),
                         reply(messages("t1", [user("u1", "질문"), assistant("a1", "답"), user("u2", "다음"), assistant("a2", "다음 답")])))
        await store.openHistory(of: "hermes", in: "t1")
        store.apply(agui(#"{"type":"RUN_ERROR","message":"실패함"}"#, run: "r1"))
        store.apply(snapshot())
        await eventually { texts(store.items(in: "t1")).count == 5 }
        #expect(texts(store.items(in: "t1")) == ["질문", "답", "실패함", "다음", "다음 답"])
    }

    /// 4. 목록을 받기 전에는 기본 채팅이 있는지 모른다(loading). 받은 뒤에만 missing.
    @Test func mainChatLoadingUntilList() {
        let store = ChatStore(outbox: nil)
        #expect(store.threads.mainChat(of: "hermes") == .loading)
        store.apply(snapshot(thread("a", updated: "10:00:00")))
        #expect(store.threads.mainChat(of: "hermes") == .missing)
        store.apply(.frame(env(antee(#"{"type":"thread.upserted","thread":\#(thread("m", main: true, updated: "10:00:00"))}"#))))
        #expect(store.threads.mainChat(of: "hermes") == .thread("m"))
    }

    /// 5. 다음 쪽이 있는 첫 쪽은 그 쪽 범위(가장 오래된 갱신 시각 이후)의 빠진 줄만 지운다.
    @Test func firstPagePrunesOnlyCoveredRange() {
        let store = ChatStore(outbox: nil)
        store.apply(snapshot([thread("old", updated: "07:00:00"), thread("gone", updated: "09:30:00")].joined(separator: ",")))
        store.apply(snapshot([thread("m", main: true, updated: "06:00:00"), thread("a", updated: "10:00:00"), thread("b", updated: "09:00:00")].joined(separator: ","), next: "c"))
        #expect(store.threads.sideChats(of: "hermes").map(\.threadId) == ["a", "b", "old"])
    }

    /// 6. 요청 뒤 thread.upserted로 바뀐 줄은 그 요청의 (더 오래된) 응답이 덮지 않는다.
    @Test func listResponseDoesNotOverwriteNewerUpsert() throws {
        let threads = ThreadStore()
        let mark = threads.mark()
        let fresh = try JSONDecoder().decode(Antee.Thread.self, from: Data(thread("a", updated: "11:00:00", title: "새 제목").utf8))
        threads.upsert(fresh)
        let old = try JSONDecoder().decode(Antee.Thread.self, from: Data(thread("a", updated: "10:00:00", title: "옛 제목").utf8))
        threads.apply(Antee.ThreadListResult(threads: [old]), agentId: "hermes", archived: false, firstPage: true, since: mark)
        #expect(threads.thread("a")?.title == "새 제목")
    }

    /// 8. 화면에서 떠난 대화의 기록은 비우고 다시 열 때 받는다. 재연결 때는 보고 있는 대화만 다시 받는다.
    @Test func hiddenThreadIsDiscarded() async throws {
        let fake = FakeConnector()
        let (store, stream) = await connected(fake)
        defer { stream.cancel() }
        fake.replyFrames(reply(messages("t1", [user("u1", "하나")])), reply(messages("t2", [user("u2", "둘")])),
                         reply(messages("t2", [user("u2", "둘")])), reply(messages("t1", [user("u1", "하나")])))
        await store.openHistory(of: "hermes", in: "t1")
        await store.openHistory(of: "hermes", in: "t2")
        #expect(store.items(in: "t1").isEmpty && !store.history(in: "t1").loaded)
        // 화면에 없는 대화의 잘린 메시지는 END 뒤에도 받지 않는다(열 때 받는다).
        store.apply(agui(#"{"type":"TEXT_MESSAGE_CONTENT","messageId":"x.m0","delta":"잘림"}"#, thread: "t1", run: "x"))
        store.apply(agui(#"{"type":"TEXT_MESSAGE_END","messageId":"x.m0"}"#, thread: "t1", run: "x"))
        store.apply(snapshot())
        await eventually { fake.frames.count == 3 }
        try? await Task.sleep(for: .milliseconds(50))
        #expect(fake.frames.count == 3) // t2만 다시 받는다
        #expect(try fake.frames.last?.decodeBody(Antee.Message.self) == .threadMessages(Antee.ThreadMessages(threadId: "t2")))
        await store.openHistory(of: "hermes", in: "t1")
        #expect(texts(store.items(in: "t1")) == ["하나"])
    }

    /// 9. 사이드 채팅 쪽 넘김은 에이전트별(agentId): 스냅숏에 다음 쪽이 있으면 그 에이전트의 첫 쪽부터 받아 커서를 얻는다.
    @Test func sideChatPagingPerAgent() async throws {
        let fake = FakeConnector()
        let (store, stream) = await connected(fake)
        defer { stream.cancel() }
        store.apply(snapshot(thread("a", updated: "10:00:00"), next: "global"))
        #expect(store.threads.hasMore(of: "hermes", archived: false))
        fake.replyFrames(reply(#"{"type":"thread.list.result","threads":[\#(thread("a", updated: "10:00:00"))],"nextBefore":"h1"}"#),
                         reply(#"{"type":"thread.list.result","threads":[\#(thread("z", updated: "05:00:00"))]}"#))
        await store.loadThreads(of: "hermes", more: true)
        await store.loadThreads(of: "hermes", more: true)
        #expect(!store.threads.hasMore(of: "hermes", archived: false))
        #expect(store.threads.sideChats(of: "hermes").map(\.threadId) == ["a", "z"])
        let sent = try fake.frames.map { try $0.decodeBody(Antee.Message.self) }
        #expect(sent == [.threadList(Antee.ThreadList(agentId: "hermes")), .threadList(Antee.ThreadList(agentId: "hermes", before: "h1"))])
    }

    // MARK: - 읽음 표시(기기별)

    private func decoded(_ id: String, updated: String) throws -> Antee.Thread {
        try JSONDecoder().decode(Antee.Thread.self, from: Data(thread(id, updated: updated).utf8))
    }

    /// 처음 받은 대화는 읽은 것, 그 뒤 갱신되면 읽지 않음, 열면 읽음. 열려 있는 동안의 갱신은 읽은 것.
    @Test func unreadAfterUpdateUntilViewed() throws {
        let threads = ThreadStore()
        threads.apply(Antee.ThreadListResult(threads: [try decoded("a", updated: "10:00:00"), try decoded("b", updated: "10:00:00")]),
                      agentId: nil, archived: false, firstPage: true)
        #expect(!threads.isUnread(threads.thread("a")!))
        threads.upsert(try decoded("a", updated: "11:00:00"))
        #expect(threads.isUnread(threads.thread("a")!))
        threads.viewing = "a"
        threads.viewing = "b"
        #expect(!threads.isUnread(threads.thread("a")!))
        threads.upsert(try decoded("b", updated: "12:00:00")) // 보고 있는 대화
        threads.viewing = nil
        #expect(!threads.isUnread(threads.thread("b")!))
        threads.upsert(try decoded("c", updated: "12:00:00")) // 다른 기기가 시작한 새 대화
        #expect(!threads.isUnread(threads.thread("c")!))
    }

    /// 읽음 기준은 앱을 다시 켜도 남는다: 꺼진 동안 갱신된 대화는 읽지 않음.
    @Test func unreadPersistsAcrossLaunches() throws {
        let suite = "antee-test-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        ThreadStore(defaults: defaults).upsert(try decoded("a", updated: "10:00:00"))
        let relaunched = ThreadStore(defaults: defaults)
        relaunched.apply(Antee.ThreadListResult(threads: [try decoded("a", updated: "11:00:00")]), agentId: nil, archived: false, firstPage: true)
        #expect(relaunched.isUnread(relaunched.thread("a")!))
    }

    /// 목록 한 쪽은 대화 수와 상관없이 한 번만 저장한다. 다음 쪽 없는 스냅숏은 없어진 대화의 기록을 지우고, forgetSeen은 모두 지운다.
    @Test func seenSavesOncePrunesAndForgets() throws {
        let suite = "antee-test-\(UUID().uuidString)"
        let defaults = try #require(CountingDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let threads = ThreadStore(defaults: defaults)
        threads.apply(Antee.ThreadListResult(threads: try ["a", "b", "c"].map { try decoded($0, updated: "10:00:00") }), agentId: nil, archived: false, firstPage: true)
        #expect(defaults.saves == 1)
        threads.apply(Antee.ThreadListResult(threads: [try decoded("a", updated: "10:00:00")]), agentId: nil, archived: false, firstPage: true)
        #expect(defaults.saves == 2)
        #expect((defaults.dictionary(forKey: ThreadStore.seenKey) as? [String: String])?.keys.sorted() == ["a"])
        threads.forgetSeen()
        #expect(defaults.dictionary(forKey: ThreadStore.seenKey) == nil)
    }
}

/// 저장(set) 횟수를 세는 UserDefaults.
private final class CountingDefaults: UserDefaults, @unchecked Sendable {
    var saves = 0
    override func set(_ value: Any?, forKey defaultName: String) {
        saves += 1
        super.set(value, forKey: defaultName)
    }
}
