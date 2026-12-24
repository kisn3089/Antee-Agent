import Foundation
import Testing
@testable import AgentKit

private func tempContainer() throws -> URL {
    let url = FileManager.default.temporaryDirectory.appending(path: "outbox-test-\(UUID().uuidString)")
    try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
    return url
}

private func respond(_ approvalId: String) throws -> Envelope {
    try Envelope(ch: Channel.antee, body: Antee.ApprovalRespond(approvalId: approvalId, decision: "once"))
}

private func files(_ box: Outbox) throws -> [String] {
    try FileManager.default.contentsOfDirectory(atPath: box.directory.path).sorted()
}

@Suite(.timeLimit(.minutes(1))) struct OutboxTests {
    @Test func enqueueWritesOneFilePerFrameAtomically() throws {
        let box = try Outbox(container: tempContainer())
        let f = try respond("a")
        try box.enqueue(f)
        let names = try files(box)
        #expect(names.count == 1) // 임시 파일이 남지 않는다
        #expect(names[0].hasSuffix("-\(f.id).json"))
        #expect(names[0].prefix(20).allSatisfy { $0.isNumber }) // 고정 폭 시각: 이름순 = 시간순
        let saved = try JSONDecoder().decode(Envelope.self, from: Data(contentsOf: box.directory.appending(path: names[0])))
        #expect(saved == f)
    }

    /// 경로 탐색 방지: 봉투 id가 파일 이름이 되므로 폴더 밖을 가리킬 수 있는 id는 받지 않는다.
    @Test(arguments: ["", "../x", "a/b", "..", ".", "a\u{0}b", "한글", String(repeating: "a", count: 129)])
    func rejectsUnsafeID(_ id: String) throws {
        let box = try Outbox(container: tempContainer())
        var f = try respond("a")
        f.id = id
        #expect(throws: (any Error).self) { try box.enqueue(f) }
        #expect(try files(box).isEmpty)
    }

    @Test func flushSendsInOrderAndDeletesOn2xx() async throws {
        let box = try Outbox(container: tempContainer())
        let frames = try (0..<5).map { try respond("ap\($0)") }
        for f in frames { try box.enqueue(f) }
        let c = FakeConnector()
        let r = await box.flush(via: InMemoryTransport(connector: c))
        #expect(r == FlushResult(sent: 5))
        #expect(c.frames == frames) // 넣은 순서대로
        #expect(try files(box).isEmpty)
    }

    /// 대화 저장이 안 될 때(500) run.start는 남기고 정지·승인 응답은 먼저 보낸다. 남겨 둔 것끼리는 순서를 지킨다.
    @Test func storeFailureDoesNotBlockHalt() async throws {
        let box = try Outbox(container: tempContainer())
        let start1 = try Envelope(ch: Channel.antee, body: Antee.RunStart(agentId: "a", input: "1"))
        let start2 = try Envelope(ch: Channel.antee, body: Antee.RunStart(agentId: "a", input: "2"))
        let title = try Envelope(ch: Channel.antee, body: Antee.ThreadUpdate(threadId: "t", title: "x"))
        let answer = try respond("p")
        let halt = try Envelope(ch: Channel.antee, body: Antee.AgentHalt())
        for f in [start1, title, answer, halt, start2] { try box.enqueue(f) }
        let c = FakeConnector()
        c.replyFrames(.status(500, errorData("store_failed")))
        let r = await box.flush(via: InMemoryTransport(connector: c))
        #expect(c.frames == [start1, answer, halt]) // title·start2는 남겨 둔 start1을 앞지르지 않는다
        #expect(r.sent == 2 && r.stopped == .unavailable(status: 500) && r.rejected.isEmpty)
        #expect(box.pendingIDs == [start1.id, title.id, start2.id])

        let again = await box.flush(via: InMemoryTransport(connector: c))
        #expect(again == FlushResult(sent: 3))
        #expect(c.frames.suffix(3) == [start1, title, start2])
    }

    /// soul.*도 진행을 커넥터 DB에 저장하는 프레임이다: 500이면 남겨 두고 뒤의 저장이 필요 없는 프레임은 먼저 보낸다. 뒤 soul.*는 앞지르지 않는다.
    @Test func soulStoreFailureIsHeld() async throws {
        let box = try Outbox(container: tempContainer())
        let keep = try Envelope(ch: Channel.antee, body: Antee.SoulKeep(sessionId: "s", baseRevision: 1), agentId: "a")
        let halt = try Envelope(ch: Channel.antee, body: Antee.AgentHalt())
        let cancel = try Envelope(ch: Channel.antee, body: Antee.SoulCancel(sessionId: "s"), agentId: "a")
        for f in [keep, halt, cancel] { try box.enqueue(f) }
        let c = FakeConnector()
        c.replyFrames(.status(500, errorData("store_failed")))
        let r = await box.flush(via: InMemoryTransport(connector: c))
        #expect(c.frames == [keep, halt])
        #expect(r.sent == 1 && r.stopped == .unavailable(status: 500))
        #expect(box.pendingIDs == [keep.id, cancel.id])
        _ = await box.flush(via: InMemoryTransport(connector: c))
        #expect(c.frames.suffix(2) == [keep, cancel])
    }

    /// 409(킬 스위치 중 거절)는 프레임 탓이 아니라 지우지 않고 멈춘다.
    @Test func conflictKeeps() async throws {
        let box = try Outbox(container: tempContainer())
        let f = try respond("a")
        try box.enqueue(f)
        let c = FakeConnector()
        c.replyFrames(.status(409, errorData("halted")))
        let r = await box.flush(via: InMemoryTransport(connector: c))
        #expect(r.sent == 0 && r.rejected.isEmpty && box.pendingIDs == [f.id])
        if case .rejected(409, let e?)? = r.stopped { #expect(e.code == "halted") } else { Issue.record("409가 멈춤 이유가 아님: \(String(describing: r.stopped))") }
    }

    /// 페어링 해제: 큐를 통째로(쓰다 남은 .tmp 포함) 비운다. 남은 봉투를 읽는 pendingFrames는 보낼 순서대로.
    @Test func removeAllAndPendingFrames() throws {
        let box = try Outbox(container: tempContainer())
        let a = try respond("a"), b = try respond("b")
        try box.enqueue(a)
        try box.enqueue(b)
        #expect(box.pendingFrames() == [a, b])
        FileManager.default.createFile(atPath: box.directory.appending(path: ".x.tmp").path, contents: Data("전문".utf8))
        box.removeAll()
        #expect(try files(box).isEmpty)
    }

    /// macOS는 entitlement 없이도 App Group 경로를 주지만 쓰지 못한다: 그러면 앱 폴더로 간다. 쓸 수 있으면 그대로.
    /// 앱 폴더 쪽은 경로만 확인한다(만들지 않음: 테스트가 실제 ~/Library에 쓰지 않게).
    @Test func defaultContainerFallsBackWhenGroupIsUnwritable() throws {
        let fm = FileManager.default
        let writable = try tempContainer()
        #expect(try Outbox.defaultContainer(group: writable) == writable)
        let locked = try tempContainer()
        try fm.setAttributes([.posixPermissions: 0o500], ofItemAtPath: locked.path)
        defer { try? fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: locked.path) }
        #expect(try Outbox.defaultContainer(group: locked) != locked)
        #expect(!fm.fileExists(atPath: locked.appending(path: "outbox").path))
        #expect(try Outbox.defaultContainer(group: nil) != locked)
    }

    /// 쓰다가 죽어 남은 .tmp: 1분 넘은 것만 다음에 열 때 지운다(지금 쓰는 중인 것은 둔다).
    @Test func staleTempsAreRemovedOnOpen() throws {
        let container = try tempContainer()
        let box = try Outbox(container: container)
        let fm = FileManager.default
        let old = box.directory.appending(path: ".old.tmp"), fresh = box.directory.appending(path: ".fresh.tmp")
        fm.createFile(atPath: old.path, contents: Data("a".utf8))
        fm.createFile(atPath: fresh.path, contents: Data("b".utf8))
        try fm.setAttributes([.modificationDate: Date.now.addingTimeInterval(-120)], ofItemAtPath: old.path)
        _ = try Outbox(container: container)
        #expect(try files(box) == [".fresh.tmp"])
    }

    @Test func rejected4xxIsDeletedAndReported() async throws {
        let box = try Outbox(container: tempContainer())
        let bad = try respond("bad"), good = try respond("good")
        try box.enqueue(bad)
        try box.enqueue(good)
        let c = FakeConnector()
        c.replyFrames(.status(422, errorData("unsupported", requestId: bad.id)))
        let r = await box.flush(via: InMemoryTransport(connector: c))
        #expect(r.sent == 1 && r.stopped == nil)
        #expect(r.rejected == [Rejection(frame: bad, error: .rejected(status: 422, error: Antee.Error(code: "unsupported", message: "m", requestId: bad.id)))])
        #expect(try files(box).isEmpty)
    }

    /// 5xx·오프라인: 지우지 않고 멈춘다(뒤 파일도 보내지 않아 순서 유지). 다시 연결되면 남은 것을 보낸다.
    @Test func unavailableKeepsFilesAndResends() async throws {
        let box = try Outbox(container: tempContainer())
        let frames = try (0..<3).map { try respond("ap\($0)") }
        for f in frames { try box.enqueue(f) }
        let c = FakeConnector()
        c.replyFrames(.status(204), .status(503, errorData("identify_failed")))
        let first = await box.flush(via: InMemoryTransport(connector: c))
        #expect(first == FlushResult(sent: 1, stopped: .unavailable(status: 503)))
        #expect(try files(box).count == 2)

        c.replyFrames(.networkError)
        #expect(await box.flush(via: InMemoryTransport(connector: c)) == FlushResult(stopped: .unavailable(status: nil)))
        #expect(try files(box).count == 2)

        let last = await box.flush(via: InMemoryTransport(connector: c))
        #expect(last == FlushResult(sent: 2))
        #expect(c.frames.map(\.id) == [frames[0], frames[1], frames[1], frames[1], frames[2]].map(\.id)) // 같은 id로 다시(멱등)
        #expect(try files(box).isEmpty)
    }

    /// 403(해제됨): 멈추고 파일을 남긴다. 다시 페어링하면 보낼 수 있다.
    @Test func forbiddenStopsAndKeeps() async throws {
        let box = try Outbox(container: tempContainer())
        try box.enqueue(respond("a"))
        let c = FakeConnector()
        c.replyFrames(.status(403, errorData("forbidden")))
        #expect(await box.flush(via: InMemoryTransport(connector: c)) == FlushResult(stopped: .forbidden))
        #expect(box.pendingCount == 1)
    }

    /// 421 wrong_host 같은 프레임과 무관한 4xx는 모든 프레임이 같은 답을 받으므로 지우지 않고 멈춘다(큐 전체 유실 방지).
    @Test(arguments: [421, 404])
    func misconfiguredKeepsAll(status: Int) async throws {
        let box = try Outbox(container: tempContainer())
        for i in 0..<3 { try box.enqueue(respond("ap\(i)")) }
        let c = FakeConnector()
        c.replyFrames(.status(status, errorData("wrong_host")))
        #expect(await box.flush(via: InMemoryTransport(connector: c)) == FlushResult(stopped: .misconfigured(status: status)))
        #expect(box.pendingCount == 3 && c.frames.count == 1)
    }

    /// 여러 프로세스(여기서는 여러 Task)가 잠금 없이 동시에 넣어도 파일이 섞이거나 깨지지 않는다.
    @Test func concurrentEnqueueIsSafe() async throws {
        let box = try Outbox(container: tempContainer())
        let frames = try (0..<200).map { try respond("ap\($0)") }
        try await withThrowingTaskGroup(of: Void.self) { group in
            for f in frames { group.addTask { try box.enqueue(f) } }
            try await group.waitForAll()
        }
        let names = try files(box)
        #expect(names.count == 200 && Set(names.map { $0.prefix(20) }).count == 200) // 시각이 겹치지 않는다
        let saved = try names.map { try JSONDecoder().decode(Envelope.self, from: Data(contentsOf: box.directory.appending(path: $0))) }
        #expect(Set(saved.map(\.id)) == Set(frames.map(\.id)))
    }

    /// 비우기가 겹쳐도(앱과 위젯이 동시에) 크래시·손상 없이 모두 보내고 지운다. 같은 파일을 두 번 보내는 것은 허용(멱등).
    @Test func overlappingFlushes() async throws {
        let box = try Outbox(container: tempContainer())
        let frames = try (0..<50).map { try respond("ap\($0)") }
        for f in frames { try box.enqueue(f) }
        let c = FakeConnector()
        let t = InMemoryTransport(connector: c)
        async let a = box.flush(via: t)
        async let b = box.flush(via: t)
        let (ra, rb) = await (a, b)
        #expect(ra.sent + rb.sent >= 50 && ra.rejected.isEmpty && rb.rejected.isEmpty)
        #expect(Set(c.frames.map(\.id)) == Set(frames.map(\.id)))
        #expect(try files(box).isEmpty)
    }

    /// 앱이 다시 시작해도(새 인스턴스) 남은 파일을 보낸다. 쓰다 죽어 남은 임시 파일은 보내지 않는다.
    @Test func newInstanceResendsLeftovers() async throws {
        let container = try tempContainer()
        let f = try respond("a")
        try Outbox(container: container).enqueue(f)
        let box = try Outbox(container: container)
        try Data("반쯤".utf8).write(to: box.directory.appending(path: ".dead.tmp"))
        let c = FakeConnector()
        #expect(await box.flush(via: InMemoryTransport(connector: c)) == FlushResult(sent: 1))
        #expect(c.frames == [f])
        #expect(try files(box) == [".dead.tmp"])
    }

    /// 읽을 수 없는 파일은 큐를 막지 않게 버리고 알린다.
    @Test func corruptFileIsDroppedAndReported() async throws {
        let box = try Outbox(container: tempContainer())
        try Data("{".utf8).write(to: box.directory.appending(path: "00000000000000000001-x.json"))
        let f = try respond("a")
        try box.enqueue(f)
        let c = FakeConnector()
        let r = await box.flush(via: InMemoryTransport(connector: c))
        #expect(r == FlushResult(sent: 1, rejected: [Rejection(frame: nil, error: nil)]))
        #expect(c.frames == [f])
    }
}
