# Antee 설계 문서

- 작성: 2026-12-11
- 상태: 초안 v0.22 (P0 착수 전) — v0.2: 앱 이름 Antee 확정 / v0.3: 센서·데이터 소스 문서(SENSORS.md) 분리, 접근 로그 추가 / v0.4: 두 계정 구조, 센서 브리지(Swift, ADR-008), 공유 작업 폴더, 권한 단계, P3.5 추가 / v0.5: 프로토콜 문서(PROTOCOL.md) 분리, AG-UI 채택(ADR-009), 상태 레코드 = OSC 7501 의미 체계(ADR-010), 아바타 상태 재정의 / v0.6: 권한 문서(PERMISSIONS.md), JSON 매니페스트 기반 설정(ADR-011), 메일 Mail 앱 경유(ADR-012), 에이전트 네트워크 권한 / v0.7: 생성형 UI 문서(GENERATIVE-UI.md), A2UI v1.0 채택(ADR-013), Apple 카탈로그 / v0.8: computer use를 위해 에이전트 계정을 화면 세션(콘솔) 계정으로, 본인 계정은 백그라운드 세션으로(ADR-014) / v0.9: 에이전트 전용 Chrome 데이터 폴더, 계정 공유는 전용 보관함 + 커넥터 입력(ADR-015) / v0.10: ADR-015를 자격 증명 브로커로 재작성 — 보안 입력 카드 기본, 1Password 선택, origin 대조, OTP 불투명 참조, P3.7 추가 / v0.11: 기존 Hermes 사용자 설치(ADR-017) — Homebrew tap + `antee setup`, 단일 계정 모드, P1.5 추가 / v0.12: 아바타 착용(소품 슬롯, `antee_avatar` 도구, 이미지로 소품 만들기, ADR-018) / v0.13: 화면 테마(시스템 따름·화이트·블랙)와 다크 모드 규칙(§8.9) / v0.14: 브로커 구현 방향(Go, 공급자 분리, 숨김 계정 LaunchDaemon, CDP pipe), 인증 코드 본인 기기 알림(Face ID·Touch ID로 열람), 채우기+제출 한 동작·쿠키 재사용 우선·DevTools 금지 정책·확장 입력 경로, 에이전트 무GUI 분리안 기각(Skydive식 실시간 화면 대비) / v0.15: Hermes `browser_vault`에서 차용/배제(ADR-015), `antee setup`의 `browser_vault` 경고(ADR-017), 공식 Hermes Mobile 앱과의 관계(ADR-019) / v0.16: 아바타를 Rive + 소품 슬롯에서 상태별 루프 영상으로 변경, 착용은 보류(ADR-018 개정) / v0.17: 앱 오프라인 큐는 App Group의 프레임당 파일 하나, 워치는 아이폰 중계(ADR-021), 터미널 에이전트 OSC 7501 수집 보류(ADR-022) / v0.18: 킬 스위치 — 앱 밖 승인 감지 시 게이트웨이 정지, 앱의 정지·재개, 메타 뮤즈 안전 장치 비교(ADR-023) / v0.19: iOS 앱 뼈대 — XcodeGen 프로젝트, 서명 보류, 페어링 저장(ADR-024) / v0.20: 에이전트 셸 명령은 deny-default Seatbelt로 감싸고 계정 분리는 유지(ADR-026, 맥미니 탈출 실험) / v0.21: 도구 호출 가드 — Hermes `pre_tool_call` 플러그인 + root 점검기, `manual` + 허용 목록, 다른 에이전트 직접 실행 금지(ADR-027), ADR-026 셸 쓰기 범위 개정 / v0.22: 브로커 저장값을 등록 기기 Secure Enclave·복구 키로만 풀리는 봉투 암호화로 개정, 브로커 키체인 기각, 자동 허용은 확장 지점만(ADR-015)
- 독자: 개발자 본인 + Claude Code. 기능을 추가하거나 구조를 바꿀 때 이 문서의 원칙(§2)과 결정 기록(§12)을 먼저 확인한다.

---

## 목차

1. 배경과 문제
2. 제품 철학
3. 타깃 사용자
4. 시스템 아키텍처
5. 구성 요소별 책임
6. 프로토콜
7. 보안 모델
8. 핵심 기능 설계 (대화 · 아바타 · 파일 · 알림/승인 · 루틴/단축어 · 워치 · 생성형 UI · 테마 · SOUL 온보딩)
9. 저장소 구조
10. 로드맵과 완료 기준
11. 하지 않을 것 (Non-goals)
12. 결정 기록 (ADR)
13. 용어집
14. 열린 질문
15. 참고 자료

---

## 1. 배경과 문제

맥미니 같은 로컬 머신에 Hermes Agent, Claude Code 같은 에이전트를 상시 띄워 두는 사람들이 늘고 있다. 이들은 보통 Slack·Telegram 봇으로 알림을 받고 지시를 내린다. 이 방식의 문제는 다음과 같다.

- **보이지 않는다.** 에이전트가 지금 일하는 중인지, 멈췄는지, 무엇을 하는지 알기 어렵다. Meta Muse 리뷰에서도 에이전트가 오래 조용해지면 작동 여부를 알 수 없다는 불만이 나왔다.
- **텍스트뿐이다.** 결과 파일을 보려면 다시 컴퓨터를 열어야 한다.
- **맥락이 없다.** 메신저는 사용자가 어디에 있는지, 언제인지 같은 상황을 에이전트에 전달하지 못한다.
- **승인 흐름이 불편하다.** 위험한 작업 승인이 일반 메시지와 섞인다.

Meta Muse·Pickle 같은 소비자 에이전트 앱은 이 경험을 잘 풀었지만, 에이전트가 **그 회사의 클라우드**에서 돈다. 이 앱은 같은 경험을 **사용자 소유 하드웨어 위의 에이전트**에 제공한다.

개발자 본인의 목표도 있다. 에이전트와 에이전트 프로토콜 표준(AG-UI, A2UI, MCP, OSC 7501 등)을 직접 다뤄 보며 배우고, 내 사용성에 맞는 에이전트를 만들어 간다. 언젠가는 맥 스튜디오에서 오픈 LLM으로 에이전트를 돌릴 수 있게 된다. 그래서 특정 에이전트·모델에 묶이지 않도록 바뀔 여지가 큰 부분(에이전트 어댑터, 요약기, 자격 증명 공급자, 모델 선택)은 프로바이더 계약 뒤에 둔다.

## 2. 제품 철학

### 2.1 세 가지 원칙

1. **두뇌는 맥미니.** 판단·기억·작업 실행은 맥미니의 에이전트가 한다. 맥미니는 브라우저·computer use·CLI·MCP를 갖춘 컴퓨터 한 대이므로, Muse의 클라우드 VM에 해당하는 능력을 사용자 소유 하드웨어에서 갖는다.
2. **앱은 엣지 단말.** 앱의 역할은 감각(입력) · 표현(출력) · 승인(사람의 확인) 세 가지로 한정한다.
3. **OS가 더 잘하는 일은 OS에 맡긴다.** 위치·시간·Siri·NFC·집중 모드 등 트리거는 iOS 단축어 + App Intents에 위임한다. 앱은 단축어가 조합할 수 있는 "부품"(인텐트)만 제공한다.

### 2.2 파생 규칙

| 규칙 | 이유 |
|---|---|
| 앱에 비즈니스 로직 금지. 진실의 원천은 커넥터 | iPhone·iPad·Mac·Watch가 항상 같은 상태를 보여야 함. 새 단말(Android, CarPlay) 추가 비용 최소화 |
| 센서 이벤트 유실 금지 (오프라인 큐 + 멱등 id) | 맥미니가 꺼져 있거나 tailnet이 끊겨도 트리거가 사라지면 안 됨 |
| 메시지 중계 서버 없음. tailnet 직결 | 운영 비용 0, 프라이버시. 타깃 사용자는 Tailscale을 이미 씀 |
| 푸시 게이트웨이만 예외, 암호문만 전달 | 앱이 꺼져 있을 때 깨울 수 있는 건 APNs뿐이고, APNs 키는 개발자 소유라 사용자 머신에 배포할 수 없음 |
| 되돌릴 수 없는 작업은 승인 필수 | 사용자 신뢰, App Store 심사 |
| 단말은 얇게 | "멀티"를 서버 쪽(여러 커넥터)뿐 아니라 단말 쪽으로도 확장 가능하게 |

### 2.3 포지셔닝

| | Meta Muse · Pickle | Antee |
|---|---|---|
| 두뇌 | 회사 클라우드 | 사용자의 맥미니(또는 사용자 서버) |
| 작업 수단 | 회사가 만든 연동 | 컴퓨터 전체 (브라우저, CLI, MCP, computer use) |
| 폰의 역할 | 대화 창구 | 대화 창구 + 센서(위치·시간·Siri) + 승인 단말 |
| 모델 | 회사 모델 고정 | 사용자가 선택 (에이전트가 모델 비종속) |

## 3. 타깃 사용자

- 맥미니·홈서버·VPS에 에이전트를 상시 구동하는 AI 얼리어답터.
- Tailscale을 이미 쓰거나 설치에 거부감이 없다.
- 단축어 자동화를 직접 조합하는 데 익숙하거나 즐긴다.
- "일반인 대상 원클릭 설정"은 1차 목표가 아니다. 설정 난이도보다 **가시성과 통제감**을 우선한다.

## 4. 시스템 아키텍처

```
┌──────────────────────── Apple 기기 (엣지 단말) ────────────────────────┐
│  iPhone / iPad / Mac / Watch  ─ SwiftUI 앱                              │
│   - 대화, 아바타, 파일 뷰어, 승인 UI                                    │
│   - App Intents  ◀── iOS 단축어 (위치·시간·Siri 트리거)                 │
│   - Notification Service Extension (알림 복호화)                        │
│   - 오프라인 이벤트 큐                                                  │
└───────────────┬──────────────────────────────────▲──────────────────────┘
                │ ① tailnet 직결 SSE + POST         │ ② APNs (앱이 꺼져 있을 때)
                │   (앱이 켜져 있을 때)              │
                │                          ┌───────┴────────┐
                │                          │ push-gateway    │  Cloudflare Worker
                │                          │ APNs 키 보관    │  암호문만 전달
                │                          └───────▲────────┘
                ▼                                  │ HTTPS (암호화된 payload)
┌──────────────────────── 맥미니 (두뇌) ─────────────┴──────────────────────┐
│ [에이전트 계정 · 화면 세션(콘솔)]                                        │
│  connector (Go, tsnet 노드)                                              │
│   - HTTP API (SSE + POST) / 인증(tailnet 신원)                           │
│   - 세션·루틴·이벤트·권한 정책·레지스트리 저장 (SQLite)                  │
│   - 파일 접근 (공유 작업 폴더, 읽기 전용 기본)                           │
│   - 어댑터 ─┬─ Hermes  → http://127.0.0.1:8642 (OpenAI 호환 API)         │
│             ├─ Claude Code (Agent SDK, 후순위)                           │
│             └─ 일반 OpenAI 호환 엔드포인트                               │
│        ▲ 로컬 소켓 (정해진 요청만)          ▲                            │
│        ▼                                    │ /Users/Shared/antee-workspace│
│ [본인 계정 · iCloud 로그인 · 백그라운드]    ▼  (공유 작업 폴더)          │
│  Antee.app (메뉴바) + 브리지 (Swift)                                │
│   - 메시지 실시간 감시, EventKit, 사진 조회, shortcuts 실행              │
│   - 승인 후 파일 복사, 접근 로그                                         │
└──────────────────────────────────────────────────────────────────────────┘
```

- **두 계정 구조:** 에이전트는 별도 macOS 계정에서 격리 실행하고, 사용자 데이터 접근은 본인 계정의 브리지를 통해서만 한다. 상세: §5.4, `docs/SENSORS.md` §3.
- **세션 배치 (ADR-014):** 에이전트 계정이 맥미니의 화면(콘솔) 세션을 차지한다. 브라우저·Final Cut 등 GUI 앱 조작(computer use)은 이 세션에서 한다. 본인 계정은 빠른 사용자 전환으로 로그인만 해 둔 백그라운드 세션이며, 화면이 필요 없는 브리지만 돈다.

- **연결 ①:** 앱이 포그라운드일 때. iOS 앱은 **자기 안에 tailnet 노드를 내장**(libtailscale `TailscaleKit`)해 커넥터에 직접 연결한다. 시스템 Tailscale 앱(VPN)은 쓰지 않으며 켜져 있어도 무시한다. 로그인은 앱 안 브라우저로 한다(ADR-025).
- **연결 ②:** 앱이 백그라운드·종료 상태일 때. 커넥터가 알림 내용을 기기 공개키로 암호화해 게이트웨이에 보내고, 게이트웨이는 APNs로 전달만 한다.
- **멀티 서버:** 커넥터는 머신마다 하나씩 설치한다. 앱은 여러 커넥터를 등록해 각 커넥터의 에이전트들을 "에이전트 카드"로 나열한다.

## 5. 구성 요소별 책임

### 5.1 connector (Go)

책임:
- tsnet으로 tailnet에 노드로 참가 (`hostname` 예: `agent-macmini`). 별도 tailscaled 없이 동작.
- HTTP 엔드포인트 제공(SSE 스트림 + POST, ADR-016). 매 요청마다 `tsnet.LocalClient().WhoIs()`로 상대의 tailnet 사용자/태그를 확인하고 설정의 허용 목록과 대조.
- 에이전트 어댑터 관리, 세션 생성·스트리밍 중계.
- 루틴 정의 저장·실행, 실행 기록 보관.
- 파일 목록/읽기 (허용 폴더만).
- 승인 요청 생성·대기·타임아웃 처리.
- 푸시 발송: 등록된 기기 토큰·공개키로 알림 payload 암호화 후 게이트웨이 호출.
- 상태 보관: SQLite (세션, 메시지, 루틴, 이벤트, 기기 등록). 앱이 보낸 프레임의 수신함은 지금 줄 단위 JSON 파일(`server.FileInbox`, 한 줄마다 fsync)이다. Go 표준 라이브러리에 SQLite 드라이버가 없어 의존성을 들이지 않았고, `server.Inbox` 계약 뒤에 두어 SQLite를 들일 때 바꾼다. 대화 저장(대화 목록·메시지·도구·실행 기록)은 순수 Go SQLite 드라이버(`modernc.org/sqlite`)로 `connector.db`에 둔다(ADR-030, 구현: `connector/store`). 저장 방식은 `store` 계약 뒤에 있어 나중에 클라우드 DB로 바꿔도 앱·프로토콜은 그대로다. 다른 컴퓨터로 옮기는 절차도 ADR-030.

하지 않는 것: 에이전트 자체의 추론·도구 실행 (그건 Hermes 등의 몫).

설정 파일: 설정 폴더(`ANTEE_HOME`, 없으면 `~/.antee`)의 `connector.json`. 진입점은 `connector/cmd/connector`.

- **형식은 JSON (2026-12-17 결정).** 표준 라이브러리만으로 읽는다(`encoding/json`, YAML 파서 의존성 없음). `antee setup`이 만들고 고치는 파일이라 다시 써도 잃을 주석이 없고, 문구 표·권한 매니페스트·`proto/` JSON Schema와 형식이 같다. YAML의 장점(주석)은 이 문서와 스키마 설명으로 대신한다. 비교한 근거: 사람이 매일 고치는 파일이 아니고, YAML은 다시 쓸 때 주석·순서가 깨지기 쉬우며 따옴표 없는 값의 타입 추측(`on`, `0755`)이 위험하다.
- **철자가 다른 키·값 뒤 데이터는 거절**(시작 실패). `encoding/json` 특성상 키 대소문자 차이와 중복 키는 잡지 않는다(오타 방지 장치이지 보안 경계가 아님). 그래서 키는 그 기능이 구현될 때 받는다. 지금 받는 키는 `agents`·`node.hostname`(기본 `antee`)·`auth.allow_users`·`storage.sqlite_path`(기본 `connector.db`)다(아래 예시의 나머지는 계획).
- 상대 경로는 설정 폴더 기준(`~`는 펼치지 않고 거절). API 키 파일은 그룹·다른 사용자 권한이 있으면 시작 실패(0600, ADR-017).
- 시작 순서: 설정 → 문구 표(`summary.Load`, 설정 폴더의 `tool-phrases.json`) → 키 파일 → 클라이언트. 하나라도 틀리면 아무것도 띄우지 않고 실패. 그 뒤 에이전트마다 백그라운드로 도구 목록을 받아 문구 표와 대조한다(PROTOCOL.md §3.3 "도구 진행 문구"). Hermes가 꺼져 있어도 시작은 막지 않는다. 이어서 수신함(`inbox.jsonl`, 잠금으로 커넥터가 둘 뜨는 것을 막음) → 설정 폴더를 0700으로 맞추고 대화 저장소(`connector.db`) 열기 → tsnet 노드(처음이면 로그인 URL을 링크·QR로 터미널에 띄우고 기다림) → 기기 목록(`devices.json`) → 세션·전송 → HTTPS `:443`. 로컬 소켓(`run/connector.sock`, PROTOCOL.md §2)은 수신함 잠금 바로 뒤, tsnet 노드 **전**에 연다(맥 앱이 로그인 주소를 받게, ADR-028). `connector daemon`은 같은 실행에 표준 에러를 설정 폴더 `connector.log`(0600, 시작 때 1MB 넘으면 비움)로 돌린다(맥 앱 LaunchAgent용). 종료는 HTTP를 먼저 멈춘 뒤 실행 펌프·노드를 닫는다.
- 허용 사용자: 커넥터 노드를 로그인한 tailnet 사용자는 늘 허용, 그 밖은 `auth.allow_users`(로그인 이름). 태그 노드는 사람이 아니라 거절한다(2026-12-18 결정).
- 폴더 나눔: 설정·상태·비밀(`connector.json`, `tool-phrases.json`, `secrets/`, `tsnet/`, `devices.json`, `inbox.jsonl`, `halted.json`(킬 스위치 상태, ADR-023), `run/connector.sock`, `connector.db`, `backup/`(SOUL.md 백업 `backup/soul/`, ADR-032), `soul-steps.json`(SOUL 질문 문구 덮어쓰기, 없으면 내장), `access.jsonl`(접근 로그, 내용 없음))은 `~/.antee`(0700 권장: 노드 키·소켓이 있다), 큰 데이터(아바타 외형, 에이전트 Chrome 프로필)는 `~/Library/Application Support/antee`.

```json
{
  "agents": [
    {
      "id": "hermes",
      "kind": "hermes",
      "base_url": "http://127.0.0.1:8642",
      "api_key_file": "secrets/hermes.key",
      "hermes_bin": "/Users/antee/.local/bin/hermes",
      "hermes_profile": "",
      "soul_model": "gpt-6-luna"
    }
  ],

  "node": { "hostname": "antee" },
  "auth": { "allow_users": ["stems@github"] },
  "files": {
    "roots": [{ "path": "/Users/Shared/antee-workspace", "mode": "read" }],
    "max_file_bytes": 20000000
  },
  "bridge": { "socket": "/Users/Shared/antee-workspace/.bridge.sock" },
  "sources": {
    "messages": { "level": "read", "realtime": true, "history_days": 30 },
    "reminders": { "level": "read" },
    "calendar": { "level": "read" },
    "photos": { "level": "metadata" },
    "shortcuts": { "level": "antee_folder" },
    "user_files": { "level": "approve_each" }
  },
  "push": { "gateway_url": "https://push.{{domain}}" },
  "storage": { "sqlite_path": "connector.db" }
}
```

- `agents`·`node`·`auth` 외 키는 계획이다(아직 넣으면 시작 실패). `auth.allow_users`는 tailnet 사용자 로그인 이름(태그는 받지 않음). `bridge.socket`은 브리지(inseong)가 만들고 0600 + `user:antee` ACL로 커넥터만 연결 허용(P3.5에서 실측). `sources`는 권한 단계(SENSORS.md §4).

### 5.2 Apple 앱 (Swift)

타깃 구성:

| 타깃 | 역할 |
|---|---|
| iOS/iPadOS 앱 | 메인 단말. 대화, 아바타, 파일, 승인, 설정. 내장 tailnet 노드(`Shared/Tailnet.swift`, ADR-025)는 iOS·macOS 앱 프로세스에만 있다(위젯·NSE 없음) |
| macOS 앱 | 한 앱에 **서버**(이 맥에서 커넥터를 LaunchAgent로 실행, 맥미니에서는 에이전트 계정)와 **클라이언트**(다른 맥의 서버에 페어링, `Shared/` 화면 재사용)를 두고 첫 실행 온보딩에서 하나를 고른다(설정 ⌘,에서 변경). Rex의 macOS 앱과 같은 방식(ADR-028). 메뉴바 상주는 후속 |
| watchOS 앱 | 알림, 승인/거절, 컴플리케이션(에이전트 상태), 음성 지시 |
| Notification Service Extension | 암호화된 푸시 복호화 후 표시 |
| App Intents (앱 내) | 단축어·Siri용 부품 |
| Widget / Live Activity (후순위) | 진행 중인 작업 표시 |

공용 패키지 `AgentKit`:
- `Protocol/` — `proto/`에서 생성된 모델
- `Client/` — 페어링(`PairingLink`, 페어링한 커넥터 기억 `PairedConnector`: host만 저장, 비밀 없음, 요청 세션은 호출마다 받음), 연결 확인(`ConnectionCheck`: hello 결과 → 화면 단계, `PairedConnector.check`), 내장 tailnet 로그인 단계 해석(`TailnetLogin`: 노드 상태 JSON → 화면 단계, TailscaleKit에 의존하지 않음), 전송 계약 `ConnectorTransport`(구현 `URLSessionTransport`: SSE + POST), 재연결(`Connection`: `Last-Event-ID`, 지수 백오프, 403이면 중단. SSE 순번은 `StreamCursor`에 두어 세션이 바뀌어 `Connection`을 새로 만들어도 이어 받음)
- `Queue/` — 오프라인 이벤트 큐. App Group 컨테이너의 `outbox/`에 프레임당 파일 하나, 2xx 후 삭제. 앱·위젯·NSE·App Intents가 공유하고 워치는 아이폰이 중계(ADR-021)
- `Crypto/` — 기기 키 쌍 생성, 키체인(App Group 공유) 저장, 복호화
- `Server/` — macOS 전용(`#if os(macOS)`). 서버 화면의 처음 설정(`ServerSetup`: `~/.hermes/.env` 읽기 → 동의 후 `connector.json`·`secrets/hermes.key` 0600 쓰기)과 커넥터 로컬 소켓 클라이언트(`LocalConnector`, `ServerState`), 맥 역할 선택(`MacRoleStore`). ADR-028
- `State/` — 상태 레코드 저장소(`StatusStore`: upsert·clear·snapshot, 에이전트당 256개)와 아바타 표현 상태 합성(PROTOCOL.md §4.6)
  - 대화 기록(`ChatStore`): 스트림 하나를 읽어 AG-UI 이벤트로 메시지·도구 작업 로그를 쌓고(같은 봉투 id는 한 번만), 상태 레코드는 `StatusStore`에 넘긴다. 보내기(`run.start`·`run.cancel`)는 `Outbox`에 넣은 뒤 비운다. 취소할 실행·상태 표시는 상태 레코드에서만 읽는다. 큐 폴더는 App Group이 없으면(서명 전, ADR-024) 앱의 Application Support
  - 대화 목록(`ThreadStore`, `ChatStore.threads`): `thread.list.result`(재연결 스냅숏·쪽 넘김·보관함)와 `thread.upserted`(전체 교체)를 그대로 담는다. 기본 채팅은 `main`으로만 안다(없어도 된다)
  - 기록은 threadId별이다. 보낼 때 화면이 고른 대화의 threadId를 적고, 새 채팅은 threadId 없이 보내 커넥터가 되보낸 내 메시지(같은 messageId)로 만든 대화를 알아 그 대화로 옮긴다. `thread.messages`는 큐를 거치지 않는 읽기 요청이고 id로 합친다(PROTOCOL.md §6B 합치기). 대화의 실행은 봉투의 runId·threadId와 목록의 `lastRunId`로 찾고, 어느 대화인지 모르는 실행은 모든 대화에서 정지할 수 있게 둔다(ADR-031, 2026-12-21). 새 채팅은 에코를 받기 전에는 두 번째 메시지를 보내지 않고, 에코를 놓친 채 재연결 스냅숏·커넥터 재시작을 받으면 "목록에서 이 대화를 여세요"로 안내한다. 기본 채팅은 목록을 받기 전에는 보내지 않는다(어느 대화인지 모르는 지시를 큐에 넣지 않음). 기록은 보고 있는 대화만 갖고, 떠나면 비워 다시 열 때 받는다
- 공용 화면 `apps/apple/Shared/` — 사이드바·대화·설정·도구 작업 로그 줄·상태 표시(§8.1). iOS·macOS 타깃이 함께 컴파일한다(UIKit 전용 API 금지)

### 5.3 push-gateway (TypeScript, Cloudflare Workers)

- 입력: `{ deviceToken, ciphertext, nonce, collapseId?, priority }`
- 동작: APNs에 `mutable-content: 1` 알림으로 전달. payload 내용은 해석하지 않는다.
- 저장: 원칙적으로 없음. 남용 방지용 커넥터 토큰 검증만 (§14 열린 질문).

### 5.4 브리지 (Swift, macOS 앱에 포함)

- **무엇:** 본인 macOS 계정(iCloud 로그인 계정)에서 도는 창구 프로그램. 에이전트 계정의 커넥터가 사용자 데이터를 쓰려면 반드시 이걸 거친다.
- **형태:** Antee macOS 앱(메뉴바)에 포함된 로그인 항목/헬퍼. 직접 만든다. 기성품을 그대로 가져다 쓰는 게 아니다. 다만 부품은 참고하거나 활용한다(아래).
- **책임:**
  - 메시지 실시간 감시 (`chat.db` + WAL, FSEvents, ROWID 워터마크)
  - EventKit (미리 알림·캘린더) 조회와 변경 감지
  - 사진 조회 (MVP: osxphotos CLI 호출)
  - Antee 폴더 단축어 목록 조회와 실행 (`shortcuts` CLI)
  - 승인 토큰 확인 후 사용자 파일을 공유 작업 폴더로 복사
  - 민감정보 가림, 접근 로그 생성
- **통신:** 브리지 전용 폴더 `/Users/Shared/antee-bridge/`의 Unix 도메인 소켓. 공유 작업 폴더에는 두지 않는다(에이전트가 `delete_child`로 지우고 가짜 소켓을 만들 수 있음). 폴더는 본인 계정 소유 0711(`antee`는 통과만, 목록·생성·삭제 불가), 소켓은 브리지가 만들고 0600 + `user:antee` ACL로 에이전트 계정만 연결을 허용한다(별도 그룹 없음, P3.5에서 실측). 커넥터가 정의한 요청 종류만 받고, 매 요청을 커넥터의 권한 정책과 대조한다.
- **활용·참고할 부품:** BlueBubbles 서버(메시지 DB 감시 구조), imessage-kit·imsg 등(WAL 감시 방식), osxphotos(사진 DB 조회), Apple `shortcuts` CLI.
- **백그라운드 세션에서 동작:** 본인 계정은 화면을 갖지 않는다(ADR-014). 브리지는 화면 없이 되는 일(DB 감시, EventKit, `shortcuts` CLI)만 맡는다. 백그라운드 세션에서 실제로 되는지는 P3.5에서 실측한다(§14).
- **단일 계정 모드:** 에이전트를 본인 계정에서 돌리는 사용자(기존 Hermes 사용자)에게는 브리지의 사용자 데이터 소스를 켜지 않는다. 두 계정 구조로 전환한 뒤에만 켠다(ADR-017).
- 상세: `docs/SENSORS.md` §3~§7, ADR-008.

## 6. 프로토콜

전체 정의는 **`docs/PROTOCOL.md`**에 있다. 요약:

- **전송:** tailnet 위 SSE(내려받기) + POST(올려보내기), JSON 봉투(ADR-016). 공통 봉투에 채널(`ch`)을 둔다.
- **`agui` 채널:** 에이전트 대화·도구·추론·하위 에이전트·사람 개입 이벤트는 **AG-UI 1.0 표준 이벤트를 수정 없이** 싣는다(ADR-009).
- **`status` 채널:** "에이전트가 지금 어떤 상태인가"는 **OSC 7501(Program Status Protocol) 의미 체계**의 상태 레코드로 통일한다. 상태: `idle / working / blocked(kind: permission·question·auth) / done / error`, 진행률, 계층 id, 수명 규칙(ADR-010). 아바타·알림·위젯·워치는 이 레코드만 본다.
- **`a2ui` 채널:** 에이전트가 대화 중에 내려주는 생성형 UI. **A2UI v1.0 메시지를 수정 없이** 싣는다(ADR-013). 상세: `docs/GENERATIVE-UI.md`.
- **`antee` 채널:** 기기 등록, 실행 시작·재개·취소, 센서 이벤트, 파일, 루틴, 접근 로그, 레지스트리 등 AG-UI 범위 밖의 것.
- **입력 정규화:** Hermes(OpenAI SSE + tool progress), Claude Agent SDK(AG-UI 네이티브), 터미널 에이전트(OSC 7501 수집, 보류 중 ADR-022)를 모두 위 두 채널로 변환한다.
- **승인:** 별도 메시지 대신 상태 레코드 `blocked(kind=permission)` + `approvalId`로 표현하고, AG-UI interrupt 재개(`run.resume`) 또는 커넥터 정책 승인(`approval.respond`)으로 응답한다.
- **스키마:** Antee 스키마는 `proto/schema/`, AG-UI JSON Schema는 `proto/vendor/ag-ui/`에 고정 버전으로 포함해 Go·Swift 타입을 생성한다.

### 6.1 Hermes 어댑터

- 호출: `POST http://127.0.0.1:8642/v1/chat/completions`, `stream: true`, `Authorization: Bearer <API_SERVER_KEY>`.
- 스트림: 표준 `chat.completion.chunk` SSE + Hermes 고유 named SSE 이벤트 `hermes.tool.progress`. Responses API 엔드포인트도 존재.
- 매핑: chunk → AG-UI `TEXT_MESSAGE_*`, tool progress → `TOOL_CALL_START/END` + `CUSTOM` 원본 보존, 상태 레코드 `working`. 상세: `docs/PROTOCOL.md` §3.3, §4.5.
- **주의:** 이벤트 필드 구조는 실제 응답을 `connector/adapters/hermes/testdata/`에 캡처한 뒤 매핑한다.
- 승인: Hermes 자체 승인 흐름과의 연결은 열린 질문(§14). 지원하지 않으면 커넥터 정책 승인으로 시작.

## 7. 보안 모델

| 위협 | 대응 |
|---|---|
| tailnet 밖에서의 접근 | 커넥터는 tsnet 리스너로만 노출. 공용 포트 개방 없음 |
| tailnet 내 다른 사용자/기기 | `WhoIs`로 사용자·태그 확인 후 허용 목록 대조 (Rex와 같은 "전송 계층 신원" 방식) |
| 푸시 내용 노출 | 기기별 X25519 키 쌍. 커넥터가 공개키로 암호화, NSE가 키체인의 비밀키로 복호화. 게이트웨이는 평문을 보지 못함. 인증 코드는 브리지가 기기별 열람용 키(Secure Enclave, Face ID·Touch ID)로 한 번 더 암호화해 커넥터도 평문을 보지 못함(§8.4) |
| 파일 경로 탈출 | 요청 경로를 `filepath.Clean` + 심볼릭 링크 해석 후 허용 루트 하위인지 검사. 테스트 필수 |
| 에이전트의 위험 작업 | 승인 요청 필수, 만료 시 자동 거절 |
| 키 유출 | Hermes API 키는 커넥터 키 파일(0600)로만(ADR-017). launchd plist·로그·터미널 출력에 넣지 않음. 앱에 전달하지 않음. 명령줄 인자로 넘기지 않음(`ps`로 다른 계정에 보임) |
| 기기 코드 피싱 (모델 공급자 계정 탈취) | 기기 코드 인증은 평소 꺼 둔다. 토큰 문제로 상시 켜야 하면, 기기 코드는 맥미니에서 사용자가 직접 시작한 인증에서만 입력한다. 프롬프트(메시지·메일·웹)로 들어와 에이전트 답변·알림·승인 카드로 전달되는 기기 코드·기기 인증 링크는 커넥터가 가리고 경고한다(edge redaction 정책에 포함). 상세: `SETUP-MACMINI.md` §3 |
| 기기 분실 | 커넥터에서 기기 등록 해제 → 토큰·공개키 폐기 |
| 에이전트의 임의 외부 연결 (SSH·DB·SMTP 등) | Antee macOS 앱의 Network Extension 콘텐츠 필터가 에이전트 계정 프로세스의 연결만 판정. 프로토콜별 차단/연결마다 승인, 접근 로그. 상세: `docs/PERMISSIONS.md` §5.2 |
| computer use 중 되돌릴 수 없는 클릭 (결제·발송·삭제) | 에이전트 계정 브라우저·앱에 결제수단을 저장하지 않는다. 본인 계정 로그인은 ADR-015 경로로 공유한 사이트만. 최종 확정 클릭 전 승인 요청(`blocked(kind=permission)`). 클릭 단위 강제 방식은 §14 |
| 에이전트 셸 명령의 파일 파괴·반출 (`rm -rf`, `curl \| sh` 등) | Hermes terminal 명령을 `(deny default)` Seatbelt 프로필로 감싼다. 쓰기는 공유 작업 폴더만, 네트워크는 허용 도메인 프록시만. GUI 우회는 계정 경계·네트워크 필터 몫. 상세: ADR-026 |
| 에이전트가 가드레일을 끄거나 우회 (플러그인·설정 수정, 다른 에이전트·터미널 실행) | 도구 호출마다 Antee 가드 플러그인이 정책 대조(허용·승인·차단). 같은 계정이라 경계는 아니므로, root 점검기가 플러그인·설정·Hermes 코어 해시를 감시하다 어긋나면 게이트웨이를 멈춤. 상세: ADR-027 |
| 공유한 계정의 비밀번호 유출 | 값은 에이전트와 다른 계정의 브로커만 다룬다. 저장값은 등록 기기 Secure Enclave·복구 키로만 풀려 맥미니 root·백업 유출에도 일괄 복호화되지 않음. 값을 돌려주는 API 없음, 입력 직전 origin 대조, 매 사용 아이폰 승인, 인증 코드는 불투명 참조, 접근 로그에는 `account_ref`만. 상세: ADR-015 |
| 사용자 데이터 과다 수집 (Muse 메시지 논란 유형) | 명시적으로 켠 경로로만 수집, 모든 접근을 접근 로그로 기록하고 앱에서 열람, 민감정보는 단말에서 가림. 상세: `docs/SENSORS.md` |

## 8. 핵심 기능 설계

- 이벤트별 화면 목업: [`docs/design/event-screens.html`](docs/design/event-screens.html)(브라우저로 연다). Hermes 캡처 시나리오의 봉투(골든 파일)를 상태별 화면에 대응시킨 사용자 목업이며, 상태별 화면·직접 보며 테스트·매핑 표로 되어 있다. 화면을 만들 때 이 목업과 아래 절을 함께 본다.

### 8.1 대화

- **틀: 사이드바 + 메신저형 대화 (결정, 2026-12-21, 구현됨).** 사용자 요구: "아이폰도 이렇게 사이드바 형태로 해주고 이런 프레임 형태를 가지도록 해줘"(Meta Muse 화면 두 장을 배치 참고로 첨부. 이름·캐릭터·색은 쓰지 않는다). 화면은 `apps/apple/Shared/` 한 벌이다.
  - **iPhone(좁은 폭):** 왼쪽 위 둥근 메뉴 버튼이나 왼쪽 가장자리에서 시작한 가로 쓸기로 대화가 오른쪽으로 밀리고 사이드바가 보인다(`SidebarDrawer`). 대화는 둥근 모서리로 일부 남고, 누르거나 되밀면 닫힌다.
  - **iPad·Mac:** 같은 사이드바 내용(`SidebarView`)을 `NavigationSplitView`에 넣는다. Mac에서는 클라이언트 모드 창.
  - **사이드바:** 맨 위 둥근 검색칸(받아 둔 대화 제목을 앱 안에서만 거름)과 "…" 메뉴(보관함 보기), 에이전트 이름(둘 이상이면 고르기)과 상태, "기본 채팅"(커넥터가 만들지 못했으면 줄이 없다), "사이드 채팅" 머리말(오른쪽 "+" = 새 채팅)과 목록·"더 보기", 메뉴로 여는 "보관함", 아래 막대에 설정·새 채팅 둥근 아이콘 버튼(44pt, 대화 화면 입력창과 같은 줄, 2026-12-21 실기기 피드백). 이름 바꾸기·보관은 사이드 채팅 줄의 맥락 메뉴·스와이프에만 있다(기본 채팅은 늘 "기본 채팅"으로 보이고 보관할 수 없어 메뉴가 없다). 동작하지 않는 항목은 보이지 않는다.
  - **대화:** 위 가운데 아바타와 이름·상태(상태 레코드만), 에이전트는 왼쪽·나는 오른쪽 말풍선, 기다리는 동안 점 세 개, 아래 둥근 입력창. 새 글자는 맨 아래를 보고 있을 때만 따라 내려가고, 보내면 늘 내려간다. 메시지는 위·아래 막대 밑으로 지나간다.
  - **설정:** 연결 상태와 복구 동작, 커넥터 버전, 이 기기 ID, 페어링 해제, tailnet 로그아웃. 연결 문제는 대화 화면 입력창 위에도 보인다.
- 진행 상황(AG-UI `TOOL_CALL_*`·`ACTIVITY_*`)은 메시지 사이에 접히는 "작업 로그"로 표시. **조용한 시간이 없도록** 하는 것이 핵심 UX 목표.
- 에이전트가 텍스트 대신 선택지·폼·지도·차트 같은 UI를 내려줄 수 있다(§8.8).
- **대화 목록 (결정, ADR-031, 앱 구현 2026-12-21):** 에이전트마다 주제별로 자유롭게 나눈 대화(thread) 여러 개. 대화는 기기에 속하지 않고 모든 기기가 커넥터의 같은 목록을 본다. 대화마다 Hermes 세션이 따로라 맥락이 섞이지 않는다.
  - 모든 기기: 위 사이드바에 "기본 채팅"과 "사이드 채팅" 구역으로 넣는다. 아래 막대의 새 채팅은 화면만 비우고 첫 메시지를 보낼 때 대화가 생긴다. 보관한 대화는 사이드바 맨 위 "…" 메뉴의 "보관함 보기"로 여는 구역.
  - iPhone은 서랍, iPad·Mac은 `NavigationSplitView`(Rex 같은 배치). Mac에서는 macOS 앱 클라이언트 모드(같은 `Shared/ClientRoot`, ADR-028)에 들어간다. macOS 서버·연결은 이미 P1에 있으므로 P1.2는 그 위에 목록만 얹는다.
  - 목록 줄: 제목 한 줄만(에이전트가 요약한 제목. 오기 전이나 실패하면 첫 사용자 메시지 앞부분. 사용자가 바꾼 제목이 항상 우선)과 오른쪽 표시 하나: 승인 대기 `systemOrange`·오류 `systemRed` 점, 실행 중은 작은 진행 표시(상태 레코드에서만 판단), 그 밖에 읽지 않았으면 강조색 점. 미리보기·갱신 시각은 2026-12-21 실기기 피드백으로 뺐다(단순하게).
  - 읽음 표시: 이 기기에서 그 대화를 마지막으로 본 뒤 `updatedAt`이 바뀌었으면 제목을 굵게 + 강조색 점(VoiceOver "읽지 않음"). 기기별 화면 상태라 커넥터에 보내지 않고 UserDefaults에 둔다. 처음 받은 대화는 그때를 본 것으로 친다(`ThreadStore.isUnread`). 이름 바꾸기·보관은 스와이프와 맥락 메뉴. 삭제는 없다(보관은 숨기기일 뿐 지우지 않는다).
  - 끝난 승인·되묻기는 대화 안에 읽기 전용 줄로 남는다(무엇을 물었고 무엇으로 답했는지). 버튼이 없고, 실제 승인은 늘 고정 네이티브 승인 화면에서 한다.
  - 다른 기기에서 보낸 내 메시지도 대화에 보인다(커넥터가 사용자 메시지를 모든 기기에 다시 보냄, PROTOCOL.md §6B). 다른 기기가 새 대화를 시작해도 지금 화면은 그대로이고 목록에만 새 줄이 생긴다.
- **대화 기록 동기화 (ADR-030, 구현됨):** 기록의 원본은 커넥터의 `connector.db`. 앱은 대화를 열 때 최근 쪽을 받고, 위로 올려 "이전 메시지 불러오기"를 누르면 이전 쪽을 받는다(자동으로 받으면 스크롤 위치가 튀어 버튼으로 시작). 실시간 부분은 스트림으로 채운다.
- **도구 줄 완료 표시 (확장안 — 추후 검토, ADR-029):** 지금 도구 줄은 실행이 끝나야 "끝남"이 된다. Hermes `tool.completed`를 `TOOL_CALL_RESULT`로 옮겨 도구마다 끝남·실패를 바로 보이는 안.

### 8.2 아바타

- **상태별 루프 영상.** 4초 안팎의 소리 없는 영상 5개(`idle`·`working`·`blocked`·`done`·`error`)를 미리 만들어 앱 번들에 넣고, 앱은 상태에 맞는 영상을 반복 재생한다. 결정 근거: ADR-018.
- **재생.** iPhone·iPad·Mac은 `AVPlayerLooper`로 재생하고, 클립 사이는 바로 바꾼다. "동작 줄이기"가 켜져 있으면 각 영상의 첫 프레임 PNG를 쓴다. 위젯·Live Activity·워치는 항상 PNG를 쓴다(`AVPlayerLooper`는 watchOS 미지원).
- **상태 표현은 앱이 그린다.** 상태 링·배지·말풍선은 영상 위에 겹쳐 그리고, 영상에는 글자를 넣지 않는다.
- 아바타는 **상태 레코드(OSC 7501 의미 체계)의 루트 레코드**를 표현하고, 앱이 표현 전용 상태(thinking, speaking, offline)를 합성한다. 상세: `docs/PROTOCOL.md` §4.6.

| 아바타 상태 | 근거 | 영상 | 앱이 겹쳐 그리는 것 |
|---|---|---|---|
| idle | 레코드 `idle` | `idle`: 정면, 숨쉬기, 가끔 깜빡임 | 없음 |
| working | 레코드 `working` (+progress) | `working`: 비스듬히 앉아 노트북 작업 | 현재 도구 문구 + 진행률 링 |
| thinking | AG-UI `REASONING_*` 진행 중 | `working` | "생각 중" |
| speaking | TTS 재생 또는 텍스트 스트리밍 중 | `working` | "응답 중" (립싱크 없음) |
| blocked · permission | 레코드 `blocked(kind=permission)` | `blocked`: 한 손 들기 | 승인 배지 |
| blocked · question | 레코드 `blocked(kind=question)` | `blocked` | 말풍선 "물어볼 게 있어요" |
| blocked · auth | 레코드 `blocked(kind=auth)` | `blocked` | 자물쇠 + "맥미니에서 직접 처리해 주세요" |
| done | 레코드 `done` (사용자 미확인) | `done`: 선물 상자 들기 | "결과 있어요" 배지. 열람 시 idle |
| error | 레코드 `error` | `error`: 난처한 표정 | 오류 요약 |
| offline | 앱이 커넥터에 연결 못함 | `idle` 정지 이미지를 흐리게 | "맥미니 연결 안 됨" |

- 자식 레코드(하위 작업·하위 에이전트) 중 하나라도 `blocked`이면 루트 아바타에 배지를 단다. 상세 화면에서 자식 트리를 펼쳐 본다.
- 표시 모드: 작은 아바타(대화 옆) / 전체화면 / 숨김. (Muse의 음성 전용·작게·전체화면 3모드를 참고)
- 실시간으로 생성하는 3D·영상 아바타는 Non-goal(§11). 미리 만든 영상 재생은 해당하지 않는다.

#### 8.2.1 착용 (보류)

대화로 "선글라스 써줘"라고 하면 아바타가 그 모습으로 바뀌는 기능은 **추후 진행한다**(2026-12-18 사용자 결정). 지금은 기본 모습 한 벌만 둔다. 지금까지 조사한 내용과 남은 결정은 §14-18.

### 8.3 파일 뷰어

- 커넥터 allowlist 루트만 탐색. 기본 읽기 전용.
- 미리보기: QuickLook으로 md·코드·이미지·PDF 우선.
- 큰 파일은 청크 스트리밍 + 크기 제한.
- 에이전트가 만든 결과물은 메시지에 파일 참조로 첨부되어 탭 한 번에 열린다.

### 8.4 알림과 승인

- 포그라운드: SSE 스트림 이벤트로 인앱 표시.
- 백그라운드: 암호화 푸시 → NSE 복호화 → 알림. 승인 요청 알림에는 [승인] / [거절] 액션 버튼.
- 승인 액션은 백그라운드에서 tailnet으로 `approval.response` 전송. 실패 시 큐에 저장 후 재시도하고, 결과를 다시 알림으로 알려줌.
- Apple Watch로 자동 미러링되며, 워치에서도 승인 가능.
- **인증 코드 알림 (선택, 권한 매니페스트로 켬):** 메일·문자로 온 인증 코드는 에이전트에게 가리지만(`docs/SENSORS.md` §9.1), 본인 iPhone·Mac에는 메일·메시지 앱을 열지 않고 볼 수 있게 알린다.
  - 브리지가 코드를 감지하면 `{서비스, 코드, 만료}`를 **등록 기기의 열람용 공개키로 직접 암호화**해 커넥터에 넘긴다. 커넥터·푸시 게이트웨이는 암호문만 전달한다(커넥터는 에이전트와 같은 계정이라 평문을 받지 않는다).
  - 알림 본문에는 코드가 없다: "네이버 인증 코드 도착 · 2:58 남음". 잠금 화면·워치·알림 미리보기에 코드가 찍히지 않는다.
  - 알림을 누르면 앱이 **iPhone은 Face ID, Mac은 Touch ID**(Touch ID가 없는 Mac은 로그인 암호)로 열람용 비밀키를 풀어 코드를 보여준다. 열람용 키는 Secure Enclave의 P-256 키(생체 인증 접근 제어)라 푸시 복호화용 키(NSE가 백그라운드에서 쓰는 X25519)와 분리한다. NSE는 화면을 띄울 수 없어 생체 인증을 요구할 수 없기 때문이다.
  - [복사]는 만료 시각이 있는 로컬 전용 클립보드(`localOnly`, `expirationDate`)에 넣는다. 만료되면 앱에서도 지운다.
  - 브로커가 `challenge_ref`로 자동 입력하는 흐름(ADR-015)과 독립이다. 자동 입력이 안 되는 경우(캡차, 다른 기기 로그인, 사용자가 직접 로그인)에 쓴다.

### 8.5 루틴과 단축어 (원칙 3의 구현)

- 루틴은 **커넥터에 저장**된다: `{ id, name, description, params: [{name, type, options}], prompt_template, requires_approval }`.
- 앱은 루틴 목록을 App Intents의 `AppEntity`로 노출하고, 루틴이 바뀌면 Siri용 단축어 매개변수를 갱신한다.
- MVP 인텐트 4개:

| 인텐트 | 매개변수 | 동작 |
|---|---|---|
| `RunRoutineIntent` | 루틴(AppEntity), 매개변수 | `routine.run` 전송 |
| `AskAgentIntent` | 에이전트, 텍스트 | 질문 후 결과 텍스트를 반환 (다른 단축어 동작과 연결 가능) |
| `ConfirmAndRunIntent` | 루틴, 확인 메시지 | 앱 알림을 [실행]/[패스] 버튼과 함께 표시. 탭하면 실행 |
| `GetAgentStatusIntent` | 에이전트 | 현재 상태 반환 (위젯·컴플리케이션에서도 재사용) |

- 센서용 인텐트(`ReportEventIntent`, `ReportMessageIntent`)와 트리거 카탈로그, 메시지 수신 처리는 `docs/SENSORS.md`에 정의한다.
- 위치·시간 트리거는 사용자가 단축어 자동화(도착/출발, 시간 범위, 요일 조건)로 만든다. 앱은 **iCloud 단축어 템플릿 링크**를 제공해 원탭으로 추가하게 한다.
- 템플릿 안내문에 자동화 "즉시 실행" 설정을 켜도록 명시한다.
- Siri 호출:
  - App Shortcut 문구는 앱 이름을 포함해야 한다. 예: "Antee로 안산 매머드 실행"
  - 사용자가 단축어 이름을 "안산 매머드"로 만들면 앱 이름 없이 호출할 수 있다.
- 예시 시나리오: "회사 앞 역 출구 도착(평일 07–10시)" → `ConfirmAndRunIntent("출근 커피")` → 알림 [주문/패스] → [주문] → 맥미니 에이전트가 루틴 실행.
- **결제가 따르는 루틴**(커피 주문 등)은 브랜드의 공개 주문 API가 없으면 에이전트가 최종 결제까지 자동화하지 않는다. 기본안은 해당 앱의 메뉴 화면을 열고(딥링크 또는 앱 실행) 결제는 사용자가 누르게 하는 것이다.

### 8.6 Apple Watch

- 알림 미러링 + 승인 액션.
- 컴플리케이션: 에이전트 상태 아이콘(아바타 축소판).
- 음성 받아쓰기로 `message.send`.

### 8.8 생성형 UI (에이전트가 그리는 대화 UI)

전체 정의는 **`docs/GENERATIVE-UI.md`**. 요약:

- **에이전트는 선언만, 앱은 네이티브로 그린다.** 와이어 형식은 A2UI v1.0(ADR-013). 에이전트는 커넥터가 MCP로 제공하는 `antee_ui.show`/`update`/`close` 도구를 호출하고, 커넥터가 검증 후 `ch: "a2ui"`로 보낸다.
- **Apple 카탈로그:** A2UI 기본 컴포넌트를 SwiftUI로 매핑하고, Apple 확장 컴포넌트(`Map`=MapKit, `Chart`=Swift Charts, `FilePreview`=QuickLook, `EventCard`=EventKitUI 시스템 시트, `ShareButton`=ShareLink, `OpenLink`, `RunShortcut`=Antee 폴더 단축어, `Timer`)를 더한다. 워치는 축약 카탈로그. 카탈로그 원천은 `proto/catalogs/`.
- **모드:** `show`(보여주기만) / `ask`(응답 대기 → 상태 레코드 `blocked(kind=question)` → 아바타·푸시·워치가 자동으로 따라옴).
- **표면:** iPhone·iPad·Mac 대화, Mac 메뉴바, 워치, Siri 스니펫. 위젯·Live Activity·컴플리케이션에는 나오지 않는다(상태 레코드만).
- **보안:** 승인 화면은 생성하지 않는다. 비밀번호 입력 컴포넌트 없음. 미디어는 커넥터 파일 참조만(기기가 임의 URL에 접속하지 않음). 모든 surface에 `fallbackText` 필수, 모르는 컴포넌트가 있으면 전체를 평문으로.
- 커넥터가 surface의 진실의 원천이며, 재연결 시 다시 보내 복원한다.

### 8.7 오프라인 동작

- 앱: 보낼 이벤트를 큐에 영속 저장 → 재연결 시 순서대로 `POST /v1/frames` → 2xx를 받은 항목만 큐에서 삭제. 내려받기는 `Last-Event-ID`로 끊긴 지점부터 재개.
- 커넥터에 닿지 못하면 아바타를 `offline`으로 표시하고, 마지막 동기화 시각을 보여준다.

### 8.9 화면 테마 (화이트·블랙)

- **설정:** 설정 화면에서 **시스템 설정 따름(기본) / 화이트 / 블랙** 중 하나를 고른다. 기기별 표시 선호라 커넥터가 아니라 앱(`@AppStorage`, App Group)에 저장한다. 비즈니스 데이터가 아니므로 "진실의 원천은 커넥터" 규칙의 대상이 아니다.
- **적용:** 루트 화면에 `.preferredColorScheme(nil / .light / .dark)`를 한 번만 건다. 화면마다 색을 분기하지 않는다. macOS 앱도 같은 설정을 따른다. watchOS는 시스템이 항상 어두운 화면이라 설정하지 않는다. 위젯·Live Activity·알림·컴플리케이션은 시스템 화면이므로 앱 설정이 아니라 시스템 모드를 따른다.
- **Apple 표준을 지킨다 (Human Interface Guidelines의 Dark Mode).**
  - 색은 **시맨틱 색**만 쓴다: 글자 `label`·`secondaryLabel`, 바탕 `systemBackground`·`secondarySystemBackground`, 채움 `systemFill`·`tertiarySystemFill`, 구분선 `separator`. 자체 색이 필요하면 에셋 카탈로그 Color Set에 라이트·다크 두 값(필요하면 고대비 값까지)을 넣는다. 코드에 hex 색을 직접 쓰지 않는다.
  - 상태 색은 `systemBlue`(working)·`systemOrange`(blocked)·`systemGreen`(done)·`systemRed`(error, 위험 규칙)·`systemGray`(idle)를 쓴다. 다크에서 시스템이 밝은 변형으로 바꿔 준다.
  - 유리 질감(Liquid Glass)·시트·바는 시스템 재료(`glassEffect`, `Material`)를 써서 모드 전환을 시스템에 맡긴다. 유리 위에 직접 흰색·검은색을 깔지 않는다.
  - 다크 바탕은 순수 검정이 아니라 시스템 바탕색(겹칠수록 밝아지는 단계)을 따른다. 그림자 대신 단계 차이로 층을 구분한다.
  - 글자 대비는 두 모드 모두 4.5:1 이상. "대비 증가"(`colorSchemeContrast == .increased`)와 "투명도 줄이기"(`accessibilityReduceTransparency`, 유리 대신 불투명 바탕)를 지원한다.
- **요소별 규칙.**
  - **명령어·오류 원문 블록**(승인 시트의 "명령 보기", 실패 카드): 검은 상자가 아니라 `tertiarySystemFill` 바탕에 `secondaryLabel` 고정폭 글씨로 주변과 색으로만 구분한다. 두 모드에서 그대로 자연스럽다.
  - **아바타:** 영상에 배경이 들어 있으므로 원 안의 배경은 테마와 관계없이 같다(밝은 단색). 테두리만 시맨틱 색으로 바꿔 블랙 테마에서 화면 바탕과 구분한다.
  - **생성형 UI(A2UI):** 에이전트는 색을 지정하지 않는다(`docs/GENERATIVE-UI.md` §5). 렌더러가 같은 시맨틱 색으로 그리므로 테마를 자동으로 따른다.
  - **승인 시트:** 위험 규칙의 빨강, 거부 버튼의 빨강은 `systemRed`. 테마와 관계없이 고정 네이티브 화면이다.
- **검증:** 화면마다 SwiftUI Preview와 스냅숏 테스트를 라이트·다크·고대비 세 경우로 만든다. P1부터 적용한다.

### 8.10 에이전트 성격 정하기 (SOUL.md 온보딩)

- 아이폰·맥북 클라이언트가 처음 페어링하면(기능 전에 페어링한 설치는 다음 연결 때 한 번) 대화 전에 채팅 모양으로 에이전트의 ① 이름 ② 성격·말투 ③ 사용자 정보 ④ 규칙·금지를 묻는다. 기존 SOUL.md에 이미 있는 항목은 묻지 않는다. Hermes가 답을 SOUL.md 글로 정리하고, 사용자가 미리 보고 고친 뒤 저장한다. "나중에 하기"로 건너뛰면 기본 성격으로 대화한다. 질문과 답은 기본 채팅에 남는다(초안 전문은 남기지 않음, 2026-12-24 사용자 결정으로 따로 만들던 대화를 없앰). 질문·초안 언어는 앱 설정의 "대화 언어"(기본 한국어)를 따른다. 이후 설정에서 고칠 수 있다. 서버 맥은 대상이 아니다.
- 질문은 커넥터가 정해 내려 주고 앱은 그리기만 한다. 저장 확인은 고정 네이티브 화면이다. 저장은 커넥터가 백업 후 원자적으로 쓰고 `hermes sessions refresh-prompts`로 반영한다.
- 상세: ADR-032, `PROTOCOL.md` §6C.

## 9. 저장소 구조

```
.
├── CLAUDE.md
├── docs/
│   ├── DESIGN.md
│   ├── PROTOCOL.md
│   ├── PERMISSIONS.md
│   ├── GENERATIVE-UI.md
│   └── SENSORS.md
├── proto/
│   ├── schema/            # Antee JSON Schema (단일 원천, bridge/ 포함)
│   ├── vendor/ag-ui/      # AG-UI 1.0 JSON Schema (고정 버전)
│   ├── vendor/a2ui/       # A2UI v1.0 JSON Schema (고정 버전)
│   ├── catalogs/          # Antee A2UI 카탈로그 (apple-v1, apple-watch-v1)
│   └── gen.sh             # Go/Swift 코드 생성 스크립트 (생성기: connector/cmd/protogen)
├── connector/             # Go
│   ├── cmd/connector/
│   ├── internal/
│   │   ├── server/        # HTTP(SSE·POST). tsnet 노드는 cmd/connector
│   │   ├── auth/          # WhoIs 기반 인가
│   │   ├── adapters/
│   │   │   ├── hermes/
│   │   │   │   └── testdata/
│   │   │   └── openai/
│   │   ├── files/
│   │   ├── routines/
│   │   ├── approvals/
│   │   ├── genui/         # antee_ui MCP 도구, A2UI 검증기, surface 저장
│   │   ├── status/        # 상태 레코드 저장소·정규화 (OSC 7501 의미 체계)
│   │   ├── osc7501/       # OSC 7501 파서 (+ 퍼징 테스트) — 보류(ADR-022)
│   │   ├── ptywrap/       # `antee run --` PTY 래퍼 — 보류(ADR-022)
│   │   ├── push/
│   │   └── store/         # SQLite
│   └── protocol/          # 생성 코드
├── broker/                # Go, 별도 모듈 (숨김 계정, ADR-015). connector/ import 금지 (P3.7에 생성)
├── go.work                # connector·broker 모듈 묶음 (broker/ 생성 시 추가)
├── apps/apple/
│   ├── project.yml        # XcodeGen 설정. Antee.xcodeproj는 여기서 생성하고 커밋하지 않음 (ADR-024)
│   ├── scripts/build-tailscalekit.sh  # libtailscale 고정 커밋 → Vendor/TailscaleKit.xcframework (iOS + macOS arm64, 커밋하지 않음, ADR-025·028)
│   ├── scripts/build-connector.sh     # connector/ → Vendor/connector (macOS 앱 번들에 넣음, 커밋하지 않음, ADR-028)
│   ├── Shared/            # SwiftUI 화면 (iOS·macOS 공용: tailnet 로그인·페어링·사이드바·대화·설정, ADR-028)
│   ├── iOS/ macOS/ watchOS/   # macOS/: 온보딩·서버 화면·설정 + LaunchAgents/com.antee.connector.plist
│   ├── macOS/Bridge/      # 브리지 (로그인 항목/헬퍼)
│   ├── NotificationService/
│   └── Packages/
│       ├── AgentKit/      # 프로토콜·연결·오프라인 큐 (공용)
│       └── BridgeKit/     # 메시지 DB·EventKit·사진·단축어 접근 (macOS 전용)
└── push-gateway/          # Cloudflare Worker (TS)
```

## 10. 로드맵과 완료 기준

기준: 주 15~20시간, AI 보조 개발, Swift·Go 학습 포함. 합계 약 16~23주 (P3.5 브리지 포함).

| 단계 | 내용 | 예상 | 완료 기준 (Definition of Done) |
|---|---|---|---|
| P0 | connector 뼈대: tsnet 노드, SSE + POST, `hello/welcome`, Hermes 어댑터, `message.send→delta` | 2–3주 | tailnet의 다른 기기에서 `curl`(`-N /v1/stream` + `POST /v1/frames`)로 Hermes와 스트리밍 대화가 됨. 끊었다가 `Last-Event-ID`로 붙으면 빠진 이벤트가 옴. 허용 목록 밖 사용자는 거절됨 |
| P1 | iOS/iPadOS 앱 + **macOS 앱 서버·연결(ADR-028, P3에서 앞당김)**: 커넥터 등록, 에이전트 목록, 스트리밍 대화(AG-UI), 도구 작업 로그, 상태 레코드 기반 상태 표시 | 3–4주 | 폰에서 맥미니 Hermes와 대화하고 도구 진행 상황이 실시간으로 보임. macOS 앱: ADR-028 성공 기준(터미널 없이 서버 켜기 → 페어링 → "연결됨") |
| P1.2 | 대화 저장·기기 간 동기화·대화 목록 (ADR-030·031, PROTOCOL.md §6B): `store` 패키지(`modernc.org/sqlite`, 계약 + 계약 테스트), 사용자 메시지 에코, 승인·되묻기 기록, 에이전트가 요약한 제목, `thread.*` 확장 메시지, 앱 대화 목록(모든 기기의 사이드바, §8.1)과 threadId별 기록 | 2–3주 | 아이폰에서 보낸 메시지·응답·도구 줄이 맥 앱에 같은 순서로 보이고, 커넥터 재시작·앱 재설치 뒤에도 기록이 남음. 대화 A에서 알려 준 내용을 대화 B는 모름. 제목·보관이 다른 기기에 바로 반영. 새 대화에 에이전트 제목이 붙고, 제목 만들기가 실패해도 첫 메시지 앞부분이 보임. 재전송이 메시지를 중복시키지 않음(테스트). 커넥터를 멈추고 `connector.db`를 다른 설정 폴더로 복사해 켜면 같은 기록이 보임 |
| P1.5 | 설치기: Homebrew tap, `antee setup`(Hermes 공급자 탐지·호환 게이트·동의 후 API 서버 켜기·키 복사), LaunchAgent, tsnet 로그인 QR, 앱 페어링 QR, 단일 계정 모드, `browser_vault` 경고, `antee uninstall` (ADR-017) | 1–2주 | API 서버가 꺼진 기존 Hermes 사용자 맥(본인 계정)에서 `brew install` + `antee setup`만으로 아이폰 앱 대화가 됨. `.env` 백업이 생기고, 키가 `ps`·launchd plist·로그·터미널 출력 어디에도 없음. Hermes는 `127.0.0.1` 유지. 호환 안 되는 Hermes는 이유와 함께 중단. 단일 계정 모드에서 브리지·브로커·computer use가 `needs_setup`으로 보임. `antee uninstall` 뒤 `.env` 해시가 설치 전과 같고, LaunchAgent가 없고, tailnet에서 노드가 사라짐 |
| P2 | push-gateway, 기기 등록, 암호화 푸시, NSE, 승인 액션, 루틴 + App Intents 4종 | 2–3주 | 앱 종료 상태에서 승인 알림 수신 → 버튼으로 승인 → 에이전트가 진행. 단축어로 루틴 실행 성공 |
| P2.5 | 생성형 UI: A2UI 검증·저장(커넥터), `antee_ui` MCP 도구, SwiftUI 렌더러(기본 카탈로그 + Map·Chart·FilePreview·OpenLink), `ask` 모드 ↔ `blocked(question)` | 2–3주 | Hermes가 `antee_ui.show(mode=ask)`로 선택지를 띄우고, iPhone에서 고른 값이 도구 결과로 에이전트에 돌아감. 카탈로그 밖 surface는 커넥터가 거절. 재연결 후 열린 surface 복원 |
| P2.2 | 도구 호출 가드: `antee-guard` 플러그인(허용·승인·차단, 감싸기, 가림, 기록), Hermes 고정 설정, root 점검기 `com.antee.guardd`, `antee update-agent` (ADR-027) | 1–2주 | ADR-027 성공 기준 4개를 맥미니 실측 스크립트로 통과. 단일 계정 모드에서는 플러그인만 설치되고 앱에 "가드레일만"이 보임 |
| P3 | macOS 앱 나머지: 메뉴바 상주 (서버·연결은 P1, 대화·기기 간 동기화는 P1.2로 앞당김, ADR-028·030·031) | 1주 | Mac에서 창을 닫아도 메뉴바에서 에이전트 상태와 승인 대기가 보이고, 거기서 대화 창을 열 수 있음 |
| P3.5 | 브리지: 두 계정 구조, 공유 작업 폴더, 메시지 실시간 감시, 승인 후 복사, 접근 로그 (사진·단축어 실행은 이후) | 2–3주 | 단일 계정 모드에서 `antee setup --split`으로 전환하면 재페어링 없이 같은 기기로 이어지고, 본인 계정의 API 서버 설정이 원복됨. 새 iMessage/SMS가 수 초 안에 커넥터에 `sensor.event`로 도착. 승인 후 파일 복사 동작. 접근 기록 화면에 표시 |
| P3.7 | 자격 증명 브로커 ① 보안 입력 카드(1회용·저장) + origin 대조 + `login`·`fill_otp` ② 1Password 선택 공급자 (§14-13·15 실측 후) | 2–3주 | ①: 아이폰 카드로 입력한 값으로 에이전트가 로그인하고, 도구 결과·로그·스크린샷 어디에도 값이 없음. 다른 origin 페이지에서는 입력 거부. 문자 OTP가 `challenge_ref`로만 전달됨 ②: `op://` 참조 항목이 Face ID 승인 후에만 조회됨 |
| P4 | 파일 뷰어 | 1–2주 | allowlist 폴더 탐색, md·PDF·이미지 미리보기. path traversal 테스트 통과 |
| P5 | 아바타: 상태별 루프 영상 재생(§8.2, ADR-018) | 2–3주 | 루트 상태 5종이 실제 이벤트로 전환되고 §8.2 표의 문구·배지가 맞게 겹침. "동작 줄이기"에서 정지 이미지로 바뀜. 워치·위젯이 같은 상태의 정지 이미지를 보임 |
| P6 | watchOS | 1–2주 | 워치에서 승인, 상태 컴플리케이션, 음성 지시 |
| P7 | 출시 준비: 온보딩(Tailscale 안내), 개인정보처리방침, TestFlight → App Store | 2주 | 심사 통과 |

- 일정 없는 확장안: 도구별 완료 `TOOL_CALL_RESULT`(ADR-029, PROTOCOL.md §3.3 "확장안 — 추후 검토"). 병렬 도구 캡처 후 P1.2 전후에 다시 판단한다.

## 11. 하지 않을 것 (Non-goals)

- Android·Windows 클라이언트 (Apple 플랫폼 효용 검증 후 재검토)
- 크로스플랫폼 UI 프레임워크(React Native, Flutter, Skip 등) 사용
- 메시지 중계 서버 운영
- 앱 내 지오펜스·상시 위치 수집
- 에이전트를 회사(우리) 클라우드에서 대신 구동
- 폰 안에서 다른 앱을 자율 조작 (iOS 샌드박스상 불가)
- 사람 확인 없는 결제·주문
- 실시간으로 생성하는 3D·영상 아바타, 립싱크 (MVP 이후 검토)
- 에이전트가 HTML·웹뷰·실행 코드로 UI를 그리는 방식 (생성형 UI는 선언형 카탈로그 컴포넌트만)
- 일반인 대상 원클릭 설정 (Tailscale 사용 전제)

## 12. 결정 기록 (ADR)

### ADR-001 Apple 네이티브(Swift/SwiftUI)로 시작
- 결정: iOS·iPadOS·macOS·watchOS를 SwiftUI 단일 프로젝트로 만든다.
- 근거: 로드맵의 핵심 기능(watchOS 앱, Notification Service Extension, App Intents, 위젯/Live Activity, 메뉴바)이 Swift에서만 제대로 지원된다. Apple 플랫폼끼리는 SwiftUI로 대부분 코드가 공유된다. 성능은 결정 이유가 아니다.
- 대안: React Native/Expo(개발자의 TS 숙련도는 활용 가능하지만 watchOS·확장 기능은 결국 Swift 필요), Swift+Skip(Android 동시 지원 가능하지만 SwiftUI 일부 미지원, 아바타 구현 부담).
- 대가: Swift 학습 비용, Android는 나중에 별도 구현.

### ADR-002 tsnet 직결, 메시지 중계 서버 없음
- 결정: 커넥터가 tsnet으로 tailnet에 참가하고, 앱은 tailnet을 통해 직접 연결한다.
- 근거: 타깃이 Tailscale 사용자다. 서버 운영 비용이 없고, 데이터가 제3자를 거치지 않는다. Rex(Superlogical)가 같은 방식(tsnet 내장, 전송 계층 신원 인증, 별도 relay 없음)을 쓴다.
- 대가: Tailscale을 쓰지 않는 사용자는 사용할 수 없다. 앱이 꺼져 있을 때는 수신할 수 없어서 ADR-003이 필요하다.

### ADR-003 푸시 게이트웨이만 운영, payload E2E 암호화
- 결정: APNs 키를 가진 상태 없는(stateless) Worker를 하나 둔다. 알림 내용은 기기 공개키로 암호화한다.
- 근거: iOS는 백그라운드 앱의 소켓을 유지하지 않으므로 APNs가 유일한 깨우기 수단이다. APNs 키는 개발자 소유라 사용자 머신에 배포할 수 없다.

### ADR-004 커넥터 본체는 Go
- 결정: 커넥터 본체(네트워크·어댑터·정책·저장)를 Go로 작성한다.
- 근거: tsnet이 Go 라이브러리다. 단일 바이너리로 배포가 쉽다. Rex도 서버를 Go로 작성했다.
- 대가: 개발자에게는 새 언어다. TS로 작성하면 tsnet을 쓸 수 없다.
- 범위: macOS 프레임워크를 다루는 부분은 ADR-008에 따라 Swift 브리지로 분리한다.

### ADR-008 브리지는 Swift, macOS 앱에 포함
- 결정: 사용자 데이터 접근(메시지 DB, EventKit, 사진, 단축어 실행, 파일 복사)을 맡는 브리지를 Swift로 직접 구현하고, Antee macOS 앱의 로그인 항목/헬퍼로 배포한다.
- 근거:
  - EventKit·PhotoKit·FSEvents 같은 macOS 프레임워크는 Swift에서 바로 쓸 수 있다. Go는 cgo/Objective-C 브리징이 필요하다.
  - 메시지 본문이 들어 있는 `attributedBody`(NSAttributedString 직렬화)를 Foundation으로 직접 디코딩할 수 있다. Go는 바이너리 포맷 파서를 따로 짜야 한다.
  - macOS 권한(전체 디스크 접근 등)은 서명된 앱 번들에 부여하는 것이 사용자에게 자연스럽고 안정적이다.
  - 어차피 Apple 앱을 Swift로 만들므로 학습 비용이 겹치고, 공용 패키지를 재사용할 수 있다.
  - Rex의 macOS 앱도 서버를 내장한다. 데스크톱 앱이 로컬 구성 요소를 품는 패턴과 같다.
- 대안: Go 커넥터에 전부 포함(언어는 하나지만 macOS 연동 비용이 큼), 기성 서버(BlueBubbles 등) 그대로 사용(범위가 메시지에 한정되고 정책·로그 통합이 어려움).
- 대가: 커넥터(Go)와 브리지(Swift) 사이의 로컬 프로토콜을 하나 더 관리해야 한다 → `proto/`에 브리지 요청 스키마도 포함한다.

### ADR-005 트리거는 iOS 단축어에 위임
- 결정: 위치·시간·Siri 트리거를 앱에서 구현하지 않는다. App Intents로 부품만 제공한다.
- 근거: 원칙 3. 구현량이 1–2주 줄어들고, 위치 권한이 필요 없어 심사가 가벼워진다. Siri 호출 문구도 단축어 이름으로 자유롭게 정할 수 있다. 위치 트리거 정확도는 같은 OS 지오펜스를 쓰므로 차이가 없다.
- 대가: 사용자가 직접 설정해야 한다 → 템플릿 링크로 완화한다.

### ADR-006 프로토콜 스키마 단일 원천 = JSON Schema
- 결정: `proto/`의 JSON Schema에서 Go·Swift 타입을 생성한다.
- 근거: 언어가 둘이라 타입 공유가 불가능하다. 수작업 동기화는 버그의 원천이다.
- 생성기 (2026-12-18): 표준 라이브러리만 쓰는 자체 Go 생성기 `connector/cmd/protogen`, 실행은 `proto/gen.sh`. 이유: 외부 의존성 0, 커넥터의 기존 Go 이름 유지(이름표를 생성기 설정에 둠), `oneOf` 유니언을 모르는 값에 강한 Swift 연관값 enum(`.unknown`)으로 직접 제어. 모르는 스키마 키워드는 무시하지 않고 실패한다.

### ADR-007 앱 이름: Antee
- 결정: 앱 이름은 **Antee**(발음 "앤티")로 한다. 코드·번들 ID 등 식별자는 소문자 `antee`.
- 근거:
  - Antenna(안테나)에서 따왔다. "앱은 엣지 단말, 즉 감각기관"이라는 철학(§2)을 담는다.
  - 라틴어 ante("먼저, 앞에")와 연결되어, 묻기 전에 먼저 움직이는 에이전트라는 의미도 갖는다.
  - 영어 auntie(이모)와 발음이 같아 귀엽고 친근한 캐릭터성을 준다. 아바타 콘셉트와 맞는다.
  - 철자 Ante는 나라마다 "안테/앤티/안떼"로 읽혀서, 영어권 발음에 맞춰 Antee로 바꿨다.
  - 2음절이라 Siri 호출 문구("Antee로 ○○ 실행")에 넣기 쉽다.
- 검토 후 제외한 이름: Huse (Meta Muse와 한 글자 차이라 상표·짝퉁 인식 리스크), Homi, Pulse, Sense, Fuse 등.
- 확인 필요: App Store 동명 앱, 도메인, GitHub 조직명, 상표 검색, Siri가 "Auntie"나 "Andy"로 오인식하는지 실측.

### ADR-009 에이전트↔UI 이벤트는 AG-UI 1.0 표준을 채택
- 결정: 대화·도구·추론·하위 에이전트·사람 개입 이벤트는 자체 정의 대신 AG-UI(Agent-User Interaction Protocol) 1.0 이벤트를 그대로 쓴다. 커넥터 어댑터는 각 에이전트의 원본을 AG-UI로 변환한다.
- 근거:
  - AG-UI 1.0은 안정화(frozen)된 스펙과 JSON Schema를 제공하므로 ADR-006(JSON Schema 단일 원천)과 그대로 맞물린다.
  - MCP(도구), A2A(에이전트 간)와 짝을 이루는 "에이전트 ↔ 사용자 화면" 표준이고, Claude Agent SDK 등 여러 프레임워크가 이미 지원한다. 어댑터를 새로 만들 때 변환할 대상이 명확하다.
  - interrupt(승인·수정·거절 후 재개) 개념이 표준에 있어 승인 UI를 표준 흐름에 얹을 수 있다.
- 대가: Swift·Go SDK는 커뮤니티 수준이다 → JSON Schema에서 직접 타입 생성. 전송은 스펙의 HTTP+SSE 바인딩을 따르되, 앱→커넥터 POST 봉투는 Antee 정의(ADR-016).
- 상세: `docs/PROTOCOL.md` §3.

### ADR-010 에이전트 상태는 OSC 7501 의미 체계로 통일
- 결정: 아바타·알림·위젯·워치가 보는 "에이전트 상태"는 OSC 7501(Program Status Protocol, rev 0.4)의 상태·kind·progress·계층 id·수명 규칙을 따르는 상태 레코드로 통일한다. 자체 `agent.status` 열거형은 폐기한다. 터미널 에이전트의 OSC 7501 보고는 PTY 래퍼(또는 Rex 연동)로 직접 수집한다(수집 구현은 보류, ADR-022).
- 근거:
  - 사용자에게 보여줄 상태 구분(대기 / 작업 중 / 사용자 대기(권한·질문·인증) / 완료(미확인) / 실패)이 이미 정의돼 있고, "결과를 사용자가 아직 안 봤다"(`done`) 같은 UX 핵심이 표준에 들어 있다.
  - "프로토콜은 상태만, 표현은 받는 쪽이"라는 원칙이 Antee 철학(앱 = 표현 단말)과 같다.
  - Claude Code·Codex 같은 터미널 에이전트도 같은 모델로 수용할 수 있다. Rex 생태계와 상호운용된다.
- 대가: 터미널 프로토콜의 규칙(셸 프롬프트 시 제거 등)을 비터미널 입력(AG-UI)에 적용하려면 정규화 규칙이 필요하다 → `docs/PROTOCOL.md` §4.5. 스펙이 아직 0.x라 변경될 수 있다 → 버전 고정·변경 기록.
- 상세: `docs/PROTOCOL.md` §4~§5.

### ADR-011 권한 설정은 JSON 매니페스트 + 범용 렌더러
- 결정: 데이터 소스·커넥터·네트워크·에이전트의 권한 항목을 커넥터가 JSON 매니페스트(`antee.permissions/v1`)로 선언하고, 앱은 범용 SwiftUI 렌더러로 그린다. 권한 값은 허용/요청하기/차단, 되돌릴 수 없는 동작은 하한선(`floor: ask`), 항목은 영향 범위(나만/공유/외부) 기준으로 나눈다. 판정·강제는 커넥터와 브리지에서만 한다.
- 근거:
  - 앱 = 표현 단말 원칙. 새 소스·어댑터가 생겨도 앱 업데이트 없이 iPhone·Mac·Watch 설정 화면에 나타난다(앱 심사 주기와 분리).
  - Meta Muse의 커넥터 권한 화면(읽기 / 쓰기 및 삭제 / 백그라운드, 항목별 허용·요청하기)과 직접 네트워크 프로토콜 화면이 검증된 정보 구조를 보여준다.
  - 같은 매니페스트로 에이전트 스킬 문서(할 수 있음/승인 필요/할 수 없음)도 생성할 수 있다.
- 대가: 렌더러가 모르는 타입이 생길 수 있다 → 지원 타입을 `hello`에서 교환하고, 모르는 항목은 건너뛰며 업데이트 안내.
- 상세: `docs/PERMISSIONS.md`.

### ADR-012 메일은 macOS Mail 앱 경유
- 결정: 네이버 메일 등 메일 계정은 macOS Mail 앱에 추가하고, 브리지는 Mail 앱 하나만 다룬다(로컬 색인 읽기 전용 조회 + 실시간 감시 + AppleScript 발송). 계정별 IMAP/SMTP 직접 연결은 기본 경로로 쓰지 않는다.
- 근거: 자격증명이 macOS 키체인에 남고 에이전트에게 넘어가지 않는다. 계정이 늘어도 브리지 코드는 그대로다. 메시지와 같은 감시 구조를 재사용한다. 네이버처럼 공개 API가 없는 서비스도 다룰 수 있다. 에이전트 계정에 IMAP/SMTP 네트워크 권한을 열 필요가 없다.
- 대가: Mail 앱과 본인 계정 로그인이 필요하고, 저장 형식이 비공개라 macOS 업데이트 리스크가 있다. Gmail 라벨 같은 서비스 고유 기능은 브리지에 Gmail API 소스를 따로 추가해야 한다(커넥터 쪽이 아님, ADR-020).
- 상세: `docs/SENSORS.md` §6A.

### ADR-013 생성형 UI는 A2UI v1.0 + Apple 네이티브 카탈로그
- 결정: 에이전트가 대화 중에 내려주는 UI는 A2UI v1.0 메시지를 `ch: "a2ui"`에 수정 없이 싣고, 앱은 SwiftUI 렌더러로 그린다. 컴포넌트는 A2UI 기본 카탈로그 + Antee Apple 확장 카탈로그(MapKit, Swift Charts, QuickLook, EventKitUI, ShareLink 등)로 한정한다. 에이전트는 커넥터가 MCP로 제공하는 `antee_ui` 도구로 UI를 선언한다.
- 근거:
  - JSON이라 ADR-006(JSON Schema 단일 원천)에 맞고, AG-UI를 표준 전송 바인딩으로 두어 ADR-009와 짝을 이룬다.
  - 카탈로그·렌더러 능력 광고(`supportedCatalogIds`) 구조가 iPhone/Mac/Watch 차이와 Apple 전용 컴포넌트를 표준 안에서 표현하게 해준다.
  - 실행 코드를 싣지 않고, 함수도 카탈로그 선언 이름만 허용한다. 네이티브 렌더링이라 접근성·다크 모드·Dynamic Type이 기본으로 따라온다.
  - ADR-011(권한 매니페스트 + 범용 렌더러)과 같은 "서버가 선언, 앱이 범용 렌더러로 그림" 패턴이다.
- 대안: OpenUI(Thesys, OpenUI Lang) — 토큰 효율이 좋고 공식 SwiftUI 렌더러가 있지만 자체 문법이라 JSON Schema 원천과 어긋나고, 서드파티 UI 라이브러리 지양 원칙과 충돌. 에이전트→커넥터 구간 입력 형식으로만 추후 검토. HTML/웹뷰 — 네이티브 경험·보안 모두 불리, Non-goal.
- 대가: SwiftUI 렌더러를 직접 만든다. A2UI를 말하지 않는 에이전트를 위해 MCP 도구 계층이 필요하다. AG-UI 안에서 A2UI를 싣는 공식 방식이 확인되지 않아 별도 채널로 시작한다.
- 상세: `docs/GENERATIVE-UI.md`.

### ADR-014 에이전트 계정이 화면 세션을 갖는다 (computer use)
- 결정: 에이전트 계정(`antee`)을 맥미니의 콘솔(화면) 세션으로 로그인해 두고, 브라우저·Final Cut 등 GUI 앱 조작은 이 세션에서 한다. 본인 계정은 빠른 사용자 전환으로 로그인만 해 둔 백그라운드 세션으로 두고, 브리지만 돌린다. Antee 서비스 계정(회원 로그인)은 여전히 두지 않는다. computer use는 맥미니 안에서 끝나는 일이고 앱 인증은 tailnet 신원으로 충분하다.
- 근거:
  - GUI 앱을 보고 조작하려면 그 계정에 WindowServer 화면 세션이 있어야 한다. `sudo -iu`로 들어간 셸에는 화면이 없다. 헤드리스 브라우저(Playwright·CDP)는 화면 없이 되지만 Final Cut 같은 네이티브 앱은 안 된다.
  - 화면 기록·손쉬운 사용 권한(TCC)은 계정마다 따로 받고, 처음에는 그 계정의 GUI에서 직접 허용해야 한다.
  - 브리지는 화면이 필요 없으므로 뒤로 보내도 된다. 에이전트 브라우저에는 본인 Chrome 프로필·쿠키·결제수단이 넘어가지 않고, 공유는 고른 사이트만 한다(ADR-015). 격리가 오히려 강해진다.
  - Muse의 "클라우드 VM 화면"에 해당하는 것을 사용자 소유 맥미니에서 갖는다(§2.1 원칙 1).
- 대안: 에이전트를 본인 계정에서 실행(같은 계정 모드) — 화면 문제는 없지만 본인 데이터·로그인 세션이 에이전트에 노출된다. 화면 공유로 에이전트 계정 가상 세션 만들기 — 연결이 끊기면 세션이 백그라운드로 가서 상시 운용이 불확실하다. 별도 VM — 맥미니 자원·라이선스 부담.
- 대가: 재부팅 후 두 계정 모두 로그인해야 한다(FileVault 사용 시 자동 로그인 불가). 모니터 없는 맥미니는 더미 HDMI 또는 가상 디스플레이가 필요할 수 있다. 앱 라이선스(App Store 구매 앱)·TCC 재확인 프롬프트·백그라운드 세션의 브리지 동작은 실측 전이다(§14).

### ADR-015 자격 증명 브로커: 보안 입력 카드가 기본, 1Password는 선택 공급자
- 결정:
  - **브라우저:** 에이전트는 `antee` 계정에서 Google Chrome을 **에이전트 전용 데이터 폴더**(`~/Library/Application Support/antee/chrome`, `--user-data-dir`)로만 띄운다. 동기화(구글 계정 로그인)는 켜지 않는다. 이 프로필의 쿠키도 자격 증명과 같은 등급으로 다룬다(백업·공유 폴더에 두지 않음).
  - **브로커:** 자격 증명 값을 다루는 프로그램은 **브로커** 하나뿐이다. 브로커는 에이전트(`antee`)와 **다른 macOS 계정**에서 돈다(위치는 §14-15). 같은 계정이면 에이전트가 터미널 도구로 저장 파일·토큰을 직접 읽을 수 있기 때문이다.
  - **구현 방향 (§14-15에서 확정):** 브로커는 **Go**로 만들고 **공급자 인터페이스**로 저장소를 분리한다. 1차 공급자는 "보안 입력 카드 + 브로커 저장", 2차는 1Password(공식 Go SDK). 사용자가 공급자를 고른다. 브로커는 **숨김 macOS 계정**(로그인 화면에 안 보임)에서 **LaunchDaemon**으로 돌아 재부팅 후 로그인할 계정이 늘지 않는다. 저장값은 그 계정 홈의 0600 파일에 **등록 기기의 Secure Enclave로만 풀리는 형태**로 둔다(아래 "저장값 보호"). 브로커 계정의 로그인 키체인은 쓰지 않는다(대안 참고). 브로커도 Unix 소켓에서 대기하는 작은 서버이며, 커넥터만 연결한다.
  - **저장값 보호 (2026-12-19 개정, 제로 트러스트):** 맥미니(브로커·커넥터·root 포함)를 저장값에 대해 신뢰하지 않는다. 저장값을 풀 수 있는 것은 **사용자가 등록한 기기(아이폰·아이패드·맥북)의 Secure Enclave 키와 복구 키**뿐이다.
    - 요구사항 (2026-12-19 사용자 답):
      - 목적: 맥미니 root 탈취·백업 유출 때도 저장값을 보호한다.
      - 대상: 등록한 아이폰·아이패드·맥북. 맥미니는 제외한다.
      - 제약: 제로 트러스트. 기기 추가는 기존 기기 서명으로만 한다. 모든 기기를 잃어도 복구할 수 있어야 한다.
      - 성공 기준: 맥미니 root로 저장 파일·백업을 복사해도, 등록 기기 승인 없이는 복호화되지 않음을 실측한다. 기기를 교체해도 값을 다시 입력하지 않는다.
      - 범위 밖: 승인한 순간의 브로커 메모리 노출과 승인 카드 위조(장악된 브로커가 다른 origin을 보여 주는 것)는 막지 않는다. 1Password 공급자에는 적용하지 않는다(1Password 자체 보관).
    - **봉투 암호화:** 항목마다 임의 데이터 키(DEK)로 값을 암호화한다. DEK는 **수신자 목록**(등록 기기마다 하나 + 복구 키 하나)의 공개키로 각각 HPKE(RFC 9180)로 감싸 저장한다. 저장한 뒤 브로커는 DEK 원본을 버린다.
    - **사용:** `login(site)` → 브로커가 감싼 DEK·요청 origin·일회용 공개키를 아이폰으로 보낸다. 커넥터는 내용을 보지 못하고 전달만 한다. Face ID 승인 → Secure Enclave가 DEK를 풀어 브로커의 일회용 공개키로 다시 감싸 돌려준다 → 브로커가 복호화·입력하고 DEK·값을 0으로 덮는다. **승인이 곧 열쇠**다.
    - **기기 목록:** 추가만 되는 목록이고, 기기를 추가·삭제할 때마다 **기존 등록 기기가 서명**한다. 브로커는 서명을 검증만 하고 스스로 기기를 추가할 수 없다. 그렇지 않으면 root가 자기 키를 기기로 등록해 래핑을 받아 갈 수 있다.
    - **첫 기기 등록:** 앱 페어링 QR(ADR-017)을 찍을 때 앱이 Secure Enclave 키를 만들어 첫 수신자로 올린다. 이 순간이 신뢰의 출발점이라, 이때 맥미니가 이미 장악돼 있으면 막지 못한다.
    - **기기 추가·교체:** 새 기기의 페어링 QR + 기존 기기 승인 → 기존 기기가 각 DEK를 풀어 새 기기 공개키로 감싼다.
    - **기기 삭제:** 그 기기의 래핑을 지운 뒤, 살아 있는 기기 승인으로 **DEK를 교체**(값 재암호화)한다. 예전 백업에 남은 래핑을 무력화하기 위해서다.
    - **맥미니는 수신자가 될 수 없다.** 맥미니의 Secure Enclave는 그 맥의 root가 쓸 수 있기 때문이다.
    - **복구 키:** 첫 기기 등록 때 기기에서 만들어 한 번만 보여 준다. 사용자가 인쇄해 오프라인에 보관한다. 수신자 목록에서는 기기 하나와 같게 취급한다. **복구 키는 기기에서만 입력**한다. 새 기기가 감싼 DEK를 받아 복구 키로 풀고 자기 키로 다시 감싼다. 맥미니에 입력하면 그 순간 root에게 노출된다.
    - **확장 지점 (구현하지 않음):** 나중에 특정 사이트를 승인 없이 자동 로그인하고 싶을 때를 위해 두 방식이 들어갈 자리만 남긴다. ① 사용자가 고른 항목만 브로커 키를 수신자로 추가(그 항목만 이 개정 전 수준으로 내려감. 되돌릴 때는 래핑 삭제 + DEK 교체) ② 한 번 승인한 DEK를 브로커 **메모리에만** N시간 보관(디스크·백업은 계속 기기 보호). 둘 다 하드 룰 "매 사용 아이폰 승인"을 바꾸는 일이라, 필요해질 때 요구사항을 받아 따로 정한다. 로그인마다 OTP를 요구하는 사이트는 어느 쪽으로도 자동화되지 않는다(시드 미저장).
  - **API는 두 개뿐:** `login(site)`와 `fill_otp(challenge_ref)`. 에이전트에게는 `{ok}`·`{otp_pending: ref}` 같은 결과만 돌아간다. **값을 돌려주는 API는 만들지 않는다.**
  - **origin 대조:** 브로커는 입력 직전에 현재 페이지의 origin(`https://nid.naver.com`)을 항목의 허용 origin과 대조한다. 다르면 입력하지 않는다. 프롬프트 인젝션으로 가짜 로그인 페이지에 유도돼도 값이 들어가지 않는다.
  - **보안 입력 카드 (기본, 1차 구현):** 저장된 항목이 없으면 아이폰에 **고정 네이티브** 카드(아이디·비밀번호·"저장" 체크)를 띄운다. 카드 자체가 승인이다. 값은 브로커 공개키로 암호화해 보내고, 브로커가 입력한 뒤 0으로 덮는다. "저장"을 고르면 값을 등록 기기 수신자들로 감싸 저장하고(아래 "저장값 보호") `account_ref`를 만든다. 생성형 UI가 아니다(승인 UI 규칙, `docs/GENERATIVE-UI.md`).
  - **1Password (선택 공급자, 2차):** `account_ref`가 1Password 참조(`op://Antee Agent/naver`)일 수 있다. 브로커가 서비스 계정 토큰으로 조회한다. 서비스 계정은 묻지 않고 값을 내주므로, **아이폰 승인(Face ID)을 확인한 뒤에만 조회**한다. 항목에 저장된 URL은 origin 대조에 쓴다. 항목이 없으면 보안 입력 카드로 넘어간다.
  - **인증 코드(OTP):** 문자로 온 코드는 브리지가 가림 정책(`docs/SENSORS.md` §9.1)으로 에이전트에게서 가리고, 코드만 브로커로 넘긴다. 브로커는 `challenge_ref`를 만든다(5분 만료, 1회 사용, 요청한 origin에 묶음). OTP 시드는 어디에도 저장하지 않는다. 캡차·앱 푸시 인증은 사람이 처리한다.
  - **CDP는 브로커만 소유:** 에이전트는 화면 기반으로만 조작하고 CDP 주소를 받지 않는다. 브로커가 에이전트에게 화면을 넘길 때 비밀번호·코드 칸이 가려졌는지 확인한다.
  - **채우기 + 제출은 한 동작:** 브로커는 origin 대조 → 채우기 → 제출을 끊지 않고 실행하고 결과(성공·실패)만 돌려준다. 채운 뒤 제출 전 틈에 폼 전송 주소가 바뀌는 것을 막는다. 로그인 페이지의 DOM·스크립트 결과는 에이전트에게 반환하지 않는다.
  - **입력은 마지막 수단:** 전용 프로필의 로그인 쿠키가 살아 있으면 재사용하고, 만료됐을 때만 `login`으로 입력한다.
  - **개발자 도구 금지:** 에이전트는 화면을 직접 보고 조작하므로(ADR-014) Cmd+Opt+I로 DevTools를 열어 입력된 값을 읽을 수 있다. 에이전트 Chrome에 `DeveloperToolsAvailability=2` 정책을 **루트 소유 관리 설정**(`/Library/Managed Preferences/antee/com.google.Chrome.plist`)으로 걸어 에이전트가 풀지 못하게 한다(§14-13).
  - **기록:** 승인·조회·입력마다 접근 로그를 남긴다. 로그에는 `account_ref`·origin·결과만 쓰고 값은 쓰지 않는다.
- 흐름:
  ```
  에이전트: login(site="nid.naver.com")
  브로커: account_ref 찾기 (브로커 저장소 → 1Password 순)
    → 있음: 아이폰 "네이버 계정으로 로그인할까요?" [거절] [Face ID로 승인]
            → 기기 Secure Enclave가 DEK를 풀어 브로커 일회용 키로 감싸 반환 → 브로커 복호화
    → 없음: 아이폰 보안 입력 카드 (아이디·비밀번호·□ 저장)
  브로커: origin 대조 → 입력 → 값 0으로 덮기 → 에이전트에게 {ok: true}
  (OTP 문자 도착) 브리지 → 브로커: challenge_ref 생성 → 에이전트에게 {otp_pending: "ch_01"}
  에이전트: fill_otp("ch_01") → 브로커: origin 대조 → 입력 → ref 삭제 → {ok: true}
  ```
- 근거:
  - 1Password를 쓰지 않는 사용자도 있고, 항목이 없을 때는 어차피 카드가 필요하다. 카드를 먼저 만들면 무료로 전체 흐름이 동작하고, 1Password는 `account_ref` 해석 하나만 더하면 된다.
  - Chrome 136부터 기본 데이터 폴더에서는 `--remote-debugging-port`가 무시된다. 자동화에는 분리된 `--user-data-dir`가 필요하다.
  - 1Password 서비스 계정은 개인·패밀리 요금제에서도 쓸 수 있고(시간당 읽기 1,000회, 계정 전체 하루 1,000회), 기본 개인 보관함에는 접근할 수 없다.
  - Meta Muse도 같은 구조를 쓴다고 답했다: 별도 Secure Vault, 에이전트는 값을 받지 않음, 인증 코드는 불투명 참조 ID, 입력 시점 승인(2026-12-16 사용자 문의, 자기 설명이라 검증된 사실은 아님).
- 대안:
  - **에이전트를 GUI 없는 계정으로 분리 (브로커·Chrome만 화면 계정에):** 에이전트가 Chrome·쿠키·pipe에 계정 경계로 닿지 못해 실행기·디스크립터 전달이 필요 없어진다. 하지만 에이전트가 화면을 도구 호출(스크린샷·클릭)로만 다루게 되어, Skydive(OpenAI, 2026-12-14)처럼 화면을 실시간 영상으로 보며 조작하는 방식과 Hermes·Claude Code 등 에이전트 고유 computer use를 그대로 쓸 수 없다. "에이전트는 교체 가능, 능력은 에이전트가 가져온다"는 원칙과 맞지 않아 기각(2026-12-16). ADR-014 유지.
  - **확장 + Native Messaging (대체 입력 경로로 유지):** 확장이 값을 채우고 값은 Native Messaging으로 브로커와 확장 사이에서만 오간다. CDP·디버깅 플래그가 없어 구글의 자동화 브라우저 로그인 차단을 피할 가능성이 있다. 단, 채워진 `input.value`는 페이지 JS가 읽을 수 있고(격리 월드는 확장 변수만 보호), 확장 서명·배포 경로를 관리해야 한다. CDP pipe 입력이 막히면 1순위 대체안(§14-13).
  - **1Password for Agents:** 본인 기기 승인 후 1Password 확장이 직접 입력한다. 파트너 에이전트만 연동되고 대기자 명단 단계다. 연동이 열리면 공급자로 재검토한다.
  - **Bitwarden Secrets Manager:** 키-값 저장소라 사이트 계정 관리가 번거롭다.
  - **본인 Chrome 프로필 공유:** 모든 로그인·기록이 넘어가므로 기각.
  - **Mac 암호 앱(iCloud 키체인):** CLI·API로 읽을 수 없어 브로커가 승인·로그를 강제할 수 없다. 기각(2026-12-16).
  - **XPC 서비스:** 계정 간 통신이 번거롭다. 브리지와 같은 Unix 소켓으로 충분하다.
  - **같은 계정(`antee`) + 데이터 보호 키체인(서명된 Swift 헬퍼):** 코드 서명 접근 그룹 항목은 같은 계정의 다른 프로세스가 읽지 못해 계정 분리 없이 Chrome 입력 문제가 사라진다. 하지만 `keychain-access-groups`는 프로비저닝 프로필이 필요한 제한 entitlement라 CLI 도구에는 넣을 수 없고 앱 형태 번들이 필요하며, 데이터 보호 키체인은 사용자(GUI) 세션에서만 쓸 수 있어 LaunchDaemon이 될 수 없다(TN3137). Swift·Apple 서명 의존이 커지므로 보류. Go로 하려면 앱 번들로 감싸야 한다.
  - **브리지(본인 계정)에 포함:** 계정이 늘지 않지만, 전체 디스크 접근 권한을 가진 브리지에 비밀번호까지 몰려 한 프로세스가 뚫리면 전부 노출된다. 본인 키체인과 섞이고(iCloud 동기화 키체인이면 모든 기기로 퍼짐), 잠자기 설정에 따라 로그인 키체인이 잠기면 멈춘다. 보류.
  - **0600 파일에 평문(또는 브로커 계정 안의 키로 암호화)으로 저장 (개정 전 방향):** 에이전트는 다른 UID라 막지만, 맥미니 root와 **백업**(Time Machine 등)에는 값이 그대로 노출된다. FileVault는 디스크만 보호하고 백업은 보호하지 않는다. 브로커 코드가 아직 없어 지금 바꾸는 비용이 가장 작으므로 개정(2026-12-19).
  - **브로커 계정 로그인 키체인:** 숨김 계정은 GUI로 로그인하지 않아 키체인이 잠겨 있다. 열려면 계정 비밀번호를 어딘가에 저장해 `security unlock-keychain`을 실행해야 하므로 비밀이 결국 그 파일에 있다. 관리자가 계정 비밀번호를 재설정하면 로그인 키체인은 옛 비밀번호로 남는 것으로 알려져 있다. 기각(2026-12-19).
  - **키체인 `.userPresence`(조회마다 생체인증):** 모니터 없는 맥미니 앞에는 사람이 없다. 사람 확인은 아이폰 승인으로 대신한다.
- 대가:
  - 브로커가 다른 계정에서 `antee` 화면 세션의 Chrome에 입력하는 방법(CDP pipe·로컬 포트·세션 간 키 입력)이 실측 전이다(§14-13, §14-15).
  - Google은 자동화 기능이 있는 브라우저의 로그인을 막는다는 보고가 많다. 구글 로그인은 실측 전까지 보장하지 않는다.
  - Go 문자열은 GC 메모리에 복사본이 남을 수 있다. 값은 `[]byte`로만 다루고 쓴 뒤 0으로 덮는다.
  - **CDP 연결 방식:** `--remote-debugging-port`는 localhost의 모든 로컬 사용자·프로세스가 붙을 수 있어 에이전트도 접속한다. 그래서 `--remote-debugging-pipe`를 쓴다. pipe는 Chrome을 띄운 부모 프로세스가 가진 파일 디스크립터라 다른 프로세스가 붙지 못한다. 그런데 Chrome은 `antee` 화면 세션에서 떠야 하고 브로커는 다른 계정이라, `antee` 쪽의 작은 실행기가 Chrome을 pipe로 띄운 뒤 그 디스크립터를 Unix 소켓(SCM_RIGHTS)으로 브로커에 넘기는 구조가 후보다. 실행기를 에이전트가 바꿔치기하지 못하게 하는 방법과 함께 실측 전이다(§14-15).
  - **저장값 보호의 대가 (2026-12-19):**
    - 암호 코드가 늘어난다(HPKE 래핑, 서명된 기기 목록, DEK 교체, 복구). 버그는 "전부 잠김" 또는 "안전해 보이지만 뚫림"이 되고 테스트로 잡기 어렵다. 직접 만드는 암호를 줄이려고 표준(HPKE)만 쓴다. 키 투명성 로그·여러 기기 동의(threshold)는 넣지 않는다.
    - 복구 키가 새로운 약한 고리다. 종이와 저장 파일이 함께 있으면 전부 풀린다.
    - 기기 교체·분실 처리(승인, DEK 교체)가 사용자 일이 된다. 등록 기기를 모두 잃고 복구 키도 없으면 값을 다시 입력해야 한다.
    - 수신자는 Secure Enclave가 있는 기기만 된다(Mac은 Apple Silicon 또는 T2). 워치는 승인 화면은 보여 줘도 수신자가 아니다.
    - 1Password 서비스 계정 토큰은 이 보호 밖이다(0600 파일). root가 탈취하면 그 보관함을 읽을 수 있다.
    - Secure Enclave 키(P-256)와 HPKE를 Swift CryptoKit·Go 표준 라이브러리에서 함께 쓸 수 있는지 실측 전이다(§14-15 ④).
  - 비밀번호 자동 변경(`/.well-known/change-password`)은 리다이렉트일 뿐이라 후순위(§14-14).
- **Hermes `browser_vault`에서 차용/배제** (출처: NousResearch/hermes-agent·hermes-official-plugins `main`, 2026-12-17 확인. 맥미니에 설치된 Hermes 버전과 다를 수 있다):
  - 사실:
    - 저장: `~/.hermes/vault`에 Fernet으로 암호화하고 **키 파일을 같은 폴더에** 둔다(키체인 저장은 선택). `op`·`bw` CLI가 있으면 자동으로 붙고, 사용자의 실제 Chrome 프로필 비밀번호도 읽을 수 있다.
    - 동작: `list`·`fill`·`save_login`·`enter_code`·`unlock`. `fill` 결과는 `{filled_fields, identifier_filled, origin, success}`뿐이고 값을 돌려주지 않는다.
    - 입력: 비밀번호는 키 입력이 아니라 CDP로 필드 값을 직접 쓴다. origin은 **정확히 일치**해야 하며, 채우기 전에 한 번, 쓰기 직전 페이지 안에서 동기적으로 한 번 더 확인한다. 채운 뒤 0.5초 후 값이 남았는지 다시 읽어 본다. 탭 전환·재연결이 있으면 거부한다.
    - 가림: 채운 값을 정확한 바이트로 등록해(프로필당 64개) 모든 `browser_*` 도구 결과에서 `«redacted-vault-secret»`로 바꾼다. 스크린샷 가림은 찾지 못했다.
    - 승인: 결제 카드 채우기만 승인을 묻고, 사람이 없으면(headless) 거부한다. 로그인·TOTP는 승인 없이 자동이다.
    - 경계: `file_safety.py`가 스스로 "NOT a security boundary"라고 적는다. 터미널 도구가 같은 OS 사용자로 돌아 `cat vault.key`로 키를 읽을 수 있기 때문이다.
  - 차용:
    1. **정확한 값 가림:** 브로커가 입력한 값을 정확한 바이트로 등록해 커넥터 로그·이벤트·도구 결과 전부에서 가린다. 등록 목록은 메모리에만 두고 개수 상한을 둔다(디스크에 쓰지 않는다).
    2. **origin 이중 대조 + 입력 후 확인:** 채우기 전 대조에 더해 쓰기 직전 페이지 안에서 동기적으로 다시 대조하고, 채운 뒤 값이 유지되는지 읽어 본다. 탭·세션이 바뀌면 거부한다.
    3. **비밀번호는 필드 값 직접 쓰기:** 키 입력으로 치지 않는다(키 이벤트를 가로채는 페이지 스크립트·입력 기록에 덜 노출된다).
    4. **사람이 없으면 기본 거부:** 승인할 사람이 없는 실행은 거부한다. Antee에서는 아이폰 승인이 그 사람 역할을 한다.
  - 배제: TOTP 시드 저장(Hermes는 시드로 코드를 자동 생성하지만, Antee는 시드를 어디에도 저장하지 않는다. 비밀번호와 시드가 한곳에 모이면 2단계 인증의 "다른 기기" 보호가 사라진다), 키를 에이전트 계정에 두는 것(같은 계정이면 경계가 아니다), 승인 없는 로그인 자동 입력, 실제 브라우저 프로필을 자격 증명 공급원으로 쓰는 것, 저장 시점 승인(grant)만으로 이후 쓰기를 허용하는 것.
  - 운영: Antee 환경에서 `browser_vault`는 **끈 채로 둔다.** `antee setup`이 켜진 것을 발견하면 경고한다(ADR-017).

### ADR-016 앱↔커넥터 전송은 SSE + POST (WebSocket 아님)
- 결정: 커넥터→앱은 `GET /v1/stream` SSE(`id:` = 단조 증가 `seq`, `Last-Event-ID`로 재개), 앱→커넥터는 봉투 하나당 `POST /v1/frames`(2xx = 영속 저장, `id`로 멱등), 파일 바이트는 `GET /v1/files/…`(Range). 상세: `docs/PROTOCOL.md` §2.
- 근거:
  - **유실 금지 규칙과 맞는다.** 오프라인 큐는 "보냈다"가 아니라 "커넥터가 받았다"를 알아야 지울 수 있다. POST는 2xx가 곧 확인이라 별도 ack 프레임·재전송 타이머가 필요 없다. WebSocket이면 같은 ack 체계를 직접 만들어야 한다.
  - **재개가 표준에 있다.** SSE `Last-Event-ID`가 끊긴 지점부터 다시 받기를 정의한다. WebSocket이면 seq·재개 핸드셰이크를 Antee가 정의해야 한다. 어느 쪽이든 커넥터의 링 버퍼는 필요하다.
  - **같은 모양을 이미 다룬다.** Hermes Runs API(`/v1/runs/{id}/events` SSE + POST 응답)와 AG-UI HTTP+SSE 바인딩이 같은 구조다. 커넥터의 `ReadSSE`·캡처 testdata·목 서버를 앱 쪽 테스트에도 그대로 쓴다.
  - **의존성이 준다.** Go는 `net/http` + `http.Flusher`만으로 된다(WebSocket 라이브러리 불필요). Swift는 `URLSession.bytes(for:)`의 `.lines`로 SSE를 읽는다.
  - **디버깅:** `curl -N`과 `curl -d`로 끝난다. 앱 없이 P0 완료 조건을 확인할 수 있다.
  - **watchOS:** Apple TN3135는 watchOS에서 `URLSessionWebSocketTask` 같은 저수준 네트워킹을 오디오 스트리밍·통화 앱으로 제한한다. 일반 `URLSession` HTTP는 제한이 없다(P6에서 실측).
- 대안:
  - **WebSocket(기존 설계):** 지연이 가장 낮고 한 연결로 양방향. 하지만 ack·재개를 직접 정의해야 하고 Go 외부 의존성이 생긴다. 지금 Antee의 앱→커넥터 메시지는 드물고(사용자 입력·승인·센서 이벤트) 각각 확인이 필요해서 POST가 더 맞다.
  - **HTTP/2 하나로 묶기(gRPC 등):** Protobuf 생성·도구가 늘어난다. JSON Schema 단일 원천(ADR-006)과 맞지 않는다.
  - Meta Muse의 방식은 확인하지 않았다(참고용, 결정 근거 아님).
- 대가:
  - 앱→커넥터마다 HTTP 요청 비용. keep-alive로 한 연결을 재사용하므로 사용자 입력 빈도에서는 무시할 수준이다.
  - **다시 볼 조건:** 앱→커넥터로 연속 스트림이 필요해질 때(음성 원본 실시간 전송 등). 그때는 그 기능만 별도 WebSocket 엔드포인트로 추가하고 나머지는 유지한다.
  - SSE는 텍스트라 바이너리(파일·스크린샷)는 봉투에 싣지 않고 `GET /v1/files/…`로 따로 받는다.

### ADR-017 기존 Hermes 사용자는 설치만으로 연결한다 (단일 계정 모드 + 분리 전환)
- 요구: 이미 Hermes를 쓰던 사용자가 계정을 새로 만들거나 Hermes를 다시 설치하지 않고, 설치 명령 하나와 `antee setup`만으로 아이폰에서 대화·승인까지 된다.
- 결정:
  - **배포는 Homebrew tap.** `brew install <tap>/antee` 한 줄로 커넥터 바이너리(`antee`)를 설치하고, 이어서 `antee setup`을 실행한다. 이것은 개발용 런북이 아니라 제품 설치기다. `antee setup`은 다시 실행해도 안전하다(이미 된 단계는 확인만 한다).
  - **에이전트 탐지는 공급자 계약으로.** 커넥터에 `AgentProvider` 계약(`Detect`·`Configure`·`Health`)을 두고 Hermes를 첫 공급자로 구현한다. Claude Code 등은 같은 계약으로 나중에 붙인다. 계약 테스트는 공급자 공통으로 하나만 둔다.
  - **Hermes 탐지 순서:** ① `hermes` 실행 파일(`PATH`, `~/.local/bin/hermes`) ② 설정 폴더(`HERMES_HOME`, 없으면 `~/.hermes`)의 `.env`에서 `API_SERVER_ENABLED`·`API_SERVER_KEY`·`API_SERVER_HOST`·`API_SERVER_PORT` ③ `GET /health`(`platform: hermes-agent`, `version`) ④ 키로 `GET /v1/capabilities`.
  - **호환 게이트:** 버전 하한(캡처 기준 `1.0.4`)과 `capabilities.features`의 필수 항목(`run_submission`, `run_events_sse`, `run_approval_response`, `approval_events`, `run_stop`)이 모두 있어야 진행한다. 모자라면 설치를 멈추고 이유와 `hermes` 업데이트 방법을 보여 준다. 버전 숫자보다 기능 플래그를 우선한다(버전이 높아도 플래그가 빠지면 중단).
  - **Hermes 설정은 동의 후에만, 백업 먼저.** API 서버가 꺼져 있으면 무엇을 바꾸는지 보여 주고 사용자가 동의해야만 ① `.env`·`config.yaml`을 `~/.antee/backup/<시각>/`에 복사(0600) ② `API_SERVER_ENABLED=true` ③ `API_SERVER_KEY`가 없을 때만 새로 만든다(있으면 그대로 쓴다. 다른 클라이언트가 쓰고 있을 수 있다) ④ 게이트웨이 재시작. `approvals.mode`가 `manual`이 아니면 같은 방식으로 바꾸기를 제안한다(`smart`는 `rm -rf`를 자동 승인했다, `SETUP-MACMINI.md` §4). 거절하면 대화는 되지만 앱의 승인은 Hermes가 묻는 것만 온다고 알린다.
  - **게이트웨이 재시작은 아는 방법만.** `hermes gateway`를 실행하는 launchd 작업을 찾으면 `launchctl kickstart -k`로 재시작한다. 못 찾으면 사용자에게 직접 재시작하라고 안내하고 `/health`가 돌아올 때까지 기다린다. Hermes 자체 서비스 관리 방식은 실측 전이라 추측해서 호출하지 않는다(§14-16).
  - **키 취급:** 키는 커넥터 설정 폴더의 키 파일(`~/.antee/secrets/hermes.key`, 0600)로만 복사한다. 명령줄 인자·launchd plist·로그·터미널 출력에 넣지 않는다(설치기도 키를 화면에 찍지 않는다). Hermes는 `127.0.0.1`에만 둔다. `API_SERVER_HOST`가 루프백이 아니면 설치를 멈추고 되돌리기를 안내한다.
  - **실행 위치:** 커넥터는 **Hermes가 도는 계정**의 LaunchAgent(`~/Library/LaunchAgents/com.antee.connector.plist`)로 등록한다. sudo가 필요 없다. 같은 계정이어야 `127.0.0.1:8642`와 `~/.hermes`를 그대로 쓸 수 있다.
  - **단일 계정 모드:** 기존 사용자는 대개 본인 계정에서 Hermes를 돌린다. 이 경우 커넥터는 `mode: single`로 동작하고 **대화·상태·승인(P0–P2 범위)과 공유 작업 폴더 파일 보기**만 켠다. 계정 분리에 기대는 기능 — 브리지의 사용자 데이터 소스, 승인 후 복사, 자격 증명 브로커(ADR-015), computer use(ADR-014), 에이전트 네트워크 필터(`PERMISSIONS.md` §5.2) — 는 끈다. 앱에는 권한 매니페스트의 소스 `status: needs_setup`과 설명 문구("두 계정 구조로 전환하면 켤 수 있습니다")로 보인다. 앱 화면을 따로 하드코딩하지 않는다.
  - **분리 전환:** `antee setup --split`이 두 계정 구조로 옮긴다. 에이전트 계정 생성·공유 작업 폴더 ACL(`SETUP-MACMINI.md` §1) → 그 계정에 Hermes 새로 설치·모델 재인증 → 커넥터 상태(`~/.antee`: tsnet 노드 상태·기기 목록·DB)를 sudo로 옮겨 **재페어링 없이** 이어짐 → 본인 계정의 API 서버 설정을 백업으로 되돌림. 본인 계정의 `~/.hermes`(세션·메모리·자격 증명)는 옮기지 않는다. 본인 데이터가 섞여 있을 수 있어서다. `config.yaml`의 일반 설정만 사용자가 고르면 가져온다.
  - **가드 설치 (ADR-027):** 두 모드 모두 `antee-guard` 플러그인을 설치하고 Hermes 고정 설정을 동의 후 적용한다. `--split`은 추가로 sudo로 Seatbelt 프로필·root 점검기를 `/Library/Application Support/Antee/`에 설치한다. 단일 계정 모드는 sudo를 요구하지 않는다.
  - **Hermes `browser_vault` 경고:** `antee setup`은 Hermes의 `browser_vault`(browser 툴셋)가 켜져 있으면 경고하고 끄기를 제안한다(바꾸지는 않는다, 동의 후에만). 단일 계정 모드에서는 보관함 키가 본인 계정에 있어 에이전트가 터미널로 읽을 수 있고, 분리 모드에서도 보관함이 에이전트 계정 안에 있어 브로커(ADR-015)의 계정 경계를 대신하지 못한다. 근거는 ADR-015 "Hermes `browser_vault`에서 차용/배제".
  - **tsnet 로그인:** 처음 실행하면 tsnet 인증 URL을 터미널에 링크와 QR로 띄운다(폰으로 찍어 로그인). 로그인한 tailnet 사용자를 `auth.allow_users`의 기본값으로 넣는다.
  - **앱 페어링:** `antee setup` 마지막 단계(또는 `antee pair`)가 QR을 띄운다. 내용은 커넥터의 tailnet 노드 이름(MagicDNS)과 1회용 페어링 토큰(10분 만료, 1회 사용)뿐이다. 앱은 tailnet 안에서 토큰을 커넥터에 보내고, 커넥터는 토큰 확인 **그리고** `WhoIs`가 허용 사용자일 때만 그 기기를 기기 목록에 넣는다. QR에 Hermes 키나 장기 비밀을 넣지 않는다.
  - **제거·되돌리기:** `antee uninstall`이 LaunchAgent 해제 → tsnet 노드 로그아웃(tailnet에서 노드 삭제) → 키 파일 삭제 → `.env`·`config.yaml` 복원 순으로 한다. 설치 이후 사용자가 그 파일을 고쳤으면(해시 비교) 덮어쓰지 않고 차이를 보여 주고 묻는다. `--purge`가 아니면 `~/.antee`의 DB·백업은 남긴다. 마지막으로 `brew uninstall`을 안내한다.
- 근거:
  - **Homebrew:** 타깃 사용자는 이미 Homebrew로 도구를 깐다(`SETUP-MACMINI.md`). `brew upgrade`로 업데이트가 따라오고, 커넥터는 사용자 계정의 LaunchAgent라 root 설치가 필요 없다. 서명된 `.pkg`는 Developer ID·공증이 있어야 하고 root로 시스템 전체에 깔리므로 "Hermes가 도는 계정에 설치"와 맞지 않는다. `.pkg`는 macOS 앱(브리지 포함)을 배포할 때 다시 본다.
  - **단일 계정 모드가 하드 룰을 깨지 않는 이유:** 본인 계정에서 도는 Hermes는 Antee가 없어도 이미 본인 홈 전체에 접근할 수 있다(터미널 도구). 단일 계정 모드의 커넥터는 이 범위를 **넓히지 않는다** — 대화·승인을 폰으로 옮길 뿐이고, 사용자 데이터 읽기·자격 증명·화면 조작 같은 새 접근은 열지 않는다. 계정 분리를 전제로 한 보장(브리지가 유일한 관문, 브로커는 다른 계정, 에이전트 브라우저 격리)은 같은 계정에서 성립하지 않으므로, 그 기능을 켜서 "보장되는 것처럼" 보이게 하는 대신 꺼 둔다.
  - 전환을 강제하지 않는 이유: 계정 생성·FileVault 재부팅 운영·모델 재인증은 "설치만으로 연결"과 충돌한다. 효용을 먼저 보고 필요할 때 옮기게 한다.
  - 공급자 계약: Hermes 전용 탐지 코드를 설치기에 흩어 두면 Claude Code를 붙일 때 설치기를 다시 짜야 한다.
- 대안:
  - **처음부터 두 계정 구조 강제:** 가장 안전하지만 기존 사용자에게 Hermes 재설치·재인증을 요구한다. 요구 사항과 충돌해 기각.
  - **커넥터를 다른 계정에 두고 본인 계정의 Hermes에 접속:** 키를 계정 경계 너머로 넘겨야 하고, 에이전트는 여전히 본인 계정에서 돈다. 격리 이득 없이 복잡도만 늘어 기각.
  - **같은 계정에서도 브리지를 관문으로 유지(v0.10까지의 §5.4 문구):** 전체 디스크 접근(TCC)은 바이너리 단위라 에이전트 프로세스가 `chat.db`를 직접 못 읽게 할 수는 있다. 하지만 커넥터의 권한 정책·접근 로그·브리지 소켓이 에이전트와 같은 계정 권한 아래 있어 에이전트가 고치거나 우회할 수 있다. 접근 로그를 보장할 수 없으므로 기각하고 그 문구를 이 ADR로 대체한다.
  - **Hermes를 tailnet에 직접 노출:** API가 터미널 도구까지 열려 있어 기각(`SETUP-MACMINI.md` §5).
  - **curl | sh 설치 스크립트:** 업데이트·제거 경로가 없다. 기각.
- 대가:
  - 단일 계정 모드에서는 Hermes가 본인 데이터에 닿을 수 있다는 기존 위험이 그대로 남는다. 설치기와 앱 설정 화면에 이 사실을 한 줄로 밝힌다.
  - Homebrew tap 저장소를 따로 운영해야 한다. 바이너리는 서명·공증 없이 배포되므로 bottle 해시만 믿는다(P7 전 재검토).
  - Hermes `.env` 형식·재시작 방법이 바뀌면 공급자 구현이 깨진다. 공급자 계약 테스트를 캡처한 `.env`·`/health`·`/v1/capabilities`로 돌린다.

### ADR-018 아바타는 미리 만든 상태별 루프 영상

- 이력: 최초 결정은 "Rive + 소품 슬롯 4개로 착용"이었다. 2026-12-17에 이 내용으로 개정했고, 착용은 2026-12-18에 보류했다(§8.2.1, §14-18).
- 요구사항 (사용자 확인):
  - 목적: Meta Muse처럼 질감 있는 캐릭터가 짧은 영상으로 상태를 보여준다.
  - 대상: 앱 사용자 본인. 영상은 iPhone·iPad·Mac, 정지 이미지는 워치·위젯.
  - 제약: 캐릭터는 `assets/avatar/template.png`의 A. Classic / Snow.
  - 성공 기준: P5 완료 기준(§10).
  - 범위 밖: 착용, 립싱크, 실시간 생성.
- 맥락: Muse 화면 녹화에서 확인한 클립은 정면 대기와 노트북 작업 두 개였다. 포즈마다 몸과 소품의 각도가 달랐고, "처리 중"·"응답 중"은 같은 영상에 글자만 바뀌었으며, 클립 사이는 바로 바뀌었다. 배경은 흰 원이라 투명 영상이 필요 없었다.
- 결정:
  - 상태 영상 5개(`idle`·`working`·`blocked`·`done`·`error`)를 앱 번들에 넣는다. 나머지 표현 상태는 이 중 하나에 문구·배지를 겹친다(§8.2 표).
  - 형식은 정사각형 HEVC(`hvc1`) mp4, 무음, 배경 포함, 메타데이터 제거. 각 영상의 첫 프레임 PNG를 함께 둔다.
  - 상태 판단은 계속 상태 레코드만 본다.
- 대안:
  - **Rive + 소품 슬롯(이전 결정):** 즉시·무료로 갈아입고 립싱크도 되지만, 포즈마다 각도가 달라지는 소품과 입체 질감을 내기 어렵다. 기각.
  - **GIF:** 색이 256개로 제한되고 파일이 크다. 기각.
  - **투명 영상(HEVC with alpha):** 배경을 테마에 맞출 수 있지만 Muse처럼 단색 원 배경이면 필요 없다. 기각.
- 대가: 립싱크와 동작 사이의 부드러운 전환이 없다. 표정·자세를 바꾸려면 영상을 다시 만들어야 한다.

### ADR-019 공식 Hermes Mobile 앱과의 관계·차별점

- 맥락: Nous Research가 공식 모바일 앱과 커넥터 플러그인(`hermes-mobile-app-connector` v2.0.3, Hermes 0.23.6 이상 필요)을 내놨다. 기존 Hermes 사용자는 "공식 앱이 있는데 왜 Antee를 쓰나"를 물을 것이다. 무엇을 잃고 무엇을 얻는지 정리하고 Antee가 공식 앱에 기대는지 정한다.
- 공식 앱 사실 (출처: NousResearch/hermes-agent·hermes-official-plugins `main`, 2026-12-17 확인. 맥미니 설치 버전과 다를 수 있다):
  - **도구 16종(`mobile_*`):** 캘린더(최대 31일·50건), 미리 알림, 건강 요약·기록, 연락처(최대 10건), 위치(앱이 앞에 있을 때만), 알람·타이머, 기기 정보, `request_result`. 도구는 최대 20초 기다리고 넘으면 `pending`을 돌려준다. 요청은 5분 뒤 만료되고, `notify_when_ready`로 결과가 오면 후속 실행을 예약한다.
  - **전달 구조:** 요청은 SQLite 큐에 쌓이고, 앱이 대시보드 웹앱(`:9120`)의 pending·results 엔드포인트로 요청을 최대 4건씩 35초 동안 빌려(lease) 간다. 앱을 깨우는 무음 APNs/FCM은 중계 서버를 거친다(Nous 운영으로 추정).
  - **설정:** `hermes update` → 게이트웨이 서비스 → `tailscale serve --bg 9120` 또는 Cloudflare Tunnel로 대시보드 공개 → Nous Portal OAuth + `hermes webapp register --public-url` → 페어링 → 에이전트별 권한 부여(기본 0개, 권한을 회수하면 대기 중 요청도 취소).
  - **보안:** 기기 토큰은 해시로 저장, 쓰기 요청은 멱등 키, 푸시 미리보기는 AES-256-GCM 종단 간 암호화. 기기 결과는 대화에 들어가 모델 제공자에게도 간다. 인자·결과는 24시간 뒤 지운다. **쓰기마다 사람 승인은 없다**(권한 범위만 본다). Android도 지원한다.
- 비교:

  | 항목 | 공식 Hermes Mobile | Antee 설계 |
  |---|---|---|
  | 네트워크 노출 | 대시보드 웹앱(`:9120`)을 tailnet 또는 Cloudflare Tunnel로 공개 | 커넥터만 tsnet 노드로 tailnet에 참가. Hermes·대시보드는 `127.0.0.1` 유지(ADR-002·017) |
  | 외부 의존 | Nous Portal 계정(OAuth) + 중계 푸시(추정 Nous 운영) | 제3자 계정 없음. 푸시 게이트웨이는 직접 운영하고 암호문만 전달(ADR-003) |
  | 되돌릴 수 없는 작업 | 권한 범위(grant)만, 쓰기마다 승인 없음 | 작업마다 고정 네이티브 승인(잠금 화면·워치에서, 요약 + 위험도 표시, `blocked(kind=permission)`) |
  | 사용자 데이터 | 폰 API만(캘린더·미리 알림·건강·연락처·위치) | 두 계정 분리 + 브리지가 유일한 관문, 모든 접근을 접근 로그에. 맥 우선: 메시지 실시간 감시, Mail.app 경유 메일, EventKit, 사진, 단축어 "Antee" 폴더 실행(`SENSORS.md`) |
  | 자격 증명 | 같은 계정 `browser_vault`(키 파일이 같은 폴더) | 다른 계정의 브로커, 값을 돌려주는 API 없음, 매 사용 아이폰 승인(ADR-015) |
  | 트리거 | 에이전트가 도구로 폰에 요청 | 단축어·App Intents: 도착/출발, NFC, 집중 모드, Siri(ADR-005) |
  | 상태 표시 | 앱 화면 | 상태 레코드 하나로 아바타·위젯·Live Activity·워치를 통일(ADR-010) |
  | 파일 | — | 허용 폴더 읽기 전용 뷰어 + 승인 후 복사(P4, `SENSORS.md` §3.3) |
  | 대화 UI | 고정 채팅 화면 | A2UI 선언형 카탈로그 생성형 UI(ADR-013) |
  | 설정 화면 | 앱 고정 | 커넥터 권한 매니페스트를 범용 렌더러로(ADR-011) |
  | 오프라인 | 요청 5분 만료 | 앱→커넥터 이벤트 유실 금지 큐 + `id` 멱등(ADR-016) |
  | 에이전트 | Hermes 전용 | 공급자 계약으로 Hermes·Claude Code 등 교체 가능(ADR-017) |
  | 기기 | iOS·Android | iOS·iPadOS·macOS·watchOS |

  - **공식 앱이 나은 점(공정하게):** 직접 빌드할 것이 없다. 업스트림이 Hermes 업데이트에 맞춰 유지한다. Android를 지원한다. HealthKit 건강 기록을 폰에서 바로 쓴다(Antee는 건강 데이터 경로가 아직 없다).
- 결정:
  - **Antee는 공식 앱·대시보드 웹앱에 의존하지 않는다.** 웹앱 공개, Nous Portal 계정, 외부 중계 푸시가 Antee의 하드 룰(직결, 자체 게이트웨이, 작업별 승인)과 맞지 않는다. 두 앱을 같이 쓰는 것을 막지는 않지만 `antee setup`은 웹앱을 켜거나 공개하지 않는다.
  - **차용할 패턴:**
    1. **임대(lease) 기반 기기 요청 큐:** 커넥터→기기 요청(센서 조회 등)은 기기가 개수·시간 제한을 두고 빌려 가고, 만료되면 다시 대기열로 돌아간다.
    2. **쓰기 멱등 키:** 기기·브리지에서 하는 쓰기(미리 알림 추가 등)에 멱등 키를 붙여 재시도해도 두 번 쓰이지 않게 한다(이벤트 `id` 멱등과 같은 원칙).
    3. **권한 회수 = 대기 요청 취소:** 권한 매니페스트에서 소스를 끄면 그 소스의 대기 중 요청을 즉시 취소한다.
    4. **비동기 결과 도구 + 완료 후속:** 오래 걸리는 기기 요청은 도구가 짧게 기다린 뒤 `pending`을 돌려주고, 결과가 오면 후속 실행을 이어 붙인다(`antee_ui` ask 모드·`blocked` 흐름과 함께 설계).
    5. **Live Activity 스냅숏은 최소 정보만:** 개수·시각·HMAC 처리한 id만 싣고 본문은 싣지 않는다.
- 대안:
  - **공식 앱을 Antee의 모바일 쪽으로 쓰고 Antee는 맥 쪽만:** 빌드가 줄지만 승인·트리거·아바타·워치 등 차별점이 대부분 사라지고 웹앱 공개·제3자 계정을 받아들여야 한다. 기각.
  - **호환 `mobile_*` 도구 제공:** 확장성을 남긴다. 커넥터가 에이전트에 내놓는 도구는 프로바이더 계약 뒤에 두어, 나중에 공식 커넥터와 같은 이름·의미의 `mobile_*` 도구를 MCP로 추가할 수 있게 한다. 승인 의미는 Antee 규칙(작업별 승인)을 따른다. 구현 시점은 미정(§14-22).
- 대가: Android 사용자는 당분간 공식 앱을 써야 한다. 건강 데이터는 범위 밖이다. 공식 앱 기능이 빨리 늘면 비교 표를 다시 봐야 한다(사실은 날짜를 붙여 갱신).

### ADR-020 구성 요소 이름은 기능 그대로: Connector · Bridge · Broker
- 맥락: 구성 요소가 커넥터·센서 브리지·브로커·앱·푸시 게이트웨이로 늘면서, 이름과 저장소 관리 방식을 정해야 했다(2026-12-18).
- 결정:
  - 이름은 코드명 없이 역할을 그대로 쓴다. **Connector**(에이전트 계정 데몬), **Bridge**(본인 계정의 사용자 데이터 관문, 옛 이름 "센서 브리지"), **Broker**(숨김 계정의 자격 증명 프로그램).
  - 연동 용어를 셋으로 고정한다. 에이전트 ↔ 커넥터는 **어댑터**, 사용자 데이터 ↔ 브리지는 **소스**, 비밀 저장소 ↔ 브로커는 **공급자**. Gmail API처럼 업계에서 "커넥터"라 부르는 사용자 데이터 연동은 브리지의 소스로 둔다. 커넥터에 붙이면 접근 로그·가림을 우회한다.
  - 저장소는 **모노레포를 유지**한다. 프로토콜 변경은 `proto/`와 Go·Swift 생성 코드를 한 PR로 바꿔야 하는데(작업 규칙), 레포가 나뉘면 이를 지킬 수 없다. 보안 경계는 레포가 아니라 실행 계정과 모듈 경계에서 생긴다. 구성 요소별로 경로 필터 CI, `connector/v0.1.0` 같은 구성 요소별 태그, 커밋 스코프(`feat(connector):`)로 나눠 관리한다. 브로커는 커넥터와 별도 Go 모듈(`broker/`, `go.work`로 묶음)로 두고 커넥터 코드를 import하지 않는다. 별도 레포는 Homebrew tap(`homebrew-antee`, Homebrew 규칙상 이름 고정)뿐이다.
- 대안:
  - **코드명(Solder·Valet·Gate 등):** 은유는 있지만 대응표를 외워야 한다. 기각.
  - **Sensor(브리지):** `sensor.event`는 아이폰 앱(App Intent·단축어)도 보내므로 이 노드에서만 오는 것처럼 읽힌다. 브리지는 발송·복사·단축어 실행도 한다. 기각.
  - **Vault(브로커):** Hermes `browser_vault`(ADR-015에서 일부를 배제한 대상)와 헷갈리고, 핵심은 보관이 아니라 값을 돌려주지 않는 대리 입력이다. 기각.
  - **Gatekeeper:** macOS 보안 기능 이름과 같다. 기각.
  - **구성 요소별 다중 레포:** 위 프로토콜 원자성 규칙과 충돌. 푸시 게이트웨이 별도 공개, 제3자 구현용 `proto/` 공개가 필요해지면 다시 검토.
- 대가: "커넥터"는 업계 용어와 겹친다. 용어집(§13)의 어댑터·소스 정의로 구분한다.

### ADR-021 앱 오프라인 큐: App Group의 프레임당 파일 하나, 워치는 아이폰 중계
- 맥락: 앱 → 커넥터 이벤트는 유실 금지다. 승인·지시는 앱 본체뿐 아니라 인터랙티브 위젯, App Intents(단축어), 알림 확장, 워치에서도 생긴다. 이들이 같은 큐를 봐야 한다(2026-12-18 사용자 결정).
- 결정:
  - **아이폰 안(앱·위젯·NSE·App Intents):** App Group 컨테이너의 `outbox/<시각>-<봉투 id>.json`에 **프레임당 파일 하나**를 쓴다. 임시 파일에 쓴 뒤 rename해 원자적으로 저장한다. 보내는 쪽은 이름순으로 POST하고 2xx(커넥터 영속 저장, PROTOCOL.md §2)를 받으면 그 파일을 지운다.
  - 프로세스마다 서로 다른 파일만 만들므로 잠금이 없다. 두 프로세스가 같은 파일을 동시에 보내도 커넥터가 봉투 `id`로 멱등 처리한다.
  - **워치:** App Group은 기기를 넘지 못하고 watchOS에서 tailnet 직결을 전제할 수 없으므로(Tailscale 미지원으로 알고 있음, 실측 필요) 워치는 `WCSession.transferUserInfo`(OS가 전달을 보장하는 큐)로 아이폰에 넘기고, 아이폰이 받아 `outbox/`에 넣는다. 워치에 별도 큐를 만들지 않는다.
- 대안:
  - **JSON 줄 파일 하나**(커넥터 inbox 방식): 여러 프로세스가 동시에 append하면 파일 잠금이 필요하다. 기각.
  - **SwiftData(`groupContainer`):** 다른 프로세스의 변경을 알아채기 어렵고 Swift 6 strict concurrency와 마찰(`ModelContext` 비 Sendable)이 있다. 화면용 캐시(대화 기록)가 생기면 그때 검토.
  - **SQLite(WAL):** 다중 프로세스에 안전하지만 C API가 장황하고, App Group 파일 잠금을 쥔 채 일시정지되면 iOS가 프로세스를 종료하는 문제(`0xdead10cc`)를 다뤄야 한다. 쿼리가 필요한 데이터가 생기면 검토.
- 대가: 파일 수가 많아지면 디렉터리 나열 비용이 든다. 큐는 오프라인 동안만 쌓이므로 수백 개 수준을 넘지 않는다고 본다.

### ADR-023 킬 스위치: 앱 밖 승인 감지와 게이트웨이 정지
- 맥락: Hermes 터미널 도구는 게이트웨이와 같은 macOS 사용자(`terminal.backend: local`)로 돈다. 그래서 프롬프트 인젝션을 받은 에이전트가 `~/.hermes/.env`(0600, 같은 소유자)의 `API_SERVER_KEY`를 읽고 `127.0.0.1:8642/v1/runs/{id}/approval`을 직접 불러 자기 승인을 통과시킬 수 있다. 앱의 승인 화면을 거치지 않는다(2026-12-18 확인). 커넥터를 다른 계정으로 옮겨도 키 원본이 Hermes 쪽에 있어 막히지 않는다. 8642를 통째로 막으면 커넥터도 끊긴다.
- 비교(메타 뮤즈의 안전 장치, 2026-12-18 사용자 제공): ① 지시 경계(웹·메일 문장은 지시가 아님) ② 승인 게이트("에이전트가 임의로 통과할 수 없음") ③ 격리(셸은 VM 안, 기기 접근은 권한 준 도구로만) ④ 복구 가능성(삭제는 휴지통 우선). ②가 참인 이유는 ③이다: 승인 런타임이 셸 밖에 있다. ①은 모델이 지키는 약속이라 강제가 아니다. Antee는 지금 ③이 없어 ②가 깨져 있다.
- 결정(2026-12-18 사용자 결정):
  - **감지:** 커넥터는 승인·되묻기마다 자기가 답했는지 기록한다(Hermes에 보내기 전에 표시). 커넥터가 답하지 않은 요청이 `settled`되거나, 커넥터의 응답이 409(이미 처리됨)를 받으면 앱 밖 응답으로 본다. Hermes 시간 초과(300초)도 `settled`로 와서 구분이 안 되므로 **커넥터가 280초에 먼저 거절(되묻기는 건너뛰기)한다.** 그래서 시간 추정 규칙이 필요 없다.
  - **정지 범위:** 진행 중인 실행을 모두 취소하고 `hermes gateway stop`(내장 기능)으로 게이트웨이를 내린다. 심어 둔 다른 실행·다른 플랫폼 세션도 멈춘다.
  - **수동 정지:** 앱의 `agent.halt`도 같은 경로를 쓴다(앱 UI는 P1).
  - **재개:** 앱에서 사건 내용(상태 레코드 `halt`의 msg)을 보고 `agent.resume`을 보낼 때만. 정지 상태는 `~/.antee/halted.json`에 남아 커넥터가 재시작해도 유지되고, 시작할 때 게이트웨이를 다시 내린다. 정지 중 `run.start`는 `error(halted)`. 재개해도 마지막 정지 시각은 파일에 남아, 정지 전에 보낸·받은 `run.start`는 재개 뒤에도 실행하지 않는다(PROTOCOL.md §6, 2026-12-21).
  - 상세 프레임·레코드: PROTOCOL.md §6 "킬 스위치".
- 요구사항: 목적 — 승인 우회가 일어나면 추가 피해를 멈추고 사용자가 알게 한다. 대상 — 맥미니 커넥터(에이전트 계정)와 페어링된 앱. 제약 — 같은 uid라 예방은 못 한다, 커넥터 코드만으로 한다(새 의존성 없음), 거짓 정지가 놓침보다 낫다. 성공 기준 — 가짜 Hermes로 앱 밖 승인(settled·409 두 경로) → 게이트웨이 정지·halt 레코드·재시작 유지·재개가 테스트로 돈다. 범위 밖 — 앱 UI·푸시(P1, 푸시 게이트웨이 생기면 halt 레코드로 보냄), 도구 명령 격리 실행, 휴지통 규칙.
- 대가·한계: **첫 명령은 막지 못한다**(승인이 처리되는 즉시 실행된다). 도구가 띄운 백그라운드 프로세스는 남고, 같은 uid라 에이전트가 게이트웨이를 다시 켤 수 있다. 커넥터 응답이 네트워크 오류로 실패했는데 Hermes는 받았다면 거짓 정지가 난다. Hermes 되묻기 대기 시간이 280초보다 짧으면(기본 90초) 거짓 정지가 나므로 `agent.clarify_timeout: 300`이 필수다.
- **감지 범위 밖(놓치는 경로):** 감지는 커넥터가 시작해 이벤트를 받는(Pump) 실행의 요청만 본다. 다음은 놓친다: 에이전트가 키로 직접 시작한 실행, 스트림이 끊긴 뒤 Hermes에서 계속 도는 실행, 커넥터 재시작 전에 시작된 실행, `config.yaml`을 고쳐 승인 자체가 생기지 않게 하는 경우(`approvals.mode`, `command_allowlist`). 후속 후보: 커넥터가 만들지 않은 실행 감시(Hermes 실행 목록 API 캡처 필요), Hermes 설정 파일 해시 감시.
- 후속:
  - **도구 명령 격리 실행(뮤즈 ③, 근본 대책):** `terminal.backend: docker` 등으로 셸이 `~/.hermes`·`~/.antee`를 보지 못하게 한다. computer use·단축어 실행(호스트 필요)과의 충돌을 설계해야 한다. 격리되면 pf의 uid 규칙으로 8642 접근도 막을 수 있다.
  - **휴지통 우선(뮤즈 ④):** `rm` 대신 macOS `trash`를 쓰게 하는 Hermes 지침. 별도 작업으로, Hermes 내장 기능을 먼저 확인한다.

### ADR-022 터미널 에이전트 OSC 7501 수집은 보류
- 맥락: PTY 래퍼(`antee run --`, PROTOCOL.md §5.2)와 OSC 7501 파서는 Claude Code·Codex 같은 터미널 에이전트를 아바타로 보이게 하려는 것이다. 사용 경로를 따져 봤다(2026-12-18).
  - Hermes가 스킬·터미널 도구로 `claude -p`·`codex exec`를 부르면 비대화형 하위 프로세스라 결과가 Hermes 도구 결과로 돌아오고, 앱에는 이미 Hermes 상태 레코드로 보인다. TTY가 없어 OSC 7501이 나올 이유도 없다.
  - Hermes 자체 하위 에이전트는 Hermes에 등록한 모델이 수행하고 AG-UI 자식 레코드로 표현된다.
  - 대화형 Claude Code·Codex는 사용자가 Rex 같은 터미널에서 직접 쓰고, Rex가 OSC 7501을 이미 표시한다. Antee를 통해 터미널을 직접 실행할 일은 없다.
- 결정: `connector/osc7501`·`ptywrap` 구현을 보류한다. 로드맵(§10)에 넣지 않는다. 상태 레코드의 OSC 7501 의미 체계(ADR-010)는 그대로다.
- 다시 검토할 조건: "Rex에서 도는 터미널 에이전트의 상태를 폰·워치로 보고 싶다"는 필요가 생기면. 그때는 PTY 래퍼보다 **Rex 연동(PROTOCOL.md §5.3)**을 먼저 검토한다(파서는 Rex에 이미 있음). 착수 전에 대상 CLI가 실제로 OSC 7501을 내보내는지 출력 캡처로 확인한다.

### ADR-024 Xcode 프로젝트는 XcodeGen으로 생성, 서명은 보류
- 맥락: P1 첫 PR(iOS·iPadOS 앱 뼈대 + 커넥터 페어링)에서 Xcode 프로젝트를 어떻게 관리할지, 서명 없이 어디까지 검증할지 정해야 했다(2026-12-18 사용자 결정).
- 결정:
  - `apps/apple/project.yml`만 커밋하고 `Antee.xcodeproj`는 `xcodegen generate`로 만든다(gitignore). `.pbxproj`의 충돌·리뷰 불가 문제를 없앤다. CI Swift job이 같은 방법으로 만들어 `generic/platform=iOS`, `CODE_SIGNING_ALLOWED=NO`, 경고를 오류로 빌드한다(필수 검사 이름 `Go`·`Swift`는 그대로).
  - **서명 보류:** 팀 ID가 아직 없다. `DEVELOPMENT_TEAM` 자리만 주석으로 두고, App Group entitlement는 서명을 설정할 때 켠다. 그때까지 App Group에 기대는 코드를 앱 타깃에 넣지 않는다(오프라인 큐 ADR-021의 App Group 경로 포함).
  - 번들 ID `com.antee.app`(ADR-007 소문자 `antee`, 커넥터 LaunchAgent `com.antee.connector`와 같은 접두사). 배포 대상 iOS 17(AgentKit과 같음), iPhone·iPad.
  - **페어링이 저장하는 것:** `POST /v1/pair`는 204(본문 없음)이고 이후 인가는 tailnet 노드 신원(`WhoIs`)이라 앱에 자격 증명이 없다. 그래서 커넥터 host(비밀 아님)만 UserDefaults에 둔다(`AgentKit` `PairedConnector`). 1회용 토큰은 저장하지 않는다. 키체인은 기기 키 쌍(§5.2 `Crypto/`, P2)부터 쓴다.
  - QR 스캔은 VisionKit `DataScannerViewController`(카메라 구성·인식을 시스템이 함, AVFoundation 직접 구성보다 코드가 적다). 지원하지 않는 기기·권한 거부 때는 링크 붙여넣기만 쓴다. 페어링 전에 host를 보여 주고 확인받는다.
- 요구사항: 목적 — 폰에서 커넥터를 등록하고 이후 PR(② 스트리밍 대화·도구 로그, ③ 에이전트 목록·상태 표시)의 바탕을 만든다. 대상 — 본인 iPhone·iPad. 제약 — 서명 없음, 이 맥의 시뮬레이터가 아직 동작하지 않음. 성공 기준 — `xcodegen generate` + 서명 없는 기기용 빌드가 경고 0으로 통과하고, 페어링 저장 로직이 `swift test`로 검증됨. 범위 밖 — 대화·에이전트 목록·상태 표시(②③), 아바타, 푸시, A2UI, macOS·watchOS·위젯, `antee://` URL 스킴 등록.
- 대안:
  - **`.xcodeproj` 직접 커밋:** 설정 없이 바로 열리지만 `.pbxproj` 병합 충돌과 리뷰 불가. 기각.
  - **SwiftPM 앱 패키지·Tuist:** SwiftPM만으로는 iOS 앱 번들·Info.plist·entitlement를 다루기 어렵고, Tuist는 Swift로 설정을 쓰는 대신 도구가 더 무겁다. XcodeGen이 YAML 한 파일로 충분하다.
- 대가: 처음 클론한 사람은 `brew install xcodegen` 후 생성해야 연다. 시뮬레이터·실기기 실행 검증은 시뮬레이터 복구·서명 설정 뒤로 미뤘다.

### ADR-025 iOS 앱은 tailnet 노드를 내장한다 (시스템 Tailscale 앱 불필요)
- 맥락: 연결 ①은 시스템 Tailscale 앱(VPN)을 전제했다(§14-4). 사용자가 Tailscale 앱 설치·VPN 켜기 없이 Antee 하나로 쓰기를 원했다(2026-12-18 사용자 결정).
- 요구사항: 목적 — Antee만 설치한 아이폰이 커넥터에 연결된다. 대상 — 본인 iPhone·iPad의 iOS 앱 프로세스(위젯·NSE·워치는 tailnet에 참가하지 않는다: 위젯은 App Group을 읽고 NSE는 푸시를 받는다). 제약 — 인증 키(auth key)를 어디에도 두지 않는다(QR·커넥터 포함), 노드 개인 키는 비밀로 다룬다. 성공 기준 — Tailscale 앱이 없는 아이폰에서 앱 안 tailnet 로그인 → QR 페어링 → "연결됨", 앱을 다시 켜도 재로그인 없음, 커넥터 `auth.allow_users`에 없는 계정은 403. 범위 밖 — 대화(다음 PR), 위젯·NSE·워치의 tailnet 참가, macOS 앱, App Store 제출.
- 추가 요구(2026-12-18 사용자): "로그아웃 후 동일한 계정으로 재로그인하면 이전 기록이 모두 살아야 하고, 다른 기기로 잡히면 안 된다." 커넥터는 기기를 StableNodeID로 기억하므로(`devices.json`), 로그아웃이 노드 신원(머신 키)을 지우면 안 된다.
- 결정:
  - **내장만:** 앱은 항상 자기 노드(github.com/tailscale/libtailscale `swift/TailscaleKit`)로 연결한다. 시스템 Tailscale VPN은 쓰지 않고 켜져 있어도 무시한다. 커넥터 요청은 모두 `URLSessionConfiguration.tailscaleSession(node)`(노드가 연 127.0.0.1 SOCKS5 프록시)로 만든 세션으로 보낸다. 앱이 자기 노드 신원을 가지므로 같은 기기의 브라우저·다른 앱과 tailnet 신원을 나누지 않는다.
  - **로그인:** `authKey: nil`이면 tsnet이 시작하면서 대화형 로그인을 열고 로그인 주소를 노드 상태(`ipnstate.Status.AuthURL`)에 둔다. 앱은 `statusJSON()`을 1초마다 읽어 `BackendState`(NeedsLogin·NeedsMachineAuth·Running)를 화면 단계로 바꾼다(`AgentKit` `TailnetLogin`). IPN 버스 long-poll(`watchIPNBus`)은 조용한 tailnet에서 60초마다 끊겨(tailscale#21220) 재구독이 필요해 쓰지 않는다. 로그인 주소는 `https://login.tailscale.com`만 받아 **앱 안 Safari(`SFSafariViewController`)**로 연다. Tailscale 로그인은 앱으로 돌아오는 콜백 주소가 없어 `ASWebAuthenticationSession`은 끝낼 시점을 모르고, 시스템 Safari로 나가면 앱이 일시정지돼 로그인을 기다리는 노드가 끊긴다. Running이 되면 시트를 앱이 닫는다. 기기 승인이 켜진 tailnet이면 NeedsMachineAuth 안내를 보인다.
  - **노드 수명은 앱 타깃 `iOS/Tailnet.swift` 한 곳:** TailscaleKit은 iOS 바이너리라 macOS `swift test`로 도는 AgentKit에 넣지 않는다. 테스트할 만한 순수 로직(상태 JSON → 단계)만 AgentKit에 둔다. `PairedConnector.pair`는 세션을 호출마다 받는다(노드를 다시 만들 때마다 세션이 바뀌므로 저장하지 않음).
  - **포그라운드 복귀:** 일시정지된 앱의 127.0.0.1 리스너는 iOS가 회수하고 TailscaleKit `loopback()`은 그 주소를 캐시해 다시 열지 않는다. 그래서 백그라운드에서 돌아오면(scenePhase `.background` → `.active`) 노드를 닫고 새로 만든다. 상태 폴더가 남아 재로그인은 없다. 화면은 "로그인됨"(저장된 플래그, 노드가 NeedsLogin을 알리면 해제)으로 고르고 "세션 준비됨"과 나눈다. 다시 만드는 동안 기존 화면 위에 "재연결 중..."(스피너)만 띄워 입력·진행 중 페어링을 잃지 않는다. 로그인 전에는 다시 만들지 않는다: 로그인 중 암호 관리자·인증 앱에 다녀오면 로그인 주소가 바뀌고 Safari 시트가 닫혀 처음부터 다시 해야 하고, 로그인 전에는 세션(루프백 리스너)도 없기 때문이다(2026-12-18). 백그라운드 연결은 없다(연결 ②가 맡음).
  - **연결 화면은 실제 연결을 확인한다(2026-12-18 사용자 요구):** 저장된 host만으로 "연결됨"을 보이지 않는다. 화면이 뜰 때와 세션이 바뀔 때(노드 재생성·포그라운드 복귀)마다 내장 노드 세션으로 `hello`를 한 번 보낸다(`deviceId`는 참고용으로 이 노드의 StableNodeID. 커넥터는 WhoIs로 식별하고 무시한다). welcome → "연결됨"(커넥터 버전·에이전트 수), 403 → "이 기기가 등록되지 않음"(안내 + "tailnet 로그아웃 (다른 계정으로 로그인)" + 확인 대화상자 뒤의 "페어링 해제하고 새 QR로 페어링", 저장한 host를 자동으로 지우지 않음), 연결 실패·시간 초과·5xx → "커넥터에 닿지 못함"(다시 시도), 421·404·400·422·welcome이 아닌 2xx → "커넥터 주소나 버전이 맞지 않음". hello만 15초 시간 제한(`URLSessionTransport.postTimeout`, 세션 설정은 그대로라 SSE·큐에 영향 없음). 다시 시도는 `.task(id:)` 키(세션 + 시도 횟수)를 바꿔 이전 확인을 취소한다. 연결 화면에 이 기기의 StableNodeID(상태 JSON `Self.ID`, `AgentKit` `TailnetLogin.nodeID`)를 "이 기기 ID"로 작게 보여, 커넥터 `devices.json`의 `nodeId`와 대조해 "로그아웃 → 같은 계정 재로그인 → 같은 기기"를 실기기에서 확인한다.
  - **로그아웃 = LocalAPI `POST /localapi/v0/logout`, 상태 폴더와 페어링은 그대로:** tsnet 로그아웃은 노드 키를 만료시키고 로그인 프로필만 지우며, 머신 키(`_machinekey`)는 상태 폴더에 남는다. TailscaleKit의 `LocalAPIClient.logout()`은 internal이라 같은 요청(루프백 주소 + `Basic tsnet:<localAPIKey>` + `Sec-Tailscale: localapi`)을 앱이 직접 보낸다. 그다음 노드를 다시 만든다(tsnet은 시작할 때만 대화형 로그인을 연다). 같은 머신 키 + 같은 계정으로 다시 로그인하면 제어 서버가 같은 노드(StableNodeID)로 잡아 커넥터 `devices.json` 항목이 그대로 맞으므로, **페어링(커넥터 host)을 잊지 않고** QR 없이 바로 연결된다. 다른 계정으로 로그인하면 Tailscale 쪽에서 다른 노드가 되어 커넥터가 403을 준다(페어링 화면의 403 안내, 연결 화면의 "이 기기가 등록되지 않음" → 사용자가 누르면 페어링 화면). 앱이 먼저 페어링을 지우지 않는다. 계정을 바꿀 수 있게 페어링 화면에도 로그아웃을 둔다. 로그아웃 요청이 실패하면(연결 끊김) 로그인 상태를 그대로 두고 알린다. `down()`은 쓰지 않는다(tailscale#21005: 실제로는 up을 부름). "같은 머신 키 + 같은 계정 → 같은 StableNodeID"는 제어 서버 동작이라 실기기에서만 확인할 수 있다(실기기 점검 목록: 로그아웃 → 같은 계정 재로그인 → QR 없이 연결됨, 연결 화면의 "이 기기 ID"가 커넥터 `devices.json`의 `nodeId`와 같음).
  - **노드 키 보관:** 상태 폴더 `Application Support/tailscale`. 파일 보호 `completeUntilFirstUserAuthentication`(안의 새 파일이 물려받음), iCloud·기기 백업 제외(복원된 다른 기기가 같은 노드 키를 쓰지 않게). TailscaleKit 로거를 넘기지 않아(nil) Go·Swift 로그를 앱 로그로 내보내지 않는다. tsnet이 진단 로그를 log.tailscale.com으로 올리는 logtail은 빌드 태그 `ts_omit_logtail`로 바이너리에서 뺀다(로거와 무관하게 켜지기 때문). 비영구 노드(`ephemeral`)는 재시작마다 재로그인이라 쓰지 않는다. 호스트 이름은 `antee-iphone`·`antee-ipad`(중복은 Tailscale이 번호를 붙임).
  - **빌드:** libtailscale은 릴리스·태그·Package.swift가 없어 `apps/apple/scripts/build-tailscalekit.sh`가 고정 커밋(`6e39932d`, 2026-12-07)을 받아 Go 정적 라이브러리(태그 `ios,ts_omit_logtail`, Makefile이 `-tags ios`를 고정해 스크립트가 직접 `go build`) + xcodebuild로 `Vendor/TailscaleKit.xcframework`(기기 arm64 + 시뮬레이터 arm64·x86_64, 서명 없음)를 만든다. 업스트림 프로젝트의 최소 버전 18.1을 17.0으로 덮어쓴다(클라이언트 API는 17에서 동작, `Listener`만 18). 바이너리는 커밋하지 않는다. `project.yml`이 embed + 앱 서명으로 넣는다. CI Swift job은 스크립트 해시를 키로 xcframework를 캐시한다. 앱 크기 +약 22MB(압축 약 8MB).
  - shortcut: 로그인 주소 호스트를 `login.tailscale.com`으로 고정했다. Headscale 같은 자체 제어 서버를 지원하게 되면 설정에서 받는다.
  - shortcut: App Store 제출에는 프레임워크의 PrivacyInfo.xcprivacy가 필요하다(libtailscale PR #57 미병합). 제출(P7) 전에 넣는다.
- 대안:
  - **시스템 Tailscale 앱 의존(기존 MVP):** 코드는 없지만 사용자가 앱 두 개를 설치하고 VPN을 켜 둬야 한다. 기각.
  - **인증 키를 QR·커넥터로 전달:** 로그인 단계를 없애지만 tailnet 가입 비밀이 QR·커넥터에 남는다. 기각.
  - **Network Extension(Packet Tunnel)로 VPN 구현:** 시스템 전체 VPN이 되어 Tailscale 앱과 충돌하고 entitlement·심사 부담이 크다. 기각.
- 대가: 앱이 Go 런타임을 포함해 커진다. 포그라운드 복귀마다 노드 재연결(수 초)이 든다. SOCKS5 경유 HTTPS(`*.ts.net`, Let's Encrypt)는 실기기에서 아직 확인하지 않았다(시뮬레이터 런타임 없음, 서명 없음).

### ADR-026 에이전트 셸 명령은 deny-default Seatbelt로 감싼다 (계정 분리는 유지)
- 요구사항 (2026-12-18 사용자 답):
  - 목적: 에이전트 계정 안에서 셸 명령이 일으킬 수 있는 피해(파일 파괴·데이터 반출)를 커널 수준에서 줄인다. 근거 틀은 OWASP Agentic Top 10 ASI05와 Meta Agents Rule of Two(§15).
  - 대상: 맥미니 `antee` 계정에서 Hermes terminal 도구가 실행하는 셸 명령.
  - 제약: VM·컨테이너를 쓰지 않는다(macOS 도구 `shortcuts`·`osascript`를 써야 함). 계정 분리를 유지한다.
  - 성공 기준: 아래 실험 표의 우회 경로(직접 쓰기, `open`, `osascript`, `launchctl`, 프록시 밖 네트워크)가 모두 막히고, 공유 작업 폴더 쓰기·`shortcuts` CLI·`git` 같은 정상 작업은 된다. 맥미니 실측 스크립트로 확인한다.
  - 범위 밖: 단일 계정 모드(ADR-017)에 적용하는 일, 브로커·브리지처럼 다른 계정에서 도는 구성 요소의 샌드박스, Codex 프로필을 재사용할지 직접 작성할지(구현 때 정함).
- 결정:
  - **계정 분리(본인·에이전트·브로커 계정)는 그대로 둔다.** Seatbelt는 계정 분리를 대신하지 않고 그 위에 한 겹 더 얹는다. 계정은 "누구의 것을 건드리나"를, Seatbelt는 "이 프로세스가 무엇을 할 수 있나"를 막는다.
  - **적용 범위는 셸 명령만이다.** computer use·브라우저는 계정 경계(ADR-014)·네트워크 필터(`PERMISSIONS.md` §5.2)·승인이 맡는다.
  - **프로필은 `(deny default)`에서 시작해 필요한 것만 연다.** `(allow default)`에 일부만 막는 프로필은 쓰지 않는다(아래 실험).
  - 쓰기는 공유 작업 폴더 하위만 허용한다. 네트워크는 로컬 프록시만 허용하고, 프록시가 허용 도메인만 통과시킨다(Claude Code 방식).
- 실험 (2026-12-18, 맥미니 `antee` 콘솔 세션, macOS 27.0.1, `/usr/bin/sandbox-exec`, Codex CLI 0.177.4):
  - 방법: 각 경로가 샌드박스 밖 폴더에 마커 파일을 만들게 하고, 마커가 생기면 탈출로 본다. 대조군으로, 샌드박스 없이 `open x.command`를 하면 마커가 생기는 것을 먼저 확인했다.

  | 경로 | `(allow default)` + 쓰기·네트워크만 차단 | Codex `codex sandbox --` (deny-default 계열) |
  |---|---|---|
  | 직접 `touch` | 차단 | 차단 |
  | `osascript` `do shell script` | 차단 (osascript도 샌드박스를 물려받음) | 차단 (AppleScript가 동작하지 않음) |
  | `open x.command` | **Terminal.app이 샌드박스 밖에서 실행됨**(ppid 1). 스크립트는 2회 모두 실행되지 않음(원인 미확인) | 차단 (LaunchServices 거부, -10661) |
  | `osascript`로 Terminal에 `do script` | 25초 타임아웃. 샌드박스는 통과했고 TCC 자동화 확인창이 유일한 관문이었던 것으로 보임 | 차단 |
  | `launchctl submit` | 실패 | 차단 |
  | `curl` (네트워크) | 차단 | 차단 |

  - Codex 기본값은 작업 폴더 쓰기도 막았다(읽기 전용 프로필로 보임). `workspace-write` 모드는 따로 시험하지 않았다.
- 근거:
  - **`(allow default)`는 위임 경로를 열어 둔다.** 직접 하는 시스템 호출은 막혀도, 샌드박스 밖 프로세스(LaunchServices, Apple Events 받는 앱)에 일을 시키는 경로가 남는다. 실험에서 앱 실행은 실제로 밖으로 나갔고, Apple Events는 사람이 누르는 TCC 확인창 하나에만 의지했다. 이는 OWASP ASI09(사람의 위험한 승인)와 같은 구조다. deny-default는 이 경로들을 아예 막았다.
  - **계정을 합치면 Seatbelt가 덮지 못하는 것이 드러난다.** computer use가 본인 화면(iCloud·메시지·키체인·결제)을 보고 조작하게 된다. Hermes 파일 도구·MCP처럼 셸을 거치지 않는 경로가 생긴다. 브로커가 같은 UID가 된다. TCC 권한도 본인 계정에 부여된다. Skydive식 실시간 화면(§14-21)에서는 에이전트가 보는 화면이 곧 권한이라, 그 범위를 줄이는 건 계정(또는 VM)뿐이다.
  - **Hermes 내장 기능을 먼저 확인했다(2026-12-18, `canary.20261214T150348Z-v1.0.4`).** terminal 백엔드는 `local`·`docker`·`ssh`·`singularity`·`modal`·`daytona`·`vercel_sandbox`뿐이고 Seatbelt 백엔드는 없다. `osascript` 위험 분류(`approval/detection/applescript.py`)는 명령 문자열 규칙에 따른 승인이며, 커널이 강제하는 것이 아니다.
  - 맥에서 VM 없이 프로세스를 가두는 수단은 사실상 Seatbelt뿐이고, Claude Code와 Codex가 같은 방식을 쓴다(§15).
- 대안:
  - **계정을 합치고 Seatbelt만 사용:** 위 근거로 기각.
  - **Hermes `docker` 백엔드:** 안이 Linux라 `shortcuts`·`osascript`·`open`이 없다. Linux VM이 상시 떠 있다. 기각.
  - **셸 전용 세 번째 계정:** 다른 사용자로 명령을 실행하려면 sudo 규칙이나 헬퍼가 필요하고, 그 계정의 네트워크와 읽기 범위는 줄지 않는다. 기각.
  - **Hermes 프로세스 전체를 감싸기:** 파일 도구·MCP까지 막지만, LLM API·브라우저·화면 권한까지 열어야 해서 프로필이 넓어진다. 범위 결정에서 제외.
  - **`(allow default)` + 일부 차단:** 실험으로 기각.
- ADR-023과의 관계: ADR-023 "후속 — 도구 명령 격리 실행"의 구체안이다. Hermes `docker` 백엔드는 아래 대안에서 기각했다. 셸이 `~/.hermes/.env`를 읽지 못하게 하면 ADR-023의 승인 우회(키로 승인 API 직접 호출)의 셸 경로가 막힌다.
- 대가:
  - `sandbox-exec`·`sandbox_init`은 공개 인터페이스가 deprecated 상태다. Apple이 제거하면 대체가 필요하다.
  - Hermes에 Seatbelt 백엔드가 없어서, 명령을 감싸는 방법을 정해야 한다(§14-23 ①).
  - **`shortcuts` CLI를 허용하는 것은 의도적으로 열어 두는 탈출구다.** 단축어의 "셸 스크립트 실행" 동작은 샌드박스 밖에서 돌 것으로 본다(실측 전, §14-23 ②). Antee 폴더 제한은 프로필 밖에서 강제해야 한다.
  - GUI 우회(computer use로 터미널 앱을 열고 입력)는 막지 못한다. 이 경로는 계정 경계·네트워크 필터·승인의 몫이다. 셸 Seatbelt는 LLM의 실수를 막는 장치이고, 인젝션에 넘어간 에이전트 전체를 막는 경계가 아니다.
  - `antee` 계정에서 TCC 자동화(Apple Events) 확인창을 실수로 허용하면, 샌드박스 밖 GUI 경로가 넓어진다.
- 개정 (2026-12-18, ADR-027): 셸 쓰기 허용을 `$HOME`(`/Users/antee`)과 공유 작업 폴더로 넓힌다. 대신 `~/.hermes` 전체 쓰기와 Hermes 자격 증명 저장소 읽기(`.env`·`auth.json`·`mcp-tokens/` 등, Hermes `agent/file_safety.py` 목록과 같은 범위)는 막는다. 프로필은 root 소유로 두고, 감싸기는 Antee 가드 플러그인의 `modify`가 한다(§14-23 ① 후보).

### ADR-027 도구 호출 가드: Hermes 플러그인 훅 + 계정 밖 변조 감지
- 요구사항 (2026-12-18 사용자 답):
  - 목적: 에이전트가 도구를 부르기 직전에 Antee 정책을 코드로 적용한다. 허용 목록 자동 허용, 승인 요청 띄우기, 브로커·키 파일 직접 접근 차단, 다른 에이전트 CLI·터미널 앱 실행 차단, 도구 결과의 민감정보 가림, 호출 기록. **보안 경계가 아니라 보조 장치(가드레일)다.** 경계는 계정 분리(ADR-014)·브로커(ADR-015)·Seatbelt(ADR-026)·OS 실행 통제가 맡는다.
  - 대상: Hermes. 두 계정 구조의 `antee` 계정과 단일 계정 모드(ADR-017) 모두에 설치한다. 단일 계정 모드에서는 소유권 보호·Seatbelt·변조 감지가 없으므로 실수 방지 장치로만 동작한다.
  - 제약: 정책 원본은 커넥터(권한 매니페스트, ADR-011)에 두고 플러그인은 받아서 적용만 한다. 플러그인 안의 오류는 막는 쪽(fail-closed). 훅 판단은 네트워크 없이 캐시한 정책만 보고 p99 20ms 이내. 사람 승인 대기는 훅이 아니라 Hermes 승인 흐름이 맡는다.
  - 성공 기준 (맥미니 실측): ① 셸·파일 도구로 `.env`를 읽으려 하면 막힌다 ② 플러그인 파일을 고치거나 플러그인을 끄려 하면 막힌다 ③ 그래도 꺼지면 계정 밖 점검기가 감지해 게이트웨이를 멈추고 앱에 보인다 ④ 매니페스트에서 `ask`인 도구는 아이폰 승인 후에만 실행된다.
  - 범위 안: computer use로 터미널·다른 앱을 띄우거나 새 터미널을 설치하려는 시도 차단, 다른 에이전트(Claude Code·Codex 등) 직접 실행 차단과 커넥터 경유 실행(`antee run --claude`)의 결정.
  - 범위 밖: GUI 실행 통제 구현 수단(Endpoint Security 직접 구현 vs Santa, §14-24), Claude Code 어댑터 구현 자체(로드맵에서 따로), `approvals.mode: smart`.
- Hermes 내장 기능 확인 (2026-12-18, 맥미니 `antee` 계정 Hermes v1.0.4 소스):
  - **플러그인 훅 `pre_tool_call`**(`hermes_cli/plugins.py` `VALID_HOOKS`): 인자는 `tool_name, args, task_id, session_id, tool_call_id, turn_id, …`. 반환은 `{"action":"block","message"}`(실행 안 함, 메시지가 도구 오류로 감), `{"action":"approve","message","rule_key"?}`(Hermes 승인 흐름으로 넘김), `{"action":"modify","args"}`(인자 교체). block이 approve보다 우선.
  - **실패 시 동작:** 훅 콜백이 `plugins.hook_callback_timeout`(기본 30초, 0 이하면 꺼짐)을 넘기면 **막는다**(`plugins.py:1159`). 하지만 훅 호출 자체에서 예외가 나면 Hermes가 `logger.debug`만 남기고 **통과시킨다**(`tools/calls.py:270`). `approve`로 넘긴 뒤 승인 장치 오류·거절·시간 초과는 막는다(`plugins.py:1389`).
  - **플러그인 탐색:** `~/.hermes/plugins`, 프로젝트 `.hermes/plugins`(환경 변수로 켤 때만), pip entry point `hermes_agent.plugins`. 켜기는 `config.yaml`의 `plugins.enabled`(opt-in). `HERMES_SAFE_MODE=1`이면 플러그인을 하나도 안 불러온다. "끌 수 없는 플러그인" 표시는 없다.
  - **승인 흐름:** 위험으로 탐지된 명령만 승인을 묻고, 나머지는 바로 실행된다(`approval/gate.py`). `approvals.mode`: `manual`(사람), `smart`(보조 LLM이 승인, 맥미니에서 `rm -rf`를 자동 승인함, `SETUP-MACMINI.md` §4), `off`. 대기 시간은 `approvals.timeout`(기본 300초), 만료·취소·전달 실패는 거절. API 서버에서는 `approval.request` → `POST /v1/runs/{id}/approval`. 응답할 사람이 없으면 `approvals.unattended_mode`(기본 deny).
  - **파일 도구 보호(내장):** 활성 프로필 `config.yaml` 쓰기 하드 거부(`tools/builtin/files/guards.py:145`). 자격 증명 저장소(`.env`·`auth.json`·`mcp-tokens/` 등)와 어디에 있든 `.env*` 읽기 거부(`agent/file_safety.py` `get_read_block_error`). 읽은 내용은 정규식 가림(`agent/redact.py`, `security.redact_secrets`, 기본 켜짐). `HERMES_WRITE_SAFE_ROOT`로 파일 도구 쓰기를 지정 폴더로 제한 가능. Hermes 스스로 이 보호들을 "defense-in-depth, not a security boundary; the terminal tool can still bypass"로 적어 두었다.
  - **명령 탐지(내장):** `curl|sh`, Hermes 설정·`.env` 수정, 게이트웨이 중지, osascript 등. `cat ~/.hermes/.env`, `open -a Terminal`, `claude`·`codex` 실행, `hermes plugins disable`은 탐지하지 않는다. 사용자 확장은 `approvals.deny`(glob, 다른 판정보다 먼저, 설정을 못 읽으면 전부 차단)와 `command_allowlist`.
  - **없는 것:** Hermes 설치 폴더 자기 수정 방지(`approval/detection/self_repo_guard.py`는 Windows에서만 켜짐), 폴더 단위 보호 경로 설정, 필수 플러그인.
- 결정:
  - **층 나눔.** 무엇을 누가 막는지 고정한다.

    | 층 | 계정 | 막는 것 | 성격 |
    |---|---|---|---|
    | 계정 분리·브로커 (ADR-014·015) | 다른 계정 | 본인 데이터, 자격 증명 값 | 경계 |
    | Seatbelt (ADR-026) | `antee`, 셸 명령만 | 셸의 파일·네트워크·실행 | 경계(셸 한정) |
    | OS 실행 통제 (§14-24) | 시스템 | GUI로 띄우는 앱·바이너리 | 경계(GUI) |
    | 가드 플러그인 (이 ADR) | `antee` 안 | 도구 단위 정책, 승인 요청, 가림, 기록 | 가드레일 |
    | Hermes 내장 보호 | `antee` 안 | 파일 도구·명령 탐지 | 가드레일 |
    | 계정 밖 점검기 (이 ADR) | root | 가드레일이 꺼진 상태로 계속 도는 것 | 감지 + 멈춤 |
  - **Antee 가드 플러그인(`antee-guard`, Python).** `antee setup`이 설치하고 `plugins.enabled`에 넣는다.
    - `pre_tool_call`: 정책 캐시와 대조해 `allow`(그대로), `ask`(`approve` 반환), `block`(`block` 반환)으로 답한다. terminal 명령은 원래 문자열을 먼저 검사한 뒤 `modify`로 `sandbox-exec -f <프로필> --`를 씌운다(두 계정 구조만).
    - 콜백 전체를 `try/except`로 감싸 예외는 `block`으로 돌려준다. Hermes가 예외를 통과시키기 때문이다. 정책을 아직 못 받았으면 매니페스트 기본값이 `allow`인 읽기 전용 도구 외에는 `ask`.
    - `transform_tool_result`: 엣지 가림 정책(커넥터 원본)으로 결과를 한 번 더 가린다. 이 훅은 실패 시 원래 결과가 가므로 보조로만 쓴다.
    - `post_tool_call`: 도구·결정·소요 시간을 커넥터에 기록한다(값·인자 원문은 가림 후).
    - 자기 보호: 파일 도구가 `~/.hermes/` 아래(`plugins/`·`hermes-agent/`·`config.yaml`·`.env`)를 쓰려 하면 막는다.
  - **허용 목록으로 자동 허용, 모르는 것만 묻는다.** 도구·스킬·명령(접두어)마다 권한 매니페스트(`antee.permissions/v1`)의 `allow/ask/block`을 쓴다. 되돌릴 수 없는 동작은 `floor: ask`(ADR-011). 목록에 없는 것은 `ask`. 셸 명령의 대부분은 Seatbelt 안에서 돌기 때문에 `allow`로 둬도 된다. Hermes `approvals.mode`는 `manual`로 고정하고 `smart`는 쓰지 않는다(근거 참조).
  - **시간 한도.** 훅 판단 p99 20ms(로컬 캐시만). `plugins.hook_callback_timeout: 2`(시간 초과 시 Hermes가 막음, 0 이하 금지). 승인 대기는 `approvals.timeout`(시작값 300초, P2에서 푸시→승인 실측 후 조정), 만료는 거절. 이 값을 바꾸면 ADR-023 커넥터 선거절 시각(280초)도 함께 바꾼다.
  - **Hermes 내장 설정을 고정값으로 쓴다.** `approvals.mode: manual`, `approvals.unattended_mode: deny`, `security.redact_secrets: true`, `memory.write_approval`·`skills.write_approval: true`, `approvals.deny`에 아래 명령 glob, `security.protected_instruction_extra_patterns`에 `plugin.yaml`. 셋째 줄까지는 동의 후 적용(ADR-017 방식), 이후 점검기가 감시한다.
  - **다른 에이전트 직접 실행 금지.** `approvals.deny`·훅이 `claude`·`codex`·`gemini` 등 에이전트 CLI와 `npx`/`bunx`로 부르는 경우를 막는다. Seatbelt 실행 허용 목록은 시스템 경로만(`$HOME`·작업 폴더의 바이너리 실행 불가). 셸 프록시는 모델 API 도메인(`api.anthropic.com`, `api.openai.com` 등)을 막는다. GUI 실행은 OS 실행 통제가 막는다.
  - **다른 에이전트는 커넥터가 실행한다.** 사용자가 Claude Code를 원하면(`antee run --claude`) 커넥터가 `AgentProvider` 계약(ADR-017)의 Claude Code 공급자로 실행하고 응답을 앱에 전달한다. 같은 정책 원본을 Claude Code의 `PreToolUse` 훅으로 적용한다(공급자마다 훅 어댑터만 다름). Hermes 에이전트가 다른 에이전트를 부르는 길은 만들지 않는다.
  - **computer use 앱 실행 차단.** `computer_use` 인자(입력 글자, 단축키, 앱 이름)에서 터미널 앱 이름·Spotlight·`Cmd+Space`·앱 설치 동작을 보면 막는다. 좌표 클릭은 훅이 무엇을 누르는지 모르므로 OS 실행 통제가 막는다. `antee`는 일반 사용자라 `/Applications`에 설치할 수 없고, `~/Applications` 등에 받은 앱은 실행 통제가 막는다.
  - **root 소유 설치 (두 계정 구조).** `antee setup --split`이 sudo로 `/Library/Application Support/Antee/`(root:wheel, 644/755)에 Seatbelt 프로필과 점검기를 설치한다. 플러그인은 Hermes가 root 폴더에서 불러오는 공식 경로가 없어 `~/.hermes/plugins`에 두고, 소유권 대신 점검기의 해시 감시로 지킨다.
  - **계정 밖 점검기 (`com.antee.guardd`, root LaunchDaemon, 두 계정 구조만).** 주기적으로 ① `plugins.enabled`에 `antee-guard`가 있는지 ② 플러그인 파일과 Hermes 훅 호출 경로(`tools/calls.py`·`hermes_cli/plugins.py`)의 해시가 설치 때 기록과 같은지 ③ 게이트웨이 환경에 `HERMES_SAFE_MODE`가 없는지 ④ `hook_callback_timeout > 0`, `approvals.mode: manual`인지 본다. 하나라도 어긋나면 **게이트웨이를 멈추고**(`launchctl bootout`) 상태 파일을 남긴다. 커넥터는 그것을 ADR-023 킬 스위치의 정지 상태(`halt` 레코드, `agent.resume`으로만 재개)로 앱에 보인다. ADR-023 "Hermes 설정 파일 해시 감시" 후속을 계정 밖에서 하는 셈이다. 커넥터가 같이 망가졌으면 앱에는 에이전트가 오프라인으로 보인다(멈춘 쪽이 안전).
  - **Hermes 업데이트는 Antee를 거친다.** 코어 해시가 바뀌므로 `hermes update` 자동 실행은 끄고, `antee update-agent`(sudo)가 업데이트 → 호환 게이트(ADR-017) → 해시 재기록을 한다.
- 근거:
  - **훅만으로는 경계가 될 수 없다.** 같은 UID라 에이전트가 플러그인·`config.yaml`·Hermes 코어를 고칠 수 있고, 훅 호출부 예외는 통과된다. Hermes도 같은 이유로 자기 파일 보호를 경계가 아니라고 적었다. 그래서 경계는 다른 층에 두고, 훅에는 "정상 에이전트를 올바른 길로 보내고, 사람에게 물을 지점을 만드는" 일을 맡긴다.
  - **`smart` 대신 `manual` + 허용 목록:** 사용성은 승인 방식이 아니라 "무엇을 묻는가"로 정해진다. `manual`도 탐지된 위험 명령만 묻고, 허용 목록과 Seatbelt가 나머지를 자동으로 통과시킨다. `smart`는 위험으로 탐지된 명령을 인젝션 가능한 문자열을 읽는 LLM이 승인한다. 실측에서 `rm -rf`를 승인했고, 프롬프트 규칙이 "package installs"를 승인하라고 해서 새 터미널·에이전트 CLI 설치를 막으려는 이 ADR과 충돌한다. Codex의 자동 승인이 쓸 만한 이유도 샌드박스가 먼저 있어서다. Antee는 같은 순서(Seatbelt → 허용 목록 → 사람)를 따른다.
  - **승인 대기는 Hermes 흐름에 맡긴다:** 훅이 사람을 기다리면 `hook_callback_timeout`에 걸려 막히고, 그 동안 다른 도구 호출이 묶인다. `approve` 반환은 즉시 끝나고, 대기·만료·거절은 이미 커넥터가 `blocked(kind=permission)`으로 바꾸는 흐름을 탄다.
  - **점검기가 멈추는 쪽인 이유:** 가드레일이 꺼진 줄 모르고 계속 돌리는 것보다 에이전트가 멈추는 편이 싸다. root는 `antee`가 끌 수 없다.
- 대안:
  - **훅을 경계로 쓰기:** 위 근거로 기각.
  - **`approvals.mode: smart`:** 실측과 프롬프트 규칙 때문에 기각. 허용 목록으로 묻는 횟수를 줄인 뒤에도 승인이 너무 잦으면 P2 실측 데이터로 다시 본다.
  - **Hermes `tool_request`/`tool_execution` middleware로 구현:** 인자 변경·실행 차단은 되지만 예외 시 통과(fail-open)이고 승인 흐름 연결이 없다. 훅이 더 맞다. 감싸기 위치 대안으로만 남긴다(§14-25 ①).
  - **플러그인을 pip entry point로 설치:** Hermes 가상 환경도 `antee` 소유라 보호가 늘지 않는다.
  - **커넥터가 점검:** 커넥터는 `antee` 계정이라 에이전트가 끌 수 있다. 기각.
  - **브로커 계정이 점검:** 가능하지만 브로커는 값만 다루는 최소 표면이어야 한다(ADR-015). root 점검기를 따로 둔다.
- 대가:
  - `antee setup --split`이 sudo를 요구하고, root LaunchDaemon 하나가 늘어난다.
  - Hermes 업데이트가 Antee를 거쳐야 한다. Hermes 코어 경로가 바뀌면 해시 대상 목록을 고쳐야 한다.
  - 단일 계정 모드는 가드레일만 있다. 앱에 그 사실을 보인다.
  - 훅의 `modify`로 감싼 뒤의 명령 문자열을 Hermes 내장 탐지·`approvals.deny`가 보게 될 수 있다(추정, §14-25 ②). 그래서 우리 훅이 감싸기 전 원래 명령을 먼저 판정한다.
  - computer use 좌표 클릭은 OS 실행 통제가 생기기 전까지 막지 못한다.

### ADR-028 macOS 앱 하나로 서버·클라이언트를 나눠 켠다 (Rex 방식, 커넥터 번들)
- 맥락: 실사용 테스트를 터미널 세팅 대신 앱으로 하고 싶다(2026-12-20 사용자 결정). §5.2는 macOS 앱을 P3로, 커넥터 내장을 "추후"로 두었다.
- 요구사항: 목적 — 터미널 명령 없이 맥미니에 커넥터를 띄우고 아이폰·맥북 앱이 붙는 실사용 테스트. 대상 — 맥미니 **에이전트 계정(`antee`)**(ADR-014 화면 세션·두 계정 구조와 같다)과 본인 맥북·아이폰. 제약 — QR 페어링 유지(허용 사용자 **그리고** 페어링한 기기, PROTOCOL.md §2), Hermes 키 규칙(ADR-017), 서명 보류(ADR-024). 성공 기준 — **맥미니 antee 계정에 앱 설치 → 서버 켜기 → 앱 안에서 tailnet 로그인 → 페어링 QR 표시 → 아이폰/맥북 앱이 QR로 페어링해 '연결됨'. 터미널 명령 없음.** 범위 밖 — 대화 UI(병렬 PR), 본인 계정 브리지, Homebrew 설치기(P1.5), Network Extension 필터, App Store·공증, 자동 업데이트.
- 결정:
  - **앱 하나, 역할 둘(첫 실행에 고름):** "서버" — 이 맥에서 커넥터를 켠다(에이전트가 이 맥에서 돈다). "클라이언트" — 다른 맥의 서버에 페어링한다. 맥북에도 같은 앱을 깔고 클라이언트를 고른다. 서버를 켠 맥이 자기 자신에 붙는 것은 지금 하지 않는다(커넥터가 같은 맥 요청을 거절, PROTOCOL.md §2).
  - **첫 실행 온보딩 (2026-12-21 실기기 피드백):** 처음에는 [서버 | 연결] 탭이었다. 연결 탭에서 앱 tailnet에 로그인한 뒤 서버를 켜면 서버 쪽에 또 "tailnet 로그인"이 뜨고, 연결 탭은 "페어링 링크 붙여넣기"를 보여 헷갈렸다. 앱(클라이언트, 내장 TailscaleKit)과 커넥터(서버, tsnet)가 tailnet의 서로 다른 노드라 로그인이 각각 필요해서다. 그래서 탭을 없애고 첫 실행에 버튼 두 개("이 맥을 서버로 구성"·"서버에 연결")로 고르게 했다. 서버를 고르면 서버 흐름(동의 버튼 → 서버 켜기 → 커넥터 tailnet 로그인 → 페어링 QR)만, 클라이언트를 고르면 연결 흐름(앱 tailnet 로그인 → 페어링 → 대화)만 보인다. 서버 맥에는 클라이언트 노드를 띄우지 않는다(`ClientRoot`가 보일 때만 시작). 선택은 `MacRoleStore`(AgentKit `Server/`, UserDefaults `antee.mac.role`, 선택 전 = nil)에 두고 설정 창(⌘,)에서 바꾼다. 서버가 켜진 채 클라이언트로 바꾸면 끌지 묻는다(켜 둔 채 바꾸기도 가능). 선택 전(온보딩 전 버전에서 서버를 켜 둔 채 업데이트한 맥)에 "서버에 연결"을 골라도 묻는다: 자동으로 서버로 정하지 않고 사용자에게 맡긴다. 클라이언트 모드에서 서버가 켜져 있으면 설정 창에 "이 맥의 서버: 켜짐"과 "서버 끄기"를 보인다. 끄기에 실패하면 역할을 바꾸지 않는다(`MacRoleStore.finishSwitch`). 바꿔도 키·커넥터 설정·페어링·대화 기록은 지우지 않는다. 같은 피드백으로 서버 화면의 "동의하고 설정 만들기"를 토글 위 버튼 하나로 줄이고 만들 파일 설명은 지웠다(키 복사 사실은 접근성 힌트에만, 동의 전에는 복사하지 않는 동작은 그대로). 배치는 `docs/design/event-screens.html`의 승인 시트(가운데 제목·설명, 세로로 쌓은 둥근 큰 버튼, 아래 작은 안내 한 줄)를 따랐다. iOS는 클라이언트 전용이라 온보딩이 없다.
    - shortcut: 클라이언트 → 서버로 바꿔도 이미 띄운 내장 tailnet 노드와 커넥터 스트림(`AnteeClient`)은 앱을 끌 때까지 남는다(화면만 바뀜). 서버 맥에 클라이언트 노드가 남는 것이 문제가 되면 역할을 바꿀 때 노드를 멈춘다.
    - 서버로 고른 맥에서 대화: 역할을 클라이언트로 바꿔도 같은 맥의 커넥터는 페어링·접속을 거절하므로(PROTOCOL.md §2, 에이전트가 스스로 기기가 되어 승인하는 것을 막는 규칙) 모드 전환으로는 안 된다. 이번에는 진입점을 만들지 않고 아이폰·다른 맥에서 대화한다. 필요해지면 같은 맥 거절 규칙과 함께 따로 설계한다.
  - **커넥터 번들 + LaunchAgent:** `scripts/build-connector.sh`가 `connector/`를 `Vendor/connector`(arm64, `-trimpath`, 커밋 안 함)로 빌드하고 `project.yml`이 `Contents/MacOS/connector`로 복사·앱 서명으로 재서명한다. `Contents/Library/LaunchAgents/com.antee.connector.plist`(`BundleProgram`, 인자 `daemon`, `RunAtLoad`, 실패 시에만 재시작)를 `SMAppService.agent(plistName:)`로 등록·해제한다(토글). 앱 창을 닫아도 돌고 로그인하면 다시 시작한다. 레이블은 `antee setup`(P1.5)과 같아 둘을 함께 설치하면 launchd가 두 번째를 거절한다(커넥터 둘 방지는 수신함 잠금도 한다). launchd plist는 `~`를 펼치지 않아 `StandardErrorPath`로 설정 폴더를 못 가리키므로 `connector daemon`이 fd 2를 `~/.antee/connector.log`(0600)로 돌린다. 앱은 커넥터가 응답하지 않을 때 이 로그 끝 20줄을 보인다. 다시 `register`해도 이미 도는 작업은 재시작되지 않으므로(2026-12-23 맥미니: 앱을 새로 설치해도 옛 커넥터가 계속 돔), 앱은 등록할 때 번들 커넥터 지문(크기+수정 시각, `ConnectorStamp`)을 남기고 켜질 때 서버가 켜져 있는데 지문이 다르면 해제 후 재등록해 다시 띄운다(꺼 둔 서버는 켜지 않음).
  - **로컬 소켓 확장(최소):** 기존 페어링 소켓에 명령 한 줄(`state`|`pair`) → JSON 한 줄(`proto/schema/local.schema.json`)을 둔다. tsnet 노드 전에 열어 로그인 주소를 앱이 받고, `running`이면 host·페어링 기기 수, `pair`면 링크. 같은 계정 0600/0700이라 새 노출은 없다(에이전트는 이미 같은 계정에서 소켓에 닿는다, PROTOCOL.md §2 남은 위협). HTTP 엔드포인트로 내지 않은 이유: 로그인 주소·토큰을 tailnet에 노출하지 않으려고.
  - **처음 설정은 읽기 + 동의 후 두 파일만:** `~/.hermes/.env`에서 `API_SERVER_ENABLED`·`API_SERVER_KEY`·`API_SERVER_HOST`(루프백만)·`API_SERVER_PORT`를 읽고, `~/.local/bin/hermes`(킬 스위치) 존재를 본다. 사용자가 "동의하고 설정 만들기"를 누를 때만 `~/.antee/secrets/hermes.key`(0600, 처음부터 0600으로 만든 임시 파일 → 대상이 없을 때만 `link`, 다른 키가 이미 있으면 멈춤)와 `~/.antee/connector.json`(`127.0.0.1:<port>`, 0600)을 쓴다. 이미 있는 `connector.json`은 덮어쓰지 않는다. 키는 화면·로그·인자·plist에 내지 않는다(ADR-017). API 서버가 꺼져 있으면 Hermes 설정을 고치지 않고 할 일을 안내한다(고치는 것은 P1.5 `antee setup`). 로직은 `AgentKit/Server/`(`#if os(macOS)`, `swift test`로 검증), 앱 타깃에는 `SMAppService`와 화면만.
  - **App Sandbox 없음:** `~/.hermes`를 읽고 `~/.antee`에 쓰고 번들 안 커넥터를 LaunchAgent로 띄워야 해서 샌드박스로는 동작할 수 없다. 대신 Hardened Runtime은 켠다. 클라이언트 tailnet 노드 상태는 샌드박스 없는 공용 Application Support라 `com.antee.mac/tailscale`(0700, 백업 제외)에 둔다. 커넥터 노드(`~/.antee/tsnet`)와 섞이지 않는다.
  - **클라이언트는 한 벌(2026-12-20 사용자 요구: "iOS 앱은 클라이언트 전용, macOS는 클라이언트도 서버도 될 수 있고, 클라이언트 모드는 iOS와 동일한 로직을 쓴다"):** 클라이언트 흐름 전체 — 내장 노드 수명(로그인·로그아웃·포그라운드 재생성), 페어링, hello 연결 확인, 대화(`ChatStore`), 화면 고르기 — 를 하나로 두고 두 타깃이 그대로 쓴다. iOS 앱 창 = `Shared/ClientRoot`, macOS 앱 클라이언트 모드 = 같은 `ClientRoot`. 앱 타깃에 클라이언트 코드는 없다(iOS `AnteeApp`은 `ClientRoot` 하나, macOS `AnteeMacApp`은 온보딩·서버 화면 + `ClientRoot`).
    - 층 나눔: 순수 로직은 AgentKit(테스트됨: `TailnetLogin`, `PairingLink`·`PairedConnector`, `ConnectionCheck`(hello 결과 → 단계), `ChatStore`, `Connection`, `Outbox`). TailscaleKit이 필요한 코드(`Tailnet`)와 SwiftUI 화면은 `apps/apple/Shared/`(두 타깃이 컴파일). AgentKit은 TailscaleKit에 의존하지 않는다(`swift test`가 TailscaleKit 없이 돈다).
    - 로컬 패키지 대신 `Shared/` 폴더인 이유: 화면이 대부분이라 패키지로 빼면 모든 뷰·초기화에 `public`이 붙고, Package.swift가 커밋하지 않는 `Vendor/` xcframework를 binaryTarget으로 가리켜야 한다. XcodeGen이 같은 폴더를 두 타깃에 넣는 것으로 충분하다. 타깃이 셋 이상(워치 등)이 되거나 화면 밖 TailscaleKit 코드가 늘면 패키지로 옮긴다.
    - 앱 수명 상태 `AnteeClient`(Shared/ClientRoot): 페어링한 커넥터·노드·대화 기록(`ChatStore`)과 커넥터 스트림을 갖는다. 스트림은 화면이 아니라 이 객체의 Task라 역할 전환·창 닫기에 끊기지 않고, 페어링 해제·로그아웃 때 대화 기록을 새로 만든다. 스트림이 다시 붙으면(잠자기 후 등) 연결 화면이 hello를 다시 확인한다. macOS는 창 하나(`Window`, ⌘N으로 늘지 않음), iPad는 여러 창을 끈다(`iOS/Info.plist`의 `UIApplicationSupportsMultipleScenes = false`, 빌드 설정 키가 없어 Info.plist로: 창마다 scenePhase가 공용 노드를 다시 만들지 않게).
    - 플랫폼 차이는 얇은 `#if os(...)`뿐: 페어링은 iOS 카메라 QR + 붙여넣기 / macOS 붙여넣기, tailnet 로그인은 iOS 앱 안 Safari / macOS 기본 브라우저(맥 앱은 나가도 일시정지되지 않음), 포그라운드 재생성은 iOS만(scenePhase, macOS는 루프백 리스너가 회수되지 않음), 노드 호스트 이름·상태 폴더(`antee-mac`, `com.antee.mac/tailscale` 0700). macOS는 클라이언트로 고른 뒤에만 노드를 띄워 서버 전용 맥미니에는 클라이언트 노드가 생기지 않는다. 서버 코드(`macOS/`, AgentKit `Server/`)는 macOS 전용이다.
  - **arm64만, macOS 15+:** TailscaleKit macOS 조각(`build-tailscalekit.sh`)과 커넥터 모두 arm64. 대상 맥(맥미니·맥북)은 Apple 실리콘이고 빌드 시간·크기가 반이다. 최소 버전은 TailscaleKit 업스트림의 macOS 15.0을 그대로 쓴다(iOS처럼 낮추지 않음, 낮출 이유가 없다).
  - **서명:** CI는 `CODE_SIGNING_ALLOWED=NO`로 빌드만 한다. `SMAppService` 등록과 번들 커넥터 실행은 서명된 앱이어야 한다. `xcodegen generate`가 프로젝트를 다시 만들면 Xcode 화면에서 고른 팀이 사라지므로, 서명 값은 xcconfig로 둔다: `apps/apple/Signing.xcconfig`(커밋, 기본 `ANTEE_BUNDLE_PREFIX = com.antee`, 빈 `DEVELOPMENT_TEAM`)가 `#include? "Local.xcconfig"`(gitignore, 없으면 건너뜀)로 개인 팀·번들 ID 접두사(예 `com.<이름>.antee`)를 읽는다. 앱 번들 ID는 `$(ANTEE_BUNDLE_PREFIX).app`·`.mac`. 예시는 `Local.xcconfig.example`.
  - `connector daemon`이 로그 파일을 열지 못하면(폴더 권한 등) 표준 에러가 launchd에 버려져 흔적이 남지 않고, 앱에는 "커넥터가 응답하지 않습니다"만 보인다. 이때는 `~/.antee` 권한을 확인한다.
  - shortcut: 공증·배포 서명 전이라 다른 계정(맥미니 antee)으로 앱을 옮기면 Gatekeeper가 막을 수 있다. 그 계정에서 Xcode로 직접 빌드·실행하거나 서명 설정 뒤 배포한다.
- 대안:
  - **커넥터를 앱 프로세스 안에서 실행(Go c-archive 링크):** 창을 닫거나 앱이 죽으면 서버가 멈추고, 로그인 시 자동 시작이 따로 필요하다. 기각.
  - **앱이 `~/Library/LaunchAgents`에 plist를 직접 쓰고 `launchctl` 호출:** 동작하지만 SMAppService가 같은 일을 시스템 설정 "로그인 항목"과 함께 해 준다(사용자가 끄고 켤 수 있음). 기각.
  - **상태용 HTTP 엔드포인트:** tailnet에 로그인 주소·토큰 발급 경로가 생긴다. 기각.
  - **유니버설(arm64 + x86_64):** Intel 맥은 대상이 아니고 빌드가 두 배. 필요해지면 스크립트에 조각만 더한다.
- 대가: 앱에 Go 바이너리 두 벌(커넥터 약 20MB, TailscaleKit 약 25MB)이 들어간다. 서명된 실행·SMAppService 승인 흐름·맥미니 antee 계정 실측은 아직이다.

### ADR-029 도구별 완료를 `TOOL_CALL_RESULT`로 알린다 (확장안 — 추후 검토)
- 상태: **제안**(2026-12-20). 구현 일정 없음. 지금 동작은 바꾸지 않는다.
- 맥락: Hermes `tool.completed`(`tool_call_id`, `error`, `duration`, 본문 없음)는 캡처돼 있고(`connector/adapters/hermes/testdata/run-basic.events.sse`, `run-stop.events.sse`) 커넥터는 이것을 `TOOL_CALL_END`로만 옮긴다. AG-UI에서 END는 "인자 끝"이라 앱은 실행이 끝날 때까지 도구 줄을 "진행 중"으로 두고, 실패한 도구도 구분하지 못한다.
- 제안: 커넥터 정규화 한 곳(`agui.go`)에서 END 뒤에 `TOOL_CALL_RESULT {messageId: <tool_call_id>.result, content: ""}`를 더 보내고, 성공·실패는 `antee.tool.summary` 활동에 `outcome`(ok·error)을 더해 교체한다. 상태 레코드는 `working` 유지 + `msg`를 아직 열린 도구 문구(없으면 빈 값)로 바꾼다. 도구 실패만으로 실행을 `error`로 만들지 않는다. 상세(필드·경계 사례): PROTOCOL.md §3.3 "확장안 — 추후 검토".
- 대안: ① END를 앱이 "끝남"으로 해석 — 스펙과 어긋나고 다른 어댑터(AG-UI를 그대로 말하는 에이전트)에서 틀린다. 기각. ② 도구별 자식 상태 레코드 — 레코드 상한을 빨리 채우고 아바타·워치는 루트만 본다. 기각. ③ `content`에 "완료" 같은 문구 — 결과를 지어내는 것이라 기각.
- 남은 확인: 병렬 도구 호출 캡처(지금 캡처는 모두 순차).

### ADR-030 대화 저장: 커넥터 안의 내장 SQLite(순수 Go 드라이버)
- 상태: **결정**(2026-12-20, 사용자 답변 반영). 커넥터 쪽 구현됨(2026-12-21, `connector/store`·`connector/session`), 앱 쪽은 P1.2에서 이어 간다. 클라이언트가 클라우드 DB를 직접 읽는 안은 결정하지 않았다(아래 "나중의 큰 변형").
- 사용자 요구(2026-12-20): "대화가 기기를 넘나들며 동기화되어야 하고, 따라서 저장이 필요하다." 질문: "커넥터에 서버와 DB를 띄워야 하는 거지?"
- 사용자 결정(2026-12-20):
  - 저장: PoC는 로컬(커넥터 안 SQLite). "대화 기록이 기기별로 저장되는 게 아니라 메타의 뮤즈처럼 대화는 주제별로 자유롭게 나눌 수 있어야 하고 모든 클라이언트 기기는 SSOT를 보고 있어야 한다."
  - 걱정: "에이전트 서버 기기를 맥미니에서 다른 PC로 옮길 때 데이터를 통째로 옮기지 않는 한 설정이나 대화 내용이 사라진다." → 아래 "서버를 다른 컴퓨터로 옮기기".
  - 방향: "추후에 DB를 클라우드로 옮긴다는 가정 하에 추상화를 통해 변경점을 잡아줘." → 아래 "바꿀 곳은 하나".
  - 보관: 모두 남긴다. 자동 삭제 없음. 대화 삭제 기능 없음(보관 = 목록에서 숨기기만). 승인·되묻기 기록도 대화 기록에 남긴다.
- **답: 서버는 이미 있다. 빠진 것은 커넥터 프로세스 안의 영구 저장소다.** 커넥터가 이미 tailnet HTTPS 서버(SSE + POST, ADR-016)이고 모든 기기가 같은 스트림을 받는다. 지금 대화가 동기화되지 않는 이유는 ① 커넥터가 최근 이벤트를 메모리 링 버퍼(`server.Hub`)에만 두고 ② 사용자 메시지는 보낸 기기에만 있으며(`ChatStore`) ③ 대화 목록이 없기 때문이다. 별도 DB 서버(Postgres 등)나 중계 서버는 띄우지 않는다: 커넥터 프로세스 안에 파일 하나로 붙는 **내장 DB**면 된다(AGENTS.md "자체 중계 서버 없음"과도 맞음).
- 요구사항 (AGENTS.md "설계 전에 필수 요구사항"):
  - 목적: 한 기기에서 한 대화(사용자 메시지·응답·도구 작업 로그·실행 결과)를 다른 기기에서도 같은 순서로 보고 이어 간다. 커넥터 재시작·앱 재설치 뒤에도 기록이 남는다.
  - 대상: 맥미니 커넥터(두 계정 구조에서는 에이전트 계정 `antee`, 단일 계정 모드에서는 본인 계정)와 페어링한 iPhone·iPad·Mac 앱.
  - 제약: 별도 DB 서버·중계 서버 없음, 의존성 최소(AGENTS.md), 기록 파일은 0600·폴더 0700, 앱→커넥터 유실 금지·봉투 id 멱등 규칙 유지. cgo 없이 빌드(Homebrew 배포·교차 빌드를 단순하게).
  - 성공 기준: 아이폰에서 보낸 메시지와 그 응답·도구 줄이 맥 앱에 같은 순서로 보인다. 커넥터를 재시작해도, 앱을 지우고 다시 깔아도 대화 기록이 다시 보인다. 오프라인 큐 재전송·수신함 재처리가 메시지를 두 번 만들지 않는다(테스트).
  - 범위 밖: 검색 UI(저장 구조만 대비), 첨부·이미지, 앱 쪽 영구 캐시(앱은 열 때마다 커넥터에서 받는다, §14-26), 대화 삭제·자동 삭제, 클라우드 DB 구현, 내보내기·가져오기 명령이나 버튼, 여러 커넥터 기록 합치기, 워치 기록 화면, 기록 암호화 저장.
- 저장하는 것(진실의 원천 = 커넥터):
  - 대화(thread): id, 에이전트, 제목·제목 출처, 만든·갱신 시각, 보관 여부, 마지막 실행, `agentSessionId`(기본 = thread id).
  - 메시지: AG-UI `Message` 모양 그대로(사용자·어시스턴트·도구 결과·도구 요약 활동). 대화 안 순번, messageId(멱등 키), 실행 id, 시각, 사용자 메시지는 보낸 기기(WhoIs StableNodeID, 표시용 속성일 뿐 키가 아님).
  - 도구: toolCallId, 이름, **요약 문구만**(Hermes `preview` 원문은 명령 원문일 수 있어 저장하지 않는다. 지금 표시 규칙과 같다), 끝남·실패·중단(끝남·실패·중단은 ADR-029 구현 뒤. 지금은 호출과 요약만 저장한다).
  - 실행: runId, 대화, 최종 결과(done·error·cancelled), 시작·종료 시각, 토큰 사용량, 오류 문장.
  - 승인·되묻기(사용자 결정: 남긴다): approvalId, 대화·실행, 종류, 상태 레코드 `msg`(명령 원문 없음), 결정(답 없이 끝났으면 그 이유), 답한 기기, 요청·응답 시각. 되묻기의 질문·자유 입력 답은 대화 내용으로 남는다. 기록은 표시용이고 승인 판단에는 쓰지 않는다. 대화 안에서의 모양: PROTOCOL.md §6B.
  - 어시스턴트 텍스트는 delta마다 쓰지 않고 `TEXT_MESSAGE_END`(또는 실행 종료로 닫힐 때) 한 번 쓴다. 대가: 커넥터가 응답 도중 죽으면 그 응답의 미완성 부분은 기록에 없다(Hermes 세션에는 남을 수 있음).
- 위치·권한: `~/.antee/connector.db`(§5.1 폴더 나눔에 이미 있는 이름, 설정 `storage.sqlite_path`). 파일 0600, 폴더 0700. DB 파일을 0600으로 먼저 만들고 연다: SQLite는 WAL 파일(`-wal`, `-shm`)을 DB 파일과 같은 권한으로 만든다(umask는 프로세스 전체 값이라 다른 고루틴이 만드는 파일까지 바꿔서 쓰지 않는다). 설정 폴더는 커넥터가 시작할 때 0700으로 맞추고, `sqlite_path`로 정한 다른 폴더가 0700이 아니면 시작하지 않는다.
- 보관: **모두 남긴다(사용자 결정).** 자동 삭제도 기간 설정도 두지 않는다. 보관(archive)은 목록에서 숨기기일 뿐 지우지 않는다. 글자만 저장하므로 크기는 작다고 본다(하루 대화 수십 개 × 수 KB, 측정은 구현 후). Hermes 쪽 세션 자동 정리(`sessions.auto_prune`)는 **[소스]** 기본이 꺼짐이고 디스크가 부족하면 켤지 묻는다. 켜면 맥락이 지워지므로 끈 채로 둔다.
- 기존 장치와의 관계:
  - **링 버퍼(`Hub`)**: 그대로 둔다. 짧은 끊김을 `Last-Event-ID`로 메우는 단기 재전송용이다. 저장소는 장기 기록이다. 저장소에 먼저 쓰고 그다음 Publish한다(스트림에서 본 메시지를 기록 요청에서 못 찾는 일이 없게). 실행을 접수한 뒤의 저장 실패는 실시간 전송을 막지 않고 `error(store_failed)`를 보낸다. 사용자 메시지를 저장하지 못하면 `500`이고 실행을 시작하지 않는다(PROTOCOL.md §6B "저장이 실패하면").
  - **수신함(`inbox.jsonl`, `server.FileInbox`)**: 당장은 그대로. 메시지 저장이 messageId로 멱등이라 "저장 → 처리 → Done" 순서로 충분하다. 수신함도 `server.Inbox` 계약 뒤에 있으니, 같은 DB로 옮겨 "메시지 저장 + Done"을 한 트랜잭션으로 묶는 일은 후속이다.
  - **halted.json·devices.json**: 이번에 옮기지 않는다(옮길 이유가 생기면 그때).
- 기술 선택(비교):

  | | (a) 대화별 JSONL (표준 라이브러리) | (b) SQLite, `modernc.org/sqlite` (순수 Go) | (c) SQLite, `mattn/go-sqlite3` (cgo) | (d) bbolt |
  |---|---|---|---|---|
  | 의존성 | 없음 | 모듈 1개 + 그 아래 `modernc.org/libc` 등 여러 개(C SQLite를 Go로 옮긴 것). 바이너리 3.9 MB 증가(21.0 → 24.9 MB, `-s -w` arm64 실측 2026-12-21) | 모듈 1개, **cgo·C 컴파일러 필요** | 모듈 1개(작음) |
  | 대화 목록(최근 순) | 별도 색인 파일을 직접 관리(원자적 rename 재작성) | `ORDER BY updated_at` + 색인 | (b)와 같음 | 키 설계로 직접 구현 |
  | 최근 N개·쪽 나누기 | 파일 끝에서 거꾸로 읽기 직접 구현 | `WHERE seq < ? ORDER BY seq DESC LIMIT ?` | (b)와 같음 | 커서 순회 직접 구현 |
  | 나중 검색 | 전체 파일 훑기 | FTS5 포함 | FTS5(빌드 태그) | 직접 색인 |
  | 충돌 안전 | 줄마다 fsync + 끝의 깨진 줄 잘라내기 직접 구현(지금 inbox와 같은 방식). 제목 변경 등 수정은 파일 재작성 | WAL + 트랜잭션(메시지와 대화 `updated_at`을 함께) | (b)와 같음 | 트랜잭션 있음 |
  | 스키마 변경 | 줄 형식 버전 관리 직접 | 버전 값 + 순서대로 마이그레이션 | (b)와 같음 | 직접 |
  | 테스트 | 임시 폴더 | 임시 폴더·`:memory:` | 같음(cgo 필요) | 임시 파일 |
  | 빌드·배포 | 단순 | 단순(`CGO_ENABLED=0` 그대로) | 교차 빌드·Homebrew 병 빌드가 C 도구에 묶임 | 단순 |

- **결정: (b) `modernc.org/sqlite`, `database/sql`로만 쓰고 `store` 패키지 하나에만 import한다.**
  - 이유: 필요한 질의(최근 순 목록, 최근 N개 쪽 나누기, 나중의 검색)와 여러 행을 함께 바꾸는 트랜잭션을 직접 구현하지 않아도 된다. (a)는 의존성이 0이지만 색인·쪽 나누기·수정·마이그레이션·충돌 복구를 손으로 짜야 하고, 그 코드가 곧 작은 DB다(버그가 기록 유실로 이어진다). (c)는 cgo 때문에 배포를 복잡하게 만든다. (d)는 질의가 없어 (a)와 같은 직접 구현이 남는다.
  - 이미 계획과 맞다: §5.1은 상태 보관을 SQLite로 적어 두었고(드라이버 의존성 때문에 미뤘음), 생성형 UI surface 저장도 SQLite를 전제한다(`GENERATIVE-UI.md`). 루틴·이벤트·기기 등록도 같은 파일로 모을 수 있다. 의존성 하나를 한 번 들여 여러 자리를 덮는다.
  - AGENTS.md "외부 의존성 최소" 예외로 기록한다: tsnet 다음의 두 번째 큰 의존성이다. 대가는 의존성 트리와 바이너리 크기, cgo판보다 느린 속도(이 규모에서는 무관하다고 봄)다.
- **바꿀 곳은 하나: 커넥터의 `store` 계약.** 로컬 → 클라우드로 바꿀 때 고치는 곳을 여기로 모은다. 인터페이스 하나, 구현 하나(SQLite)만 만든다. 클라우드용 코드·설정 키·빈 구현은 미리 만들지 않는다.

  ```go
  // 요약. 계약 조항과 타입은 connector/store/store.go. SQL·파일 경로·드라이버 타입은 이 경계 밖으로 나오지 않는다(구현은 하위 패키지 connector/store/sqlite, 여는 함수 sqlite.Open(path)만 경로를 안다. 계약만 쓰는 session은 드라이버를 끌어오지 않는다).
  type Store interface {
      // 대화
      CreateThread(ctx context.Context, t Thread) (created bool, err error)       // Thread.ID로 멱등. 기본 채팅은 에이전트마다 많아야 하나
      UpdateThread(ctx context.Context, id string, p ThreadPatch) (Thread, error) // 제목·제목 출처·보관·마지막 실행. 준 값만 바꾼다
      Thread(ctx context.Context, id string) (Thread, error)                      // 없으면 ErrNotFound
      Threads(ctx context.Context, q ThreadQuery) (ThreadPage, error)             // 기본 채팅 먼저, 그다음 최근 활동 순, 불투명 커서

      // 메시지
      AppendMessage(ctx context.Context, m Message) (added bool, err error)       // (대화, Message.ID)로 멱등. 대화의 갱신 시각·미리보기도 한 트랜잭션으로
      Messages(ctx context.Context, threadID string, before Cursor, limit int) (MessagePage, error)

      // 승인·되묻기. 처음 저장할 때 대화 안 자리가 정해지고, 답하면 내용만 바뀐다. Messages에 함께 나온다
      SaveApproval(ctx context.Context, a Approval) error                         // Approval.ID로 멱등

      ExpireApprovals(ctx context.Context) error                                  // 시작할 때: 남은 pending을 expired로

      // 실행 결과(토큰·종료 시각·오류)
      SaveRun(ctx context.Context, r Run) error                                   // Run.ID로 멱등
      Run(ctx context.Context, id string) (Run, error)
      RunByInput(ctx context.Context, input string) (Run, error)                  // 같은 run.start로 실행이 두 번 시작되지 않게(PROTOCOL.md §6B)

      // SOUL 온보딩(ADR-032). 진행은 에이전트마다 하나, 내용은 저장소가 해석하지 않는 JSON
      SoulState(ctx context.Context, agentID string) (SoulState, error)
      SaveSoulState(ctx context.Context, st SoulState) error
      SoulProgress(ctx context.Context, agentID string) (SoulProgress, error)
      SaveSoulProgress(ctx context.Context, p SoulProgress) error                // 저장된 revision이 p.Revision-1일 때만(원자적), 아니면 ErrConflict
      EndSoulProgress(ctx context.Context, st SoulState) error                   // 진행 삭제 + 상태 저장을 한 트랜잭션으로
      Close() error
  }
  ```

  - **공통 계약 테스트 `storetest`** (`agenttest`·`summarytest`와 같은 방식)를 모든 구현이 통과해야 한다: 같은 id 두 번 저장해도 하나, 순서와 쪽 나누기(빠짐·중복 없음), 제목 변경과 메시지 추가가 겹쳐도 서로 덮지 않음, 닫고 다시 열어도 그대로, 사용자가 바꾼 제목을 에이전트 제목이 덮지 않음, 기본 채팅은 에이전트마다 하나(동시에 만들어도)이고 보관 불가, ctx 취소, 없는 id는 `ErrNotFound`.
  - **앱은 DB를 모른다.** 앱이 보는 것은 프로토콜 메시지(`thread.*`, AG-UI)뿐이다.

  | 로컬 SQLite → 클라우드 DB로 바꿀 때 | |
  |---|---|
  | 바뀜 | `store` 구현 하나 추가, 커넥터 시작 코드에서 여는 한 줄, `connector.json`의 `storage` 설정(종류·주소·자격 증명 파일 경로. 값은 0600 파일로), 기존 기록을 한 번 옮기는 작업 |
  | 안 바뀜 | 앱 전부, `proto/` 스키마와 PROTOCOL.md §6B, 세션·어댑터·Hub 코드, 페어링, Hermes, 계약 테스트 |
  | 그때 새로 정할 것 | DB가 느리거나 끊길 때(지금은 저장 → Publish 순서라 저장이 늦으면 화면도 늦다), 대화 내용이 제3자에게 가므로 커넥터에서 먼저 암호화할지(암호화하면 서버 쪽 검색·미리보기가 안 됨) |

  이렇게 바꿔도 앱은 여전히 커넥터를 거치므로 **맥이 꺼지면 기록을 읽지 못한다.** 얻는 것은 "서버를 옮겨도 기록이 남는다"이다.
- **지금부터 옮길 수 있는 모양으로 저장한다:**
  - 키는 전역에서 겹치지 않는 id: 대화 130비트(처음 보낸 `run.start`의 기기·봉투 id 해시. 재처리해도 같은 대화가 되게, PROTOCOL.md §6B. 기본 채팅은 무작위), 실행 `run_<uuid>`, 메시지 id는 실행 id·봉투 id에서 나온다. 도구 호출 id는 에이전트가 정하므로 메시지의 유일 키는 (대화 id, 메시지 id)로 둔다. 자동 증가 행 번호나 tailnet 노드 id를 키·외래 키로 쓰지 않는다. 대화 안 순번은 정렬용이고 바깥에는 불투명 커서로만 나간다.
  - 시각은 모두 UTC RFC 3339(밀리초).
  - 스키마 버전은 SQLite 전용 `PRAGMA user_version`이 아니라 `meta` 표의 `schema_version` 값으로 둔다. 커넥터가 아는 것보다 새 버전이면 열지 않고 멈춘다(옛 커넥터가 새 기록을 망가뜨리지 않게).
  - 행에 이 컴퓨터에만 있는 값(절대 경로, 호스트 이름, macOS 계정 이름)을 넣지 않는다. 대화 내용에 사람이나 에이전트가 쓴 경로 글자는 내용이므로 그대로 둔다.
- **서버를 다른 컴퓨터로 옮기기 (PoC 절차):**

  | 항목 | 어떻게 | 이유 |
  |---|---|---|
  | `connector.db`(+ 남아 있으면 `-wal`·`-shm`) | **옮김** | 대화 기록 전체. 없으면 앱 목록이 빈다 |
  | `connector.json` | 옮긴 뒤 확인 | `hermes_bin` 절대 경로, 포트, `auth.allow_users`가 새 컴퓨터에 맞는지 본다. 앱 처음 설정은 있는 파일을 덮어쓰지 않는다 |
  | `tool-phrases.json` | 있으면 옮김 | 사용자가 고친 문구 표. 없으면 내장 표 |
  | `soul-steps.json`·`backup/soul/`·`access.jsonl` | 있으면 옮김 | SOUL 질문 문구 덮어쓰기·SOUL.md 백업·접근 로그(ADR-032). SOUL.md 자체는 Hermes 폴더에 있다(`hermes backup`에 들어가는지는 미확인) |
  | `inbox.jsonl` | 옮김 | 받았지만 처리 못 한 앱 메시지와 중복 방지 id. 두고 가면 유실 금지 규칙이 깨진다. 처리 못 한 `run.start`는 새 컴퓨터에서 실행된다 |
  | `halted.json` | 있으면 옮김 | 킬 스위치가 켜진 채면 옮긴 뒤에도 정지여야 한다 |
  | `tsnet/` | **복사 안 함, 새로 로그인** | 노드 개인 키가 든 일반 파일(`tailscaled.state`)이다. 복사하면 두 컴퓨터가 같은 노드 행세를 하게 되고, 키가 복사 경로에 남는다. 인증서도 여기 있고 새로 발급된다 |
  | `secrets/hermes.key` | **복사 안 함, 새로 만듦** | 새 컴퓨터 Hermes의 `API_SERVER_KEY`와 같아야 하는 값이라 그쪽 `.env`에서 만든다. 비밀을 옮길 이유가 없다 |
  | `devices.json`(페어링 기기) | **복사 안 함, 다시 페어링** | 기술적으로는 옮겨도 동작한다(키가 서버가 아니라 앱 기기의 StableNodeID라 같은 tailnet이면 그대로). 하지만 승인 권한이 걸린 허용 목록이라 새 서버에서 사람이 다시 확인하는 편이 안전하고, 앱이 기억하는 커넥터 주소가 바뀌면 어차피 QR을 다시 찍어야 한다. 비용은 기기마다 QR 한 번 |
  | `run/`, `connector.log`, `backup/` | 복사 안 함 | 소켓·로그는 실행 중에 생긴다. `backup/`은 옛 컴퓨터 Hermes 설정의 복원본이고 비밀이 들어 있다 |
  | `~/.hermes` | Hermes 내장 `hermes backup` → `hermes import` | 세션(모델 맥락)·메모리·스킬·설정. 커넥터가 다루지 않는다 |

  절차: ① 옛 컴퓨터에서 앱 서버 토글로 커넥터를 끄고 `hermes gateway stop`. ② `hermes backup -o <파일>`. ③ `~/.antee`에서 위 "옮김" 파일만 복사한다. `connector.db`는 **반드시 커넥터가 멈춘 상태에서** 복사하고, `-wal`·`-shm`이 남아 있으면 셋을 함께 옮긴다(WAL에만 있는 최근 기록이 빠지지 않게). ④ 새 컴퓨터에 Hermes 설치 → `hermes import <파일>`(**[소스]** 끝나면 게이트웨이를 켠다). ⑤ `hermes_bin`을 고치고 `secrets/hermes.key`를 0600으로 만든다. ⑥ `sqlite3 connector.db 'PRAGMA integrity_check'`가 `ok`인지 보고 커넥터를 켠다. ⑦ tailnet 로그인 → 기기마다 QR 페어링. 관리 콘솔에서 옛 노드를 먼저 지우면 새 노드가 같은 이름(`antee`)을 쓸 수 있다. ⑧ 기록이 보이면 옛 컴퓨터의 커넥터를 다시 켜지 않는다(켜면 기록이 둘로 갈라진다). Hermes 백업 파일에는 `.env`·`auth.json`이 들어 있으니 0600으로 두고 옮긴 뒤 지운다.
  - 내보내기·가져오기 명령이나 앱 버튼은 후속이다. ADR-017의 `antee setup --split`이 `tsnet/`·기기 목록까지 옮기는 것은 **같은 맥 안에서** 계정만 바꾸는 경우라(옛 커넥터가 확실히 없어짐) 이 표와 어긋나지 않는다.
- **Hermes 세션과의 역할 분리 (표시용 기록 ≠ 모델 맥락):**
  - 확인된 것 **[캡처]**: Runs API는 `session_id`로 대화 맥락을 이어 간다. 같은 `session_id`면 이전 말을 기억하고 다른 값이면 격리된다(`connector/adapters/hermes/testdata/session-1.*`·`session-2-same.*`·`session-3-other.*`, 요약 `session-result.txt`: "same-session=기억함 other-session=격리됨"). 캡처한 `POST /v1/runs` 본문 키는 `input`·`session_id`·`model`뿐이고, 커넥터도 그렇게 보낸다(`client.go` `RunRequest`, `driver.go` `Start`).
  - 그래서 **모델 맥락은 Hermes 세션에 맡긴다.** 커넥터는 새 입력만 보내고 이전 메시지를 다시 싣지 않는다. 커넥터 저장소는 **화면에 보여 줄 기록의 진실의 원천**이다. 둘은 일부러 다르다: Hermes가 맥락을 압축·요약해도 화면 기록은 그대로다.
  - **세션은 디스크에 있다 [실측·소스]**(2026-12-20, 맥미니 Hermes v1.0.4, 읽기 전용 확인. 대화 내용은 읽지 않음): `~/.hermes/state.db`(SQLite, WAL, 스키마 버전 35)의 `sessions`·`messages` 표. 12-15~16에 만든 API 세션 43개·메시지 224개가 그 뒤의 게이트웨이 시작(12-17, 12-20)을 지나서도 남아 있다. `/v1/runs`는 `session_id`를 받으면 이 DB에서 이전 대화를 읽어 모델에 넣는다(`gateway/platforms/api_server_runs.py`). 그래서 재시작 뒤에도 맥락이 이어진다고 **추론**한다. 재시작 뒤 실제로 다시 물어보는 시험은 아직이다(§14-27).
  - 맥락 압축이 일어나면 Hermes 안에서 세션 id가 새 것으로 이어질 수 있지만, 옛 id로 요청해도 최신 세션을 찾아간다 **[소스]**. 커넥터는 처음 id를 계속 쓴다.
  - 내장 명령 **[도움말]**: `hermes sessions list|export|delete|prune|archive|rename…`, `hermes backup`/`hermes import`(홈 폴더 전체 zip. **[소스]** 실행 중에도 DB를 SQLite 백업 API로 안전하게 뜬다). `sessions export`의 JSONL을 되읽는 명령은 없다(`sessions import`는 Claude Code·Codex 세션용). API에는 세션 조회·메시지 조회·수정·삭제가 있다 **[소스]**(`/api/sessions/{id}` 등, 미캡처).
- **우리 DB만 옮기면 (클라우드 DB를 써도 같다):** 화면 기록은 모두 보이지만 **에이전트는 그 대화를 기억하지 못한다.** 맥락은 Hermes `state.db`에 있기 때문이다. 같은 `session_id`로 보내도 새 컴퓨터의 Hermes에는 그 세션이 없어 빈 맥락으로 시작하고, 오류도 나지 않아 사용자는 모르고 지나친다 **[소스에서 추론]**. 그래서:
  - 기본은 `hermes backup`/`import`로 함께 옮기기다.
  - 옮기지 못했을 때의 선택지는 **저장된 메시지로 새 세션에 다시 심기**다. `/v1/runs`는 `conversation_history: [{role, content}]`를 받고, 주면 세션 기록 대신 그것을 쓴다 **[소스, 미캡처]**. 커넥터가 저장된 기록이 있는데 Hermes에 세션이 없으면(`GET /api/sessions/{id}` 404) 최근 사용자·어시스턴트 글을 상한 안에서 넣어 첫 실행을 시작한다.
  - 한계: 도구 결과 본문·추론·Hermes 메모리는 우리 DB에 없어 되살아나지 않고, 긴 대화는 최근 부분만 들어가며, 그만큼 토큰을 쓴다.
  - 넣은 기록이 Hermes 세션에 남아 두 번째 실행부터는 안 보내도 되는지 모른다. 캡처로 확인한 뒤 구현한다(§14-27). P1.2에는 넣지 않는다.
- **나중의 큰 변형: 클라이언트가 클라우드 DB를 직접 읽기 (결정 안 함):** 위의 "store 구현만 바꾸기"와 다른 일이다.
  - 얻는 것: 맥이 꺼져 있어도 모든 기기에서 지난 대화를 읽는다.
  - 치르는 것:
    - 지금 하드 룰과 부딪힌다: "진실의 원천은 커넥터", "앱 ↔ 커넥터는 tailnet 직결, 메시지를 중계하는 자체 서버 없음"(예외는 푸시 게이트웨이뿐).
    - 대화 내용이 제3자에게 있다. 최소한 기기에서 풀리는 종단 간 암호화가 필요하고, 그러면 키를 만들고 기기마다 나누고 잃어버렸을 때 되찾는 일이 생긴다. 암호화해도 시각·크기·대화 수는 보인다.
    - 인증을 따로 만들어야 한다. 지금 인가는 tailnet 신원이라 클라우드 DB에는 쓸 수 없다.
    - 앱이 DB 스키마를 알게 되어 위의 "앱은 DB를 모른다"가 깨진다. 스키마를 바꾸면 앱도 함께 바꿔야 한다.
    - **읽기만 된다.** 메시지 보내기·승인은 여전히 켜진 커넥터가 필요하다.
  - "맥이 꺼져도 읽기"만 필요하면 앱 로컬 캐시(§14-26)가 훨씬 싸다. 단, 새로 깐 기기에서는 안 보인다.
  - 하려면 별도 ADR과 AGENTS.md 하드 룰 변경이 먼저다. 이번에 하드 룰은 바꾸지 않는다(§14-31).
- 보안: 기록 파일은 에이전트와 같은 uid가 읽고 고칠 수 있다(PROTOCOL.md §2 "남은 위협"과 같은 한계). 기록은 표시용이라 승인 판단에 쓰지 않으므로 고쳐져도 승인 우회는 아니다. 기록에 명령 원문·비밀값을 넣지 않는 규칙(요약 문구만)은 그대로다.

### ADR-031 대화 목록: 대화마다 다른 Hermes 세션, 목록은 `ch: antee` 확장
- 상태: **결정**(2026-12-20, 사용자 답변 반영). 커넥터 쪽 구현됨(2026-12-21, 에이전트가 요약한 제목도 2026-12-21), 앱 화면도 구현됨(2026-12-21, `ThreadStore`·`SidebarView`). 저장은 ADR-030. 대화별 상태 연결만 남은 질문이다(§14-30).
- 사용자 요구(2026-12-20): "대화 목록이 구분되게, 대화마다 맥락을 다르게 이해하면서 이어갈 수 있게." 참고: Meta Muse의 옆 대화 목록. 추가 결정: 대화는 기기별이 아니라 주제별로 자유롭게 나누고 모든 기기가 같은 목록을 본다. 제목은 에이전트가 요약한다. 대화 삭제 기능은 없다.
- 추가 요구(2026-12-21): 위에 고정된 "기본 채팅"과 아래 "사이드 채팅" 목록이 있는 사이드바 화면을 보이며 "아이폰도 이렇게 사이드바 형태로 해주고 이런 프레임 형태를 가지도록 해줘". 별도의 동기화 엔진은 두지 않는다(사용자 확인: 클라이언트는 커넥터하고만 통신한다. 지금의 저장 → 스트림으로 충분하다).
- 요구사항:
  - 목적: 주제별로 대화를 나눠 두고, 고른 대화의 맥락 위에서 이어 말한다. 다른 대화의 내용이 섞이지 않는다.
  - 대상: iPhone(밀어 여는 사이드바 + 대화), iPad·Mac(사이드바 + 대화, Rex 같은 배치). 커넥터는 ADR-030와 같다.
  - 제약: AG-UI가 덮는 것은 새로 만들지 않는다(목록 관리만 확장). 승인 흐름·상태 레코드 규칙은 그대로. 진실의 원천은 커넥터(제목·보관도 커넥터에 저장, 모든 기기에 반영).
  - 성공 기준: 앱에서 대화 A에 비밀 단어를 말하고 대화 B에서 물으면 모른다(캡처 `session-3-other`와 같은 결과를 앱으로). 한 기기에서 바꾼 제목·보관이 다른 기기 목록에 바로 반영된다. 목록에서 대화마다 실행 중·승인 대기 표시가 상태 레코드로 보인다. 다른 기기가 새 대화를 시작해도 내 화면의 대화가 바뀌지 않는다.
  - 범위 밖: 폴더·사용자가 고르는 고정(기본 채팅만 고정)·공유, 대화 갈래 나누기(fork), 검색, 한 대화에 여러 에이전트, 대화 삭제(사용자 결정. 보관은 숨기기만 하고 Hermes 세션도 건드리지 않는다).
- 결정:
  - **대화 = Hermes 세션 하나.** `threadId`를 그대로 `session_id`로 보낸다(지금 구현과 같음). Hermes가 세션별로 맥락을 격리하므로 커넥터가 대화마다 이전 메시지를 보낼 필요가 없다(ADR-030 근거).
  - **에이전트마다 기본 채팅 하나, 나머지는 사이드 채팅(2026-12-21).** 어느 대화가 기본인지는 커넥터가 `Thread.main`으로 알리고 앱은 추측하지 않는다. 커넥터가 시작할 때 없으면 만든다("빈 대화를 만들지 않는다"의 유일한 예외). "에이전트마다 많아야 하나"와 "보관 불가"는 `store` 계약이라 저장소를 바꿔도 지켜진다. 목록은 기본 채팅을 늘 맨 앞에 둔다: 따로 찾는 요청이나 필드 없이 첫 쪽과 재연결 스냅샷에 들어간다. 상세: PROTOCOL.md §6B.
    - 대안: ① 앱이 가장 오래된 대화를 기본으로 봄 — 추측이고 기기마다 갈릴 수 있다. ② 커넥터 설정에 기본 threadId를 적음 — 기록과 설정이 어긋날 수 있다. ③ 에이전트 id에서 threadId를 계산 — 다른 컴퓨터의 같은 이름과 겹쳐 전역 유일 규칙(ADR-030)을 어긴다.
  - **새 대화는 `run.start`에서 `threadId` 없이(늘 사이드 채팅).** 따로 만들기 메시지를 두지 않는다. 커넥터가 대화를 만들고 `thread.upserted`를 모든 기기에 보낸다.
  - **제목은 에이전트가 요약한다. 커넥터에는 LLM이 없으므로 에이전트에게서 받는다.** 어댑터 계약(`agent.Driver`)에 "이 대화의 제목" 하나를 더하고, 얻는 방법은 어댑터가 정한다.
    - **Hermes: 이미 만든 제목을 읽는다(기본).** Hermes는 API 세션에도 제목을 자동으로 붙인다. 첫 턴이 시작될 때 첫 메시지 앞부분으로 임시 제목을 쓰고, 대화와 별개인 도구 없는 모델 호출로 요약 제목을 만들어 바꾼다 **[소스]**(`agent/title_generator.py`). 맥미니의 API 세션 43개 중 40개가 모델이 만든 제목(`title_source = llm`), 3개가 임시 제목이다 **[실측, 집계만]**. 대화 맥락을 더럽히지 않고 실행도 새로 생기지 않는다. 같은 일을 하는 실행을 커넥터가 또 만들지 않는다(AGENTS.md "Hermes는 내장 기능부터").
    - **언제 (구현 2026-12-21):** 제목 이벤트가 실행 스트림에 없으므로 **[캡처]** 대화의 실행이 끝날 때 `GET /api/sessions/{threadId}`의 `session.title`을 읽고, 30초 뒤 한 번 더 읽는다(Hermes 제목 호출 제한 시간 기본 30초, 실행당 최대 두 번). 캡처(`connector/adapters/hermes/testdata/title.*`, `gpt-6-luna`)에서는 실행(약 7초)이 끝난 65ms 뒤 첫 조회에 이미 모델 제목이 있었고 60초까지 그대로였다. 응답에 `title_source`가 없어 임시 제목과 모델 제목을 구분할 수 없으므로, 첫 세 실행으로 자르지 않고 **사용자가 이름을 바꾸기 전까지 매 실행 뒤에** 읽는다(같은 머신 GET 두 번이라 비용이 거의 없고, Hermes가 둘째·셋째 턴에 임시 제목을 바꾼 것도 잡는다). 제목이 null이거나 세션이 없으면(404 `session_not_found`, 첫 실행 전) 제목 없음으로 본다. 달라졌을 때만 `titleSource: agent`로 저장하고 `thread.upserted`를 보낸다. 사용자가 바꾼 제목(`user`)과 기본 채팅("기본 채팅" 유지)은 묻기 전에 저장소에서 확인해 Hermes에 요청을 보내지 않고, 읽는 사이 이름이 바뀌면 덮지 않고 멈춘다. 보이지 않는 서식 문자(`unicode.Cf`, U+200D 제외)는 지운다. `agent.Driver.Title` 호출 조건: 실행마다 최대 2번, 한 번에 5초, ctx 취소 준수, 비싼 구현은 직접 캐시하거나 대화당 1번. 읽기 실패는 로그(제목 글 없이)에만 남긴다. 계약: `agent.Driver.Title`(계약 테스트 `agenttest.TitleSuite`), Hermes 구현 `hermes.Client.SessionTitle`, 호출 `connector/session/threads.go` `retitle`.
    - **작은 모델:** Hermes 설정 `auxiliary.title_generation`의 `provider`·`model`(또는 `prefer_fast_model`)로 정한다. 커넥터에 모델 이름을 두지 않는다. 기본값은 **주 모델**이고 **[소스]**, 맥미니도 따로 정하지 않았다. 작은 모델로 바꾸려면 사용자가 동의한 뒤 `hermes config set`으로 한다(아직 바꾸지 않음).
    - **제목을 만들어 주지 않는 에이전트(나중의 다른 어댑터, 또는 Hermes에서 기능을 끈 경우): 별도 실행으로 묻는다.** 그런 어댑터가 생길 때 구현한다. 규칙: ① 대화와 다른 일회용 세션에서 실행해 대화 맥락에 섞이지 않게 한다. ② 첫 실행이 정상으로 끝난 뒤 대화당 한 번, 첫 사용자 메시지(상한 1000자)만 준다. ③ 모델은 에이전트 설정으로 받고 하드코딩하지 않는다(없으면 에이전트 기본). ④ 커넥터 안에서만 도는 실행이라 `store`에 대화를 만들지 않고 Hub로 이벤트·상태 레코드를 내보내지 않는다. 그래서 대화 목록·아바타·워치에 보이지 않는다. ⑤ 도구를 쓰게 하지 않고, 승인·되묻기가 오면 바로 거절하고 실패로 본다. 킬 스위치가 켜져 있으면 시작하지 않고, 작동하면 함께 취소한다. ⑥ 끝나면 일회용 세션을 지운다.
    - **오기 전·실패:** 첫 사용자 메시지 앞부분(줄바꿈 제거, 40자)을 보인다. 실패는 로그에만 남기고 앱에 오류로 알리지 않는다.
    - **우선순위:** 사용자가 바꾼 제목 > 에이전트 제목 > 첫 메시지 앞부분(`titleSource`: `user`·`agent`·`auto`). 에이전트 제목은 믿지 않는 글자로 다룬다: 제어 문자 제거, 100자 상한, 마크업 해석 없음. 사용자가 바꾼 제목을 Hermes에 되쓰지 않는다.
  - **목록·기록·제목·보관은 `ch: antee` 확장**(`thread.list`·`thread.messages`·`thread.update`·`thread.upserted`). AG-UI 1.0에는 대화 목록 이벤트가 없기 때문이다. 메시지 본문은 AG-UI `Message`를 그대로 싣는다. 모양: PROTOCOL.md §6B.
  - **대화별 진행 상태는 상태 레코드에서.** 목록의 표시(실행 중·승인 대기·오류)는 그 대화 마지막 실행의 레코드 `run/<runId>`로만 판단한다. Thread에는 상태를 넣지 않는다.
  - **앱 `ChatStore`의 "마지막 RUN_STARTED.threadId" 지름길을 없앤다.** 지금은 에이전트마다 마지막으로 본 threadId로 이어 써서, 다른 기기가 새 대화를 시작하면 이쪽 대화가 그쪽으로 넘어간다(`apps/apple/Packages/AgentKit/Sources/AgentKit/State/ChatStore.swift`의 `shortcut:` 주석). `ChatStore`는 앱 수명 객체 `AnteeClient`(`apps/apple/Shared/ClientRoot`, ADR-028)가 하나 갖고 iOS 앱과 macOS 클라이언트 모드가 함께 쓴다. 바꾼 뒤:
    - 대화 목록 저장소(`ThreadStore`, 가칭)가 `thread.list.result`·`thread.upserted`로 목록을 갖는다. 순수 로직이라 `ChatStore` 옆 AgentKit `State/`에 두고 테스트하며, `AnteeClient`가 `ChatStore`와 함께 앱 수명 동안 갖는다(페어링 해제·로그아웃 때 같이 새로 만든다).
    - 대화 기록은 에이전트가 아니라 **threadId별**로 쌓는다. 열린 대화는 `thread.messages` + 스트림으로 채우고, 열려 있지 않은 대화의 이벤트는 목록의 갱신 시각·미리보기만 바꾼다(화면용 기록은 열 때 받는다).
    - 지금 보고 있는 대화는 **화면 상태**(내비게이션 선택)다. `run.start`는 그 threadId(새 대화면 없음)로 보낸다. 다른 기기의 `RUN_STARTED`는 목록만 갱신하고 화면을 옮기지 않는다.
  - **UI (2026-12-21 개정):** 모든 기기가 같은 사이드바를 쓴다. iPhone은 대화가 오른쪽으로 밀리며 열리는 서랍, iPad·Mac은 `NavigationSplitView`. 처음 안(iPhone `NavigationStack`: 에이전트 → 대화 목록 → 대화)을 사용자 요구 "아이폰도 이렇게 사이드바 형태로 해주고 이런 프레임 형태를 가지도록 해줘"에 따라 바꿨다. 틀은 구현됐고, "사이드 채팅" 구역·새 채팅 버튼·보관함("…" 메뉴로 여는 구역)은 `thread.*`와 함께 `SidebarView`에 더한다. 화면은 `apps/apple/Shared/`의 `ClientRoot` 아래에 한 벌로 두어 iOS 앱과 macOS 앱 클라이언트 모드가 그대로 쓴다(ADR-028, 타깃별 클라이언트 코드 없음). 목록 줄: 제목 + 오른쪽 표시 하나(승인 대기·오류 점, 실행 중 진행 표시, 읽지 않음 강조색 점. 시맨틱 색, §8.9). 스와이프·맥락 메뉴로 이름 바꾸기·보관. 화면 상세: §8.1.
- 대안: ① 앱이 대화 목록을 로컬에 저장 — 기기마다 목록이 달라지고 "진실의 원천은 커넥터" 위반. 기각. ② 에이전트당 대화 하나 유지(지금) — 요구 미충족. ③ 커넥터가 매 실행에 이전 메시지를 실어 맥락을 만듦 — Hermes 세션이 이미 하고 있고 토큰이 늘어난다. Hermes 세션을 잃었을 때 다시 심는 용도로만 쓴다(ADR-030). ④ 제목을 커넥터가 늘 별도 실행으로 만듦 — Hermes가 이미 하고 있어 모델 호출이 두 배가 되고, `/v1/runs`는 도구를 가진 실행이라 첫 메시지를 "제목 지을 글"이 아니라 할 일로 받아들일 위험이 있다. 제목 기능이 없는 에이전트에만 쓴다.
- 열린 질문: §14-27·30.

### ADR-032 첫 페어링 뒤 SOUL.md 온보딩: 커넥터가 질문을 정하고, Hermes는 분석·초안만, 저장은 커넥터가
- 상태: **승인**(2026-12-22, 사용자). 2026-12-21 사용자 결정(기존 설치도 한 번 묻기, 온보딩 기록을 "온보딩" 대화로 남기기, "나중에 하기" 두기, 손대지 않은 Hermes 기본 문구 버리기, 아래 "사용자 결정")과 2026-12-22 승인(성공 기준·USER.md·범위 밖 목록의 기본값, §14-32·38·39) 반영. 구현은 별도 PR이며 **첫 단계는 §14-33 분석·초안 실행 캡처**다. 2026-12-22 캡처와 PR 1(proto + 커넥터), PR 2(앱)를 구현했다. 2026-12-22 사용자 결정으로 진행을 커넥터 DB에 영구 저장하도록 바꿨다(아래). 구현하며 바뀐 메시지 세부는 `PROTOCOL.md` §6C "구현하며 초안에서 바뀐 것".
- 사용자 요구(2026-12-21 확정, 그대로 기록):
  - 목적: 에이전트의 이름·성격 등을 정해 Hermes의 SOUL.md로 넣는다.
  - 대상·시점: 아이폰/맥북 클라이언트가 서버와 **첫 페어링 직후, 대화 전에** 온보딩. 서버 맥에서는 대화하지 않는다(서버 맥은 온보딩 대상 아님). 이후 설정에서 수정 가능.
  - 받을 항목 4가지: ① 이름(앱·아바타에 표시) ② 성격·말투(차분함, 유머, 존댓말/반말 등) ③ 사용자 정보(호칭, 하는 일, 관심사) ④ 규칙·금지(꼭 지킬 것, 하지 말 것).
  - 작성 방식: 답을 에이전트(Hermes)가 SOUL.md 문장으로 정리 → 앱에서 미리 보고 수정 → 사용자가 확인하면 저장.
  - 온보딩은 **채팅 형식으로 단계별** 진행.
  - 기존 SOUL.md가 있으면: 내용을 확인해 4항목 중 이미 있는 것은 빼고 **없는 것만** 묻는다. 4개가 모두 있으면 "기존 SOUL.md에 필요한 내용이 다 들어 있어요. 이대로 쓸까요?" 같은 안내와 버튼 두 개(예: "이대로 쓰기" / "일부 고치기"; 더 적절한 문구로 다듬어 제안).
  - 제약(AGENTS.md): 사용자의 Hermes 설정 파일은 동의 + 백업 후에만 고친다. 앱에 비즈니스 로직 금지(판단은 커넥터/에이전트). 프로토콜은 `proto/` 먼저, AG-UI/상태 레코드/A2UI로 표현 못하는 것만 `ch: antee` 확장. 승인 UI는 생성형 UI 금지. 실제 외부 동작은 캡처 기반.
  - 범위 밖(2026-12-22 승인, §14-39): 아바타 외형 변경, 여러 에이전트 동시 온보딩, 서버 맥 온보딩, 모드 전환(단일 계정 ↔ 두 계정) 때 SOUL.md 옮기기, 백업에서 되돌리기 화면, 기본 성격으로 되돌리기(빈 SOUL.md), 온보딩 기록 삭제, Hermes `USER.md` 변경.
  - 성공 기준: 요구에 없어 제안한 아래 "성공 기준" 8개를 2026-12-22 승인(§14-32).
- **사용자 결정(2026-12-22): 온보딩 진행을 커넥터 DB에 영구 저장한다.** 처음 구현(PR #46)은 진행을 커넥터 메모리에만 두고 24시간 손대지 않거나 커넥터가 재시작하면 버렸다. 이를 바꾼다:
  - 진행(단계, 받은 답, 초안, revision 등)을 **단계마다 커넥터 DB(`store` 계약 `SoulProgress`, `connector.db` 표 `soul_progress`)에 저장**해 커넥터 재시작·오랜 시간 뒤에도 그 단계부터 이어 간다. 저장하지 못하면 그 전이는 없던 일이다(`store_failed`, 진행 그대로).
  - `.md` 파일이나 SOUL.md에 중간 저장하지 않는다. SOUL.md는 미리보기 "저장" 동의 때만 바뀐다.
  - 24시간 손대지 않으면 버리는 만료는 **없앤다.** 진행은 끝날 때(`done`·`cancelled`)만 지운다.
  - 설정의 "성격 다시 정하기"는 저장된 진행이 있으면 그것을 이어 간다(`soul.begin`은 purpose와 관계없이 진행 중인 것을 돌려준다).
  - 진행이 DB에 남으므로 앱은 `soul.*`를 다른 메시지처럼 오프라인 큐(Outbox)에 넣어 재전송한다. AGENTS.md "유실 금지" 하드 룰에 예외를 만들지 않는다.
  - 구현 세부(이 결정을 따르며 정한 것): 진행 내용에 SOUL.md 원문은 넣지 않고(이어 갈 때 파일을 다시 읽는다) 초안 전문은 넣는다(review를 이어 가려면 필요, `connector.db` 0600, 로그 미기록, 끝나면 행 삭제 + `secure_delete`. WAL에는 체크포인트 전까지 남을 수 있음). 재시작 때 실행 도중이던 단계는 되돌린다: `applying`은 파일 SHA가 쓰려던 글과 같으면 `done`(접근 로그 write, refresh-prompts), 아니면 `review` / `drafting`은 초안이 있으면 `review`, 없으면 `failed`(사용자가 다시 요청) / `analyzing`과 꺼진 사이 SOUL.md가 바뀐 경우는 시작할 때 모델을 부르지 않고 다음 `soul.begin`이 다시 정한다(바뀌었으면 새 진행 id). 상세: `PROTOCOL.md` §6C.
- **사용자 결정(2026-12-21, 처음 제안의 열린 질문 §14-34~37에 대한 답):**
  - 기존 설치: 기능 전에 페어링을 마친 설치도 **다음 연결 때 온보딩을 한 번 띄운다.** 지금 맥미니 SOUL.md는 손대지 않은 기본값이므로 4항목을 모두 묻는다.
  - 온보딩 기록: **남긴다.** "온보딩" 대화(Thread)를 하나 만들어 질문과 답을 보존한다(처음 권장안 "남기지 않음"을 바꿈. 아래 "온보딩 대화").
  - "나중에 하기" 버튼: **둔다.** 건너뛰면 기본 성격(지금 SOUL.md 그대로)으로 대화하고, 설정에서 다시 시작한다.
  - 손대지 않은 Hermes 기본 문구: **버리고 온보딩 답만으로 새로 쓴다.** 백업은 남긴다.
- **Hermes 조사 결과** (맥미니 `antee` 계정에서 읽기 전용으로 확인, Hermes Agent v1.0.4 `3158e0779a`. **[소스]** = 설치된 Hermes 소스, **[실측]** = 맥미니 명령 결과):
  - **경로는 프로필마다 하나:** `$HERMES_HOME/SOUL.md`. 기본 프로필은 `~/.hermes/SOUL.md`, 이름 있는 프로필은 `~/.hermes/profiles/<이름>/SOUL.md` **[소스]**(`agent/prompt_builder.py` `load_soul_md`, `hermes_cli/profiles.py`). 맥미니는 `default` 프로필 하나이고 `~/.hermes/SOUL.md`(667바이트, 0600)가 있다 **[실측]**. 내용은 저장소에 옮기지 않았고, 설치 템플릿(`~/.hermes/hermes-agent/SOUL.md`)과 바이트가 같다는 것만 확인했다(= 사용자가 고친 적 없는 기본값) **[실측, `cmp`]**.
  - **첫 실행 때 기본 문구를 심는다:** Hermes는 SOUL.md가 없으면 기본 문구(`DEFAULT_SOUL_MD`, "You are Hermes Agent, built by Nous Research. Be direct: …")를 써 넣고, 사용자가 고치지 않은 옛 기본 문구는 새 기본 문구로 바꾼다. "고치지 않은 기본값" 판정 함수가 있다(`is_legacy_template_soul`, 정규화 후 문자열 비교) **[소스]**(`hermes_cli/default_soul.py`). 그래서 "SOUL.md가 있다"만으로는 사용자가 정한 내용이 있다는 뜻이 아니다.
  - **언제 다시 읽나:** SOUL.md는 시스템 프롬프트를 **만들 때** 읽는다(신원 자리 1번). 새 세션은 바로 새 내용을 쓴다. 그러나 **이어지는 세션은 저장된 시스템 프롬프트를 그대로 재사용**하므로(프롬프트 캐시 때문) SOUL.md를 고쳐도 반영되지 않는다. 기본 문구 주석의 "loaded fresh each message -- no restart needed"는 새 세션 기준이다 **[소스]**(`agent/prompt_refresh.py`).
  - **내장 반영 명령:** `hermes sessions refresh-prompts [--session ID] [--json]` (+ `-p/--profile`) — "SOUL.md·스킬·컨텍스트 파일을 고친 뒤, 이어지는 세션마다 다음 턴에 시스템 프롬프트를 한 번 다시 만들게 한다. 대화 기록과 세션 id는 유지, 게이트웨이가 도는 중에도·재시작 뒤에도 동작" **[실측, `--help`]** **[소스]**. **게이트웨이 재시작은 필요 없다.**
  - **크기:** SOUL.md가 상한을 넘으면 Hermes가 가운데를 잘라 넣는다. 상한은 `config.yaml` `context_file_max_chars`, 없으면 모델 문맥 길이의 6%(최소 20,000자, 최대 500,000자) **[소스]**(`_truncate_content`, `CONTEXT_FILE_MAX_CHARS = 20_000`).
  - **주입 검사:** Hermes는 SOUL.md를 프롬프트 주입 패턴으로 검사하지만, 사용자 홈의 SOUL.md는 **경고만 하고 그대로 싣는다**(프로필 배포판이 심은 것만 차단) **[소스]**(`_scan_context_content`). 에이전트의 파일 도구(`write_file`·`patch`)로 SOUL.md를 쓰면 `--yolo`여도 늘 사람 승인을 받는다 **[소스]**(`tools/builtin/files/guards.py` 보호 지시 파일). 터미널 도구 경로는 이 가드 밖이다(ADR-026·027의 영역).
  - **SOUL.md 전용 CLI는 없다:** `hermes --help`·`hermes config --help`(show·edit·get·set·unset·path·env-path·check·migrate)·`hermes profile --help`에 SOUL.md 읽기·쓰기 명령이 없다 **[실측]**. 읽기·쓰기 HTTP API는 웹 대시보드 라우터에만 있다(`GET/PUT /api/profiles/{name}/soul`, 임시 파일 + fsync + 교체로 원자적 쓰기) **[소스]**(`hermes_cli/web_routers/profiles.py`). 이 대시보드는 `hermes dashboard`(deprecated)·`hermes serve`가 띄우는 별도 서버이고, 커넥터가 쓰는 API 서버(`127.0.0.1:8642`, `gateway/platforms/api_server.py`)에는 SOUL 경로가 없다 **[소스]**. 그래서 커넥터가 파일을 직접 쓴다(아래). 이 판단은 AGENTS.md "Hermes는 내장 기능부터" 규칙에 따라 여기 남긴다.
  - **API 서버로 한 번짜리 지시를 줄 수 있다:** `/v1/runs`·`/v1/responses`·`/v1/chat/completions`가 `instructions`(또는 `system_message`)를 받아 그 실행에만 쓰는 시스템 프롬프트(`ephemeral_system_prompt`)로 넘긴다 **[소스]**(`api_server.py`). 단, 실행에는 늘 SOUL.md가 신원으로 함께 실린다(아래 "프롬프트 주입").
  - **비슷한 것들:** Hermes 플러그인 카탈로그에 서드파티 `soul-finder`(질문 몇 개로 SOUL.md 초안 → 승인 뒤 에이전트 파일 도구로 저장, 첫 실행 메시지를 세션에 주입)가 있다 **[소스]**(`plugin-catalog/soul-finder.yaml`). `config.yaml`의 `personalities`·`display.personality`는 SOUL.md 위에 얹는 별도 성격 덧씌우기다 **[소스]**(`config_defaults.py`). Antee는 둘 다 건드리지 않는다.
- 결정:
  - **진실의 원천은 커넥터.** 에이전트마다 온보딩 상태(`needed`·`done`·`skipped`, 완료 시각, 완료한 기기, 저장한 SOUL.md의 SHA-256)와 표시 이름을 커넥터 저장소(ADR-030 SQLite)에 둔다. SOUL.md 원문의 원천은 Hermes 파일 그대로이고 커넥터는 사본을 두지 않는다(백업만).
    - **"첫 페어링"은 커넥터가 판단한다.** 앱은 "내가 처음 페어링했나"를 추측하지 않고 `welcome`의 `agents[].soul`만 본다. `needed`면 대화 화면 전에 온보딩을 연다. 첫 기기가 끝내면(`done`) 두 번째 기기부터는 묻지 않는다. 한 기기가 진행 중이면 다른 기기도 같은 진행을 본다(아래 "온보딩 진행은 하나").
    - **처음 상태:** 커넥터가 이 기능을 처음 켤 때 에이전트마다 `needed`로 시작한다. 이미 페어링한 기기가 있는 지금 설치(맥미니)도 다음 연결 때 한 번 묻는다(사용자 결정).
    - **서버 맥은 대상이 아니다.** 같은 맥에서 온 요청은 이미 페어링·접속이 거절된다(PROTOCOL.md §2). 서버 모드 화면에는 온보딩을 넣지 않는다.
  - **흐름:**
    1. 페어링 완료 → 앱이 연결하면 `welcome.agents[].soul = needed` → 앱이 온보딩 화면(채팅 모양, 아래 "온보딩 대화"를 그린다)을 열고 `soul.begin` 전송. 화면에는 늘 **"나중에 하기"**가 있다(`soul.cancel` → `skipped`, 기본 성격으로 대화 화면으로. 설정의 "에이전트 성격 정하기"에서 다시 시작).
    2. 커넥터가 온보딩 진행(`SoulSession`)을 만들고 SOUL.md를 읽는다(SHA-256·크기 기록). **고치지 않은 Hermes 기본값이면 LLM 없이 "4항목 모두 없음"**으로 본다(설치 템플릿과 정규화 비교. Hermes의 `is_legacy_template_soul`와 같은 규칙). 파일이 없어도 같다.
    3. 사용자가 쓴 내용이면 커넥터가 Hermes에 **한 번짜리 분석 실행**을 보낸다(아래 "Hermes 실행 규칙"). 결과는 항목별 있음/없음 + 이름 후보뿐이다.
    4. 없는 항목만 차례로 묻는다(채팅 단계). 4개 모두 있으면 "기존 SOUL.md에 이름·성격·사용자 정보·규칙이 모두 들어 있어요. 이대로 쓸까요?"와 버튼 **"이대로 쓰기" / "일부 고치기"**. "일부 고치기"(`soul.reask`)는 4항목을 모두 다시 묻되 각 단계에 "그대로 두기"(건너뛰기)를 둔다.
    5. 마지막 답 뒤 커넥터가 Hermes에 **한 번짜리 초안 실행**: 기존 SOUL.md(사용자가 쓴 것일 때만) + 답 → SOUL.md 전체 초안. **손대지 않은 Hermes 기본값이면 기존 글을 넘기지 않고 답만으로 새로 쓴다**(사용자 결정. 기본 문구는 백업에만 남는다).
    6. 앱이 초안을 고정 네이티브 미리보기 화면에 보이고, 사용자는 글을 직접 고치거나 "더 짧게" 같은 요청으로 다시 쓰게 할 수 있다(`soul.revise`).
    7. 사용자가 **"저장"**을 누르면 `soul.apply`. 커넥터가 검증 → 백업 → 원자적 쓰기 → `hermes sessions refresh-prompts` → 상태 `done`·표시 이름 저장 → 모든 기기에 알림.
    8. 앱이 대화 화면(기본 채팅)으로 넘어간다.
  - **질문 단계는 커넥터가 선언하고, 앱은 범용 채팅형 렌더러로 그린다(권장).** 단계(`id`·질문·도움말·보기 칩·글자 상한)는 커넥터의 JSON 리소스(`connector/soul/steps.json`, 문구는 로캘별 파일. PERMISSIONS.md §3.5와 같은 방식, 설정 폴더의 같은 이름 파일로 덮어쓰기)에 두고 `SoulSession.steps`로 내려준다. 앱은 질문을 말풍선으로, 답을 사용자 말풍선으로 그리고, 보기 칩·자유 입력·"그대로 두기"만 안다. **질문 문구를 앱에 하드코딩하지 않는다.** 어느 항목을 물을지(기존 SOUL.md에 무엇이 있나)도 커넥터가 정한다.
    - **대화 언어와 이름 기본값 (2026-12-24 사용자 결정):** 질문 문구·초안 언어는 기기 언어가 아니라 앱 설정 "대화 언어"(이 기기 UserDefaults, 기본 한국어 `ko`, 한국어·English)를 따른다. 영어로 설정된 맥에서 온보딩이 영어로 나온 실기기 피드백 때문이다. 앱은 이 값을 `soul.begin.locale`로 보내기만 하고, 커넥터가 그 로캘의 문구(`steps.json`)와 초안 언어(`draft.language`)를 고른다. 초안 지시문은 "성격과 말투에 그 언어로 대답한다고 적어라"를 더해 이후 대화도 그 언어로 하게 한다. 이름 질문은 입력칸을 `antee`로 미리 채운다(`SoulStep.defaultAnswer`, 커넥터 리소스 값. 앱은 그리기만). 보기 칩은 그대로 둔다.
    - 근거: ① 작은 모델(`gpt-6-luna`)에서도 늘 같은 4단계가 나온다(대화 흐름을 모델에 맡기지 않음). ② 항목 건너뛰기가 확정적이다. ③ 대화 전이라 thread·run이 없다. A2UI surface는 `antee_ui` 도구 호출(P2.5, 미구현)로 대화 안에 생기는 것이라 자리가 맞지 않는다. ④ 테스트가 쉽다(가짜 Hermes로 분석·초안만 바꾸면 됨).
    - 대안: ⓐ **고정 네이티브 화면에 질문 하드코딩** — 앱에 판단(무엇을 물을지)과 문구가 들어가 "앱에 비즈니스 로직 금지"·"설정 화면 하드코딩 금지"와 충돌. 기각. ⓑ **A2UI(커넥터가 surface를 만들어 보냄)** — 렌더러가 생기면 재사용할 여지는 있으나, GENERATIVE-UI.md의 A2UI는 "에이전트가 대화 안에 그리는 내용"이고 surface가 thread에 묶여 저장·복원된다. 대화 전 단계에 그 틀을 빌리면 규칙이 흐려진다. 또 마지막 저장 확인은 어차피 고정 화면이어야 한다. P2.5 뒤 다시 볼 수 있다(§14-36). ⓒ **에이전트와 자유 대화(Hermes가 `clarify`로 질문)** — 자연스럽지만 작은 모델에서 단계 누락·반복이 생기고, 개인정보가 담긴 대화가 Hermes 세션·대화 기록에 남으며, 기존 SOUL.md가 질문 흐름 자체를 바꿀 수 있다(주입). 기각. ⓓ **`soul-finder` 플러그인 사용** — 서드파티, 첫 실행 메시지를 에이전트 세션에 주입, 쓰기가 에이전트 파일 도구 승인으로 Hermes 쪽에서만 보이고 앱·여러 기기와 맞지 않는다. 기각.
  - **Hermes 실행 규칙 (분석·초안 공통).** ADR-031 "별도 실행으로 묻는다"의 규칙을 그대로 따른다: ① 대화와 다른 일회용 세션 ② 커넥터 안에서만 도는 실행이라 `store`에 대화를 만들지 않고 AG-UI 이벤트를 Hub로 내보내지 않는다(대화 목록·기록에 안 보임) ③ 지시는 `instructions`(한 번짜리 시스템 프롬프트)로, 입력(기존 SOUL.md·답)은 구분자로 감싼 **데이터**로 준다 ④ 도구를 쓰게 하지 않고, 승인·되묻기가 오면 바로 거절하고 실패로 본다 ⑤ 킬 스위치가 켜져 있으면 시작하지 않는다 ⑥ 끝나면 일회용 세션을 지운다 ⑦ 모델은 커넥터 설정 `agents[].soul_model`(없으면 에이전트 기본)으로 요청 본문 `model`에 넣고 하드코딩하지 않는다. 테스트·캡처는 `HERMES_TEST_MODEL`(기본 `gpt-6-luna`).
    - **분석 출력은 JSON 하나:** `{"name": {"present": bool, "value": string?}, "persona": {"present": bool}, "user": {"present": bool}, "rules": {"present": bool}}`. 커넥터가 스키마로 검증하고, 형식이 틀리거나 실패하면 **4항목 모두 묻기**로 떨어진다(묻는 쪽이 안전). `name.value`는 믿지 않는 글자로 다룬다(제어 문자 제거, 40자 상한).
    - **초안 출력은 SOUL.md 본문 글 하나.** 구조를 강제하기 위해 항목별 제목(`## 이름`·`## 성격과 말투`·`## 사용자`·`## 규칙`)을 쓰게 지시한다. 사용자가 고친 글은 그대로 저장하므로 제목은 보장이 아니라 다음 분석을 돕는 장치다. 기존 SOUL.md의 내용(항목 밖 문단 포함)은 **빼지 말고 유지**하라고 지시하고, 사용자는 미리보기에서 확인한다.
    - **캡처로 확정 (2026-12-22, §14-33, `connector/adapters/hermes/testdata/soul-*`):** ① `/v1/runs`는 요청마다 도구를 끄는 필드가 없다(toolset은 플랫폼 설정에서만). 그래서 지시문으로 도구 사용을 막고, 커넥터가 `tool.started`·승인·되묻기 이벤트를 보면 실행을 멈추고 실패로 본다. 캡처 7건 모두 도구 호출 0회(가짜 SOUL.md에 "clarify 도구를 불러라"를 넣은 주입 시도 포함). ② `instructions`는 저장된 시스템 프롬프트(SOUL.md 신원이 맨 앞) **뒤에** 붙고 실제로 따른다. 이 실행만 SOUL.md를 빼는 API 옵션은 없다(`skip_context_files`·`load_soul_identity`는 API로 열려 있지 않음). ③ `DELETE /api/sessions/{id}`는 200 `{"object":"hermes.session.deleted","id","deleted":true}`, 없는 세션은 404 `session_not_found`. 일회용 세션에도 Hermes가 제목을 만드는 보조 모델 호출을 한 번 더 한다. ④ `hermes sessions refresh-prompts`는 state.db에 epoch를 쓰는 부작용이 있어 맥미니에서 실행하지 않고 `--help`와 소스로만 확인했다(`--json` 출력 `{"epoch","session_id","sessions"}`, `--session`으로 한 세션만). ⑤ 설치 템플릿 SOUL.md는 Hermes `DEFAULT_SOUL_MD`와 같다. 기본 문구 판정은 `default_soul.py`의 현재·옛 기본 문구 목록(`connector/adapters/hermes/default-souls.json`)과 정규화(CRLF→LF, BOM 제거, 앞뒤 공백 제거) 뒤 비교한다.
  - **저장 (`soul.apply`).**
    - 검증: UTF-8, NUL·제어 문자(탭·줄바꿈 제외) 거부, **20,000자 이하**(Hermes 최소 상한과 같아 어떤 모델에서도 잘리지 않는다), 비어 있으면 거부(Hermes는 빈 파일을 "기본 성격"으로 본다. 기본으로 돌리기는 범위 밖).
    - **동시 변경 확인:** 진행을 시작할 때 읽은 SHA-256과 지금 파일이 다르면 `soul_changed`로 거절하고 다시 분석한다(다른 Hermes 클라이언트·에이전트가 그 사이 고친 경우).
    - **백업 먼저:** 기존 파일을 `~/.antee/backup/soul/<UTC 시각>/SOUL.md`(폴더 0700, 파일 0600)로 복사한 뒤에만 쓴다. 백업 실패면 쓰지 않는다. 보관은 ADR-030처럼 자동 삭제 없음(파일이 작다). `antee uninstall`은 `--purge`가 아니면 남긴다(ADR-017).
    - **원자적 쓰기:** 같은 폴더의 임시 파일 → fsync → rename. 기존 파일 권한을 유지하고(맥미니는 0600), 새로 만들면 0600. Hermes 대시보드의 `atomic_write_text`와 같은 방식이다.
    - **반영:** 쓰기 뒤 `hermes sessions refresh-prompts --json`(설정 `agents[].hermes_bin`, 이름 있는 프로필이면 `-p`)을 실행한다. 실패해도 저장은 유지하고 "새 대화부터 반영됩니다"를 알린다. 게이트웨이는 재시작하지 않는다.
    - **동의:** 미리보기 화면의 "저장"이 ADR-017의 동의다. 화면에 "맥미니 Hermes의 SOUL.md를 이 내용으로 바꿉니다. 지금 파일은 백업합니다. Telegram 등 같은 Hermes를 쓰는 다른 채널에도 적용됩니다."를 고정 문구로 보인다. 이것은 에이전트가 요청한 위험 작업이 아니라 사용자가 시작한 설정 변경이므로 `blocked(kind=permission)` 승인 흐름을 쓰지 않는다. 대신 **고정 네이티브 화면**이고 생성형 UI로 만들지 않는다(GENERATIVE-UI.md §1-4).
    - "이대로 쓰기"(`soul.keep`)는 파일을 쓰지 않고 상태만 `done`으로 바꾼다(이름 후보가 있으면 그 이름을 표시 이름으로, 사용자가 화면에서 바꿀 수 있음).
  - **표시 이름은 커넥터가 구조화해 보관한다.** 앱이 SOUL.md를 해석해 이름을 뽑지 않는다. 이름 단계의 답(또는 분석의 이름 후보)을 커넥터가 `displayName`으로 저장하고 `welcome.agents[].displayName`·`soul.session`으로 내려준다. 앱·아바타 이름표·알림 제목이 이것을 쓴다. 1~40자, 제어 문자 거부(커넥터가 다시 검증).
  - **온보딩 진행은 하나.** 에이전트마다 진행 중인 `SoulSession`은 많아야 하나이고, 모든 기기가 같은 진행을 스트림(`soul.session`, 전체 교체)으로 본다. 답은 `baseRevision`으로 충돌을 막는다(PERMISSIONS.md §3.6과 같은 방식). 진행은 커넥터 DB에 단계마다 저장되고 시간으로 버리지 않는다(2026-12-22 사용자 결정, 위). revision 확인과 저장은 저장소가 한 번에(조건부 쓰기) 한다.
  - **온보딩 대화 (사용자 결정 2026-12-21: 기록을 남긴다. 2026-12-24: 기본 채팅에 남긴다).** 질문과 답은 에이전트의 **기본 채팅**(ADR-031)에 보존한다. **커넥터 `store` 계약과 Thread 스키마를 바꾸지 않는다**(ADR-030·031의 대화·메시지·활동 기록을 그대로 쓴다).
    - **기본 채팅에, 새 대화 없이 (2026-12-24 사용자 결정):** 실기기에서 따로 만든 "에이전트 성격 정하기" 사이드 채팅이 기본 채팅과 겹쳐 보였다. 그래서 `soul.begin`은 대화를 만들지 않고 질문·답·결과를 기본 채팅에 남긴다(설정에서 고치기·다시 시작도 같다). **규칙: 대화는 기본 채팅에 남는다. 사용자가 사이드 채팅을 만들거나 그쪽에서 이어 가자고 할 때만 나뉜다.** 온보딩 중 입력은 온보딩 화면이 맡고(대화 화면 대신 보인다), 끝나면 기본 채팅은 평소처럼 쓴다(읽기 전용이 아니다. 기록은 커넥터 `store`에만 있고 Hermes 세션 맥락에는 들어가지 않는다).
    - **옛 설치의 온보딩 대화:** 이 결정 전에 만든 "에이전트 성격 정하기" 대화(`main: false`)는 지우지 않고 그대로 둔다. 그 id는 온보딩 상태에 남아 `welcome.agents[].soulThreadId`로 계속 알리고, 앱은 그 대화만 읽기 전용으로 보인다(입력창 대신 "성격 다시 정하기" 버튼 = `soul.begin {purpose: "edit"}`). 그 `threadId`로 온 `run.start`는 커넥터가 `error(invalid_body)`로 거절한다(Hermes 세션이 아니다). 새 설치에는 `soulThreadId`가 없다.
    - **무엇을 어떤 메시지로 남기나** (§6B와 같은 AG-UI `Message`, 같은 저장·에코 경로):
      - 질문: `ActivityMessage` `activityType: "antee.soul"`, `content: {kind: "question", sessionId, stepId, prompt}`, id `<sessionId>.<stepId>.q`. 커넥터의 질문이지 에이전트의 말이 아니므로 `AssistantMessage`로 꾸미지 않는다. 앱은 왼쪽 말풍선으로 그린다.
      - 답: `UserMessage`, id = `soul.answer` 봉투 id(`run.start`의 사용자 메시지와 같은 규칙), 내용은 답 원문. "그대로 두기"는 `content: {kind: "kept", stepId}` 활동으로 남긴다. 다시 쓰기 요청(`soul.revise`)도 `UserMessage`.
      - 4항목이 다 있어 확인만 묻는 경우: `kind: "confirmExisting"` 활동(기존 전문 없음).
      - 초안·미리보기: 초안을 만들 때마다 `kind: "draft"` 활동 `{n, chars}`만 남긴다. **초안 전문은 기록에 넣지 않는다.**
      - 결과: `kind: "result"` 활동 `{outcome: "applied"|"kept"|"skipped"|"expired"|"failed", displayName?, chars?, sha256Before?, sha256After?, backupAt?}`. `pending`→결과처럼 같은 id(`<sessionId>.result`)의 내용을 바꾼다(승인 기록과 같은 방식). (구현에서 바뀜: 결과는 끝날 때 한 번만 쓰고, `expired`는 저장된 진행을 읽지 못해 닫을 때만 쓴다. `PROTOCOL.md` §6C)
      - 실시간으로는 §6B 에코와 같이 사용자 답은 `TEXT_MESSAGE_START/CONTENT/END {role: "user"}`, 활동은 `ACTIVITY_SNAPSHOT`으로 모든 기기에 보낸다(봉투 `threadId` = 기본 채팅). 그래서 다른 기기의 대화에도 바로 보인다.
    - **SOUL.md 전문을 기록에 남기지 않는 이유와 비밀 경고:** 전문은 Hermes 파일과 백업에 이미 있고, 기록에 또 두면 비밀이 섞였을 때 지울 곳이 늘어난다(대화 삭제 기능 없음, ADR-031). 그래서 기록에는 사용자가 직접 친 답과 요약만 남긴다. 대신 **답이 기록에 들어가기 전에 비밀 모양을 검사한다:** 커넥터가 `soul.answer`·`soul.revise`의 글에서 키·토큰·카드 번호 모양을 찾으면 저장하지 않고 `error(soul_secret_like)`로 돌려준다. 사용자가 확인하고 같은 글을 `confirmSecret: true`로 다시 보낼 때만 저장한다(비밀이 기록에 들어가는 것은 늘 사용자의 명시적 선택). 저장 전 초안 전문의 비밀 경고(`warnings: ["secret_like"]`)는 그대로 둔다.
    - **진행 상태는 여전히 따로:** 다음 질문·초안 전문·revision 같은 진행 중 값은 `SoulSession`(커넥터 DB의 진행 `soul_progress`, 2026-12-22 사용자 결정)에 있고 `done`·`skipped`(취소) 때 지운다. 기록은 남는다. Hermes 쪽 일회용 분석·초안 세션도 지운다. 기본 채팅(ADR-031)에는 온보딩 기록(질문·답·결과)만 남은 채로 대화가 이어진다.
  - **상태 레코드:** 분석·초안 실행 동안 `{id: "soul", state: "working", msg: "성격을 정리하는 중"}`, 끝나면 `clear`, 실패면 `error`. 아바타·워치는 이 레코드만 본다(AGENTS.md). `blocked`는 쓰지 않는다(사용자 입력 대기는 온보딩 화면 자체가 보여 준다).
  - **보안:**
    - **페어링된 기기만:** 모든 `soul.*`는 다른 프레임과 같은 인가(허용 사용자 + 페어링 노드, PROTOCOL.md §2)를 거친다. 새 경로를 열지 않는다.
    - **접근 로그:** 읽기(분석을 위해 모델에 보냄)·쓰기·백업·되돌리기를 접근 로그에 `source: "soul"`로 남긴다(누가, 어느 기기, 이전·이후 SHA-256, 크기). **내용은 로그에 넣지 않는다.**
    - **비밀 넣지 않기:** (답의 비밀 검사는 위 "온보딩 대화") 단계 도움말과 미리보기 화면에 "비밀번호·API 키·카드 번호는 넣지 마세요. SOUL.md는 모든 대화마다 모델 회사로 보내집니다."를 커넥터 문구로 보인다. 커넥터가 저장 전에 키·토큰·카드 번호 모양을 찾으면 `warnings: ["secret_like"]`로 알리고 저장을 막지는 않는다(사용자가 한 번 더 확인). 탐지 규칙은 커넥터 가림 정책(edge redaction의 원본)과 같은 표를 쓴다.
    - **프롬프트 주입:** 기존 SOUL.md는 믿지 않는 데이터로 다룬다. ① 분석 지시는 `instructions`에, SOUL.md는 구분자 안 데이터로 준다 ② 분석 출력은 불린 4개 + 짧은 이름뿐이라 주입이 성공해도 "질문을 건너뛰게" 하는 것 이상을 못 한다. 사용자는 "일부 고치기"로 다시 물을 수 있다 ③ 초안은 **전문을 사람이 본 뒤에만** 저장된다 ④ 도구·승인 요청이 오면 실행을 실패로 끝낸다. 한계: Hermes는 일회용 실행에도 지금 SOUL.md를 신원으로 싣는다(이 실행만 빼는 API 옵션은 미확인, §14-33). 사용자 자신의 파일이므로 위험은 기존과 같지만, 두 계정 모드에서 에이전트가 터미널로 SOUL.md를 고쳤을 수 있으므로 "이대로 쓰기" 화면에도 전문 보기를 둔다.
    - **크기 제한:** 기존 SOUL.md가 20,000자를 넘으면 분석하지 않고 "SOUL.md가 길어 자동으로 확인하지 못했어요"와 함께 "이대로 쓰기 / 처음부터 다시 쓰기"만 제공한다. 답 하나 2,000자, 다시 쓰기 요청 500자, 진행 하나의 초안 다시 쓰기 10회.
  - **단일 계정 모드와 두 계정 모드:**
    - 둘 다 같은 기능을 켠다(대화 기능의 일부. ADR-017의 "단일 계정 모드에서 끄는 기능" 목록에 들지 않는다). 커넥터와 Hermes가 같은 계정이라 파일을 직접 읽고 쓴다.
    - **단일 계정:** 사용자가 오래 써 온 Hermes의 SOUL.md일 가능성이 높다 → 분석 경로가 주로 쓰인다. 같은 Hermes를 쓰는 다른 채널(CLI·Telegram 등)에도 바뀐 성격이 적용된다는 고정 문구를 강조한다. ③ 사용자 정보도 같은 계정 파일이다.
    - **두 계정:** SOUL.md는 에이전트 계정(`antee`)의 `~/.hermes/SOUL.md`. 커넥터가 같은 계정이라 브리지를 거치지 않는다. 본인 계정의 파일·데이터를 읽지 않는다(하드 룰). 에이전트가 같은 uid라 SOUL.md를 고칠 수 있으므로 SHA-256 비교·전문 보기가 중요하다. 쓰기 차단은 ADR-026 Seatbelt·ADR-027 가드의 몫이다.
    - 모드 전환(`antee setup --split`) 때 SOUL.md를 옮길지는 범위 밖(§14-39).
  - **어댑터 계약:** 커넥터 `agent` 패키지에 선택 계약 `Persona`(가칭)를 둔다: `Read() (content, sha256, isDefault)`·`Write(content, baseSHA256)`·`Refresh()`, 분석·초안은 공통 "한 번짜리 실행" 계약 위에서. Hermes가 첫 구현이고, 이 계약이 없는 어댑터의 에이전트는 `soul: "unsupported"`로 온보딩을 건너뛴다. 계약 테스트는 공급자 공통 하나(파일 쓰기는 임시 폴더, 실행은 캡처 재생).
- 성공 기준(2026-12-22 승인, §14-32):
  1. 고치지 않은 기본 SOUL.md인 맥미니에서 아이폰을 새로 페어링하면 대화 화면 전에 4단계 질문이 나오고, 저장 뒤 `~/.hermes/SOUL.md`가 바뀌며 백업이 `~/.antee/backup/soul/`에 있다.
  2. 그 직후 새 대화에서 에이전트가 정한 이름·말투로 답한다(작은 모델 `gpt-6-luna`).
  3. 맥북을 두 번째로 페어링하면 온보딩 없이 대화 화면으로 가고, 앱·아바타에 정한 이름이 보인다.
  4. 4항목이 모두 있는 SOUL.md면 질문 없이 "이대로 쓰기 / 일부 고치기"가 나오고, "이대로 쓰기"는 파일을 바꾸지 않는다.
  5. 설정에서 고친 뒤 기존 대화의 다음 답에도 반영된다(`refresh-prompts`).
  6. 진행 중 다른 곳에서 SOUL.md가 바뀌면 저장이 `soul_changed`로 거절된다.
  7. 질문·답·결과가 기본 채팅에 남고(사이드 채팅이 새로 생기지 않음, 2026-12-24), 다른 기기에서도 같은 순서로 보인다. 초안 전문은 기록에 없다.
  8. "나중에 하기"를 누르면 SOUL.md가 바뀌지 않은 채 대화 화면으로 가고, 다른 기기에서도 다시 묻지 않는다.
- 대가:
  - 질문 문구가 커넥터에 있어 앱만 업데이트해서는 문구를 못 바꾼다(커넥터 업데이트 필요). 대신 앱 배포 없이 고칠 수 있다.
  - 분석·초안에 모델 호출 2~(2+다시 쓰기 횟수)번이 든다. 고치지 않은 기본값이면 분석을 건너뛴다.
  - Hermes 기본 문구("Be direct…")는 새 SOUL.md로 바뀌며 사라진다(사용자 결정, 백업에만 남음).
  - 온보딩 답은 대화 기록에 남고 삭제 기능이 없다(보관은 숨기기만). 비밀 모양 검사가 첫 방어선이다.
  - (앱 구현, 2026-12-22) soul.*가 앱 오프라인 큐(Outbox)를 거치므로 보내기 전까지 `soul.apply` 전문·비밀 모양 답이 기기의 큐 파일에 남는다. 2xx·4xx를 받으면 바로 지우고, 쓰다 남은 `.tmp`는 1분 뒤 지우며, 페어링 해제 때 큐를 비운다(로그아웃은 남김). 삭제는 덮어쓰기가 아니다(APFS·데이터 보호에 맡김).
  - (앱 구현) 큐는 순서대로 하나씩 보내므로, 오래 걸리는 `soul.apply`(커넥터 쓰기 최대 30초 + refresh-prompts 최대 30초, 앱 대기 120초)가 큐 앞에 있으면 그동안 뒤의 메시지(대화 지시·중단 등)도 기다린다. 커넥터 저장 실패(500)인 soul.*는 남겨 두고 뒤 프레임을 먼저 보낸다.
- 구현 PR 나누기(제안):
  1. **proto + 커넥터:** `proto/schema/antee.schema.json`에 `soul.*`·`SoulSession`, `Agent`에 `displayName`·`soul`·`soulThreadId` 추가 → Go·Swift 생성 코드 함께 갱신. 커넥터 `soul` 패키지(상태 저장, 온보딩 대화 기록(기존 `store` 계약), `run.start` 거절, 단계 리소스·i18n, 진행·revision, 검증·백업·원자적 쓰기·refresh, 접근 로그, 상태 레코드), Hermes `Persona` 구현, 계약 테스트. 그 전에 §14-33 캡처를 `connector/adapters/hermes/testdata/`에 저장.
  2. **앱:** AgentKit `SoulStore`(순수 로직, `soul.session` 반영·테스트), `Shared/` 온보딩 채팅 화면(범용 단계 렌더러: `SoulSession.steps`의 질문·답을 말풍선으로 그림. 사이드바의 온보딩 대화는 커넥터가 남긴 같은 질문·답 기록을 대화 화면이 읽기 전용으로 그림, "나중에 하기") + 고정 미리보기·저장 화면 + "이대로 쓰기" 화면, 설정의 "에이전트 성격 고치기", `displayName` 표시. iOS·macOS 클라이언트가 같은 화면을 쓴다(ADR-028).
  3. (선택) 백업 목록·되돌리기, 단계 문구 다듬기.

## 13. 용어집

| 용어 | 뜻 |
|---|---|
| 커넥터 (connector) | 맥미니 등 에이전트가 도는 머신에 설치하는 Go 데몬. tailnet 노드. **LLM이 없는 일반 프로그램**이며 에이전트가 아니다. 연결·변환·승인·정책·저장을 담당 |
| 브리지 (bridge) | 본인 macOS 계정에서 도는 Swift 헬퍼(Antee macOS 앱에 포함). 사용자 데이터 접근의 유일한 관문. 옛 이름 "센서 브리지"(ADR-020) |
| 소스 (source) | 브리지가 사용자 데이터를 가져오는 경로 하나(메시지, Mail 앱, EventKit, 필요하면 Gmail API). 모든 소스는 브리지의 접근 로그·가림을 거친다 |
| 공급자 (provider) | 브로커가 자격 증명 값을 가져오는 저장소(보안 입력 카드, 1Password) |
| 공유 작업 폴더 | `/Users/Shared/antee-workspace`. 본인 계정과 에이전트 계정이 함께 읽고 쓰는 유일한 파일 공간 |
| 센서 레지스트리 | 사용자가 실제로 켜둔 iPhone 자동화(센서) 목록. 등록 인텐트와 이벤트 수신 기록으로 관리 |
| Antee 폴더 | 단축어 앱의 "Antee" 폴더. 에이전트가 맥에서 실행할 수 있는 단축어의 범위 |
| 에이전트 | 실제 추론·작업을 하는 프로그램 (Hermes Agent 등). 커넥터가 어댑터로 감싼다 |
| 대화 (thread) | 에이전트와 주고받는 대화 하나. `threadId` = Hermes `session_id`라 대화마다 모델 맥락이 따로다. 기록의 원본은 커넥터 저장소(ADR-030·031) |
| 어댑터 (adapter) | 특정 에이전트(Hermes, Claude Code, OpenAI 호환)의 API를 공통 프로토콜로 변환하는 커넥터 모듈. 외부 서비스 연동을 업계에서 "커넥터"라 부르더라도 Antee에서 에이전트 연동은 어댑터, 사용자 데이터 연동은 소스라 부른다 |
| 엣지 단말 | 앱이 설치된 Apple 기기. 감각·표현·승인 담당 |
| 루틴 | 이름과 매개변수를 가진, 미리 정의된 에이전트 작업. 커넥터에 저장 |
| 센서 이벤트 | 단축어 등에서 발생해 커넥터로 보내지는 상황 정보 |
| 승인 요청 | 되돌릴 수 없는 작업 전에 사람의 확인을 받는 절차 |
| 푸시 게이트웨이 | APNs 키를 보관하고 암호화된 알림을 전달만 하는 Worker |
| tailnet | 사용자의 Tailscale 사설 네트워크 |
| tsnet | 프로그램을 tailnet 노드로 내장하는 Tailscale의 Go 라이브러리 |
| NSE | Notification Service Extension. 알림을 표시 전에 가공(복호화)하는 iOS 확장 |
| AG-UI | Agent-User Interaction Protocol. 에이전트가 사용자 화면으로 대화·도구·상태·사람 개입 이벤트를 스트리밍하는 개방형 이벤트 표준 (1.0) |
| OSC 7501 | Program Status Protocol. 프로그램이 터미널에 idle/working/blocked/done/error 상태를 보고하는 터미널 이스케이프 시퀀스 표준. Antee 상태 레코드의 의미 체계 |
| 상태 레코드 | OSC 7501 의미 체계를 따르는 에이전트 상태 단위. id 계층, kind, progress, 수명 규칙을 가짐. 아바타·알림·워치의 유일한 상태 원천 |
| A2UI | Agent-to-User Interface. 에이전트가 선언형 JSON으로 UI(surface)를 보내고 클라이언트가 자기 컴포넌트로 그리는 생성형 UI 표준 (v1.0). Antee `a2ui` 채널의 형식 |
| surface | A2UI에서 에이전트가 만든 UI 한 덩어리. 컴포넌트 목록 + 데이터 모델. Antee에서는 대화 타임라인의 카드 하나 |
| 카탈로그 | surface에서 쓸 수 있는 컴포넌트·함수 목록. Antee는 A2UI 기본 + Apple 확장(`apple/v1`), 워치 축약(`apple-watch/v1`) |
| 브로커 (broker) | 에이전트와 다른 macOS 계정에서 도는, 자격 증명 값을 다루는 유일한 프로그램. `login`·`fill_otp`만 제공하고 값을 돌려주지 않는다(ADR-015) |
| 보안 입력 카드 | 저장된 계정이 없을 때 아이폰에 뜨는 고정 네이티브 아이디·비밀번호 입력 화면. 카드 자체가 승인 |
| `account_ref` / `challenge_ref` | 에이전트에게 주는 불투명 참조. 앞은 저장된 계정(브로커 저장소 항목 또는 `op://`), 뒤는 인증 코드(5분·1회·origin 고정) |
| 에이전트 전용 보관함 | 1Password의 "Antee Agent" 보관함. 선택 공급자(ADR-015). 에이전트가 써도 되는 본인 사이트 계정만 넣는다 |
| 에이전트 Chrome 프로필 | `antee` 계정의 `~/Library/Application Support/antee/chrome`. 에이전트 브라우저 전용 데이터 폴더. 동기화 꺼짐(ADR-015) |
| 화면 세션 | 맥미니 콘솔에 로그인돼 실제 화면을 가진 macOS 세션. 에이전트 계정이 차지하며 computer use가 여기서 일어난다(ADR-014) |
| 상태 영상 | 아바타 상태 하나를 나타내는 4초 안팎의 루프 영상과 그 첫 프레임 PNG. `idle`·`working`·`blocked`·`done`·`error` 5개(ADR-018) |
| PTY 래퍼 | `antee run -- <명령>`. 터미널 에이전트를 가상 터미널 안에서 실행하며 OSC 7501을 수집하는 커넥터 기능 |

## 14. 열린 질문

1. ~~앱 이름~~ → Antee로 확정 (ADR-007). 남은 일: 도메인(`{{domain}}` 치환), 동명 앱·상표 확인, Siri 인식 실측.
2. **푸시 게이트웨이 남용 방지:** 커넥터 인증을 어떻게 할지 (설치별 토큰 발급? App Attest?).
3. ~~Hermes 승인 흐름 연동~~ → 대부분 확정 (2026-12-15 캡처, `PROTOCOL.md` §3.3 확정 사항). `approval`은 `blocked(kind=permission)`, `clarify`는 `blocked(kind=question)`으로 매핑한다. API 세션에 clarify 도구를 켜고(`platform_toolsets.api_server`) 대기 시간은 300초(`agent.clarify_timeout`, 승인과 같은 값)로 정했다(2026-12-16). 2026-12-16 캡처로 `clarify.request`/`clarify.settled`와 `answer`(문자열) 확정. 다중 질문(질문마다 prompt가 차례로)·다중 선택(JSON 배열 문자열)도 확정. 건너뛰기는 `answer: ""`(2026-12-16 캡처).
4. ~~iOS Tailscale 내장(libtailscale) 여부~~ → 내장만 쓰기로 확정 (ADR-025, 2026-12-18). 남은 일: 실기기에서 SOCKS5 경유 HTTPS 확인, App Store용 PrivacyInfo.xcprivacy.
5. **Claude Code 어댑터:** Agent SDK 직접 호출과 tmux/Rex 세션 연동 중 선택.
6. ~~맥미니 커넥터 실행 형태~~ → 두 계정 구조로 방향 결정 (커넥터·에이전트는 별도 계정, 브리지는 본인 계정). 남은 일: 로컬 소켓 권한 구성, FileVault 사용 시 재부팅 후 두 계정 로그인 운영 방식.
7. **아바타 에셋:** 기본 상태 영상 5개를 무엇으로 만들지(생성 서비스, 직접 제작, 외주). 착용과 같은 도구를 쓸 가능성이 커서 18번과 함께 정한다.
8. **단축어 자동화 "즉시 실행" 옵션**의 트리거별·iOS 버전별 동작 실측.
9. **수익 모델:** 무료 + 프로(멀티 커넥터, 커스텀 아바타 등)? Muse는 무료와 월 $20·$100 두 가지 구독 구조.
10. **생성형 UI 남은 질문:** AG-UI 안에서 A2UI를 싣는 공식 방식, Hermes MCP 장시간 도구 호출, Siri 대화형 스니펫 범위. `docs/GENERATIVE-UI.md` §11.
11. **computer use 세션 (ADR-014) 실측:** ① 빠른 사용자 전환 뒤 본인 계정 백그라운드 세션에서 메시지 DB 감시·EventKit·`shortcuts run`이 계속 되는지 ② 모니터 없는 맥미니의 해상도(더미 HDMI·가상 디스플레이 필요 여부) ③ App Store로 산 Final Cut이 `antee`에서 실행되는지 ④ 화면 기록 권한 주기적 재확인 프롬프트가 무인 운용을 멈추는지 ⑤ 화면을 아이폰에 보여주는 방식(커넥터가 스크린샷·프레임을 tailnet으로 전송, `ch: antee` 확장 여부).
12. **computer use 승인 강제:** "결제" 클릭과 일반 클릭은 같은 클릭이라 커넥터가 구분할 수 없다. 에이전트 쪽 도구 정책(확정 버튼 전 승인 요청), 결제수단 미저장, 네트워크 필터(PERMISSIONS.md §5.2) 중 무엇으로 어디까지 강제할지. → 앱 실행·입력은 ADR-027 가드 훅이 일부 막는다. 확정 버튼 클릭 단위 강제는 아직 열려 있다.
13. **에이전트 Chrome 로그인 실측 (ADR-015):** ① 에이전트 Chrome 프로필에서 구글 로그인이 되는지. 화면 기반 조작(디버깅 포트 없음)과 CDP 연결 두 경우를 각각 확인 ② 사람이 디버깅 포트 없이 한 번 로그인한 쿠키를 CDP 실행에서 재사용할 수 있는지 ③ 브로커 입력 방식: CDP pipe(채우기+제출 한 동작) 또는 확장 + Native Messaging. 구글 로그인 차단 여부를 두 방식에서 각각 확인 ④ `DeveloperToolsAvailability=2`를 사용자별 관리 설정으로 걸었을 때 `antee`가 풀 수 없는지, Cmd+Opt+I·`chrome://inspect`가 막히는지.
14. **비밀번호 자동 변경:** 에이전트가 사용한 뒤 비밀번호를 바꿀지와 그 절차(새 값을 보관함에 먼저 저장 → 변경 제출 → 새 값으로 로그인 확인). 다른 기기 세션 로그아웃 영향과 승인 여부. 서비스 계정 토큰은 읽기 전용이므로 쓰기 권한 범위도 정해야 한다.
15. **브로커 계정 위치 (ADR-015):** 방향은 **Go 브로커 + 숨김 별도 계정 + LaunchDaemon**(ADR-015 구현 방향). 확정 조건 실측: ① 숨김 계정 LaunchDaemon에서 0600 파일 저장·Unix 소켓 서버 동작 ② `antee` 화면 세션의 실행기가 Chrome을 `--remote-debugging-pipe`로 띄우고 디스크립터를 SCM_RIGHTS로 브로커에 넘길 수 있는지 ③ 에이전트가 실행기를 바꿔치기하거나 디버깅 포트를 연 Chrome을 따로 띄우는 것을 막는 방법(실행기 루트 소유 설치, 브로커의 Chrome 프로세스 확인). 실패하면 후보: 브리지 포함, 같은 계정 + 서명된 Swift 헬퍼(ADR-015 대안). ④ 저장값 보호(ADR-015 개정): Secure Enclave P-256 키를 HPKE 수신자로 쓸 수 있는지(CryptoKit), Go 쪽 HPKE 구현(표준 라이브러리 지원 버전 또는 대안), root로 저장 파일·백업을 복사해 기기 없이 복호화가 실패하는지. 결정 전까지 브로커 코드를 쓰지 않는다.
16. **Hermes 게이트웨이 재시작·서비스 방식 (ADR-017):** 기존 사용자가 게이트웨이를 어떻게 상시 실행하는지(터미널, 자체 서비스 등록 명령, launchd) 실측해 `antee setup`이 재시작할 수 있는 경우를 늘린다. 그 전까지는 launchd 작업만 재시작하고 나머지는 안내만 한다.
17. **Homebrew tap 위치·바이너리 서명 (ADR-017):** tap 저장소 이름, P7 전에 Developer ID 서명·공증을 붙일지.
18. **아바타 착용 (보류, §8.2.1):** 2026-12-18까지 확인한 것:
    - 원하는 흐름(Meta Muse와 같음): 대화로 요청 → 착용 이미지 1장을 보여주고 "이 모습으로 바꿀까?" → 승인하면 상태 영상을 자동으로 만들어 바로 적용. 중간에 다른 확인 단계는 두지 않는다. 한도 없이 계속 바꿀 수 있기를 원한다.
    - 원하는 비용: 가능하면 로컬·무료. Muse가 무료인 것은 Meta가 자기 서버에서 생성 비용을 부담하기 때문이고, 사용자 기기에서 도는 것은 아니다.
    - 현재 맥미니(M4, 메모리 16GB): 착용 이미지는 로컬 생성 가능성이 있다(FLUX.2 Klein 4B, 약 10~14GB). 루프 영상은 사실상 불가하다(공개 측정치: M3 Max 64GB에서 Wan 2.2 5B 영상 1개에 96분, 57GB). 둘 다 직접 측정하지는 않았다.
    - 유료 대안: fal.ai(키 발급 + 카드 등록 또는 선불 크레딧). 외형 1벌에 이미지 5장 + 4초 영상 5개 기준 약 $0.7~3.3(2026-12-17 가격).
    - 대화에서 시작하므로 만드는 쪽은 Claude Code 스킬보다 Hermes 내장 `image_generate`·`video_generate`가 맞다. 구독을 무인 실행하는 것은 Anthropic 약관상 애매하다.
    - 남은 결정: 생성 위치(로컬·fal.ai 혼합·Mac Studio 도입 후 전부 로컬), 비용 상한, 외부 전송 시 보관 설정, 원본 이미지(`assets/avatar/template.png`의 A. Classic / Snow를 기본형으로 쓰기로 함), 생성기를 교체 가능한 계약 뒤에 둘지.
19. **도구 진행 문구 요약기:** 지금은 문구 표(`connector/summary/tool-phrases.json`, 설정 폴더의 같은 이름 파일로 덮어쓰기). Hermes 도구·스킬이 바뀔 때 훅으로 표를 고치는 일은 후속. 맥미니 로컬 모델로 더 자연스러운 요약을 낼 여지가 있어 `summary.Summarizer` 계약 뒤에 두었다(주입: `hermes.WithSummarizer`, 계약: `summarytest.Check`). 어떤 구현이든 문구 표 밖의 문구는 낼 수 없다.
20. **인증 코드 알림 실측 (§8.4):** ① Secure Enclave 생체 인증 키로 브리지가 암호화한 코드를 알림 탭 후 Face ID로 여는 흐름 ② Mac 앱의 Touch ID 열람(Touch ID 없는 Mac은 로그인 암호) ③ 메일 인증 코드 감지: Mail 앱 경유(ADR-012)로 새 메일을 실시간 감지할 수 있는지 ④ 워치 표시 범위(코드 미표시, 도착 알림만)
21. **실시간 화면 computer use (Skydive식):** 에이전트가 화면을 실시간 영상으로 보며 조작하는 방식(OpenAI Skydive, 2026-12-14)을 Antee가 막지 않아야 한다. 요구: 화면 캡처·입력은 에이전트 계정 화면 세션 안에서(ADR-014), 같은 영상을 아이폰에서 Muse처럼 실시간으로 보고(§14-11 ⑤) 끼어들기(일시정지·중단)할 수 있게. 실시간 영상에서도 비밀번호·코드 칸 가림(ADR-015)이 유지되는지.
22. **호환 `mobile_*` 도구 (ADR-019):** 확장성을 남기기로 결정(2026-12-17). 커넥터의 도구 노출 계층을 프로바이더 계약으로 두어 공식 Hermes Mobile 커넥터와 같은 이름·의미의 `mobile_*` 도구를 MCP로 낼 수 있게 한다. 남은 것은 구현 시점과 공식 도구 변경을 따라가는 방법이다. 승인 의미는 Antee 규칙(작업별 승인)을 유지한다.
23. **에이전트 셸 Seatbelt 구현 (ADR-026):** ① Hermes terminal 명령을 감싸는 방법. 내장 기능이 없으므로 후보는 업스트림 기능 요청, `local` 백엔드 앞단 셸 래퍼, **ADR-027 가드 훅의 `modify`(1순위)**다. Hermes 업데이트에 깨지지 않아야 한다. ② `(deny default)`에서 `shortcuts run`이 돌려면 어떤 mach 서비스를 열어야 하는지, 그것이 `open`·Apple Events 경로도 함께 여는지, 단축어의 "셸 스크립트 실행" 동작이 샌드박스 밖에서 도는지. ③ 허용 도메인 프록시를 어디에 둘지(커넥터 내장 여부)와 네트워크 필터(`PERMISSIONS.md` §5.2)의 역할 분담. ④ 성공 기준 실측 스크립트(우회 경로 차단 + 공유 폴더 쓰기·`shortcuts`·`git` 정상).
24. **GUI 실행 통제 (ADR-027):** `antee` 계정에서 허용 목록 밖 앱·바이너리 실행을 OS 수준에서 막는 수단. 후보: Endpoint Security `AUTH_EXEC`(시스템 확장, Apple entitlement 신청 필요), Santa(오픈소스, 외부 의존성). 허용 목록에 넣을 앱(Chrome 전용 프로필, Final Cut 등)과 `shortcuts` 실행 경로의 관계도 정한다.
25. **가드 플러그인 실측 (ADR-027):** ① terminal 감싸기를 `pre_tool_call` `modify`로 할 때 Hermes 내장 탐지·`approvals.deny`가 감싼 뒤 문자열을 보는지, 대안 위치(`tool_execution` middleware) ② 플러그인 파일이 바뀌면 재시작 없이 다시 불러오는지(점검기 주기 결정) ③ 맥미니 `config.yaml`의 승인 대기 값(180초로 보임)과 `approvals.timeout` 기본 300초의 관계 ④ 점검기의 `launchctl bootout`이 `antee` gui 도메인의 `ai.hermes.gateway`를 확실히 멈추는지, 다시 켜지지 않게 하는 방법 ⑤ 성공 기준 4개 실측 스크립트.
26. **앱 로컬 캐시 (ADR-030):** 커넥터에 닿지 않을 때도 지난 대화를 읽게 앱에 사본을 둘지. P1.2는 캐시 없이 간다(모든 기기가 커넥터의 원본을 본다). 나머지는 결정됨(2026-12-20): 로컬 SQLite(`modernc.org/sqlite`, cgo 없음), 모두 보관·자동 삭제 없음, 승인·되묻기 기록도 남김.
27. **Hermes 세션 실측 (ADR-030·031):** 확인됨 — 세션은 `~/.hermes/state.db`에 남고 조회·수정·삭제 API와 `hermes backup`/`import`가 있다. 남은 캡처(작은 모델로): ① 게이트웨이 재시작 뒤 같은 `session_id`로 물어 실제로 기억하는지 ② `GET /api/sessions/{id}`의 `title` 모양과 바뀌는 시점, 없는 세션의 404 ③ `conversation_history`로 다시 심은 기록이 다음 실행에도 남는지 ④ `hermes backup` → 다른 컴퓨터 `hermes import` 뒤 같은 세션이 이어지는지. ②는 P1.2 제목 구현 전에, ③은 다시 심기 구현 전에 필요하다.
28. ~~대화 제목~~ → 결정 (2026-12-20): 에이전트가 요약한다. Hermes가 만든 제목을 읽고, 오기 전·실패 시 첫 메시지 앞부분(ADR-031).
29. ~~대화 삭제~~ → 결정 (2026-12-20): 삭제 기능 없음. 보관(숨기기)만 둔다(ADR-030·031).
30. **대화별 상태 연결 (ADR-031):** 실행 레코드(`run/<runId>`)에 `threadId`를 실어 보낼지(상태 스키마 필드 추가), 앱이 Thread의 `lastRunId`로 찾을지. 한 대화에서 실행이 겹치면(앞 실행이 끝나기 전에 보냄) 목록 표시를 어떻게 할지도 함께 정한다. 따로 정하지 않으면 스키마를 바꾸지 않는 `lastRunId`로 시작한다(구현을 막지 않음).
31. **클라이언트가 클라우드 DB를 직접 읽기 (ADR-030 "나중의 큰 변형"):** 맥이 꺼져도 기록을 읽는 것이 하드 룰 변경·종단 간 암호화·별도 인증을 감수할 만큼 필요한지. 하려면 별도 ADR과 AGENTS.md 변경이 먼저다.
32. ~~SOUL 온보딩 성공 기준~~ → 결정 (2026-12-22 승인): ADR-032의 "성공 기준" 8개.
33. ~~SOUL 분석·초안 실행 캡처~~ → 캡처 완료 (2026-12-22): 결과는 ADR-032 "캡처로 확정", 파일은 `connector/adapters/hermes/testdata/soul-*`. refresh-prompts는 부작용 때문에 실행하지 않고 소스·`--help`로만 확인(다음 턴 반영은 앱 PR 뒤 실제 기기에서 본다). 원래 질문: 작은 모델로 ① `/v1/runs`(또는 `/v1/responses`)를 도구 없이 돌리는 방법(요청 필드·toolset 지정) ② `instructions`가 SOUL.md 신원과 함께 어떻게 실리는지, 이 실행만 SOUL.md를 빼는 옵션이 있는지 ③ 일회용 세션 삭제 응답 ④ `hermes sessions refresh-prompts --json` 출력과 다음 턴 반영을 캡처해 `testdata/`에 둔다. 구현 PR 1 전에 필요.
34. ~~이미 쓰고 있는 설치~~ → 결정 (2026-12-21): 다음 연결 때 한 번 띄운다(ADR-032 "사용자 결정").
35. ~~온보딩 기록~~ → 결정 (2026-12-21): "온보딩" 대화 하나에 남긴다. 기존 `store` 계약 그대로, 초안 전문은 넣지 않음, 답은 비밀 모양 검사 후 저장(ADR-032 "온보딩 대화").
36. ~~건너뛰기~~ → 결정 (2026-12-21): "나중에 하기"를 둔다. 기본 성격으로 대화, 설정에서 다시 시작. 남은 것: A2UI 렌더러(P2.5)가 생긴 뒤 단계 화면을 A2UI로 옮길지는 그때 다시 본다.
37. ~~Hermes 기본 문구~~ → 결정 (2026-12-21): 버리고 온보딩 답만으로 새로 쓴다. 백업은 남긴다.
38. ~~사용자 정보 위치~~ → 결정 (2026-12-22 승인): ③ 사용자 정보는 SOUL.md에 넣고, Hermes 메모리 파일(`USER.md`)과 겹쳐도 그대로 둔다. Antee는 `USER.md`를 건드리지 않는다.
39. ~~SOUL 온보딩 범위 밖~~ → 결정 (2026-12-22 승인): 아바타 외형 변경, 여러 에이전트 동시 온보딩, 서버 맥 온보딩, 모드 전환(단일 ↔ 두 계정) 때 SOUL.md 옮기기, 백업에서 되돌리기 화면, 기본 성격으로 되돌리기(빈 SOUL.md), 온보딩 기록 삭제.

## 15. 참고 자료

- Hermes Agent API Server 문서: https://hermes-agent.nousresearch.com/docs/user-guide/features/api-server
- Tailscale tsnet: https://tailscale.com/kb/1244/tsnet
- AG-UI (Agent-User Interaction Protocol) 1.0: https://github.com/ag-ui-protocol/ag-ui
- Program Status Protocol (OSC 7501) rev 0.4: https://www.superlogical.com/rex/docs/build/program-status
- Rex (Superlogical) — 서버 Go, macOS Swift, Windows Odin, 엔진 libghostty(Zig). tsnet 내장 + SSH, relay 없음
- Happy (slopus/happy) — Expo 앱 + CLI 래퍼 + E2E 암호화 + QR 페어링. 구조 비교용 레퍼런스: https://github.com/slopus/happy
- Meta Muse — 클라우드 Secure VM, Mac 앱으로 로컬 접근, 승인과 활동 기록, 아바타 3모드: https://ai.meta.com/muse/
- Apple App Intents / App Shortcuts, UserNotifications(Notification Service Extension), WidgetKit, ActivityKit 공식 문서
- A2UI v1.0: https://a2ui.org/specification/v1.0-a2ui/
- OpenUI (Thesys): https://github.com/thesysdev/openui
- Hermes Agent `browser_vault`, Hermes Mobile 커넥터(`hermes-mobile-app-connector` v2.0.3): https://github.com/NousResearch/hermes-agent, NousResearch/hermes-official-plugins (2026-12-17 `main` 기준)
- Claude Code sandboxing (Seatbelt·bubblewrap, 도메인 프록시): https://code.claude.com/docs/en/sandboxing, https://www.anthropic.com/research/claude-code-sandboxing
- Codex sandboxing·approvals: https://developers.openai.com/codex/concepts/sandboxing, https://developers.openai.com/codex/agent-approvals-security
- Meta Agents Rule of Two (2025-10-31): https://ai.meta.com/blog/practical-ai-agent-security/
- OWASP Top 10 for Agentic Applications 2026: https://genai.owasp.org/top-10-for-agentic-applications-2026/
- Simon Willison, The lethal trifecta: https://simonwillison.net/2025/Jun/16/the-lethal-trifecta/
