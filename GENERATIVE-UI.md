# Antee 생성형 UI 설계 (에이전트가 그리는 대화 UI)

- 작성: 2026-12-15
- 상태: 초안 v0.1
- 관련: `docs/DESIGN.md` §8.8, ADR-013 / `docs/PROTOCOL.md` §6A / `docs/PERMISSIONS.md` §3.3(범용 렌더러 선례)

대화 중에 에이전트가 텍스트 대신 **상황에 맞는 UI**(선택지, 폼, 지도, 차트, 파일 미리보기, 일정 카드 등)를 내려주고, 사용자가 그 UI로 답하게 한다. A2UI·OpenUI가 하는 일을 Antee에 들여오되, **그리는 것은 Apple 네이티브 컴포넌트**이고 **에이전트는 무엇을 보여줄지만 선언**한다.

---

## 1. 원칙

1. **에이전트는 선언만, 앱은 네이티브로 그린다.** 에이전트는 "어떤 컴포넌트를 어떤 데이터로"만 보낸다. 실행 코드·HTML·스타일은 받지 않는다. 앱은 SwiftUI와 Apple 프레임워크(MapKit, Swift Charts, QuickLook, EventKitUI, ShareLink, AVKit)로 그린다.
2. **카탈로그 밖은 없다.** 에이전트가 쓸 수 있는 컴포넌트는 커넥터가 선언한 카탈로그로 한정한다. 커넥터가 보내기 전에 검증하고, 앱은 받은 뒤 다시 검증한다.
3. **생성형 UI는 내용이지 상태가 아니다.** 아바타·위젯·Live Activity·컴플리케이션은 계속 상태 레코드만 본다(CLAUDE.md 하드 룰). 생성형 UI는 대화 타임라인과 그 연장선(Siri 스니펫, 워치 대화 화면)에만 나타난다.
4. **승인 화면은 생성하지 않는다.** 되돌릴 수 없는 작업의 승인은 지금처럼 상태 레코드 `blocked(kind=permission)` + 고정된 네이티브 승인 UI로만 받는다. 에이전트가 그린 버튼은 "에이전트에게 답하기"일 뿐 승인이 아니다. 에이전트가 승인 화면을 흉내 내 사용자를 속이는 경로를 원천 차단한다.
5. **진실의 원천은 커넥터.** 표시 중인 surface와 데이터 모델은 커넥터가 저장하고, 재연결 시 커넥터가 다시 보내 복원한다. 앱의 로컬 입력값은 화면 상태일 뿐이다.
6. **표준을 쓴다.** 와이어 형식은 A2UI v1.0을 수정 없이 싣는다(ADR-013). 새 UI 기술 언어를 만들지 않는다.

## 2. 표준 선택: A2UI v1.0 채택, OpenUI는 참고

| | A2UI v1.0 (Google 주도, a2ui.org) | OpenUI (Thesys, OpenUI Lang) |
|---|---|---|
| 형식 | JSON 메시지 (`createSurface`·`updateComponents`·`updateDataModel`·`deleteSurface`, 응답은 `action`) | 줄 단위 자체 문법, 스트리밍 우선, JSON 대비 토큰 최대 67% 절감 주장 |
| 컴포넌트 | 카탈로그(`catalogId`)로 분리, 플랫폼별·커스텀 카탈로그 허용, 렌더러가 `supportedCatalogIds` 광고 | 앱이 정의한 컴포넌트 라이브러리(Zod, SwiftUI는 매크로)에서 프롬프트 생성 |
| 데이터 | 데이터 모델 + JSON Pointer 바인딩(`{"@path": "/x"}`), 부분 갱신 | 문법 안에 값 포함 |
| 실행 코드 | 없음. 함수는 카탈로그에 이름으로 선언, `allowedCallers`·`requiresUserActivation`으로 제한 | 없음 |
| 전송 | AG-UI를 표준 전송 바인딩으로 명시. A2A·MCP·WebSocket도 가능 | 프레임워크 런타임 중심 |
| 네이티브 | 렌더러 직접 구현 | 공식 SwiftUI 렌더러 있음 |

**결정: A2UI v1.0.** 근거:
- JSON이라 `proto/`의 JSON Schema 단일 원천(ADR-006)에 그대로 들어가고, Go 검증·Swift 타입을 생성할 수 있다. OpenUI Lang은 별도 파서가 양쪽 언어에 필요하다.
- 카탈로그 개념이 "Apple 전용 컴포넌트 묶음"을 표준 안에서 정의하게 해준다. 렌더러가 기기별로 지원 카탈로그를 광고하는 구조가 iPhone/Mac/Watch 차이를 그대로 담는다.
- AG-UI(ADR-009)와 짝이다. 이미 채택한 표준과 결이 맞는다.
- 데이터 모델 부분 갱신(`updateDataModel`)이 있어, 진행 중 값을 바꿀 때 UI 전체를 다시 보내지 않는다.

**OpenUI를 택하지 않은 이유:** 자체 문법이라 JSON Schema 원천 원칙과 어긋나고, 공식 SwiftUI 렌더러를 쓰면 서드파티 UI 라이브러리 지양 원칙(CLAUDE.md)과 충돌한다. 다만 토큰 절감은 실익이 있으므로, 나중에 비용이 문제가 되면 **에이전트→커넥터 구간만** OpenUI Lang을 받아 커넥터가 A2UI로 변환하는 안을 검토한다(§11 열린 질문). 앱 쪽 와이어 형식은 바뀌지 않는다.

**기준 버전:** A2UI v1.0 (a2ui.org, 2026-06-08 갱신, 상태 "Current"). `proto/vendor/a2ui/`에 고정 버전으로 포함한다.

## 3. 전체 흐름

```
에이전트(Hermes 등)
   │ ① 도구 호출 antee_ui.show({ mode, surface })   ← 커넥터가 MCP 도구로 제공
   ▼
커넥터
   │ ② 카탈로그·크기·보안 검증 → 실패 시 도구 오류로 에이전트에 반환(텍스트로 대체하게)
   │ ③ surface 저장(스레드별) → ch:"a2ui" 프레임으로 A2UI 메시지 전송
   │ ④ mode=ask면 상태 레코드 blocked(kind=question) + 푸시
   ▼
앱 (iPhone / iPad / Mac / Watch)
   │ ⑤ 대화 타임라인에 surface를 네이티브로 렌더링
   │ ⑥ 사용자가 버튼 탭 → A2UI action → 오프라인 큐 → ch:"a2ui"로 커넥터에
   ▼
커넥터
   │ ⑦ 멱등 처리(envelope id), 다른 기기 동시 응답은 먼저 온 것만 채택
   │ ⑧ mode=ask: 도구 결과로 에이전트에 반환 / mode=show: 다음 사용자 메시지로 전달
   ▼
에이전트가 이어서 작업 (위험 작업이면 기존 승인 흐름이 따로 끼어든다)
```

### 3.1 에이전트가 UI를 만드는 방법

에이전트 대부분은 A2UI를 직접 말하지 않는다. 그래서 **커넥터가 도구를 제공**하고 에이전트는 도구를 호출한다.

- 커넥터는 MCP 서버로 `antee_ui.show` 도구를 노출한다. 입력 스키마는 카탈로그에서 생성한다(§4.3). 도구 설명에는 "언제 UI를 쓰고 언제 텍스트로 충분한가" 지침을 넣는다.
- 입력:

```json
{
  "mode": "ask",
  "title": "커피 메뉴 고르기",
  "fallbackText": "아이스 아메리카노 / 라테 / 패스 중 골라 주세요",
  "expiresInSec": 900,
  "surface": {
    "catalogId": "https://antee.app/catalogs/apple/v1",
    "components": [ /* A2UI 컴포넌트 평면 목록, id "root" 필수 */ ],
    "dataModel": { "choice": "americano" }
  }
}
```

| 필드 | 설명 |
|---|---|
| `mode` | `show`: 보여주기만(결과 카드, 지도, 차트). 도구는 즉시 반환. `ask`: 사용자 응답을 기다림. 도구는 응답 또는 만료까지 반환하지 않는다 |
| `title` | 상태 레코드 `msg`·푸시 문구·워치 요약에 쓰는 한 줄 |
| `fallbackText` | **필수.** 렌더링할 수 없는 곳(구버전 앱, 알림, Siri 음성, 지원 안 하는 컴포넌트)에서 대신 보여줄 평문 |
| `expiresInSec` | `ask` 만료. 기본 30분. 만료 시 도구 결과 `{ "expired": true }` |
| `surface` | A2UI `createSurface`의 `catalogId`·`components`·`dataModel`. `surfaceId`는 커넥터가 발급 |

- 커넥터는 이를 A2UI `createSurface`로 바꿔 보낸다. `title`·`fallbackText`·`mode`는 A2UI가 허용하는 `metadata.extensions`의 `antee` 키에 싣는다.
- 갱신: `antee_ui.update({ surfaceId, path, value })` → A2UI `updateDataModel`. 진행 중 결과(예: 검색 결과 목록이 늘어남)에 쓴다.
- 닫기: `antee_ui.close({ surfaceId })` → `deleteSurface`.
- **AG-UI 네이티브 에이전트**(Claude Agent SDK 등)가 이미 A2UI를 내보내면 커넥터는 같은 검증을 거쳐 통과시킨다. 이때 `fallbackText`가 없으면 커넥터가 컴포넌트의 Text를 모아 만든다.
- **MCP를 못 쓰는 에이전트**의 대비책: 응답 텍스트 안의 ```` ```a2ui ```` 코드 블록을 커넥터가 추출. 불안정하므로 기본 경로로 쓰지 않는다.
- Hermes의 MCP 클라이언트 지원과 도구 호출 형식은 실측 후 확정한다(§11).

### 3.2 사용자 응답 (action)

- 버튼 등 컴포넌트의 A2UI `action.event`가 발생하면 앱은 A2UI `action` 메시지(`name`, `surfaceId`, `sourceComponentId`, `timestamp`, `context`)를 만든다. `context`의 바인딩은 렌더러가 데이터 모델 값으로 풀어서 보낸다(A2UI 규칙).
- 앱→커넥터 이벤트이므로 **유실 금지 규칙**을 그대로 따른다: 오프라인 큐에 저장, 봉투 `id`로 멱등 처리.
- 커넥터는 `context`를 surface 선언과 대조해 다시 검증한다(선택지에 없는 값, 형식이 틀린 값은 거절). 앱이 보낸 값을 그대로 믿지 않는다.
- 여러 기기에 같은 surface가 떠 있으면 **먼저 도착한 응답만 채택**하고, 나머지 기기에는 `surface.closed`(answeredBy=기기 이름)를 보내 읽기 전용으로 바꾼다.
- 만료됐거나 이미 답한 surface에 대한 action은 `error`(code=`surface_closed`)로 돌려주고, 앱은 "이미 처리됐어요"로 표시한다.

### 3.3 상태 레코드와의 관계

정규화는 커넥터 한 곳에서 한다(`docs/PROTOCOL.md` §4.5에 행 추가).

| 입력 | 레코드 |
|---|---|
| `antee_ui.show(mode=ask)` | 루트(또는 하위 작업) `blocked(kind=question)`, `msg`=`title` |
| `ask` surface에 action 수신 | `working` |
| `ask` 만료 | `working`(에이전트가 만료 결과로 진행) |
| `antee_ui.show(mode=show)` | 변화 없음 (내용일 뿐) |

결과적으로 "에이전트가 선택지를 내밀고 기다림"은 아바타 손 들기, 푸시, 워치 미러링을 별도 코드 없이 얻는다.

## 4. Apple 카탈로그

### 4.1 두 층

| 카탈로그 | id | 내용 |
|---|---|---|
| A2UI 기본 | A2UI v1.0 basic catalog | Text, Image, Icon, Video, AudioPlayer, Row, Column, List, Card, Tabs, Divider, Modal, Button, CheckBox, TextField, DateTimeInput, ChoicePicker, Slider + 함수 `required`, `email`, `regex`, `formatString` |
| Antee Apple 확장 | `https://antee.app/catalogs/apple/v1` | 기본 카탈로그 전부 + 아래 §4.2 |

`catalogId`는 A2UI 규칙대로 식별자일 뿐 실제로 내려받는 URL이 아니다.

### 4.2 기본 컴포넌트 → SwiftUI 매핑

| A2UI | SwiftUI / Apple | 비고 |
|---|---|---|
| Text | `Text` | **마크업 해석 안 함**(평문). 굵게 등은 `variant`로만 |
| Image | `AsyncImage` 대신 커넥터 파일 참조 로더 | 출처 제한 §6 |
| Icon | `Image(systemName:)` | SF Symbols 이름만 허용 |
| Video / AudioPlayer | AVKit `VideoPlayer` / `AVPlayer` | 커넥터 파일 참조만 |
| Row / Column / List | `HStack` / `VStack` / `List`·`LazyVStack` | |
| Card | `GroupBox` 스타일 | |
| Tabs | `Picker(.segmented)` + 콘텐츠 | 워치는 세로 나열 |
| Modal | `.sheet` | Mac은 시트, 워치는 내비게이션 푸시 |
| Button | `Button` | `role`로 강조. destructive 스타일은 허용하지 않음(승인처럼 보이는 것 방지) |
| CheckBox | `Toggle` | |
| TextField | `TextField` / `TextEditor` | 보안 입력(`SecureField`) 없음 — 비밀번호를 받지 않는다 |
| DateTimeInput | `DatePicker` | |
| ChoicePicker | `Picker` (메뉴·인라인·휠은 플랫폼 기본) | |
| Slider | `Slider` | 워치는 Digital Crown |

### 4.3 Apple 확장 컴포넌트

Apple 생태계에서 얻을 수 있는 걸 에이전트가 "선언만으로" 쓰게 하는 부분이다. 모두 **기기 쪽 실행은 사용자 탭이 있어야 한다**(A2UI `requiresUserActivation`).

| 컴포넌트 | Apple 프레임워크 | 무엇 | 제약 |
|---|---|---|---|
| `Map` | MapKit `Map` + `Marker`, 선택적으로 `MKDirections` 경로 | 에이전트가 준 좌표·장소 표시, "지도에서 열기"는 Apple 지도 앱으로 | 기기 위치를 읽지 않는다(지오펜스 금지 원칙). 현재 위치 표시 버튼도 두지 않음 |
| `Chart` | Swift Charts (`BarMark`·`LineMark`·`AreaMark`·`PointMark`) | 데이터 모델 배열을 차트로 | 점 개수 상한 500 |
| `FilePreview` | QuickLook (`QLPreviewController`/`.quickLookPreview`) | 공유 작업 폴더 파일 미리보기 | 경로는 커넥터 파일 참조(`fileRef`)만. 파일 뷰어(§8.3)와 같은 경로 검증 |
| `EventCard` | EventKitUI `EKEventEditViewController` | 일정 카드 + [캘린더에 추가] | 기기에서 **시스템 편집 시트**를 띄워 사용자가 직접 저장. 앱은 캘린더를 읽지 않음(쓰기 전용 접근 요청) |
| `ShareButton` | `ShareLink` | 결과 텍스트·파일을 공유 시트로 | 발송은 사용자가 시스템 시트에서 직접 |
| `OpenLink` | `openURL` (유니버설 링크·URL 스킴) | 다른 앱의 특정 화면 열기 (예: 커피 앱 메뉴, §8.5의 "결제는 사용자가") | 탭 전에 목적지 도메인·앱 이름 표시. `http`/`https`와 허용 목록 스킴만 |
| `RunShortcut` | `shortcuts://run-shortcut` | **폰에서만** 할 수 있는 일(홈 장면, 집중 모드, NFC 이후 동작)을 단축어로 실행 | 커넥터 레지스트리의 Antee 폴더 단축어 이름만 허용. 렌더러가 레지스트리와 대조 |
| `Timer` | `Text(timerInterval:)` | 남은 시간·경과 시간 | 표시 전용 |

추가 후보(v1 제외): `ContactCard`(ContactsUI), `PhotoPicker`(PhotosUI로 사진을 골라 공유 작업 폴더로 업로드 — 업로드 경로·승인 설계 필요), `LinkPreview`(LPLinkView는 기기가 임의 URL에 접속하므로 제외, 필요하면 커넥터가 메타데이터를 대신 가져옴).

### 4.4 카탈로그 정의 위치 (단일 원천)

- `proto/catalogs/apple-v1.json`: A2UI 카탈로그 형식(JSON Schema)으로 컴포넌트·속성·함수를 정의한다.
- 여기서 생성하는 것:
  - Swift: 컴포넌트 모델 타입 (`AgentKit`)
  - Go: 커넥터 검증기
  - MCP 도구 `antee_ui.show`의 입력 스키마와 사용 지침 프롬프트
- 카탈로그를 바꿀 때도 프로토콜 규칙과 같다: `proto/`부터 고치고 Go·Swift 생성 코드를 함께 갱신한다.

## 5. 기기·표면별 렌더링

| 표면 | 지원 | 동작 |
|---|---|---|
| iPhone / iPad 대화 | Apple v1 전부 | 메시지 사이에 surface 카드로 표시. 탭하면 전체 화면 |
| Mac 대화 + 메뉴바 | Apple v1 전부 | 메뉴바 팝오버에서도 `ask` surface에 바로 답할 수 있게 |
| Apple Watch | 축약 카탈로그 `https://antee.app/catalogs/apple-watch/v1`: Text, Icon, Row, Column, Card, Divider, Button, ChoicePicker, CheckBox, Slider, Timer, Chart(단순) | TextField는 받아쓰기로 대체. 모르는 컴포넌트가 있으면 `fallbackText` + "iPhone에서 열기" |
| Siri / App Intents (`AskAgentIntent`) | Apple v1 중 표시 전용 + 버튼 | 결과에 surface가 있으면 **스니펫 뷰**로 같은 렌더러를 띄우고, 음성 응답은 `fallbackText`. 스니펫 안 버튼은 App Intent로 action 전송(대화형 스니펫 지원 범위는 iOS 버전별 실측, §11) |
| 알림 | — | `fallbackText` + `title`. 탭하면 대화의 해당 surface로 이동. `ask`의 선택지가 3개 이하 버튼뿐이면 알림 액션 버튼으로도 노출(후순위) |
| 위젯 · Live Activity · 컴플리케이션 | 표시 안 함 | 상태 레코드만 본다(원칙 3) |

- 앱은 `hello`에서 기기별 `a2uiRendererCapabilities`(A2UI 표준 필드: `supportedCatalogIds`)를 보낸다. 커넥터는 이를 `antee_ui.show` 도구 설명에 반영해 에이전트가 처음부터 맞는 카탈로그를 쓰게 한다(지금 연결된 기기 중 가장 넓은 카탈로그 기준).
- 렌더러는 **모르는 컴포넌트가 하나라도 있으면 surface 전체를 `fallbackText`로** 그린다. 일부만 그려 의미가 틀어지는 것보다 낫다.
- 접근성: 네이티브 컴포넌트라 VoiceOver·Dynamic Type·다크 모드는 기본으로 따라온다. 커넥터 검증기는 라벨 없는 Icon 전용 Button, 대체 텍스트 없는 Image를 거절한다.
- 스타일: 에이전트는 색·폰트·크기를 지정하지 않는다. A2UI v1.0도 `createSurface`에서 `theme`을 받지 않는다. 앱 디자인 시스템과 시스템 설정이 정한다.

## 6. 보안 규칙

| 위협 | 대응 |
|---|---|
| 에이전트가 승인 화면을 흉내 내 사용자를 속임 | 승인은 생성형 UI로 받지 않는다(원칙 4). surface는 항상 "에이전트가 보낸 카드" 틀 안에 그려 시스템 UI·승인 UI와 시각적으로 구분한다. destructive 버튼 스타일·자물쇠·체크 배지 아이콘 사용 금지 목록 |
| 비밀번호·카드번호 수집 | `SecureField` 없음. 커넥터 검증기가 TextField의 라벨·힌트에 비밀번호·카드·OTP 등 키워드가 있으면 거절하고 `blocked(kind=auth)` 안내로 돌린다 |
| 임의 코드 실행 | A2UI는 실행 코드를 싣지 않는다. 함수는 카탈로그에 선언된 이름만, 렌더러가 `allowedCallers`를 강제 |
| 기기가 외부로 접속(추적 픽셀, IP 노출) | Image·Video·Audio는 커넥터 `fileRef`만. 앱은 surface 때문에 임의 URL에 접속하지 않는다. `OpenLink`는 사용자 탭 후 시스템이 연다 |
| 텍스트 위장 (bidi 오버라이드 등) | Text는 마크업 해석 안 함, 제어·서식 문자 무력화(OSC 7501 파서와 같은 규칙 재사용) |
| 거대 surface로 앱 정지 | 커넥터·앱 양쪽 상한: 컴포넌트 200개, 깊이 12, 데이터 모델 256KB, 메시지 512KB, `updateDataModel` 초당 10회 |
| 민감정보 노출 | 엣지 가림(edge redaction) 정책을 surface의 Text와 데이터 모델 문자열에도 적용 |
| action 위조·재전송 | 봉투 `id` 멱등, surface별 1회 응답, `context` 값은 커넥터가 선언과 대조 |
| 감사 | surface 생성·응답을 접근 로그에 `source: "a2ui"`로 기록(무엇을 보여줬고 누가 어느 기기에서 무엇을 골랐는지) |

**원칙 재확인:** 사용자가 surface에서 "주문" 버튼을 눌러도 그건 에이전트에게 "주문을 원함"을 전달할 뿐이다. 에이전트가 실제 주문 도구를 호출하면 커넥터 정책에 따라 별도로 `blocked(kind=permission)` 승인이 뜬다.

## 7. 저장과 복원

- 커넥터는 스레드별로 surface 목록(최신 컴포넌트 + 데이터 모델 + 상태: open/answered/expired/closed)을 SQLite에 저장한다.
- 재연결 시 커넥터는 `MESSAGES_SNAPSHOT` 다음에 열려 있는 surface마다 `createSurface`(현재 데이터 모델 포함)를 다시 보낸다. 답한·만료된 surface는 `surface.closed`와 함께 읽기 전용으로 보낸다.
- 대화 기록에서 과거 surface는 마지막 상태 그대로 읽기 전용으로 보인다.
- 앱의 입력 중 값(채우다 만 폼)은 기기 로컬에만 두고 동기화하지 않는다.

## 8. 앱 코드 구조

- `AgentKit/A2UI/`: 생성된 모델, 검증기, 데이터 모델 저장소(JSON Pointer 적용), 바인딩 해석, action 생성. UI 없음.
- `AgentKit/SurfaceRenderer` (SwiftUI): 컴포넌트 id → View 매핑. 권한 화면의 `PermissionsRenderer`(PERMISSIONS.md §3.4)와 같은 자리, 같은 방식. iPhone·iPad·Mac·Siri 스니펫이 공유하고, 워치는 축약 카탈로그만 등록한 같은 렌더러.
- 확장 컴포넌트는 `[componentName: (Component, Binding) -> AnyView]` 레지스트리에 등록한다. 플랫폼에 없는 프레임워크(예: watchOS의 QuickLook)는 등록하지 않으면 자동으로 "모르는 컴포넌트" 처리가 된다.

## 9. 테스트

- 카탈로그 스키마 → Go·Swift 생성 코드 골든 테스트.
- 커넥터 검증기: 카탈로그 밖 컴포넌트, `root` 누락, 순환 참조, 상한 초과, 비밀번호 필드, 라벨 없는 버튼, 허용 밖 URL 스킴, `fileRef` 경로 탈출(파일 뷰어와 같은 path traversal 테스트 재사용).
- 데이터 바인딩: JSON Pointer 해석, `updateDataModel` 적용·삭제(`null`), 상대 경로.
- action: 오프라인 큐 재전송 시 중복 응답이 1회만 반영되는지, 두 기기 동시 응답 시 하나만 채택되는지.
- 렌더러 스냅샷 테스트: 기기별(iPhone, Mac, Watch) 대표 surface 5종.
- 퍼징: A2UI 메시지 디코더.

## 10. 예시: 출근 커피 (DESIGN.md §8.5 시나리오 확장)

1. 단축어 "역 출구 도착" → `ConfirmAndRunIntent("출근 커피")` → 에이전트 실행.
2. 에이전트가 `antee_ui.show(mode=ask)`: Card [어제 주문: 아이스 아메리카노] + ChoicePicker(아메리카노/라테/패스) + Map(매장 위치) + Button "이걸로".
3. 상태 레코드 `blocked(question)` → 푸시, 워치로 미러링. 워치 카탈로그에는 Map이 없으므로 워치는 **모르는 컴포넌트 규칙에 따라 surface 전체를 `fallbackText`로** 보여주고 "iPhone에서 열기"를 단다. 워치에서도 바로 답하게 하려면 `ask` surface는 워치 카탈로그 범위로 만들고 지도는 별도 `show` surface로 보내도록 도구 지침에 적는다(§5).
4. 사용자가 "라테" 선택 → action → 에이전트가 주문 준비.
5. 결제는 공개 API가 없으므로 에이전트가 `antee_ui.show(mode=show)`로 `OpenLink`(커피 앱 메뉴 화면) 카드를 보냄 → 사용자가 탭해 앱에서 직접 결제.

## 11. 열린 질문

1. **AG-UI 안에서 A2UI를 싣는 공식 방식:** A2UI v1.0이 AG-UI를 표준 전송 바인딩이라 부르지만, 어떤 AG-UI 이벤트에 싣는지는 확인하지 못했다. 확정 전까지 Antee 봉투의 별도 채널 `ch: "a2ui"`로 싣는다. AG-UI 쪽 공식 매핑이 확인되면 그 방식으로 옮길지 결정한다.
2. **Hermes의 MCP 도구 호출 지원 범위**와 `ask` 모드처럼 오래 걸리는 도구 호출(최대 30분)이 타임아웃 없이 되는지. 안 되면 `ask`를 "즉시 반환 + 응답은 다음 사용자 메시지로 주입"으로 바꾼다.
3. **Siri 대화형 스니펫:** App Intents 스니펫 안 버튼으로 action을 보내는 것의 iOS 버전별 지원 범위 실측.
4. **OpenUI Lang 수신:** 에이전트 토큰 비용이 문제가 되면 에이전트→커넥터 구간만 OpenUI Lang을 받아 A2UI로 변환할지.
5. **승인 화면에 에이전트 설명 카드 첨부:** 주문 요약 같은 읽기 전용 surface를 승인 화면에 붙이면 이해가 쉬워지지만 위장 위험이 생긴다. v1은 하지 않는다. 필요하면 커넥터가 도구 인자로 직접 만든 요약만 붙인다.
6. **PhotoPicker 업로드:** 폰 사진을 공유 작업 폴더로 올리는 경로가 필요한지, 필요하면 업로드 크기·승인 규칙.

## 12. 참고

- A2UI v1.0 스펙: https://a2ui.org/specification/v1.0-a2ui/ , 메시지: https://a2ui.org/concepts/messages/
- A2UI v0.9 소개 (Google Developers Blog): https://developers.googleblog.com/en/a2ui-v0-9-generative-ui/
- OpenUI (Thesys): https://github.com/thesysdev/openui , https://www.openui.com
- Apple: MapKit for SwiftUI, Swift Charts, QuickLook, EventKitUI, ShareLink, App Intents 스니펫 공식 문서
