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
                    .disabled(!isOpen && drag == nil) // 닫혀 있을 때 외장 키보드 초점이 들어가지 않게. 끌어 여는 중에는 흐려 보이지 않게 둔다
                    .accessibilityHidden(!isOpen)
                    .accessibilityAction(.escape) { isOpen = false } // VoiceOver 두 손가락 Z 동작
                content
                    .disabled(isOpen) // 외장 키보드 초점이 가려진 대화로 가지 않게. ChatView는 이때 키보드도 내린다
                    .accessibilityHidden(isOpen)
                    .frame(width: geo.size.width)
                    .background(.background)
                    // clipShape는 안전 영역 안쪽만 남기므로, 화면 끝까지 넓힌 mask로 모서리를 둥글린다.
                    .mask { RoundedRectangle(cornerRadius: x > 0 ? 40 : 0, style: .continuous).ignoresSafeArea() }
                    // simultaneous: 대화의 스크롤·누르기를 막지 않고 함께 인식한다. 열려 있을 때는 아래 덮개가 대신 받는다.
                    .simultaneousGesture(openSwipe(width: width, edge: geo.safeAreaInsets.leading + 24), including: isOpen ? .subviews : .all)
                    .overlay { if isOpen { closeArea(width: width) } }
                    .offset(x: x)
            }
            // 손을 떼거나 열림이 바뀔 때만 움직임을 넣는다. 끄는 동안은 손가락을 그대로 따라간다.
            .animation(reduceMotion ? nil : .snappy, value: [isOpen, drag != nil])
        }
        .background { Rectangle().fill(.background.secondary).ignoresSafeArea() }
        // 화면이 크게 바뀌었다고 VoiceOver에 알려 초점을 보이는 쪽으로 옮긴다.
        .onChange(of: isOpen) { AccessibilityNotification.ScreenChanged().post() }
    }

    /// 열렸을 때 남은 대화 전체를 덮는 투명한 버튼. 누르거나 되밀면 닫는다.
    private func closeArea(width: CGFloat) -> some View {
        Color.clear
            .contentShape(Rectangle())
            .ignoresSafeArea()
            .onTapGesture { isOpen = false }
            // .global: 끌면 이 영역도 함께 밀리므로 자기 좌표로 재면 이동량이 떨린다.
            .gesture(DragGesture(coordinateSpace: .global)
                .updating($drag) { value, state, _ in state = value.translation.width }
                .onEnded { isOpen = width + $0.predictedEndTranslation.width > width / 2 })
            .accessibilityElement()
            .accessibilityLabel("사이드바 닫기")
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { isOpen = false }
    }

    /// 왼쪽 가장자리(edge 안쪽)에서 시작해 뚜렷하게 가로로 움직일 때만 연다. 세로로 움직이면 아무것도 하지 않아 스크롤이 그대로 된다.
    /// 시작 위치를 가장자리로 묶는 이유: 말풍선 안에서 글자 선택 손잡이를 가로로 끄는 동작과 겹치지 않게.
    private func openSwipe(width: CGFloat, edge: CGFloat) -> some Gesture {
        DragGesture(coordinateSpace: .global)
            .updating($drag) { value, state, _ in
                // 한 번 열기로 인식했으면(state != nil) 손가락이 조금 휘어도 계속 따라간다.
                if state != nil || Self.opens(value, edge: edge) { state = value.translation.width }
            }
            .onEnded { value in
                // 놓은 속도까지 반영한 도착 위치가 절반을 넘으면 연다.
                if Self.opens(value, edge: edge), value.predictedEndTranslation.width > width / 2 { isOpen = true }
            }
    }

    private static func opens(_ value: DragGesture.Value, edge: CGFloat) -> Bool {
        value.startLocation.x <= edge && value.translation.width > 2 * abs(value.translation.height)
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
