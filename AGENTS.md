# AGENTS.md

> 이 파일은 코딩 에이전트(Claude Code, Codex 등)가 이 저장소에서 작업을 시작할 때 가장 먼저 읽는 요약본이자 단일 원천(SSOT)이다. `CLAUDE.md`는 이 파일을 가져오기만 한다. 규칙은 이 파일에서만 고친다.
> 전체 설계·결정 근거·로드맵은 [`docs/DESIGN.md`](docs/DESIGN.md)에 있다. 작업 전 해당 섹션을 반드시 확인할 것.

## 한 줄 요약

**맥미니(로컬 서버)에서 돌아가는 AI 에이전트를, Apple 기기에서 Meta Muse처럼 "보이고, 말 걸고, 승인할 수 있게" 만드는 앱.**
Slack·Telegram으로 받던 알림/지시를 아바타·파일 뷰어·푸시·Siri·단축어로 대체한다.

- 앱 이름: **Antee** (앤티) — 2026-12-11 확정. 코드·번들 ID·식별자는 소문자 `antee`를 쓴다. 이름 유래는 `docs/DESIGN.md` ADR-007.
- 타깃: 맥미니 등 로컬 머신에 에이전트(Hermes Agent, Claude Code 등)를 상시 구동하는 AI 얼리어답터. Tailscale 사용을 전제로 한다.
- 1차 플랫폼: iOS · iPadOS · macOS · watchOS (Apple 네이티브). Android는 효용 검증 후 검토.

## 제품 철학 (모든 설계 판단의 기준)

1. **두뇌는 맥미니.** 판단·기억·작업 실행은 전부 맥미니의 에이전트가 한다.
2. **앱은 엣지 단말.** 앱의 역할은 세 가지뿐이다.
   - 감각(입력): 대화, 음성, 위치·시간 등 센서 이벤트를 에이전트로 보낸다.
   - 표현(출력): 아바타, 진행 상태, 알림, 파일 미리보기로 에이전트를 보이게 한다.
   - 승인: 위험하거나 돈이 드는 작업은 사람이 확인한다.
3. **OS가 더 잘하는 일은 OS에 맡긴다.** 위치·시간·Siri·NFC·집중 모드 같은 트리거는 앱에서 직접 구현하지 않고 iOS 단축어 + App Intents에 위임한다.

## 이 철학에서 나오는 하드 룰

- 앱에 비즈니스 로직을 두지 않는다. 루틴 정의·실행 기록·세션 상태의 **진실의 원천(source of truth)은 커넥터(맥미니)**다. 앱은 표시하고 이벤트를 보낼 뿐이다.
- 앱 → 커넥터 이벤트는 **유실 금지**. 오프라인이면 로컬 큐에 저장 후 재연결 시 전송, 이벤트 `id`로 멱등 처리.
- 메시지를 중계하는 자체 서버를 만들지 않는다. 앱 ↔ 커넥터는 **tailnet 직결**. 예외는 APNs 키를 보관하는 **푸시 게이트웨이** 하나뿐이며, 게이트웨이는 암호문만 전달하고 내용을 볼 수 없어야 한다.
- 앱 안에서 지오펜스(CoreLocation 상시 위치)를 구현하지 않는다. 위치 트리거는 단축어 "도착/출발" 자동화가 담당한다.
- 결제·주문·메시지 발송·파일 삭제 등 되돌릴 수 없는 작업은 반드시 사용자 승인을 거친다(상태 레코드 `blocked(kind=permission)` → `run.resume` 또는 `approval.respond`, `docs/PROTOCOL.md` §3.2·§6). 이 단계를 우회하는 코드를 쓰지 않는다.
- 파일 접근은 커넥터 설정의 허용 폴더(allowlist) 안에서만, 기본 읽기 전용. 기본 허용 폴더는 공유 작업 폴더 `/Users/Shared/antee-workspace` 하나다.
- **두 계정 구조:** 커넥터·에이전트는 별도 macOS 계정, 브리지는 본인 계정. 에이전트 쪽 코드에서 본인 계정의 파일·DB를 직접 읽는 코드를 쓰지 않는다. 반드시 브리지 요청을 거친다.
- **에이전트 셸 명령은 `(deny default)` Seatbelt 프로필 안에서만 실행한다.** `(allow default)`에 일부만 막는 프로필은 쓰지 않는다(맥미니 실험에서 `open`으로 앱이 샌드박스 밖에서 실행됨). Seatbelt는 계정 분리를 대신하지 않는다. 상세: `docs/DESIGN.md` ADR-026
- **도구 호출 가드는 보조 장치다.** Hermes `pre_tool_call` 플러그인(`antee-guard`)이 정책(원본은 커넥터 권한 매니페스트)을 적용하고, 콜백 예외는 반드시 `block`으로 돌려준다(Hermes는 훅 예외를 통과시킨다). 사람 승인을 훅 안에서 기다리지 말고 `approve`로 Hermes 승인 흐름에 넘긴다. `approvals.mode`는 `manual` 고정(`smart` 금지). 에이전트가 다른 에이전트 CLI(Claude Code·Codex 등)를 직접 실행하는 경로를 만들지 않는다. 다른 에이전트는 커넥터가 공급자로 실행한다. 상세: `docs/DESIGN.md` ADR-027
- **화면 세션은 에이전트 계정이 갖는다.** computer use(브라우저·Final Cut 등 GUI 조작)는 에이전트 계정의 콘솔 세션에서만 하고, 본인 계정은 백그라운드 세션에서 브리지만 돈다. 에이전트 계정 브라우저·앱에 결제수단을 저장하지 않는다. 상세: `docs/DESIGN.md` ADR-014
- **에이전트 브라우저는 전용 Chrome 데이터 폴더만**(`--user-data-dir`, 동기화 꺼짐). 자격 증명 값은 에이전트와 **다른 계정의 브로커만** 다룬다. 브로커 API는 `login(site)`·`fill_otp(challenge_ref)`뿐이고 **값을 돌려주는 API를 만들지 않는다.** 입력 직전 origin 대조, 매 사용 아이폰 승인. 저장값은 **등록 기기 Secure Enclave·복구 키로만 풀리게** 봉투 암호화하고, 맥미니는 수신자가 될 수 없으며, 기기 추가는 기존 기기 서명으로만 한다. 기본은 보안 입력 카드, 1Password는 선택 공급자. 값·인증 코드를 도구 결과·LLM 문맥·이벤트·로그·스크린샷에 넣는 코드를 쓰지 않는다. 상세: `docs/DESIGN.md` ADR-015
- **단일 계정 모드**(기존 Hermes 사용자가 본인 계정에 `antee setup`으로 설치)에서는 대화·상태·승인·공유 폴더 보기만 켠다. 브리지 사용자 데이터·자격 증명 브로커·computer use·네트워크 필터는 두 계정 구조(`antee setup --split`)에서만 켠다. 사용자의 Hermes 설정 파일은 동의 + 백업 후에만 고치고, Hermes API 키는 0600 키 파일로만 다룬다(인자·plist·로그·출력 금지). 상세: `docs/DESIGN.md` ADR-017
- 공유 폴더 밖의 사용자 파일은 **승인 후 복사**로만 가져온다(이동 금지, 차단 목록 적용). 상세: `docs/SENSORS.md` §3.3
- 메시지 DB 등 사용자 데이터는 **읽기 전용 핸들**로만 연다. iCloud 동기화 때문에 맥에서의 삭제가 모든 기기에 반영되기 때문이다.
- 사용자 데이터(메시지, 미리 알림, 캘린더 등)는 사용자가 명시적으로 켠 경로로만 수집하고, 모든 접근을 **접근 로그**에 남긴다. 접근 로그를 남기지 않는 데이터 읽기 코드는 쓰지 않는다. 상세: `docs/SENSORS.md`
- 앱 단말의 유일한 로직 예외는 **민감정보 가림(edge redaction)**이다. 정책 원본은 커넥터에 두고, 앱은 받아서 적용만 한다.

## 구성 요소

| 디렉터리 | 무엇 | 언어/스택 |
|---|---|---|
| `connector/` | 맥미니 **에이전트 계정**에 상주하는 데몬. LLM 없는 일반 프로그램(에이전트 아님). tsnet으로 tailnet에 노드로 참가, HTTP API(SSE + POST, ADR-016), 에이전트 어댑터, 권한 정책, 레지스트리, 푸시 발송 | Go, `tailscale.com/tsnet` |
| `apps/apple/macOS/Bridge/` + `Packages/BridgeKit/` | **브리지.** 본인 macOS 계정(iCloud 로그인)에서 도는 헬퍼. 메시지 실시간 감시, EventKit, 사진 조회, Antee 폴더 단축어 실행, 승인 후 파일 복사, 접근 로그. 사용자 데이터 접근의 유일한 관문 | Swift (ADR-008) |
| `apps/apple/` | iOS·iPadOS·macOS·watchOS 앱 (하나의 Xcode 프로젝트, 타깃 분리). 공용 화면은 `Shared/`. macOS 앱은 첫 실행에 서버(번들 커넥터를 LaunchAgent로)·클라이언트 중 하나를 고른다(ADR-028) | Swift 6, SwiftUI, Observation |
| `apps/apple/Packages/AgentKit/` | 앱 공용 Swift 패키지: 프로토콜 모델, 연결 클라이언트, 오프라인 큐 | Swift Package |
| `broker/` (P3.7에 생성) | **브로커.** 숨김 macOS 계정에서 LaunchDaemon으로 도는 자격 증명 프로그램. `login`·`fill_otp`만 제공, 값을 돌려주지 않음. 커넥터와 별도 Go 모듈이며 커넥터 코드를 import하지 않는다 | Go (ADR-015) |
| `push-gateway/` | APNs 키를 보관하고 암호화된 알림을 APNs로 전달만 하는 서버 | TypeScript, Cloudflare Workers |
| `proto/` | 앱·커넥터 간 메시지 스키마·A2UI 카탈로그의 단일 원천. 여기서 Go/Swift 타입을 생성 | JSON Schema |
| `docs/` | 설계 문서 | Markdown |

## 작업 규칙

- **프로토콜을 바꿀 때는 `proto/`부터 수정**하고 Go·Swift 양쪽 생성 코드를 함께 갱신한다(`proto/gen.sh` 한 번으로 둘 다 생성, 생성 파일은 손으로 고치지 않음). 한쪽만 바꾸는 PR 금지.
- **이벤트·상태 체계를 새로 발명하지 않는다.** 대화·도구·사람 개입은 AG-UI 1.0 이벤트(`ch: agui`), 에이전트 상태는 OSC 7501 의미 체계의 상태 레코드(`ch: status`)를 쓴다. 에이전트가 그리는 대화 UI는 A2UI v1.0(`ch: a2ui`)을 쓴다. 셋으로 표현할 수 없는 것만 `ch: antee` 확장으로 정의한다. 상세: `docs/PROTOCOL.md`
- **설정 화면을 하드코딩하지 않는다.** 권한·설정 항목은 커넥터의 JSON 매니페스트(`antee.permissions/v1`)로 선언하고 앱은 범용 렌더러로 그린다. 앱이 보낸 값은 커넥터가 다시 검증한다(floor, options, revision).
- **생성형 UI는 선언형 카탈로그 컴포넌트만.** 에이전트가 HTML·웹뷰·실행 코드로 UI를 그리게 하지 않는다. 컴포넌트는 `proto/catalogs/`에 선언된 것만 렌더링하고, 커넥터·앱 양쪽에서 검증한다. **승인 UI는 생성형 UI로 만들지 않는다**(항상 고정 네이티브 승인 화면). 상세: `docs/GENERATIVE-UI.md`
- 메일은 macOS Mail 앱 경유로만 다룬다. 메일 계정 비밀번호를 커넥터·에이전트 쪽에 저장하는 코드를 쓰지 않는다.
- 아바타·알림·위젯·워치는 **상태 레코드만** 보고 상태를 판단한다. AG-UI 이벤트를 UI 곳곳에서 직접 해석해 상태를 추론하는 코드를 쓰지 않는다(정규화는 커넥터 §4.5 한 곳에서).
- **아바타는 미리 만든 상태별 루프 영상 5개를 재생한다.** 상태 링·배지·문구는 영상에 넣지 않고 앱이 위에 그린다. 착용(외형 변경)은 보류 중이므로 관련 코드를 쓰지 않는다. 상세: `docs/DESIGN.md` §8.2, ADR-018
- **색은 시맨틱 색(`label`, `systemBackground`, `systemRed` 등)이나 에셋 카탈로그 Color Set(라이트·다크 값)만 쓴다.** 코드에 hex 색을 하드코딩하지 않는다. 테마(시스템 따름·화이트·블랙)는 루트의 `.preferredColorScheme` 한 곳에서만 바꾼다. 상세: `docs/DESIGN.md` §8.9
- OSC 7501 파서는 스펙의 보안 규칙(크기 제한, base64 검증, 제어 문자 거부, 마크업 해석 금지)을 반드시 지키고 퍼징 테스트를 포함한다.
- Swift: Swift 6 strict concurrency, SwiftUI + `@Observable`, 서드파티 UI 라이브러리 지양. 공용 로직은 `AgentKit`에 두고 타깃별 코드에는 UI만.
- Go: 표준 라이브러리 우선. 외부 의존성은 tsnet과 rsc.io/qr(페어링 QR, 하위 의존성 없음) 정도로 최소화(설정 파일은 JSON, DESIGN.md §5.1. 전송은 `net/http`만, ADR-016).
- 테스트: 프로토콜 인코딩/디코딩, 경로 탐색 방지(path traversal), 오프라인 큐 재전송은 반드시 테스트를 함께 작성.
- **에이전트를 실제로 돌리는 캡처·테스트는 작은 모델(기본 `gpt-6-luna`)로 한다.** 작은 모델에서도 통과해야 결과가 모델 성능에 기대지 않고 일관된다. 모델은 요청 본문 `model`로 지정하고 하드코딩하지 않는다(`HERMES_TEST_MODEL`, 추후 로컬 모델 대비).
- 보안 민감 코드(인증, 파일 경로 처리, 암호화)는 변경 이유를 PR 설명에 적는다.
- **코드 PR은 머지 전에 리뷰 에이전트로 리뷰하고 반영한다.** 예외 없이, PR을 올린 직후 사용자가 요청하지 않아도 돌린다.
  - Go(`connector/`, `broker/`, `proto/` 스키마·생성기) → `go-reviewer`, Swift(`apps/apple/`) → `swift-reviewer`. 둘 다 바뀌면 둘 다. 정의: `.claude/agents/*.md`. 서브 에이전트가 없는 도구(Codex 등)는 같은 파일을 리뷰 지침으로 읽고 그 기준으로 스스로 리뷰한다.
  - 차단·중요 지적은 같은 PR에서 고친다. 미루는 것은 이유와 함께 PR 설명에 남긴다. PR 설명에 `리뷰: go-reviewer 차단 0·중요 2(반영)·사소 3(1 반영)` 같은 한 줄을 적는다.
  - 리뷰 전 기본 검사: Go는 `gofmt -l`이 비어 있고 `go vet ./...`·`go test ./...` 통과, Swift는 `swift build` 경고 0·`swift test` 통과, 스키마를 건드렸으면 `proto/gen.sh` 후 차이 없음.
  - 문서만 바꾼 PR은 생략할 수 있다.
- **개발자 배경:** 주 언어는 TypeScript(중급), 웹 프론트엔드 출신. Swift·Go는 학습 중이다. 낯선 Swift/Go 관용구(actor, Sendable, goroutine/context 취소 등)를 쓸 때는 코드 주석이나 PR 설명에 한두 줄로 이유를 남긴다.
- **설계 전에 필수 요구사항을 받는다.** 설계 작업(ADR, 새 구성 요소, 프로토콜·스키마 변경, 운영 방식 결정)은 아래 항목이 사용자 요청에 있는지 먼저 확인한다. 하나라도 빠졌으면 설계안·코드를 내기 전에 사용자에게 묻고, 추측으로 채우지 않는다. 받은 답은 설계 문서에 적는다.
  - 목적: 무엇을 해결하는가 / 대상: 누가·어느 기기·어느 계정에서 쓰는가 / 제약: 보안·비용·성능·플랫폼 / 성공 기준: 무엇이 되면 끝인가 / 범위 밖: 이번에 하지 않을 것
- **Hermes 설정·운영은 내장 기능부터 확인한다.** 서비스 등록, 설정 변경, 도구 켜고 끄기, 작업 폴더 같은 Hermes 관련 작업은 먼저 `hermes <명령> --help`, `hermes config`, `hermes tools`로 이미 지원하는 기능이 있는지 찾고, 있으면 그것을 쓴다. 직접 plist·래퍼·스크립트를 만드는 것은 내장 기능이 없거나 요구사항을 못 채운다고 확인한 뒤에만 하고, 그 이유를 문서에 남긴다. 예: 게이트웨이 상시 실행은 직접 쓴 LaunchDaemon 대신 `hermes gateway install`(2026-12-17, `SETUP-MACMINI.md` §5).
- 확인되지 않은 외부 API 동작(Hermes 이벤트 형식 등)은 추측으로 구현하지 말고 실제 응답을 캡처해 `testdata/`에 저장한 뒤 그걸 기준으로 파서를 짠다.

## 현재 단계

로드맵은 `docs/DESIGN.md` §10. 지금은 **P0 (커넥터 뼈대)** 시작 전 단계다.

## 빠른 참조

- Hermes Agent API 서버: `~/.hermes/.env`에 `API_SERVER_ENABLED=true`, `API_SERVER_KEY=...` → `hermes gateway` 실행 시 `http://127.0.0.1:8642`에서 OpenAI 호환 API 제공. 커넥터는 같은 머신에서 localhost로만 호출한다.
- 권한(JSON 매니페스트, 허용/요청하기/차단, 하한선, 범용 렌더러, 네트워크 권한): `docs/PERMISSIONS.md`
- 맥미니 초기 세팅(에이전트 계정, 공유 폴더, Hermes 설치, API 서버, 응답 캡처): `docs/SETUP-MACMINI.md`. 기존 Hermes 사용자 설치(`antee setup`): 같은 문서 §9
- 프로토콜(봉투·AG-UI 채널·상태 레코드·OSC 7501 수신·Antee 확장·브리지 소켓): `docs/PROTOCOL.md`
- 생성형 UI(A2UI v1.0, Apple 카탈로그, `antee_ui` MCP 도구, show/ask 모드, 기기별 렌더링, 보안 규칙): `docs/GENERATIVE-UI.md`
- 센서·데이터 소스(메시지 실시간 감시, 단축어 트리거, 단축어 스킬·센서 레지스트리, 접근 로그): `docs/SENSORS.md`
- 원칙: 맥에서 얻을 수 있는 데이터(메시지·미리 알림·캘린더)는 맥이 우선, 폰에만 있는 맥락(위치·NFC·집중 모드 등)은 단축어.
- 에이전트는 `shortcuts` CLI로 맥 단축어를 실행할 수 있다. 실행 대상은 단축어 앱의 "Antee" 폴더에 있는 것으로 제한한다.
- 용어 정의: `docs/DESIGN.md` §13. 구성 요소 이름은 Connector·Bridge·Broker, 연동은 에이전트=어댑터·사용자 데이터=소스(브리지)·비밀 저장소=공급자(브로커). Gmail API 같은 사용자 데이터 연동은 커넥터가 아니라 브리지 소스로 둔다(ADR-020). 저장소는 모노레포 유지
- 하지 않을 것(Non-goals): `docs/DESIGN.md` §11
