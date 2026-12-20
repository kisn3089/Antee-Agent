// 에이전트 아바타. 지금은 중립 자리표시 그림이고, 상태별 루프 영상(DESIGN.md §8.2, ADR-018)은 P5에서 이 파일만 바꿔 넣는다.
// 상태는 상태 레코드에서 합성한 AvatarState로만 받는다. 이름·상태 문구가 늘 옆에 있어 VoiceOver에서는 숨긴다.
import AgentKit
import SwiftUI

struct AvatarView: View {
    let state: AvatarState
    let size: CGFloat

    var body: some View {
        Image(systemName: "face.smiling")
            .resizable()
            .scaledToFit()
            .fontWeight(.light)
            .foregroundStyle(.secondary)
            .padding(size * 0.2)
            .frame(width: size, height: size)
            .background(.fill.tertiary, in: Circle())
            .background(.background, in: Circle()) // 메시지가 아래로 지나가도 비치지 않게
            .opacity(state == .offline ? 0.5 : 1)
            .overlay { Circle().strokeBorder(ring, lineWidth: 2) } // 상태 링은 그림이 아니라 앱이 그린다(ADR-018)
            .accessibilityHidden(true)
    }

    private var ring: AnyShapeStyle {
        switch state {
        case .idle, .offline: AnyShapeStyle(.separator)
        default: AnyShapeStyle(AgentStatusView.color(state))
        }
    }
}

#Preview {
    HStack {
        ForEach([AvatarState.idle, .working, .blocked, .done, .error, .offline], id: \.self) { AvatarView(state: $0, size: 56) }
    }
    .padding()
}
