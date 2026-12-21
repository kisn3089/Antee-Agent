// 첫 실행 온보딩(ADR-028): 이 맥을 서버로 쓸지, 다른 맥의 서버에 붙는 클라이언트로 쓸지 고른다.
// 배치는 event-screens.html 승인 시트(.sheet)를 따른다: 가운데 제목·작은 설명, 세로로 쌓은 둥근 큰 버튼, 맨 아래 작은 안내 한 줄.
import AgentKit
import SwiftUI

struct OnboardingView: View {
    let onChoose: (MacRole) -> Void

    var body: some View {
        VStack(spacing: 20) {
            VStack(spacing: 6) {
                Text("이 맥을 어떻게 쓸까요?")
                    .font(.title2.bold())
                    .accessibilityAddTraits(.isHeader)
                Text("고른 쪽의 설정만 보입니다.")
                    .foregroundStyle(.secondary)
            }
            .multilineTextAlignment(.center)

            VStack(spacing: 10) {
                choice(.server, title: "이 맥을 서버로 구성", detail: "에이전트가 이 맥에서 일합니다. 맥미니라면 에이전트 계정에서 고르세요.", symbol: "server.rack")
                choice(.client, title: "서버에 연결", detail: "다른 맥에서 도는 서버에 이 맥을 연결해 대화합니다.", symbol: "link")
            }

            Text("나중에 설정(⌘,)에서 바꿀 수 있습니다.")
                .font(.footnote)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: 420)
        .padding(32)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func choice(_ role: MacRole, title: String, detail: String, symbol: String) -> some View {
        Button { onChoose(role) } label: {
            HStack(spacing: 12) {
                Image(systemName: symbol)
                    .font(.title2)
                    .foregroundStyle(.tint)
                    .frame(width: 32)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.headline)
                    Text(detail)
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true) // 긴 문구·큰 글자에서 잘리지 않고 줄바꿈
                }
                Spacer(minLength: 0)
            }
            .padding(14)
            .frame(maxWidth: .infinity, minHeight: 44)
            .contentShape(.rect(cornerRadius: 14))
        }
        .buttonStyle(ChoiceButtonStyle())
    }
}

/// macOS `.bordered` 버튼은 라벨을 가운데로 모아 두 버튼의 아이콘·글자 줄이 어긋난다. 같은 회색 칸을 시맨틱 채움으로 직접 그린다.
private struct ChoiceButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View { ChoiceLabel(configuration: configuration) }
}

/// 환경값(포커스·대비)은 View 안에서만 읽을 수 있어 라벨을 따로 둔다.
private struct ChoiceLabel: View {
    let configuration: ButtonStyleConfiguration
    @Environment(\.isFocused) private var focused
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 14)
        configuration.label
            .background(configuration.isPressed ? AnyShapeStyle(.fill.secondary) : AnyShapeStyle(.fill.tertiary), in: shape)
            .overlay {
                // 키보드 포커스: 시스템 포커스 링에 더해 강조색 테두리(사용자 정의 스타일이라 링이 칸 모양과 어긋날 수 있다). 대비 높이기: 구분선 테두리.
                if focused { shape.strokeBorder(.tint, lineWidth: 2) } else if contrast == .increased { shape.strokeBorder(.separator) }
            }
    }
}
