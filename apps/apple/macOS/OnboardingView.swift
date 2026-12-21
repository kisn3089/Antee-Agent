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
/// 키보드 포커스 링은 SwiftUI가 그대로 그린다.
private struct ChoiceButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed ? AnyShapeStyle(.fill.secondary) : AnyShapeStyle(.fill.tertiary), in: .rect(cornerRadius: 14))
    }
}

#Preview { OnboardingView(onChoose: { _ in }) }
