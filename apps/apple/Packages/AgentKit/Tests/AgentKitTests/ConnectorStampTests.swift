#if os(macOS)
import Foundation
import Testing
@testable import AgentKit

/// 앱 업데이트 뒤 옛 커넥터 재시작 판단(ADR-028).
struct ConnectorStampTests {
    @Test func restartsOnlyWhenEnabledAndChanged() throws {
        let name = "connector-stamp-test-\(UUID().uuidString)"
        let d = try #require(UserDefaults(suiteName: name))
        defer { d.removePersistentDomain(forName: name) }
        let stamp = ConnectorStamp(defaults: d)

        #expect(stamp.needsRestart(enabled: true, current: "1-1")) // 지문 없이 등록된 옛 버전
        #expect(!stamp.needsRestart(enabled: false, current: "1-1")) // 사용자가 끈 서버는 켜지 않는다
        #expect(!stamp.needsRestart(enabled: true, current: nil)) // 바이너리를 못 읽으면 건드리지 않는다
        stamp.save("1-1")
        #expect(!stamp.needsRestart(enabled: true, current: "1-1"))
        #expect(stamp.needsRestart(enabled: true, current: "2-2"))
    }

    @Test func fingerprintChangesWithFile() throws {
        let url = FileManager.default.temporaryDirectory.appending(path: "stamp-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: url) }
        #expect(ConnectorStamp.of(url) == nil)
        try Data("a".utf8).write(to: url)
        let first = try #require(ConnectorStamp.of(url))
        try Data("bb".utf8).write(to: url)
        #expect(ConnectorStamp.of(url) != first)
    }
}
#endif
