// 손으로 쓴 파일. 대화가 새 글자를 따라 맨 아래로 내려갈지의 판단. 화면은 위치만 넘기고 결과를 읽는다.
import CoreGraphics

/// 맨 아래를 보고 있으면 따라가고, 사용자가 위로 올리면 멈추고, 다시 맨 아래로 오면 따라간다.
/// "맨 아래에서 멀다"만으로는 멈추지 않는다: 긴 글이 한꺼번에 붙거나 키보드가 올라와도 잠깐 멀어지기 때문이다.
public struct ScrollFollow: Sendable {
    public var isFollowing = true
    private var top: CGFloat?

    public init() {}

    /// top: 내용 위쪽 끝의 화면 위치(위로 올려 보면 커진다). distanceToEnd: 보이는 영역 아래에 남은 내용 길이.
    public mutating func moved(top: CGFloat, distanceToEnd: CGFloat) {
        defer { self.top = top }
        if distanceToEnd <= 8 {
            isFollowing = true
        } else if let old = self.top, top > old + 0.5 { // 내용이 붙을 때 top은 그대로거나 작아진다. 커지면 사용자가 올린 것
            isFollowing = false
        }
    }
}
