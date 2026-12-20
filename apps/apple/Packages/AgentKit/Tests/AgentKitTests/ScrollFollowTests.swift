import Testing
@testable import AgentKit

@Test func followsUntilUserScrollsUp() {
    var f = ScrollFollow()
    f.moved(top: -500, distanceToEnd: 0)
    f.moved(top: -500, distanceToEnd: 300) // 긴 글이 붙음(스크롤이 따라가기 전)
    #expect(f.isFollowing)
    f.moved(top: -800, distanceToEnd: 0) // 따라 내려감
    f.moved(top: -780, distanceToEnd: 20) // 사용자가 위로 올림
    #expect(!f.isFollowing)
    f.moved(top: -780, distanceToEnd: 120) // 읽는 동안 글이 더 붙음
    f.moved(top: -850, distanceToEnd: 50) // 조금 내림
    #expect(!f.isFollowing)
    f.moved(top: -900, distanceToEnd: 0) // 맨 아래로 돌아옴
    #expect(f.isFollowing)
}
