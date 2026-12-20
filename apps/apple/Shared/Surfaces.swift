// 떠 있는 버튼·막대의 바탕. 새 시스템 효과(Liquid Glass, iOS·macOS 26)가 있으면 쓰고 없으면 시스템 재료로 그린다(DESIGN.md §8.9).
// "투명도 줄이기"·"대비 증가"는 두 경로 모두 시스템이 처리한다.
import SwiftUI

extension View {
    /// 둥근 버튼·이름표·입력창의 바탕.
    @ViewBuilder func floatingSurface(in shape: some InsettableShape) -> some View {
        if #available(iOS 26, macOS 26, *) {
            glassEffect(.regular, in: shape)
        } else {
            background(.regularMaterial, in: shape)
                .overlay { shape.strokeBorder(.separator) }
        }
    }

    /// 위·아래 막대. 스크롤 내용이 막대 밑으로 지나가고, 막대 쪽 가장자리는 흐려진다.
    @ViewBuilder func floatingBar(edge: VerticalEdge, @ViewBuilder content: () -> some View) -> some View {
        if #available(iOS 26, macOS 26, *) {
            safeAreaBar(edge: edge, content: content)
        } else {
            safeAreaInset(edge: edge) { content().background(.bar) }
        }
    }
}

/// 둥근 메뉴 버튼(44pt). 아이폰에서 사이드바를 연다.
struct MenuButton: View {
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: "line.3.horizontal")
                .font(.system(size: 18, weight: .medium)) // 고정 44pt 원 안의 아이콘이라 글자 크기를 따라 키우지 않는다
                .frame(width: 44, height: 44)
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .floatingSurface(in: Circle())
        .accessibilityLabel("사이드바 열기")
        .accessibilityShowsLargeContentViewer { Label("사이드바 열기", systemImage: "line.3.horizontal") }
    }
}
