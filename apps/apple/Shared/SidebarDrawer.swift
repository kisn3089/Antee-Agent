// 아이폰(좁은 폭) 틀: 메뉴 버튼이나 왼쪽 가장자리 쓸기로 대화가 오른쪽으로 밀려나며 사이드바가 보인다(DESIGN.md §8.1).
// iPad·Mac은 NavigationSplitView를 쓴다(ConnectedView).
#if os(iOS)
import SwiftUI

struct SidebarDrawer<Sidebar: View, Content: View>: View {
    @Binding var isOpen: Bool
    @ViewBuilder let sidebar: Sidebar
    @ViewBuilder let content: Content

    /// 끄는 중의 가로 이동량. nil = 끌지 않음. @GestureState라 시스템이 제스처를 취소해도(전화 등) 저절로 nil로 돌아온다.
    @GestureState private var drag: CGFloat?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        GeometryReader { geo in
            let width = min(geo.size.width * 0.8, 340)
            let x = min(max((isOpen ? width : 0) + (drag ?? 0), 0), width)
            ZStack(alignment: .leading) {
                sidebar
                    .frame(width: width)
                    .accessibilityHidden(!isOpen)
                    .accessibilityAction(.escape) { isOpen = false } // VoiceOver 두 손가락 Z 동작
                content
                    .disabled(isOpen) // 외장 키보드 초점이 가려진 대화로 가지 않게. ChatView는 이때 키보드도 내린다
                    .accessibilityHidden(isOpen)
                    .frame(width: geo.size.width)
                    .background(.background)
                    // clipShape는 안전 영역 안쪽만 남기므로, 화면 끝까지 넓힌 mask로 모서리를 둥글린다.
                    .mask { RoundedRectangle(cornerRadius: x > 0 ? 40 : 0, style: .continuous).ignoresSafeArea() }
                    .overlay(alignment: .leading) { handle(width: width, leadingInset: geo.safeAreaInsets.leading) }
                    .offset(x: x)
            }
            // 손을 떼거나 열림이 바뀔 때만 움직임을 넣는다. 끄는 동안은 손가락을 그대로 따라간다.
            .animation(reduceMotion ? nil : .snappy, value: [isOpen, drag != nil])
        }
        .background { Rectangle().fill(.background.secondary).ignoresSafeArea() }
        // 화면이 크게 바뀌었다고 VoiceOver에 알려 초점을 보이는 쪽으로 옮긴다.
        .onChange(of: isOpen) { AccessibilityNotification.ScreenChanged().post() }
    }

    /// 제스처를 받는 투명한 영역. 닫혔을 때는 왼쪽 여백(16pt, 말풍선·버튼이 없는 곳)만 덮어
    /// 대화의 세로 스크롤·글자 선택과 다투지 않는다. 열렸을 때는 남은 대화 전체를 덮어 누르거나 되밀면 닫는다.
    @ViewBuilder private func handle(width: CGFloat, leadingInset: CGFloat) -> some View {
        if isOpen {
            Color.clear
                .contentShape(Rectangle())
                .ignoresSafeArea()
                .onTapGesture { isOpen = false }
                .gesture(slide(width: width))
                .accessibilityElement()
                .accessibilityLabel("사이드바 닫기")
                .accessibilityAddTraits(.isButton)
                .accessibilityAction { isOpen = false }
        } else {
            Color.clear
                .frame(width: 16 + leadingInset) // 가로 화면에서는 노치 옆 여백까지
                .contentShape(Rectangle())
                .offset(x: -leadingInset)
                .gesture(slide(width: width))
                .accessibilityHidden(true)
        }
    }

    private func slide(width: CGFloat) -> some Gesture {
        // .global: 끌면 이 영역도 함께 밀리므로 자기 좌표로 재면 이동량이 떨린다.
        DragGesture(coordinateSpace: .global)
            .updating($drag) { value, state, _ in state = value.translation.width }
            .onEnded { value in
                // 놓은 속도까지 반영한 도착 위치가 절반을 넘으면 연다.
                isOpen = (isOpen ? width : 0) + value.predictedEndTranslation.width > width / 2
            }
    }
}

#Preview {
    @Previewable @State var isOpen = true
    SidebarDrawer(isOpen: $isOpen) {
        Text("사이드바")
    } content: {
        VStack { MenuButton { isOpen = true }; Spacer() }.frame(maxWidth: .infinity)
    }
}
#endif
