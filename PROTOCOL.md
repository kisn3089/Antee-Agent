# Antee 프로토콜 설계

- 작성: 2026-12-11
- 상태: 초안 v0.1
- 관련: `docs/DESIGN.md` §6(요약), ADR-006(JSON Schema 단일 원천), ADR-009(AG-UI 채택), ADR-010(상태 모델 = OSC 7501 의미 체계)

이 문서는 앱 ↔ 커넥터, 커넥터 ↔ 에이전트, 커넥터 ↔ 브리지 사이에 오가는 메시지를 정의한다. 핵심 결정은 두 가지다.

1. **에이전트 대화·도구·사람 개입 이벤트는 AG-UI 표준을 그대로 쓴다.** 직접 이벤트 체계를 만들지 않는다.
2. **"에이전트가 지금 어떤 상태인가"는 OSC 7501(Program Status Protocol)의 의미 체계로 통일한다.** 입력이 AG-UI든, 터미널 OSC 7501이든, Hermes 고유 이벤트든 하나의 상태 레코드 모델로 정규화하고, 아바타·알림·위젯·워치가 전부 이 모델만 본다.

---

## 1. 전체 구조

```
                   ┌──────────────────── 커넥터 (Go) ────────────────────┐
[에이전트 입력]     │                                                      │      [앱]
Hermes (OpenAI SSE)─┤▶ 어댑터 ─▶ AG-UI 이벤트 스트림 ──────────────────────┼─▶ 대화·도구·승인 UI
Claude Agent SDK ───┤▶ (AG-UI 네이티브)        │                           │
터미널 에이전트 ────┤▶ PTY 래퍼 ─▶ OSC 7501 파서 │                           │
(Claude Code·Codex) │                  │        ▼                           │
                    │                  └──▶ 상태 레코드 저장소 ─────────────┼─▶ 아바타·알림·위젯·워치
                    │                       (OSC 7501 의미 체계)            │
브리지 ────────┤▶ sensor.event, 접근 로그 (Antee 확장)                  │
                   └──────────────────────────────────────────────────────┘
```

- **AG-UI 스트림:** "무슨 말을 하고 무슨 도구를 쓰는가"를 세밀하게 전달 (대화 화면용)
- **상태 레코드:** "지금 일하는 중인가, 나를 기다리는가, 끝났는가"를 요약 (아바타·알림·워치용)
- **Antee 확장:** 센서, 파일, 기기 등록, 루틴처럼 AG-UI 범위 밖의 것

## 2. 전송과 봉투

- 전송: tailnet 위 **HTTP, 내려받기는 SSE, 올려보내기는 POST** (DESIGN.md ADR-016). AG-UI HTTP+SSE 바인딩, Hermes Runs API와 같은 모양이다. 매 요청마다 커넥터가 `WhoIs`로 상대를 확인한다.
  - **주소:** `https://<hostname>.<tailnet>.ts.net/` (tsnet 노드, `:443`, 인증서는 tsnet이 MagicDNS 이름으로 받는다. tailnet 관리 콘솔에서 MagicDNS·HTTPS Certificates를 켜야 시작된다). 공용 포트는 열지 않는다. 2026-12-18 결정: iOS ATS 예외 없이 붙게 HTTPS. 대가로 노드 이름이 인증서 공개 로그(CT)에 남는다.
  - **인가 (구현: `connector/auth`):** 허용 사용자(커넥터 노드를 로그인한 사용자 + 설정 `auth.allow_users`, 태그 노드는 거절) **그리고** 페어링한 노드(`devices.json`, StableNodeID)일 때만 받는다. 페어링한 노드의 주인이 다른 사용자로 바뀌면 거절. 그 밖은 `403 forbidden`, `WhoIs` 장애는 `503 identify_failed`. **커넥터가 도는 맥 자신에서 온 요청(커넥터 tsnet 주소·이 맥 인터페이스 주소, 호스트 Tailscale 포함)은 페어링도 접속도 거절한다**: 에이전트가 같은 맥·같은 계정이라 페어링 소켓·`devices.json`에 닿아 스스로 기기가 되어 승인할 수 있기 때문이다(그래서 맥미니에서 도는 Antee 맥 앱은 이 커넥터에 붙지 못한다).
  - **남은 위협(2026-12-18):** 에이전트(Hermes 터미널 도구)는 커넥터·Hermes와 같은 macOS 사용자라 커넥터 상태 폴더 전체(`secrets/hermes.key`, `tsnet/` 노드 키, `devices.json`, 설정)와 Hermes의 `~/.hermes/.env`에 닿는다. 특히 Hermes 키로 승인 API를 직접 부르면 앱 승인을 거치지 않는다. 같은 맥 거절은 페어링 경로만 막는다. 커넥터만 다른 계정으로 옮기면 키 원본이 Hermes 쪽에 남아 해결되지 않는다. 지금은 **킬 스위치**(§6, 감지 후 정지)로 피해를 줄이고, 근본 대책은 도구 명령 격리 실행이다(DESIGN.md ADR-023).
  - **남은 위협: 로그인 전 주소 탈취(2026-12-20).** tailnet 로그인 전에는 로그인 주소가 로컬 소켓 `state` 응답과 `connector.log`(둘 다 같은 계정만)에 있다. 같은 계정의 다른 프로세스가 먼저 그 주소를 열어 자기 tailnet 계정으로 로그인하면 커넥터 노드의 주인(=늘 허용되는 사용자)이 그 계정이 된다. 같은 계정 프로세스는 이미 노드 키·`devices.json`에 닿으므로 새 경계를 여는 것은 아니다. 사용자는 앱·터미널에서 로그인 뒤 노드 주인이 자기 계정인지 확인한다.
  - **페어링** `POST /v1/pair` 본문 `{token}`(`proto/schema/pair.schema.json`, 봉투 아님): QR(`antee://pair?host=<MagicDNS 이름>&token=<토큰>`)의 토큰은 10분·1회용이고 실행 중인 커넥터가 `connector pair`(설정 폴더의 0600 유닉스 소켓) 요청에 발급한다. 허용 사용자 기기면 `204`로 기기 목록에 넣는다. 소켓은 설정 폴더의 `run/`(0700) 안에 있다. 기기 이름 등은 본문이 아니라 `WhoIs` 값으로 기록한다. 허용 사용자가 아니면 토큰을 건드리지 않고 `403`(다른 사용자가 토큰을 태우지 못하게), 틀리거나 만료된 토큰은 `403`(그 토큰은 버림). Identify를 거치지 않는 유일한 경로다. 기기 해제는 아직 `devices.json`을 고치고 재시작.
  - **로컬 소켓** `run/connector.sock`(0600, 폴더 0700, 같은 macOS 계정만): 요청은 명령 한 줄(`state` | `pair`), 응답은 JSON 한 줄(`proto/schema/local.schema.json` `LocalReply`). tailnet 로그인 **전**부터 열려 있어 `state`가 단계(`starting`·`needs-login`+`authUrl`·`needs-machine-auth`·`running`+`host`·`devices`)를 준다. `pair`는 `running`일 때만 `link`(위 QR 내용)를 주고, 아니면 `error`. 응답의 비밀은 `pair`의 1회용 토큰뿐이다(Hermes 키·노드 키 없음). `connector pair`와 맥 앱 서버 화면(DESIGN.md ADR-028)이 쓴다.
  - **Host 검사:** 모든 경로에서 `Host`가 커넥터 MagicDNS 이름이 아니면 `421 wrong_host`(DNS 리바인딩은 `Origin` 검사로 못 막음). 요청 ctx는 커넥터 수명을 따라(`http.Server.BaseContext`) 종료 신호에 열린 SSE가 끝난다.
  - **커넥터→앱** `GET /v1/stream` (SSE): SSE 이벤트 하나 = 봉투 하나(`data:` 한 줄 JSON). SSE `id:`는 단조 증가하는 `seq`(모든 기기가 같은 이벤트를 받으므로 순번·링 버퍼 하나를 함께 쓴다. 커넥터 시작 시각의 마이크로초부터 세어 재시작 전 순번과 겹치지 않는다). 재연결 시 앱이 `Last-Event-ID`를 보내면 그 뒤부터 다시 보낸다. 커넥터 보관 범위(링 버퍼) 밖이면 `welcome` + 스냅샷(상태 레코드 `snapshot`, 열린 surface, `MESSAGES_SNAPSHOT`)부터 다시 보낸다. 처음 연결할 때도 같다. 스냅샷은 마지막 이벤트에만 `id:`를 붙여, 받다가 끊기면 처음부터 다시 받는다. 15초마다 SSE 주석(`:`)으로 연결을 유지한다. 현재 구현된 스냅샷은 `welcome` → 상태 레코드 `snapshot` → 대화 목록 첫 쪽 `thread.list.result` 순서다(열린 surface는 §6A 구현 때). 목록을 읽지 못하면 그 자리에 `error(store_failed)`가 오고 스트림은 이어진다. 메시지는 스냅샷에 없고 앱이 `thread.messages`로 쪽 단위로 받는다(`MESSAGES_SNAPSHOT`을 쓰지 않는 이유는 §6B).
  - **앱→커넥터** `POST /v1/frames`: 본문은 봉투 하나. **2xx는 커넥터가 영속 저장했다는 뜻**이고 앱은 이때 오프라인 큐에서 지운다. 같은 `id`를 다시 보내면 처음 결과를 그대로 돌려준다(멱등). 요청-응답이 자연스러운 메시지(`hello`→`welcome`, `file.list`, `error`)는 응답 본문에 봉투로 돌려준다.
    - 응답 코드: `200`(본문에 응답 봉투) · `204`(저장함) / `4xx`(`error` 봉투. 다시 보내도 결과가 같으므로 앱은 재시도하지 않고 사용자에게 알린다: `400 invalid_frame`, `400 invalid_body`·`404 unknown_thread`(읽기 요청, §6B), `403 forbidden`, `409 halted`(조회 `soul.begin`, §6C. 앱 큐는 409를 지우지 않고 멈춘다), `413 too_large`(1 MiB 초과), `422 unsupported`) / `5xx`·연결 실패(저장 못 함. 앱이 큐에 두고 다시 보낸다).
    - 멱등 키는 (전송 계층이 확인한 기기, 봉투 `id`)다. `hello`와 읽기 요청(`thread.list`·`thread.messages`)은 상태를 바꾸지 않아 저장하지 않고 매번 답한다. 처리기가 대화 저장소에 쓰지 못하면 `500 store_failed`이고, 이때는 같은 `id`를 다시 보내면 다시 처리한다(§6B "저장이 실패하면"). 같은 `id`가 처리 중에 겹쳐 오면 끝나길 기다려 같은 결과를 준다.
    - 저장한 뒤 처리를 끝내기 전에 커넥터가 죽으면 다음 시작 때 다시 처리한다. 그래서 처리기는 같은 프레임으로 두 번 불려도 되게 만든다.
    - 신원 확인 자체가 일시 실패하면 `403`이 아니라 `503 identify_failed`다(앱이 다시 보낸다).
    - 다른 출처의 웹페이지가 보낸 요청(`Origin`이 다름)은 거절한다. tailnet 신원은 기기 단위라 그 기기의 브라우저도 같은 신원을 갖기 때문이다.
  - **파일 바이트** `GET /v1/files/{경로}`: `Range` 지원. 허용 폴더·경로 검증은 커넥터(§6 `file.read`와 같은 규칙). 경로는 공유 작업 폴더 기준 상대 경로다(허용 폴더를 여러 개 받게 되면 주소 형식을 다시 정한다). 폴더 밖·일반 파일 아님·없음은 모두 `404`, 크기 제한 초과는 `413`(지금 1 GiB 고정, 설정 `files.max_file_bytes`는 계획). 공유 작업 폴더가 없으면 파일은 모두 `404`. 구현: `connector/server`.
- 모든 프레임은 공통 봉투를 가진다.

```json
{
  "v": 1,
  "id": "b6f1…-uuid",
  "ch": "agui",
  "ts": "2026-12-11T14:41:00+09:00",
  "agentId": "hermes",
  "threadId": "t_123",
  "runId": "r_456",
  "body": { "type": "TEXT_MESSAGE_CONTENT", "messageId": "m_1", "delta": "안녕" }
}
```

| 필드 | 설명 |
|---|---|
| `ch` | 채널. `agui`(AG-UI 이벤트 원형), `status`(상태 레코드), `a2ui`(A2UI 생성형 UI 메시지 원형, §6A), `antee`(Antee 확장) |
| `body` | `ch=agui`면 AG-UI 이벤트, `ch=a2ui`면 A2UI v1.0 메시지를 **수정 없이** 그대로. 나머지는 각 채널 스키마 |
| `id` | 앱→커넥터 프레임은 멱등 처리 키 |

스키마 단일 원천(ADR-006): `proto/schema/`에 Antee 봉투·확장 스키마를 두고, AG-UI 1.0이 배포하는 JSON Schema를 `proto/vendor/ag-ui/`에 고정 버전으로 포함해 Go·Swift 타입을 함께 생성한다. 현재: `proto/schema/envelope.schema.json`·`status.schema.json`·`antee.schema.json`(구현된 확장 메시지: `hello`·`welcome`·`error`·`run.start`·`run.cancel`·`approval.respond`·`clarify.respond`·`agent.halt`·`agent.resume`·`thread.*`)·`approval-activity.schema.json`(승인 기록 활동, §6B)·`pair.schema.json`(`/v1/pair` 본문), `proto/vendor/ag-ui/1.0/schema.json`(출처·커밋은 같은 폴더 README). Go 타입(`connector/protocol/protocol_gen.go`)과 Swift 타입(`apps/apple/Packages/AgentKit/Sources/AgentKit/Protocol/*.gen.swift`)은 `proto/gen.sh`(생성기 `connector/cmd/protogen`, 표준 라이브러리만)로 함께 생성하고, 생성 파일이 스키마와 어긋나면 `TestUpToDate`가 실패한다. Go는 커넥터가 내보내는 타입만, Swift는 루트에서 닿는 정의 전부를 만든다. `oneOf` 판별 유니언은 Swift 연관값 enum이 되고 모르는 판별 값은 `.unknown`으로 받는다(새 버전 이벤트에 디코딩이 실패하지 않음). 어댑터 계약 테스트(`agenttest`)가 내보내는 모든 봉투를 스키마 전체와 재귀 대조한다(표준 라이브러리로 쓴 JSON Schema 2020-12 부분 검사기: `$ref`·`allOf`·`oneOf`·`anyOf`·`not`·`type`·`const`·`enum`·`required`·`properties`·`additionalProperties`·`unevaluatedProperties:false`·`items`·`minItems`/`maxItems`·`minLength`/`maxLength`·`minimum`/`maximum`·`pattern`. `format`·`contentEncoding`은 주석으로만 보고 검사하지 않는다. 구현하지 않은 키워드가 스키마에 나오면 테스트가 실패한다. 생성기도 모르는 키워드에서 실패한다).

## 3. AG-UI 채널 (`ch: "agui"`)

### 3.1 채택 범위

AG-UI 1.0은 안정화된 스펙과 JSON Schema를 제공한다. Antee가 쓰는 이벤트 계열:

| AG-UI 계열 | 이벤트 | Antee에서의 쓰임 |
|---|---|---|
| 실행·단계 | `RUN_STARTED`, `RUN_FINISHED`, `RUN_ERROR`, `STEP_STARTED`, `STEP_FINISHED` | 작업 단위 경계. 상태 레코드 갱신의 주요 입력 |
| 텍스트 | `TEXT_MESSAGE_START/CONTENT/END`, `TEXT_MESSAGE_CHUNK` | 스트리밍 대화, 아바타 `speaking` |
| 도구 | `TOOL_CALL_START/ARGS/END/RESULT`, `TOOL_CALL_CHUNK` | 작업 로그, 말풍선의 "지금 하는 일" |
| 상태 | `STATE_SNAPSHOT`, `STATE_DELTA`(JSON Patch), `MESSAGES_SNAPSHOT` | 재연결 시 화면 복원, 공유 상태 |
| 추론 | `REASONING_*` | 아바타 `thinking`, "생각 중" 접힘 표시 (본문 표시는 설정에 따름) |
| 활동 | `ACTIVITY_SNAPSHOT`, `ACTIVITY_DELTA` | 진행 카드(예: "파일 12개 중 7개 처리") |
| 하위 에이전트 | `SUBAGENT_STARTED/FINISHED/ERROR` | 상태 레코드의 자식 레코드 (§4.4) |
| 확장 | `CUSTOM`, `RAW` | 에이전트 고유 이벤트 전달 (예: Hermes 원본) |

### 3.2 사람 개입 (승인)

- AG-UI에서 실행은 `interrupt` 결과로 끝날 수 있고, 사용자가 승인·수정·거절하면 다음 실행이 재개된다.
- Antee는 이 흐름을 승인 UI로 그대로 쓴다.
  - interrupt로 끝난 실행 → 커넥터가 상태 레코드를 `blocked`(kind=`permission`/`question`/`auth`)로 갱신 → 앱 승인 화면 + 푸시
  - 사용자 응답 → 커넥터가 AG-UI 재개 입력으로 에이전트에 전달
- Hermes는 Runs API의 `approval`·`clarify` 엔드포인트로 사람 개입을 지원한다. 단, Hermes는 실행을 끝내지 않고 도중에 멈추므로 AG-UI interrupt(실행 종료 + 새 실행으로 재개)로 옮기지 않고 상태 레코드 `blocked` + `CUSTOM`으로 표현한다(§3.3 "AG-UI 변환"). 두 응답 모두 같은 권한 경로를 쓰며 `execution_generation`으로 오래된 응답을 막는다(§3.3 확정 사항).
- 에이전트가 interrupt를 지원하지 않으면 커넥터 정책(도구 이름·인자 기반)으로 승인을 끼워 넣는다. DESIGN.md §14 열린 질문 3.

### 3.3 어댑터별 매핑

| 에이전트 | 원본 | 변환 |
|---|---|---|
| Hermes (1차: Runs API) | `POST /v1/runs` + `GET /v1/runs/{id}/events` 스트림(`tool.started`·`tool.completed` 등), `approval`·`clarify`·`stop` 엔드포인트 | 실행 → `RUN_STARTED/FINISHED`, 도구 → `TOOL_CALL_START/END`, approval 대기 → 상태 레코드 `blocked(permission)`, clarify 대기(`pending_controls[kind=clarify]`) → `blocked(question)`, 사용자 응답 → 해당 엔드포인트 호출, 취소 → `stop`. 필드 구조는 아래 확정 사항, 구현된 변환은 아래 "AG-UI 변환 (구현)" |
| Hermes (대비책: Chat Completions) | OpenAI 호환 SSE(`chat.completion.chunk`) + `hermes.tool.progress` | chunk → `TEXT_MESSAGE_*`, tool progress → `TOOL_CALL_START`/`TOOL_CALL_END` + 원본은 `CUSTOM(name="hermes.tool.progress")`로 보존. 요청 시작/종료 → `RUN_STARTED`/`RUN_FINISHED` |
| Claude Agent SDK | AG-UI 공식 통합이 존재 | 거의 그대로 통과 (후순위 어댑터) |
| 터미널 에이전트 (Claude Code, Codex 등) | PTY 출력 + OSC 7501 | AG-UI 텍스트 스트림은 만들지 않는다(화면 출력은 터미널 영역). 상태 레코드만 생성 (§5) |
| 일반 OpenAI 호환 | SSE | Hermes와 같되 tool progress 없음 |

**주의:** Hermes 이벤트 필드 구조는 실제 응답을 `connector/adapters/hermes/testdata/`에 캡처한 뒤 매핑한다. 현재 캡처 원본은 맥미니 `/Users/Shared/antee-workspace/fixtures/`에 있다(`capture-hermes.sh`로 재생성).

#### Hermes Runs API 확정 사항 (2026-12-15~16 캡처 + 설치된 Hermes 소스 기준)

출처 표기: **[캡처]** 실제 응답으로 확인, **[소스]** `gateway/platforms/api_server_runs.py`·`api_server_authority_runs.py`를 읽고 확인(응답은 아직 캡처하지 않음).

- **이벤트 스트림** `GET /v1/runs/{id}/events` **[캡처]**: SSE의 `data:` JSON 안 `event` 필드로 종류를 구분한다. 모든 이벤트에 `run_id`·`timestamp`·`seq`가 있다.
  - `tool.started` {tool, tool_call_id, preview} / `tool.completed` {tool, tool_call_id, duration, error}
  - `message.delta`, `run.completed` {output, usage, completed, partial, interrupted}, `run.cancelled` {interrupted, turn_exit_reason}
  - `approval.request`·`approval.settled`, `clarify.request`·`clarify.settled` (아래)
- **실행 상태** `GET /v1/runs/{id}` **[캡처]**: `status`(queued·running·waiting_for_approval·completed·failed·cancelled), `pending_controls`, `execution_generation`, `admission_id`, `session_id`, `output`, `usage`.
- **세션** **[캡처]**: `session_id`는 라벨이 아니라 대화 맥락이다. 같은 값이면 이전 대화를 기억하고, 다르면 격리된다. 세션은 `~/.hermes/state.db`에 남고 실행마다 여기서 이전 대화를 읽는다(**[소스]**, 재시작 뒤 기억 시험은 미캡처, DESIGN.md ADR-030). `execution_generation`은 세션 안에서 실행이 시작될 때마다 1씩 증가한다.
- **승인** **[캡처]**
  - `approval.request` {prompt_id, execution_generation, command(실행하려는 명령. Hermes가 비밀값만 가림), description(걸린 위험 규칙), choices: [once, deny, session, always]}
  - `POST /v1/runs/{id}/approval` 본문 키는 정확히 `{request_id(=prompt_id), execution_generation, choice}`. 키가 하나라도 다르면 `400 invalid_params`.
  - 성공: `200 {run_id, status:"resolved", prompt_id}` → `approval.settled` {prompt_id, execution_generation}. `approval.responded` 이벤트는 없다. 300초 타임아웃도 `settled`로 정리된다.
  - **[소스]** generation 불일치는 `409 stale_generation`, 대기 중이 아닌 prompt는 `409 approval_not_pending`.
- **되묻기(clarify)**
  - **[소스]** 모델이 `clarify` 도구를 호출할 때만 생긴다. 질문은 1~5개, 질문당 보기 최대 4개 + 자유 입력.
  - **[캡처]** `clarify.request` {kind:"clarify", prompt_id, execution_generation, question, choices, multi_select}. 같은 객체가 `GET /v1/runs/{id}`의 `pending_controls[]`에도 나온다. **`status`는 `running` 그대로다**(approval만 `waiting_for_approval`로 바뀜). 커넥터는 status가 아니라 `clarify.request`/`pending_controls`로 대기를 판단한다.
  - **[캡처]** Hermes가 표시용 문구를 덧붙인다: `question` 끝에 `Reply "skip" to skip this question.`, 첫 보기에 ` (Recommended)`. 앱에 그대로 보여 줄지 커넥터가 정리할지는 어댑터에서 정한다.
  - **[캡처]** `POST /v1/runs/{id}/clarify` 본문 키는 정확히 `{request_id(=prompt_id), execution_generation, answer}`. `answer`는 문자열(보기 원문 `"hello.md"`로 확인). 키가 다르면 `400 invalid_params`. 성공: `200 {run_id, status:"resolved", prompt_id}` → `clarify.settled` {prompt_id, execution_generation} → 도구가 끝나고 실행이 이어진다. 대기 기본값 90초, Antee 맥미니는 `agent.clarify_timeout: 300`(승인과 같은 값)으로 둔다. 넘기면 "응답 없음"으로 실행이 계속된다.
  - **[캡처]** 기본 설정의 API 세션에서는 모델에게 clarify 도구가 주어지지 않는다(**[소스]** 기본 툴셋 `hermes-api-server`가 clarify를 뺌. `platform_toolsets.api_server`에 clarify를 추가해 켠다). Antee 맥미니는 켜 두었다(`SETUP-MACMINI.md` §5-1). 모델은 질문을 텍스트로 쓰고 `run.completed`로 끝낸다. 이 경우 답은 같은 `session_id`의 새 run으로 보낸다.
  - **[캡처]** 도구 한 번 호출에 질문이 여러 개면 **질문마다 prompt가 따로, 차례로** 온다. 앞 질문이 `clarify.settled` 되어야 다음 `clarify.request`가 나온다(수십 ms 뒤). `tool.started`/`tool.completed`는 전체를 한 번 감싼다. 대기 시간(300초)은 질문마다 따로 걸린다.
  - **[캡처]** 자유 입력 질문은 `choices: []`(null 아님). `answer`는 문자열만 받는다(배열을 보내면 `400 invalid_params`). 다중 선택에 `"1,3"`을 보내면 번호로 풀리지 않고 그 글자 그대로 답 하나가 된다.
  - **[캡처]** 시간 초과도 `clarify.settled`로 끝난다(답한 경우와 이벤트가 같다). 답 못 받은 질문은 도구 결과에서 빈 값이 된다.
  - **[캡처]** 다중 선택은 **JSON 배열을 문자열로** 보낸다: `answer: "[\"work\",\"urgent\"]"` → 도구 결과 `user_response: ["work","urgent"]`. 보기 원문은 ` (Recommended)` 없이 보낸다.
  - **[캡처]** API 경로는 채팅 게이트웨이의 텍스트 해석(번호 `"1,3"`, `"skip"`)을 하지 않는다. `"skip"`을 보내면 건너뛰기가 아니라 `status:"answered", user_response:"skip"`이 된다.
  - **[캡처]** **건너뛰기는 빈 문자열** `answer: ""`(자유 입력), 다중 선택은 `"[]"`도 된다 → 도구 결과 `status:"skipped", user_response:null`. `answer: null`은 `400 invalid_params`. 보기 1개 선택 질문의 `""`는 아직 캡처하지 않았다(같은 경로라 동작할 것으로 봄).
  - **[캡처]** 도구 결과(모델이 받는 값): `{"responses":[{question, choices_offered, status:"answered"|"skipped"|"unanswered", user_response}], "outcome":"submitted"}`. 시간 초과된 질문은 `user_response: null`.
- **중단** **[캡처]**: `POST /v1/runs/{id}/stop` → `{run_id, status:"stopping", admission_id}` → `run.cancelled` {completed:false, interrupted:true, turn_exit_reason:"interrupted_by_user"} → 최종 status `cancelled`. 실행 중이던 도구는 `tool.completed {error:true}`로 끝난다.
- **실행 모델 지정** **[캡처]**: run 본문 `model`이 실제로 적용된다. 공급자가 지원하지 않는 모델도 접수(`202`)는 되고, 실행이 `failed`로 끝난다(output에 공급자 오류 `HTTP 400 ... not supported`). 상태의 `runtime.requested.model`에는 요청한 값만 남고 `runtime.provider/model`은 비어 있다.
- **Responses API** **[캡처]**: `previous_response_id`와 `conversation`(문자열 id) 모두 맥락을 이어간다. 단, 응답 객체의 두 필드는 항상 `null`로 돌아오므로 커넥터가 직접 기록한다. 스트림 이벤트는 OpenAI 표준(`response.created` → `output_item.added` → `output_text.delta`… → `output_text.done` → `output_item.done` → `response.completed`).

**상태 레코드 매핑:** `approval.request` → `blocked(kind=permission)`, clarify 대기 → `blocked(kind=question)`, `approval.settled`/`clarify.settled` → `working` 복귀, `run.completed` → `done`, `run.cancelled` → `idle`, `failed` → `error`.

#### 어댑터 계약 (구현: `connector/agent`)

어댑터는 바꿔 끼울 수 있게 계약 뒤에 둔다. 새 에이전트를 붙일 때는 계약을 구현하고 자기 `NewRun` 하나만 추가한다.

- `agent.Adapter[In]`: 실행 하나의 원본(`In`)을 **AG-UI 이벤트만** 만든다(`Convert(In)`, 스트림 밖 실패는 `Fail(message)`). 봉투·상태 레코드는 만들지 않는다. 계약 조항(첫 이벤트, 열고 닫기, 끝난 뒤 `ErrRunClosed`, 원본을 버리지 않고 `CUSTOM`으로, 원본 상한, 시각은 주입된 시계)은 `agent.go` 주석.
- AG-UI로 표현 못 하는 대기(실행 도중 승인·되묻기)와 도구 진행 문구는 **`CUSTOM`·`ACTIVITY_SNAPSHOT`에만** `status.Hint{kind, msg, approvalId}`를 붙여 알린다. kind는 `permission`·`question`(→ `blocked`) 또는 `status.KindWorking`(대기 해제·도구 진행 문구 → `working`). 다른 이벤트에 붙은 힌트는 정규화가 무시한다(이벤트 의미가 우선). `ACTIVITY_SNAPSHOT`에는 `working` 힌트만 받는다: `blocked` 힌트는 원본을 실은 `CUSTOM`에서만 오고, `ACTIVITY_SNAPSHOT`에 붙은 `blocked` 힌트는 무시한다. 승인 힌트는 승인 id와 사람이 볼 명령이 모두 있을 때만 낸다.
- `agent.Driver`: 세션 관리자(`connector/session`)가 에이전트를 다루는 제네릭이 아닌 경계(`Start`·`Pump`·`Approve`·`Clarify`·`Cancel`). `Run[In]`은 원본 타입마다 다른 타입이라 어댑터마다 이 계약으로 감싼다(구현: `hermes.Driver`). 승인 응답에 필요한 에이전트 내부 값은 Driver가 기억한다.
- `agent.Run`이 봉투를 조립하고, 상태 레코드는 **`status.Normalize` 한 곳**에서 §4.5 표대로 만든다. 어댑터와 무관하다.
- 계약 테스트 `agenttest.Suite.Check`: 모든 어댑터가 자기 캡처와 "모르는 원본" 견본(`Unknown(runID)`)을 넣어 같은 스위트를 돌린다. 순서 규칙, 끝난 뒤 `ErrRunClosed`, 모르는 원본 → `CUSTOM`, 다른 실행 원본 → 에러, 힌트는 `CUSTOM`·`ACTIVITY_SNAPSHOT`에만(`ACTIVITY_SNAPSHOT`은 `working`만), 진행 문구(계약 7, 형식은 `summary.CheckProgress`), 원본 상한, `proto/schema`·AG-UI 스키마 재귀 대조.
- 원본 상한: `rawEvent`·`CUSTOM value`는 64 KiB(`protocol.MaxRaw`). 넘으면 `{"truncated":true,"bytes":N}`로 바꾼다(중간을 자르면 JSON이 깨짐). **예외: 사람 개입 요청(`blocked` 힌트를 붙인 `CUSTOM`, 예: `hermes.approval.request`·`hermes.clarify.request`)의 value는 64 KiB 대신 1 MiB(`protocol.MaxBlockingRaw`, macOS 명령줄 상한 ARG_MAX와 같음)까지 허용한다.** 앱 승인 시트가 명령 전체를 보여야 하기 때문이다(잘린 명령을 승인하게 하지 않음). 1 MiB를 넘으면 어댑터는 힌트를 떼고(승인 요청으로 띄우지 않음) 64 KiB 상한을 적용한다 — 볼 수 없는 명령을 승인하게 하지 않는다. 공용 계약 스위트(`agenttest`)가 같은 상수로 모든 어댑터를 검사한다.
- 종료 원본은 항상 실행을 닫는다: 부속 필드(`usage` 등)를 못 풀면 그 필드만 버리고 `RUN_FINISHED`를 낸다("못 옮기면 `CUSTOM`" 규칙의 예외).
- **도구 진행 문구(계약 7):** 도구 호출을 열면(`TOOL_CALL_START`) 바로 뒤에 표준 `ACTIVITY_SNAPSHOT` {messageId=`<toolCallId>.summary`, activityType=`antee.tool.summary`, content=`{toolCallId, summary}`}(`proto/schema/tool-summary.schema.json`)를 `Hint{kind: working, msg: summary}`와 함께 낸다. 아래 "도구 진행 문구" 참고.
- 터미널 에이전트(OSC 7501)는 AG-UI를 만들지 않으므로 이 계약 밖이다(§5, 레코드를 그대로 씀).

#### 도구 진행 문구 (구현: `connector/summary`)

명령 원문은 모바일에서 길고 경로·인자가 드러나므로 **기본 표시는 짧은 요약 문구**다. 커넥터에는 LLM이 없어 기본 요약기는 **문구 표**다(`connector/summary/tool-phrases.json`, 바이너리에 내장).

- **원칙:** 문구는 도구 이름으로만 고른다(명령 원문은 보지 않음). 표의 한 줄은 `{"tool", "progress", "approval"}`이고 진행 문구(`"… 중..."`)와 승인 명사구 두 형태를 함께 갖는다. 도구 이름이 정확히 같은 줄만 쓰고, 없으면 `fallback`("도구 실행 중..."). 이름 조각으로 짐작하는 규칙은 두지 않는다(`"code"`가 엉뚱한 도구에 걸리는 식의 오표시 방지). 대신 표는 Hermes 도구 목록 캡처(`adapters/hermes/testdata/toolsets.json`, 꺼진 도구 포함 68개)의 이름을 전부 적고, `TestPhraseTableCoversToolsets`가 양방향(빠진 도구·사라진 도구)을 검사한다. **터미널은 명령이 하나든 여럿이든 항상 "명령어 실행 중..."**이라 요약이 명령을 잘못 말할 수 없다(예전의 셸 파서·확신 여부·`antee_show_command`는 없앴다).
- **예:** `read_file` → "파일 읽는 중..." / 승인 "파일 읽기" · `terminal`(`rm -rf /…/x`, `ls && rm -rf /` 모두) → "명령어 실행 중..." / 승인 "명령어 실행 승인 필요 · delete in root path" · `image_generate` → "이미지 만드는 중..." · 모르는 도구 → "도구 실행 중...".
- **표 검증·교체:** 커넥터는 시작할 때 표를 읽고 검증한다(`summary.Parse`): 문구마다 비지 않음·앞뒤 공백 없음·제어 문자(줄바꿈 포함) 없음·24글자 이하, 진행 문구는 `" 중..."`으로 끝남, 승인 문구는 `" 중..."`으로 끝나지 않음(명사구), `tool` 필수·중복 금지, 모르는 키 금지, JSON 값 뒤 데이터 금지. 커넥터 설정 폴더에 `tool-phrases.json`이 있으면 내장 표 대신 쓴다(`summary.Load`, 틀리면 시작 실패). 커넥터 진입점(`connector/cmd/connector`)이 시작할 때 `summary.Load`를 한 번 부른다. 읽은 표는 도구 목록 점검에 쓰고, `hermes.NewDriver`가 받아 실행마다 변환기에 넘긴다(`hermes.WithSummarizer`). 진입점이 Driver를 만드는 일은 포트를 여는 작업(tsnet)과 함께 한다. 그 전까지 진입점 밖에서 쓰는 변환기는 내장 표(`summary.Default()`)를 쓴다. Hermes 도구·스킬이 바뀔 때 훅이 이 파일만 고치게 하려는 자리다(훅은 아직 없음).
- **도구 목록 동기화:** 커넥터 시작 시(게이트웨이 재시작 감지는 아직 없음) 백그라운드 고루틴이 `GET /v1/toolsets`를 한 번 받아 `summary.Missing(표, 도구 이름들)`로 표에 없는 도구를 찾아 로그·설정 화면에 알린다. **이벤트 경로에서는 절대 부르지 않는다**: 문구 조회는 메모리의 표만 보므로 도구 호출마다 지연이 없다. 동기화가 실패하거나 늦어도 표시는 그대로다(빠진 도구는 `fallback` 문구). 구현: `hermes.Client.Tools`(GET /v1/toolsets, 꺼진 도구 포함) → 진입점의 `checkPhrases`가 빠진 도구를 경고 로그로 남긴다(설정 화면 알림은 아직 없음). 시간 안에(`toolsTimeout`) 못 받거나 목록이 비면 경고만 하고 넘어간다.
- **어디에 실리나:**
  - 타임라인 도구 행: `ACTIVITY_SNAPSHOT antee.tool.summary`의 `summary`(`toolCallId`로 짝). 원문은 `TOOL_CALL_START.rawEvent.preview`("자세히 보기").
  - 상태 `msg`(Live Activity·위젯·워치): `working`이면 요약 문구. 승인·되묻기가 풀리면 아직 열린 도구의 요약 문구로 돌아간다(끝난 도구의 문구는 되살리지 않는다: 열린 도구가 없으면 빈 msg).
  - 승인(`blocked(permission)`) `msg`(푸시·잠금 화면): `"<approval> 승인 필요 · <위험 규칙>"`. `approval.request`에는 도구 이름이 없어 **지금 열린(가장 나중에 연) 도구 호출의 문구**를 쓴다. 캡처에서는 `terminal`이 열린 채 오므로 `"명령어 실행 승인 필요 · <위험 규칙>"`. 열린 도구가 없으면 `fallback`("도구 실행 승인 필요 · …")이다(짐작하지 않음).
  - 앱 승인 시트: 승인 원본 `CUSTOM` value의 `command`(전체, 에이전트 원본 그대로)를 접힌 "자세히 보기"로 보여 준다.
- **왜 `ACTIVITY_SNAPSHOT`인가:** AG-UI `TOOL_CALL_START`는 `unevaluatedProperties: false`라 필드를 더할 수 없고, `rawEvent`는 에이전트 원본 자리다. 진행 정보는 AG-UI의 활동 이벤트가 맞는 자리라 새 이벤트를 만들지 않는다.
- **교체:** 요약기는 `summary.Summarizer` 계약 뒤에 있고 기본은 `summary.Default()`, 어댑터 주입은 `hermes.WithSummarizer`. 모든 구현은 `summarytest.Check`(결과가 문구 표 안의 항목·결정적)를 통과해야 한다.

#### Hermes Runs API → AG-UI·상태 레코드 변환 (구현: `connector/adapters/hermes/agui.go`)

AG-UI 사실은 고정한 스키마 `proto/vendor/ag-ui/1.0/schema.json`과 스펙 문서(docs.ag-ui.com/spec/1.0, 저장소 `docs/spec/1.0/`)로 확인했다. 기대값은 `testdata/golden/<시나리오>.jsonl`(골든 테스트, `-update`로 재생성).

| Hermes 이벤트 | AG-UI (`ch: agui`) | 상태 레코드 (`ch: status`, 루트) |
|---|---|---|
| 실행의 첫 이벤트 (Hermes에는 시작 이벤트가 없음) | 먼저 `RUN_STARTED` {threadId=session_id, runId=run_id, protocolVersion "1.0"} | `working` |
| `message.delta` | 열린 메시지가 없으면 `TEXT_MESSAGE_START`(role assistant, messageId `<run_id>.m<n>`), 그다음 `TEXT_MESSAGE_CONTENT` | 변화 없음 |
| `tool.started` | 열린 텍스트 메시지 `TEXT_MESSAGE_END` → `TOOL_CALL_START` {toolCallId=tool_call_id, toolCallName=tool} → `ACTIVITY_SNAPSHOT antee.tool.summary` {toolCallId, summary=요약(tool, preview)}. tool·tool_call_id가 비었거나 이미 쓴 id면 `CUSTOM` | `working`, msg=요약 문구(preview 원문은 rawEvent에만) |
| `tool.completed` | `TOOL_CALL_END`. 열려 있지 않은 id면 `CUSTOM` | 변화 없음 |
| `approval.request` | `CUSTOM` name=`hermes.approval.request`, value=원본(상한 예외) | `blocked(permission)`, msg=`"<승인 명사구> 승인 필요 · <description>"`(명령 원문 없음), approvalId=prompt_id (§4.8). `prompt_id`나 `command`가 비었으면 변화 없음(CUSTOM만, value는 상한 적용) |
| `clarify.request` | `CUSTOM` name=`hermes.clarify.request`, value=원본(상한 예외) | `blocked(question)`, msg=질문(끝의 `Reply "skip"…` 안내 제거). `prompt_id`가 비었으면 변화 없음 |
| `approval.settled` / `clarify.settled` | `CUSTOM` name=`hermes.<이벤트>` | `working`, msg=열린 도구의 진행 문구(없으면 빈 msg), approvalId=풀린 `prompt_id` |
| `run.completed` | 열린 메시지·도구 호출 닫기 → `RUN_FINISHED` {usage: [{inputTokens, outputTokens, totalTokens}]}. usage를 못 풀면 usage만 빼고 닫는다 | `done` |
| `run.cancelled` | 열린 것 닫기 → `RUN_FINISHED` {outcome: {type: "cancelled"}} | `idle` |
| 실패 (`GET /v1/runs/{id}` status `failed`) | `RUN_ERROR` {message=output} | `error`, msg=output |
| 그 밖의 이벤트, 풀 수 없는 아는 이벤트 | `CUSTOM` name=`hermes.<이벤트>`, value=원본 | 변화 없음 |

- 원본 보존: 도구·종료 이벤트는 AG-UI 공통 필드 `rawEvent`에 Hermes 원본을 싣는다(`tool.completed`의 error·duration 등). 단 `run.completed`의 `output`은 `message.delta`와 같은 내용이라 뺀다. `timestamp`는 Hermes 초(소수)를 밀리초 정수로 바꾼다(스펙: 정수, 관례상 epoch ms). 원본에 시각이 없으면 커넥터 시계.
- 봉투 `id`는 `<run_id>.<n>`(실행 안에서 순번), `ts`는 이벤트 timestamp(UTC).
- 실행이 닫힌 뒤(`RUN_FINISHED`·`RUN_ERROR`) 온 이벤트는 보내지 않고 `ErrRunClosed`로 호출자에게 알린다(스펙: 닫힌 실행에 더 보내지 않음).

**AG-UI 1.0 스펙과 이 문서의 차이 (2026-12-16 확인, 위 구현은 스펙을 따름):**

1. **승인·되묻기는 AG-UI interrupt로 보내지 않는다.** AG-UI의 interrupt는 실행을 `RUN_FINISHED {outcome: {type: "interrupt", interrupts: [...]}}`로 **끝내고**, 답은 `resume`을 실은 **새 실행**으로 보낸다("소비자→생산자 실행 중 채널이 없다"). Hermes는 같은 실행 안에서 멈췄다가 이어지므로 이 모델에 맞지 않는다. 그래서 Hermes의 대기는 `CUSTOM` + 상태 레코드 `blocked`로만 표현한다. §3.2의 interrupt 흐름은 AG-UI를 그대로 말하는 에이전트(Claude Agent SDK 등)에 해당한다.
2. **`TOOL_CALL_END`는 "도구 실행 끝"이 아니라 "인자 전송 끝"이다.** 도구 결과는 `TOOL_CALL_RESULT`(messageId·content 필수)로 따로 온다. Hermes `tool.completed`에는 결과 본문이 없어(preview `""`) `TOOL_CALL_RESULT`를 만들지 않고(내용을 지어내지 않음), Hermes가 인자를 주지 않으니 `TOOL_CALL_ARGS`도 없다. `TOOL_CALL_END`를 `tool.completed` 시점에 보내는 것은 스펙상 허용된다(닫는 시점은 생산자 재량). 앱은 END를 "도구 끝남"으로 해석하지 말고 상태 레코드를 본다.
3. **취소는 `RUN_FINISHED` + `outcome: cancelled`** (1.0에서 추가). 성공으로도 실패로도 보고하면 안 된다.
4. **텍스트 메시지와 도구 호출은 겹쳐도 된다.** 스펙은 실행이 끝나기 전에 닫으라고만 한다. 도구 앞에서 메시지를 닫는 것은 Hermes 응답 단위에 맞춘 선택이다.
5. **실패 이벤트는 미확인.** `model-bogus` 캡처에는 이벤트 스트림이 없고 최종 상태(`failed`, output=공급자 오류)만 있다. 그래서 변환기는 `Fail(message)`(run_id는 생성 때 고정, 시각은 주입된 시계)를 따로 두고, 스트림이 종료 이벤트 없이 끝나면 호출자가 `GET /v1/runs/{id}`로 확인해 넘긴다. 실패 이벤트가 캡처되면 매핑을 추가한다(그전까지는 `CUSTOM`으로 넘어감).

#### 확장안 — 추후 검토: 도구별 완료 (`TOOL_CALL_RESULT`) (2026-12-20, DESIGN.md ADR-029, 미구현)

- **문제:** Hermes는 도구마다 `tool.completed`를 보낸다 **[캡처]** (`testdata/run-basic.events.sse` 7·13행: `{tool, tool_call_id, duration, error:false, preview:"", seq}`, `run-stop.events.sse` 9행: 중단 시 `error:true`). 커넥터는 이것을 `TOOL_CALL_END`로만 옮긴다(위 표). 그런데 END는 스펙상 "인자 전송 끝"이라(차이 2) 앱 `ChatStore`는 결과(`TOOL_CALL_RESULT`)나 실행 종료(`RUN_FINISHED`·`RUN_ERROR`)가 와야 도구 줄을 끝난 것으로 바꾼다(`ChatStore.swift` `ToolActivity.Phase` 주석). 그래서 도구 줄은 각 도구가 끝나도 **실행이 끝날 때까지 "진행 중"**으로 보이고, 실패한 도구도 구분되지 않는다. 상태 레코드 `msg`도 마지막 도구의 진행 문구("파일 읽는 중")가 다음 이벤트가 올 때까지 남는다.
- **제안:** 커넥터 정규화(`agui.go` 변환 한 곳)에서 `tool.completed`를 `TOOL_CALL_END` **바로 뒤에** `TOOL_CALL_RESULT`로도 옮긴다. AG-UI 1.0에서 "도구가 끝났다"를 말하는 이벤트는 `TOOL_CALL_RESULT` 하나뿐이다(새 이벤트를 만들지 않는다).

  ```json
  {"type": "TOOL_CALL_RESULT", "messageId": "<tool_call_id>.result", "toolCallId": "<tool_call_id>",
   "content": "", "role": "tool", "timestamp": 1797400883519,
   "rawEvent": {"event": "tool.completed", "error": false, "duration": 0, "...": "Hermes 원본(상한 적용)"}}
  ```

  - `content`는 필수인데 Hermes는 결과 본문을 주지 않는다. **빈 문자열**로 둔다(내용을 지어내지 않는다는 기존 원칙 유지). 앱은 빈 `content`를 "결과 본문 없음"으로 보고 본문 칸을 그리지 않는다.
  - 실패 여부: `ToolCallResultEvent`에는 `error` 필드가 없다(스키마 `unevaluatedProperties: false`. `error`는 `ToolMessage`에만 있다). 그래서 성공·실패는 이미 있는 Antee 활동 `ACTIVITY_SNAPSHOT antee.tool.summary`를 같은 `messageId`(`<tool_call_id>.summary`)로 **교체**해 알린다: `{toolCallId, summary: <완료 문구>, outcome: "ok" | "error"}`. `outcome`은 Antee가 정한 활동 내용이라 AG-UI 스키마를 건드리지 않는다(구현 때 `proto/schema`의 `ToolSummary`에 선택 필드로 추가). 저장 기록(§6B)에서는 `ToolMessage.error`(문자열, 예: `"도구 실패"`)로 남긴다.
  - `messageId`를 `<tool_call_id>.result`로 고정하는 이유: 같은 도구의 결과가 두 번 만들어져도 앱이 messageId로 한 번만 반영하고, 저장소(§6B)에서도 같은 키로 멱등 저장된다.
- **경계 사례:**
  - **`tool.completed`가 오지 않음:** 실행 종료 때 열린 도구를 닫는 지금 동작(END만)을 유지한다. 결과를 지어내지 않으므로 RESULT는 만들지 않고, 앱은 지금처럼 `RUN_FINISHED`·`RUN_ERROR`로 끝난 것으로 본다(`RUN_FINISHED cancelled`면 "중단됨"). 중단 때 Hermes는 `tool.completed {error:true}`를 먼저 보내므로(**[캡처]** `run-stop`) 보통은 RESULT가 온다.
  - **중복:** 이미 닫은 `tool_call_id`의 `tool.completed`는 지금처럼 `CUSTOM`으로만 넘긴다(RESULT 두 번 없음).
  - **순서 뒤바뀜(`started`보다 먼저 온 `completed`):** 열린 적 없는 id라 `CUSTOM`. 커넥터가 버퍼에 들고 기다리지 않는다(Hermes 스트림은 `seq` 순서라 캡처에서 본 적 없음).
  - **병렬 도구:** 지금도 `openTools` 목록으로 id마다 따로 연다. 완료는 id로 찾아 그 도구만 닫는다. 캡처는 모두 순차였고 병렬 호출은 **미캡처**라, 구현 전에 병렬 도구 시나리오를 캡처한다.
  - **닫힌 실행 뒤 도착:** 지금처럼 `ErrRunClosed`로 버린다.
- **상태 레코드 영향:** `tool.completed`에 상태 힌트(`working`)를 단다. `msg`는 아직 열린 도구 중 가장 나중 것의 진행 문구, 열린 도구가 없으면 빈 `msg`(이미 끝난 도구 문구를 남기지 않는다. `approval.settled`와 같은 규칙). 실패한 도구 하나로 실행 레코드를 `error`로 바꾸지 않는다: 모델이 실패를 보고 다른 방법으로 이어 가는 경우가 흔하므로 실행 결과는 `RUN_FINISHED`·`RUN_ERROR`로만 정한다. 도구별 자식 레코드(`run/<runId>/tool/<id>`)는 만들지 않는다: 레코드 상한(256)을 빨리 채우고 아바타·워치는 루트만 보기 때문이다.
- **해야 할 일(구현 때):** 골든 파일 재생성, `ToolSummary.outcome` 스키마·생성 코드, `ChatStore`가 RESULT로 도구 줄을 닫는 경로는 이미 있으므로 앱은 `outcome` 표시만 추가, 병렬 도구 캡처.

### 3.4 SDK

- AG-UI 공식 SDK는 TypeScript·Python·.NET이고, Swift·Go는 커뮤니티 SDK다.
- Antee는 커뮤니티 SDK에 의존하지 않고 **AG-UI JSON Schema에서 Go·Swift 타입을 직접 생성**한다. 필요하면 커뮤니티 SDK 코드는 참고만 한다.

## 4. 상태 레코드 (`ch: "status"`) — OSC 7501 의미 체계

### 4.1 왜 OSC 7501인가

- OSC 7501(Program Status Protocol)은 Ghostty 메인테이너가 만든 범용 터미널 프로토콜로, 프로그램이 터미널에 "대기 / 작업 중 / 사용자 대기 / 완료 / 실패와 그 이유"를 알리는 표준이다. Rex가 구현하고 있다.
- 상태 종류, 사용자 대기의 세부 종류(권한·질문·인증), 진행률, 계층 id, 그리고 **언제 상태가 사라지는가**(수명 규칙)까지 정의돼 있다. 에이전트 상태를 사용자에게 보여주는 데 필요한 것이 이미 정리돼 있으므로, 자체 상태 체계(`agent.status`)를 만들지 않고 이 의미 체계를 따른다.
- 스펙 원칙도 Antee 철학과 같다. **프로토콜은 상태만 전달하고, 표현은 받는 쪽이 정한다.** Antee에서는 아바타·알림·워치가 표현을 맡는다.
- 기준 버전: Program Status Protocol revision 0.4 (2026-10-10).

### 4.2 상태 값

| state | 의미 (스펙) | 수명 (스펙) | Antee 표현 |
|---|---|---|---|
| `idle` | 쉬는 중, 다음 지시 대기 | 교체·삭제될 때까지 | 아바타 숨쉬기 |
| `working` | 실행 중, `progress` 선택 | 교체·삭제·프로세스 종료·다음 셸 프롬프트까지 | 작업 모션 + 진행률 링 |
| `blocked` | 사용자가 행동해야 진행 가능. `kind`·`msg` 사용 | `working`과 같음 | 손 들기 + 배지 + 푸시 |
| `done` | 끝났고 **사용자가 아직 결과를 안 봄** | 프로세스 종료·셸 프롬프트에도 유지 | "결과 있어요" 배지. 사용자가 열람하면 `idle`로 |
| `error` | 실패하고 멈춤 | `done`과 같음 | 난처한 표정 + 오류 요약 |
| `clear` | 상태가 아님. 해당 레코드와 자식 삭제 | — | 표시 제거 |

`blocked`의 `kind`:

| kind | 의미 | Antee 동작 |
|---|---|---|
| `permission` | 권한 승인 필요 | 승인 UI [허락/거절], 워치 승인 가능 |
| `question` | 사용자 답변 필요 | 답변 입력 UI, 음성 답변 |
| `auth` | 인증 필요 (로그인, 비밀번호 등) | "맥미니에서 직접 처리해 주세요" 안내 (자격증명은 원격으로 받지 않음) |

### 4.3 Antee 레코드 스키마

OSC 7501의 키를 그대로 쓰고, Antee에 필요한 필드만 덧붙인다.

```json
{
  "agentId": "hermes",
  "id": "deploy/us-east",
  "state": "blocked",
  "kind": "permission",
  "progress": 40,
  "app": "hermes",
  "title": "us-east 배포",
  "msg": "프로덕션 DB 마이그레이션을 실행해도 될까요?",
  "source": "agui",
  "updatedAt": "2026-12-11T14:41:03+09:00",
  "seenAt": null,
  "approvalId": "ap_789"
}
```

| 필드 | 출처 | 설명 |
|---|---|---|
| `id`, `state`, `kind`, `progress`, `app`, `title`, `msg` | OSC 7501 | 의미·제약 동일. 단, Antee 내부에서는 `msg`·`title`을 base64가 아닌 UTF-8 문자열로 저장. `msg`는 4096바이트 이하이고 명령 원문을 넣지 않는다(§4.8) |
| `agentId` | Antee | 어느 에이전트(어느 커넥터 세션)의 레코드인지 |
| `source` | Antee | `agui` / `osc7501` / `hermes` / `connector` |
| `seenAt` | Antee | `done`·`error`를 사용자가 확인한 시각. 확인하면 `idle`로 전환 |
| `approvalId` | Antee | `blocked(permission)`·`blocked(question)`일 때 응답할 요청 id(`approval.respond`·`clarify.respond`, §6). `working`이면 방금 풀린 요청 id(대화 기록이 그 요청만 닫는다, §6B. 없으면 기다리던 요청 모두). Hermes는 `prompt_id` |

규칙 (스펙 준수):
- 레코드는 id당 하나. 갱신은 **전체 교체**다(부분 갱신 없음). 키를 매번 반복한다.
- 알 수 없는 state가 오면 그 보고 전체를 무시한다.
- `progress`가 없으면 진행률 미정(스피너)이다.
- 에이전트당 레코드 상한 256개, 초과 시 가장 오래 갱신되지 않은 레코드부터 제거한다.

### 4.4 계층 (id 경로)

- `/`로 부모·자식을 표현한다(최대 8단계, 128바이트). 부모가 없어도 자식이 존재할 수 있다.
- 루트(id 없음) = 에이전트 전체 상태. 자식 = 하위 작업·하위 에이전트.
- 매핑:
  - AG-UI `SUBAGENT_STARTED` → 자식 레코드 `sub/<subagentId>` `working`
  - AG-UI `STEP_STARTED` → 자식 레코드 `step/<stepName>` (설정으로 표시 여부 선택)
  - 터미널 에이전트의 OSC 7501 자식 레코드 → 그대로
- UI: 아바타는 **루트 레코드**를 표현하고, 상세 화면에서 자식 트리를 펼쳐 보여준다. 자식 중 하나라도 `blocked`이면 루트에 배지를 단다.
- **실행별 레코드(구현: `agent.Run`, `server.Hub`, `status.Summarize`):** 에이전트 실행은 자식 레코드 `run/<runId>`에 쓴다. 루트는 커넥터가 그 에이전트의 실행 레코드들로 만든 요약이다: 가장 급한 상태(`blocked` > `error` > `working` > `done` > `idle`), 같으면 최근 갱신. 그래서 실행 둘이 동시에 돌아도 A의 `blocked`가 B의 `done`에 가려지지 않는다(2026-12-18 결정). 실행 레코드가 바뀔 때마다 Hub가 루트를 다시 계산해 바로 뒤 순번으로 보내고, 실행이 하나도 남지 않으면 루트는 `idle`이다. 킬 스위치 레코드 `halt`(§6)도 루트 요약에 들어간다. `run/`으로 시작하는 id와 `halt`는 커넥터가 쓰는 자리다: 터미널 에이전트(OSC 7501)의 자식 레코드를 붙일 때 이 접두사와 겹치지 않게 한다.
- 끝난 실행 레코드는 에이전트마다 최근 16개만 남기고 오래된 것부터 `clear`한다(`session.keepFinished`). `status.seen`은 아직 없다.

### 4.5 입력별 정규화 규칙

구현은 `connector/status`의 `Normalize` 한 곳이다(어댑터와 무관). 에이전트 실행에서 나온 행의 "루트"는 실제로는 그 실행의 레코드 `run/<runId>`이고, 에이전트 루트는 실행 레코드들의 요약이다(§4.4). 표의 각 행은 `status_test.go` 테이블 테스트로 확인한다. `msg`는 UTF-8 4096바이트(OSC 7501 한도)에서 글자 경계로 자른다.

| 입력 | 레코드 변환 |
|---|---|
| AG-UI `RUN_STARTED` | 루트 `working` |
| AG-UI `TEXT_MESSAGE_*` 진행 중 | 루트 `working` 유지 (아바타는 별도로 `speaking` 표현) |
| AG-UI `TOOL_CALL_START` | 변화 없음. 진행 문구는 바로 뒤 `ACTIVITY_SNAPSHOT antee.tool.summary`의 힌트로 온다(§3.3 "도구 진행 문구") |
| AG-UI `ACTIVITY_*`에 진행률 정보 | `progress` 반영 |
| AG-UI `RUN_FINISHED` (정상) | 루트 `done` (사용자 미확인) |
| AG-UI `RUN_FINISHED` (interrupt) | 루트 `blocked` + `kind` |
| AG-UI `RUN_ERROR` | 루트 `error` |
| Hermes `hermes.tool.progress` | 루트 `working`, `msg`=도구 진행 요약 문구(§3.3 "도구 진행 문구", 원문 금지) |
| 터미널 OSC 7501 | 파싱 후 그대로 (§5) |
| 커넥터가 에이전트와 연결 끊김 | 실행 레코드 `error`(msg="에이전트 응답 없음", 실행 상태가 `failed`면 그 output). 구현: `hermes.Driver.Pump`. 앱 연결 끊김은 앱이 로컬에서 `offline` 표현 |
| 사용자가 실행을 중단 | 루트 `idle` (스펙: 사용자 인터럽트 시 idle 보고) |
| `antee_ui.show(mode=ask)` | 루트(또는 해당 하위 작업) `blocked(kind=question)`, `msg`=surface `title` (`docs/GENERATIVE-UI.md` §3.3) |
| `ask` surface에 action 수신 또는 만료 | `working` |
| 어댑터 힌트(`status.Hint`, `CUSTOM`·`ACTIVITY_SNAPSHOT`에만, §3.3) | `permission`·`question`이면 루트 `blocked(kind)`+`msg`+`approvalId`, `working`(대기 해제·도구 진행 문구)이면 루트 `working`+`msg` |

### 4.6 아바타 표현 상태와의 관계

상태 레코드는 **에이전트의 상태**이고, 아바타에는 **표현 상태**가 몇 개 더 있다. 앱이 둘을 합성한다.

| 아바타 표현 | 결정 근거 |
|---|---|
| idle / working / blocked / done / error | 루트 상태 레코드 |
| thinking | AG-UI `REASONING_*` 진행 중 (레코드는 working) |
| speaking | TTS 재생 중 또는 `TEXT_MESSAGE_CONTENT` 수신 중 (레코드는 working) |
| offline | 앱이 커넥터에 연결하지 못함 (레코드와 무관, 앱 로컬 판단) |

아바타가 상태별로 어떤 영상을 트는지는 `docs/DESIGN.md` §8.2. 착용(외형 변경)은 보류 중이다(§8.2.1).

### 4.7 프레임 예시

```json
{
  "v": 1, "id": "…", "ch": "status", "ts": "2026-12-11T14:41:03+09:00",
  "agentId": "hermes",
  "body": {
    "op": "upsert",
    "record": { "id": null, "state": "working", "progress": 65, "app": "hermes", "msg": "PR 리뷰 코멘트 정리 중" }
  }
}
```

- `op`: `upsert` / `clear` / `snapshot`(재연결 시 전체 레코드 목록)
- 앱은 재연결 시 `snapshot`으로 전체 상태를 복원한다.

### 4.8 상태 변화와 푸시

- 스펙은 터미널이 레코드가 바뀔 때 알림을 보내도 되고, 알림 같은 외부 효과는 빈도를 제한해야 한다고 정한다. Antee 푸시 규칙:

| 전환 | 푸시 | 비고 |
|---|---|---|
| → `blocked` | 즉시 (승인 버튼 포함) | 워치로 미러링 |
| → `done` | 설정에 따라 (기본: 5분 이상 걸린 작업만) | |
| → `error` | 즉시 | |
| → `working`, `idle` | 없음 | 위젯·Live Activity만 갱신 |

- 푸시·잠금 화면·워치 본문은 상태 레코드 `msg`다. 그래서 `msg`에 **명령 원문을 넣지 않는다.**
  - `blocked(permission)`: `msg`=요약 명사구 + 걸린 위험 규칙(예: "명령어 실행 승인 필요 · delete in root path"). 명령 원문은 앱 안 고정 네이티브 승인 시트의 접힌 "자세히 보기"에서만 보여 준다(승인 요청 원본 `CUSTOM` value에서 읽음).
  - `blocked(question)`: `msg`=질문 문장만. 보기·입력은 앱 안 질문 카드.
  - `working`: `msg`=도구 진행 요약 문구만(예: "파일 읽는 중...", §3.3 "도구 진행 문구"). Live Activity도 잠금 화면에 보이므로 원문을 넣지 않는다.
- 같은 레코드의 푸시는 최소 간격(기본 30초)을 둔다.
- 알림에는 출처(어느 커넥터·어느 에이전트)를 표시한다.

## 5. 터미널 에이전트와 OSC 7501 수신

### 5.1 목적

Claude Code·Codex처럼 **터미널에서 도는 에이전트**도 Antee 아바타와 알림으로 보이게 한다. 이런 에이전트는 AG-UI를 말하지 않지만 OSC 7501을 보고할 수 있다(스펙 발표 시점에 Terraform, Claude 등에서 프로토타입이 나왔다고 알려짐. 실제 지원 범위는 실측 필요).

> **보류 (2026-12-18, DESIGN.md ADR-022):** 이 절의 수집 구현은 보류한다. 필요해지면 방식 B(Rex 연동)를 먼저 검토한다.

### 5.2 방식 A: Antee PTY 래퍼 (기본)

- `antee run -- claude` 처럼 커넥터가 PTY를 열고 그 안에서 에이전트를 실행한다. 사용자는 터미널에서 평소처럼 쓴다.
- 래퍼는 출력 스트림에서 `ESC ] 7501 ; … ST`를 찾아 파싱해 상태 레코드로 만든다. 터미널 표시용 출력은 그대로 통과시킨다.
- **기능 질의 응답:** 프로그램이 `ESC ] 7501 ; ? ST`를 보내면, 래퍼는 지원 터미널처럼 `?`(그리고 `states=`·`kinds=` 목록)로 응답한다. 상위 터미널(Rex, Ghostty 등)도 지원한다면 원본 시퀀스를 그대로 전달해 양쪽 모두 상태를 받게 한다.
- OSC 133(셸 통합)의 프롬프트 시작(`133;A`)을 감지하면 스펙대로 `working`·`blocked` 레코드를 제거한다. 프로세스 종료 시에도 제거하고, `done`·`error`는 유지한다.
- 같은 PTY에 OSC 9;4(진행률)만 오는 프로그램은 루트 레코드로 매핑하되, OSC 7501을 한 번이라도 받으면 매핑을 멈춘다(스펙 권고).

### 5.3 방식 B: Rex 연동 (선택)

- 사용자가 에이전트를 Rex에서 돌리는 경우, Rex 서버가 이미 OSC 7501 레코드를 저장하고 Lua 이벤트(`program_status`)를 발생시키는 것으로 알려져 있다.
- Rex 설정(Lua)에서 이 이벤트를 커넥터의 로컬 엔드포인트로 전달하면, PTY 래퍼 없이 Rex 세션의 에이전트 상태를 Antee로 가져올 수 있다.
- Rex의 Lua 이벤트 형식과 외부 전송 가능 여부는 실측이 필요하다.

### 5.4 파서 보안 규칙 (스펙 준수)

- 시퀀스 전체 4096바이트 초과, base64 오류, 디코딩된 `msg`·`title`에 제어 문자가 있으면 **보고 전체를 버린다.**
- 키는 `[a-z]+`, 값은 `[A-Za-z0-9_.,+/=-]*`만 허용. 잘못된 쌍은 건너뛰고, 모르는 키는 무시, 중복 키는 마지막 값.
- `msg`·`title`은 **절대 마크업으로 해석하지 않는다.** bidi 오버라이드·보이지 않는 서식 문자는 무력화한 뒤 표시한다.
- 터미널(래퍼)은 기능 질의 응답 외에는 프로그램에 아무 데이터도 돌려주지 않는다.
- 파서는 퍼징 테스트를 포함한다.

### 5.5 Antee가 OSC 7501을 "보내는" 경우

- 커넥터 자체 CLI(`antee` 명령)도 긴 작업(예: 사진 인덱싱, 메시지 백필)에서 OSC 7501을 보고해, 사용자가 Rex·Ghostty에서 커넥터 작업 상태를 볼 수 있게 한다. 우선순위 낮음.

## 6. Antee 확장 채널 (`ch: "antee"`)

AG-UI 범위 밖의 메시지. `body.type`으로 구분한다.

| 방향 | type | 설명 |
|---|---|---|
| 앱→커넥터 | `hello` | 앱 버전, 기기 id, 지원 기능(지원 AG-UI 버전, 상태 프로토콜 버전, A2UI 버전과 `a2uiRendererCapabilities.supportedCatalogIds`) |
| 커넥터→앱 | `welcome` | 커넥터 버전, 에이전트 목록, 지원 버전(`agui`·`status`), `instance`(커넥터 프로세스마다 새 값. 바뀌었으면 커넥터가 다시 시작해 메모리에만 있던 진행 중 실행·대기 요청이 사라졌다는 뜻이고, 앱은 아직 `RUN_STARTED`를 못 받은 메시지를 더 기다리지 않는다). 서버 시각은 봉투 `ts` |
| 앱→커넥터 | `device.register` | APNs 토큰 + 기기 공개키 |
| 앱→커넥터 | `run.start` | `{agentId, threadId?, input}`. 사용자 메시지로 실행 시작. `threadId`가 없으면 커넥터가 새로 만든다(Hermes `session_id`). `runId`는 에이전트가 정하고 스트림의 `RUN_STARTED`로 알린다. AG-UI `RunAgentInput`(앱이 runId·messages를 정함)은 Hermes 모델(서버가 run_id를 만들고 입력 문자열 하나)과 맞지 않아 쓰지 않는다(2026-12-18 결정) |
| 앱→커넥터 | `run.resume` | AG-UI interrupt로 끝난 실행을 재개. interrupt를 내는 어댑터가 생길 때 정의 |
| 앱→커넥터 | `run.cancel` | `{runId}`. 실행 중단 → `RUN_FINISHED`(cancelled) + 실행 레코드 `idle` |
| 앱→커넥터 | `status.seen` | `done`·`error` 레코드 확인 처리 |
| 앱→커넥터 | `routine.run` | 루틴 실행 |
| 앱→커넥터 | `sensor.event` | 센서 이벤트 (`docs/SENSORS.md` §9) |
| 앱→커넥터 | `file.list` / `file.read` | 공유 작업 폴더 파일. 바이트는 봉투가 아니라 `GET /v1/files/{경로}`로 받는다(§2) |
| 커넥터→앱 | `access.log` | 접근 로그 항목 (`docs/SENSORS.md` §11) |
| 커넥터→앱 | `registry.snapshot` | 센서 레지스트리·Antee 폴더 단축어 목록 |
| 커넥터→앱 | `surface.closed` | 생성형 UI surface가 응답·만료·닫힘으로 읽기 전용이 됨 (`surfaceId`, `reason`, `answeredBy`) |
| 양방향 | `thread.list`·`thread.messages`·`thread.update`·`thread.upserted` (+ `*.result`) | 대화 목록·기록·제목/보관. §6B |
| 양방향 | `soul.begin`·`soul.session`·`soul.answer`·`soul.revise`·`soul.apply`·`soul.keep`·`soul.reask`·`soul.cancel` | SOUL.md 온보딩(커넥터 구현 2026-12-22, 앱 미구현). §6C |
| 양방향 | `error` | 코드, 메시지, 원 요청 id |

승인 요청은 별도 메시지가 아니라 **상태 레코드 `blocked(kind=permission)` + `approvalId`**로 표현하고, 응답은 `run.resume`(AG-UI interrupt를 지원하는 에이전트) 또는 `approval.respond`(Hermes 실행 도중 승인, 커넥터 정책 승인, 파일 복사 승인 등)로 보낸다. 되묻기(`blocked(kind=question)`)는 `clarify.respond`로 답한다.

| 방향 | type | 설명 |
|---|---|---|
| 앱→커넥터 | `approval.respond` | `{approvalId, decision}`. decision은 `once`·`session`·`deny` |
| 앱→커넥터 | `clarify.respond` | `{approvalId, answer}`. answer는 보기 원문 또는 자유 입력, 다중 선택은 JSON 배열 문자열, 건너뛰기는 `""`(§3.3 확정 사항) |
| 앱→커넥터 | `agent.halt` | `{}`. 킬 스위치: 모든 실행 취소 + 에이전트 게이트웨이 정지(아래 "킬 스위치") |
| 앱→커넥터 | `agent.resume` | `{}`. 킬 스위치 해제: 게이트웨이를 다시 켜고 `halt` 레코드를 지운다 |

**세션 경계 (구현: `connector/session`, `hermes.Driver`, 2026-12-18)**

- 목적: 앱 프레임으로 에이전트 실행을 시작·중단하고 사람 응답을 넘긴다. 대상: 커넥터(에이전트 계정)와 tailnet의 앱. 제약: 응답에 필요한 에이전트 내부 값(`execution_generation`)은 앱에 노출하지 않는다, 앱이 보낸 값은 커넥터가 다시 검증한다. 성공 기준: 가짜 Hermes(캡처 재생)로 시작→승인·되묻기→완료·중단·실패 흐름이 테스트로 돈다. 범위 밖: 포트 열기·기기 인증(tsnet), `status.seen`, `run.resume`, 경로 단위 영구 허용 정책.
- 처리 실패는 HTTP 응답이 아니라(204 = 저장됨) 원 프레임 봉투 id를 `requestId`로 단 `error`로 모든 기기에 보낸다. 코드: `invalid_body`, `unknown_agent`, `unknown_run`, `unknown_prompt`(이미 답했거나 시간 초과 포함), `bad_decision`, `agent_failed`, `halted`(킬 스위치가 켜져 있음), `unknown_thread`(없는 대화), `store_failed`(§6B, 실행 도중의 저장 실패는 requestId 없이 봉투 `threadId`·`runId`로 가리킨다).
- **승인 선택지:** 커넥터는 에이전트가 그 요청에 제시한 선택지만 받는다(Hermes는 요청마다 다르다: 위험 터미널 명령은 4개, 보호 파일 쓰기는 once·deny만, 메모리 저장·smart 거절은 always 없음 — Hermes `approval_transport.py`). 단, **`always`는 항상 거절한다**(어댑터와 무관하게 `session`에서, decision이 `once`·`session`·`deny`가 아니면 `bad_decision`). `deny`는 제시 여부와 상관없이 늘 받는다. Hermes의 always는 경로가 아니라 규칙 패턴 전체(예: 모든 `rm -r`)를 `config.yaml` `command_allowlist`에 영구 허용하기 때문이다. 영구 허용이 필요하면 경로 단위의 Antee 정책으로 따로 설계한다(2026-12-18 결정).
- 결제·민감정보 인증은 Hermes 승인 종류에 없다(Hermes는 브라우저 클릭이 결제인지 모른다). 이 둘은 브로커(ADR-015, 매번 아이폰 승인)와 커넥터 정책(`floor: ask`, PERMISSIONS.md)으로 once·deny만 쓴다.
- **볼 수 없는 요청은 바로 거절:** 변환기가 `blocked` 레코드를 내지 않은 승인(원본 1 MiB 초과, 명령 없음 등. 판정은 변환 결과 한 곳)은 Hermes가 300초 기다리게 두지 않고 바로 `deny`하고, 1 MiB를 넘는 되묻기는 건너뛴다(`""`). 앱에는 `error`(`approval_hidden`·`clarify_hidden`, requestId 없음)로 알린다.
- **답 없는 요청은 280초에 커넥터가 정리:** 앱에서 답이 없으면 Hermes 시간 초과(300초)보다 먼저 커넥터가 `deny`(되묻기는 `""`)를 보낸다. 킬 스위치가 `settled`를 앱 밖 응답으로 오판하지 않게 하려는 것이다. 그래서 Hermes 대기 시간은 280초보다 길어야 한다: 되묻기 기본값은 90초이므로 `agent.clarify_timeout: 300`이 필수다(SETUP-MACMINI.md §5-1, `antee setup`도 설정). 짧으면 답 없는 되묻기마다 거짓 정지가 난다. 요청 이벤트의 `timeout_s`(소스에만 있고 캡처에 없음)를 쓰는 것은 캡처 후 검토.
- 이벤트 스트림이 `RUN_FINISHED`·`RUN_ERROR` 없이 끊기면 `GET /v1/runs/{id}`로 확인해 `RUN_ERROR`로 닫는다(§4.5). 커넥터 종료로 끊긴 것이면 닫지 않는다.
- 알려진 한계: `run.start`를 Hermes가 접수한 뒤 저장소에 처리 완료를 적기 전에 커넥터가 죽으면 다시 시작할 때 같은 입력으로 실행이 한 번 더 시작될 수 있다(Hermes에 멱등 키를 넘길 방법이 없음). 스트림만 끊기고 Hermes 실행이 계속 도는 경우도 error로 닫는다(스트림 재개 방식 미확인). 진행 중인 실행·기다리는 승인은 메모리에만 있어서, 커넥터가 재시작하면 Hermes 실행은 계속 돌지만 다시 붙지 않아 보이지 않고, 저장만 된 채 남은 `approval.respond`는 `unknown_prompt`가 된다(거절 쪽으로 닫히므로 승인 우회는 아니다). Hub 순번도 새로 시작하므로 그 `error`는 앱이 받지 못할 수 있다. 진행 중인 runId를 디스크에 두고 시작할 때 다시 붙이는 일은 후속 작업이다.

**킬 스위치 (구현: `session.Manager.Halt`, `hermes.Driver`, 2026-12-18, DESIGN.md ADR-023)**

- **자동 감지:** 커넥터가 답하지 않은 승인·되묻기가 `settled`되거나, 커넥터 응답이 "이미 처리됨"(409 `approval_not_pending` 등, 또는 200인데 `status`가 `resolved`가 아님 — [소스] `already_resolved`)이면 앱 밖 응답(에이전트가 키를 읽어 스스로 승인)으로 보고 정지한다. 409 `stale_generation`은 실행이 중단·재시작됐다는 뜻이라 제외한다. 커넥터는 한 요청에 한 번만 답한다: 두 기기가 함께 답하면 늦은 쪽은 커넥터에서 `unknown_prompt`가 된다. `run.cancel`은 Stop을 보내기 전에 그 실행의 대기 요청을 커넥터가 답한 것으로 표시한다(Hermes가 중단하며 내는 `settled`를 오판하지 않게).
- **수동:** 앱의 `agent.halt`.
- **정지:** 모든 에이전트 게이트웨이 정지(`hermes gateway stop`, 설정 `agents[].hermes_bin`, 단계마다 30초, 커넥터 종료 중에도 시도) → 정지에 실패한 에이전트의 실행만 취소 → `error(halted)`(requestId 없음) + 에이전트마다 상태 레코드 `{id: "halt", state: "error", msg: "킬 스위치: <이유>"}`. 정지에 실패한 에이전트는 msg 앞에 "정지 실패(맥미니에서 직접 확인 필요)"를 붙인다. 정지와 재개는 차례로만 돈다. `halt` 레코드는 실행 레코드와 함께 루트 요약에 들어간다(§4.4). 이미 정지 중이면 아무것도 하지 않는다.
- **유지:** 정지 상태는 `~/.antee/halted.json`(`{reason, at, resumedAt?}`)에 남는다. `resumedAt`이 없으면 정지 상태다(이 필드가 없던 옛 파일도 정지). 커넥터가 재시작해도(파일을 읽지 못하거나 `resumedAt`이 시각이 아니어도) 정지 상태로 시작하고 게이트웨이를 다시 내린다. 정지 중 `run.start`는 `error(halted)`.
- **정지 전 지시는 재개 뒤에도 실행하지 않는다 (2026-12-21):** 커넥터는 마지막 정지 시각 `at`을 재개 뒤에도 파일에 남긴다. `run.start`의 봉투 `ts`(기기 시계)나 커넥터가 그 프레임을 처음 받은 시각(수신함 기록, 커넥터 시계)이 `at`보다 앞서면, 저장·실행 전에 `error(halted, requestId)` "정지 전에 보낸 메시지라 실행하지 않았습니다"로 끝내고 처리 완료로 적는다. 다른 기기에서 재개한 경우, 다른 기기나 앱 밖 응답 감지로 정지한 경우, 기기 큐에 있다가 늦게 온 경우, 수신함에 남아 재시작 때 다시 처리되는 경우를 한 곳에서 막는다. 받은 시각을 모르는 옛 수신함 기록은 정지 전으로 본다.
  - 앱에서는 그 사용자 메시지가 실패 표시(사유 = 위 문장)로 바뀐다(`ChatStore`가 requestId로 찾음). 기록(§6B)에는 남지 않는다: 저장 전에 끝낸다.
  - **남는 틈:** 기기 시계가 실제보다 빨라 `ts`가 정지 뒤로 찍히고, 그 프레임을 커넥터가 재개 뒤에 처음 받으면(정지 전부터 기기 큐에 있던 오프라인 항목) 실행된다. 반대로 `ts`는 초 단위라, 정지와 같은 초에 보낸 메시지는 정지 전으로 보고 실행하지 않는다.
- **재개:** 앱의 `agent.resume`만. 게이트웨이 시작 → 파일에 `resumedAt` 기록(지우지 않음) → `halt` 레코드 `clear`. 어느 단계든 실패하면 이미 켠 게이트웨이를 다시 내리고 `error(agent_failed)`, 정지 상태는 그대로다.
- 한계: 승인된 첫 명령은 이미 실행된 뒤다. 도구가 띄운 백그라운드 프로세스는 남고, 같은 uid의 에이전트가 게이트웨이를 다시 켤 수 있다. 푸시는 푸시 게이트웨이가 생기면 `halt` 레코드로 보낸다.

## 6A. 생성형 UI 채널 (`ch: "a2ui"`)

- `body`는 A2UI v1.0 메시지 원형이다. 전체 설계: `docs/GENERATIVE-UI.md`.
- 커넥터→앱: `createSurface`, `updateComponents`, `updateDataModel`, `deleteSurface`. 봉투의 `threadId`·`runId`로 대화 타임라인 위치를 정한다. Antee 전용 값(`mode`, `title`, `fallbackText`, `expiresAt`)은 `createSurface.metadata.extensions.antee`에 싣는다.
- 앱→커넥터: `action`. 유실 금지 규칙(오프라인 큐, 봉투 `id` 멱등)을 따른다. 커넥터는 `context` 값을 surface 선언과 대조해 다시 검증하고, surface당 첫 응답만 채택한다.
- v1에서는 A2UI 함수 호출 메시지(`callRendererFunction`, `callAgentFunction` 등)를 쓰지 않는다. 받으면 `error`로 거절한다.
- 스키마: A2UI JSON Schema는 `proto/vendor/a2ui/`(고정 버전), Antee 카탈로그는 `proto/catalogs/`.
- AG-UI 이벤트 안에 A2UI를 싣는 공식 방식이 확인되면 이 채널을 유지할지 다시 판단한다(`docs/GENERATIVE-UI.md` §11).

## 6B. 대화 저장·기기 간 동기화·대화 목록 (2026-12-20 결정, 커넥터 구현 2026-12-21)

결정 근거·요구사항은 DESIGN.md ADR-030(저장)·ADR-031(대화 목록). 앱은 이 메시지만 보고 커넥터의 저장 방식(지금은 로컬 SQLite)은 모른다. 저장소를 나중에 클라우드로 바꿔도 이 절은 바뀌지 않는다. 모양의 원천은 `proto/schema/antee.schema.json`·`approval-activity.schema.json`이다. 커넥터 구현: `connector/store`(저장소), `connector/session`의 `record.go`(무엇을 저장하나)·`threads.go`(요청·에코). 에이전트가 요약한 제목(`titleSource: agent`)은 실행이 끝난 뒤 커넥터가 에이전트에게서 읽는다(`connector/session/threads.go` `retitle`, 2026-12-21). 앱 구현(2026-12-21): `ThreadStore`(목록)·`ChatStore`(대화별 기록 합치기·보내기), 화면은 `apps/apple/Shared/SidebarView`·`ChatView`.

**AG-UI가 덮는 것과 덮지 않는 것 (스키마 `proto/vendor/ag-ui/1.0/schema.json`로 확인):**

- 덮는 것: 메시지 모양(`Message` = `UserMessage`·`AssistantMessage{toolCalls}`·`ToolMessage{toolCallId, error}`·`ActivityMessage`…), 사용자 메시지 스트리밍(`TEXT_MESSAGE_START.role`에 `user` 허용), 실행과 대화의 연결(`RUN_STARTED.threadId`), 대화 전체 상태(`MESSAGES_SNAPSHOT`).
- 덮지 않는 것: 대화 **목록**·제목·보관·쪽 단위 기록 요청. AG-UI 1.0에는 thread를 만들거나 나열하는 이벤트가 없다. 그래서 이것만 `ch: antee`로 정의하고, 메시지 본문은 AG-UI `Message` 객체를 **수정 없이** 싣는다.

**식별자:**

- `threadId` = 대화 id = Hermes `session_id`. 커넥터가 새로 만들 때는 수신함의 멱등 키(기기, `run.start` 봉투 id)의 SHA-256 앞 130비트다: 무작위로 뽑으면 같은 프레임을 다시 처리할 때(재시작·재전송) 대화가 하나 더 생긴다. 앱이 보낸 `threadId`(128바이트 이하)가 저장소에 없으면 그 id로 대화를 만든다(저장소가 생기기 전의 대화·기록을 잃은 대화도 Hermes 세션은 남아 있다). 다른 에이전트의 대화면 `invalid_body`. 커넥터 저장소는 대화마다 `agentSessionId`를 따로 기록해 두되 기본값은 `threadId`와 같다(맥락 초기화 등으로 둘을 나눌 여지만 남긴다).
- 사용자 메시지 `messageId` = 그 메시지를 실은 `run.start` 봉투 `id`(앱이 이미 그렇게 쓴다, `ChatStore`). 어시스턴트 메시지는 `<run_id>.m<n>`, 도구 결과는 `<tool_call_id>.result`(§3.3 확장안), 도구 호출은 `<tool_call_id>.call`(`AssistantMessage.toolCalls` 하나, `arguments`는 늘 `""`: 인자는 명령 원문일 수 있어 저장하지 않는다), 도구 요약 활동은 `<tool_call_id>.summary`. 도구 결과는 §3.3 확장안이 구현될 때 생긴다. 그 전까지 기록에는 도구가 끝났는지·실패했는지가 없고, 앱은 그 대화의 `lastRunId` 실행이 상태 레코드에서 진행 중이 아니면 끝난 것으로 본다. 모두 커넥터가 정하고 저장소의 멱등 키가 된다.

**메시지 (`ch: antee`, `body.type`):**

| 방향 | type | 모양 | 설명 |
|---|---|---|---|
| 앱→커넥터 | `run.start` | `{agentId, threadId?, input}` (변경 없음) | `threadId`가 없으면 새 대화. 커넥터가 대화를 만들고 아래 `thread.upserted`를 먼저 보낸다. 늘 사이드 채팅이고, 기본 채팅에 말하려면 앱이 그 `threadId`를 적는다. 별도의 `thread.create`는 두지 않는다(빈 대화를 만들 이유가 없다: "새 대화" 버튼은 앱 화면만 비우고, 첫 메시지에 대화가 생긴다. 예외는 커넥터가 만드는 기본 채팅 하나, 아래) |
| 앱→커넥터 | `thread.list` | `{agentId?, archived?: false, before?: <cursor>, limit?: 50}` | 응답 본문(200)에 `thread.list.result`. 기본 채팅이 맨 앞, 그다음 최근 활동 순 |
| 커넥터→앱 | `thread.list.result` | `{threads: [Thread], nextBefore?: <cursor>}` | 요청 응답이자 재연결 스냅샷(§2)의 일부(첫 쪽만) |
| 앱→커넥터 | `thread.messages` | `{threadId, before?: <cursor>, limit?: 50}` | 응답 본문(200)에 `thread.messages.result`. 최신 쪽부터 거꾸로 |
| 커넥터→앱 | `thread.messages.result` | `{threadId, messages: [AG-UI Message], nextBefore?: <cursor>, seq: <int>}` | `messages`는 오래된 것→최신 순. `seq`는 기록을 읽기 직전의 스트림 순번(아래 "합치기") |
| 앱→커넥터 | `thread.update` | `{threadId, title?: string, archived?: bool}` | `title`·`archived` 중 하나는 필수. 204(저장함) 후 모든 기기에 `thread.upserted`. 제목 1~100자, 공백뿐인 제목·제어 문자 거부(커넥터가 다시 검증, `error(invalid_body)`). `title`을 주면 `titleSource`는 `user`가 된다 |
| 커넥터→앱 | `thread.upserted` | `{thread: Thread}` | 대화가 생기거나 제목·보관·마지막 활동이 바뀔 때 스트림으로 모든 기기에. 레코드처럼 **전체 교체** |

```jsonc
// Thread
{
  "threadId": "Zq3…",
  "agentId": "hermes",
  "main": false,                  // true = 이 에이전트의 기본 채팅, false = 사이드 채팅
  "title": "이번 주 회의록 정리",
  "titleSource": "agent",         // auto(첫 사용자 메시지 앞부분) | agent(에이전트 요약) | user(사용자가 바꿈, 항상 우선)
  "createdAt": "2026-12-20T10:00:00Z",
  "updatedAt": "2026-12-20T10:05:12Z",   // 마지막 메시지 시각(없으면 만든 시각), 목록 정렬 키
  "archived": false,
  "lastRunId": "run_8a14…",       // 이 대화의 진행 상태는 상태 레코드 run/<lastRunId>에서 읽는다
  "preview": "회의록 3개를 요약했어요…"   // 마지막 메시지 앞 80자, 명령 원문 없음
}
```

- **기본 채팅 (2026-12-21 사용자 요구, DESIGN.md ADR-031):** 에이전트마다 `main: true`인 대화가 하나 있고 나머지는 모두 사이드 채팅이다. 앱은 `main`만 보고 판단하며 시각·제목·순서로 추측하지 않는다.
  - 커넥터가 시작할 때 설정된 에이전트마다 없으면 만든다(있으면 그대로). 메시지가 없어도 목록에 있는 유일한 대화다. `threadId`는 무작위 130비트이고 다른 대화처럼 Hermes `session_id`로 쓴다.
  - **찾는 법:** `thread.list`는 기본 채팅을 늘 맨 앞에 둔다. 그래서 재연결 스냅샷과 첫 쪽에 있다. 사이드 채팅이 더 최근이어도 같고, 다음 쪽에 다시 나오지 않는다. 만들지 못했으면(저장 실패, 로그에만 남음) 다음 시작 때까지 목록에 없으므로, 앱은 `main`이 없는 경우도 견뎌야 한다.
  - 보관할 수 없다: `thread.update {archived: true}`는 `error(invalid_body)`이고 함께 온 제목도 바꾸지 않는다.
  - 앱은 제목 대신 "기본 채팅"을 보인다. 커넥터가 넣는 `title`도 "기본 채팅"(`auto`)이고 첫 메시지로 바꾸지 않는다. 에이전트 제목도 기본 채팅에는 묻지 않는다(커넥터가 Hermes에 제목 요청을 보내지 않음).
- **진행 상태는 Thread에 넣지 않는다.** 대화의 "실행 중·승인 대기·오류" 표시는 상태 레코드(`run/<runId>`)로만 판단한다(AGENTS.md). 구현 때 실행 레코드에 `threadId`를 실어 보낼지(스키마 필드 추가), 앱이 `lastRunId`로 찾을지는 ADR-031 열린 질문.
- **삭제(`thread.delete`)는 없다(사용자 결정).** `archived: true`는 목록에서 숨기기만 하고 기록과 Hermes 세션은 그대로 둔다.
- **제목:** 대화가 생길 때 `titleSource: auto`(첫 메시지 앞 40자)로 시작하고, 에이전트 제목이 오면 `titleSource: agent`로 저장하고 `thread.upserted`로 바꾼다. Hermes는 실행이 끝날 때와 30초 뒤에 `GET /api/sessions/{threadId}`의 `session.title`을 읽는다(캡처 `connector/adapters/hermes/testdata/title.*`: 실행이 끝났을 때 이미 모델 제목이 있음). 제목이 바뀌었을 때만 보낸다. 에이전트 제목은 제어 문자·줄바꿈을 공백으로 바꾸고, 보이지 않는 서식 문자(`unicode.Cf`: 방향 바꾸기·폭 없는 공백 등, 이모지용 U+200D 제외)는 지우고, 100자에서 자른다(자동 제목·미리보기도 같음). `thread.update`의 사용자 제목은 그런 문자가 있으면 `invalid_body`로 거절한다. `user` 제목 대화와 기본 채팅에는 제목을 묻지 않는다. 끝내 오지 않아도 오류 메시지는 없다. 제목을 얻으려는 커넥터의 요청은 앱에 이벤트·상태 레코드·대화로 보이지 않는다(DESIGN.md ADR-031).

**사용자 메시지를 모든 기기에 (에코):** `run.start`를 처리할 때 커넥터는 사용자 메시지를 저장한 뒤 그 대화에 AG-UI `TEXT_MESSAGE_START {role: "user", messageId: <run.start 봉투 id>}` → `TEXT_MESSAGE_CONTENT {delta: input}` → `TEXT_MESSAGE_END`를 `RUN_STARTED`보다 먼저 보낸다(봉투 `threadId` 포함, `runId`는 아직 없음). 보낸 기기는 같은 messageId라 중복 없이 확정 표시로 바꾸고, 다른 기기는 새 메시지로 붙인다. 지금은 사용자 메시지가 보낸 기기에만 있다.

**승인·되묻기 기록:** 대화 기록에 남긴다(사용자 결정). `thread.messages.result`의 `messages` 안에 AG-UI `ActivityMessage`로 들어간다.

```jsonc
{
  "id": "<approvalId>.approval", "role": "activity", "activityType": "antee.approval",
  "content": {
    "approvalId": "…", "runId": "run_8a14…",
    "kind": "permission",            // permission | question
    "msg": "터미널 명령 실행 승인 요청",  // 상태 레코드 msg와 같은 글. 명령 원문 없음
    "requestedAt": "2026-12-20T10:01:00.000Z",
    "outcome": "answered",           // pending | answered | expired(앱이 답하지 않은 채 끝남: 시간 초과, 앱 밖 응답) | cancelled(실행이 중단되거나 먼저 끝남)
    "decision": "once",              // permission이고 answered일 때
    "answer": "…",                   // question이고 answered일 때. ""는 건너뛰기
    "answeredAt": "2026-12-20T10:01:20.000Z"
  }
}
```

- 요청 때 한 번 저장해 대화 안 자리를 정하고, 끝나면 같은 id의 내용을 바꾼다. 실시간으로는 같은 `messageId`의 `ACTIVITY_SNAPSHOT`(교체)으로 모든 기기에 보낸다.
- **읽기 전용 기록이다.** 지금 승인을 기다리는지는 상태 레코드 `blocked`로만 판단하고, 승인 버튼은 고정 네이티브 승인 화면에만 있다. 앱은 `pending`인 기록에 버튼을 그리지 않는다.
- 커넥터가 죽어 `pending`으로 남은 기록은 다시 시작할 때 `expired`로 닫는다(기다리는 승인은 메모리에만 있어 이어지지 않는다).

**`MESSAGES_SNAPSHOT`을 기록 전달에 쓰지 않는 이유:** 스키마 설명상 "생산자가 가진 메시지 **전체**를 순서대로" 선언하는 이벤트다. 긴 대화를 매번 통째로 보내면 크고, 일부만 보내면 의미를 어긴다. 그래서 쪽 단위 요청은 Antee 확장(`thread.messages`)으로 하고, 담는 메시지 객체만 AG-UI 모양을 쓴다. 대화가 짧은 경우를 위해 두 경로를 두지 않는다(경로 하나).

**합치기 (기록 응답 ↔ 실시간 스트림):**

1. 앱은 대화를 열 때 `thread.messages`(최신 쪽)를 요청한다. 스트림은 계속 받는다.
2. 응답의 `messages`와 스트림 이벤트는 messageId·toolCallId로 합친다(같은 id면 한 번만, 지금 `ChatStore`의 봉투 id 중복 제거와 같은 원리). 응답에는 `seq`까지의 스트림 이벤트가 만든 기록이 모두 들어 있다(저장 → Publish 순서이고, 순번을 먼저 읽고 기록을 읽는다). `seq`보다 큰 이벤트의 기록은 들어 있을 수도, 없을 수도 있으므로 순번으로 버리지 말고 id로 합친다. 응답에 이미 있는 어시스턴트 메시지는 완성본이니 같은 id의 START·CONTENT를 덧붙이지 않는다.
3. 진행 중인 실행의 어시스턴트 메시지는 저장소에 아직 없을 수 있다(완성 시점에 저장, ADR-030). 그 부분은 스트림(링 버퍼 재전송 포함)으로 채워진다. **`TEXT_MESSAGE_START`를 받지 못한 메시지**(실행 도중에 붙어 CONTENT부터 받음)는 앞부분이 잘려 있으므로, 그 메시지의 `TEXT_MESSAGE_END`를 받은 뒤 `thread.messages`를 다시 받아 같은 id의 완성본으로 교체한다.
3-1. 상태 레코드(`ch: status`)는 기록에 남지 않으므로 커넥터가 저장을 기다리지 않고 먼저 보낸다. 그래서 같은 묶음의 AG-UI 이벤트·승인 기록보다 먼저 올 수 있다(예: `done` 레코드가 마지막 `TEXT_MESSAGE_END`·`RUN_FINISHED`보다 먼저). 앱은 실행 상태를 레코드로만 판단한다(AGENTS.md): `done` 레코드를 받으면 그 실행의 열린 메시지·도구를 닫고(`ChatStore.closeStaleRuns`), 뒤늦게 온 같은 id의 CONTENT·END는 닫힌 어시스턴트 메시지에 그대로 이어 붙는다. 승인 화면도 레코드만 본다(§6).
4. 링 버퍼 밖에서 다시 붙으면(§2) `welcome` + 상태 레코드 스냅샷 + `thread.list.result`(첫 쪽)를 받고, 열려 있던 대화는 `thread.messages`로 다시 받는다.

**저장 시점과 멱등:** 사용자 메시지는 `run.start` 처리 때(수신함 재처리로 두 번 불려도 messageId가 같아 한 번만), 어시스턴트 텍스트는 `TEXT_MESSAGE_END`(또는 실행 종료로 닫힐 때) 한 번, 도구 호출·결과·요약은 해당 이벤트 때 저장한다. 같은 (대화 id, 메시지 id)가 다시 오면 무시하므로 커넥터 재시작·재처리에 안전하다. 승인·되묻기 기록만 같은 id의 내용을 바꾼다(요청 → 결과). 저장하는 시각은 UTC다.

**저장이 실패하면 (2026-12-21 결정):** 2xx는 저장했다는 뜻이므로, 저장하지 못한 것을 저장했다고 알리는 길이 없어야 한다.

| 언제 | 동작 |
|---|---|
| 사용자 메시지(`run.start`)·`thread.update` | `500 store_failed`. 에코·`thread.upserted`를 보내지 않고 **실행도 시작하지 않는다.** 앱은 큐에 두고 같은 `id`로 다시 보내며, 커넥터는 이때 다시 처리한다. 앱이 다시 보내지 않아도 수신함에 남아 다음 시작 때 처리한다. 앱 큐는 이 둘만 남겨 두고(서로의 순서는 지킴) 뒤의 `run.cancel`·`approval.respond`·`clarify.respond`·`agent.halt`·`agent.resume`은 먼저 보낸다(아래 "큐 앞지르기") |
| 커넥터가 종료 중(SIGTERM) | `run.start`는 에이전트에 보내기 전에 `500`으로 멈추고 수신함에 남아 다음 시작 때 실행된다. 이미 보낸 실행 시작 요청은 종료 신호로 자르지 않고 끝나길 기다린다(상한 10초). 종료 순서: HTTP 종료(5초, 넘으면 연결을 끊음) → 진행 중인 실행 시작 요청 → 실행 스트림 정리. 합계 15초로 launchd 기본 `ExitTimeOut` 20초 안이다 |
| 실행을 접수한 뒤(응답·도구·승인 기록·실행 결과) | 실시간 이벤트·상태·승인은 그대로 보낸다(승인은 기록보다 급하다). 실행마다 한 번 `error(store_failed)`(requestId 없음, 봉투에 `agentId`·`threadId`·`runId`)로 기록이 빠졌음을 알린다. 다시 시도하지 않는다. 500을 돌려주지도 않는다(다시 보내면 실행이 한 번 더 시작된다) |
| 읽기(`thread.list`·`thread.messages`) | `500 store_failed`. 재연결 스냅샷에서는 목록 자리에 `error(store_failed)` |
| 시작할 때 DB를 열지 못함(손상, 더 새 스키마, 폴더 권한) | 커넥터가 시작하지 않는다 |

**큐 앞지르기 (2026-12-21):** 대화 저장소가 고장 나도 중단·승인 응답·정지 버튼은 동작해야 한다. 그래서 앱 큐(`Outbox.flush`)는 `run.start`·`thread.update`가 `500`이면 그것과 뒤의 같은 종류를 남겨 두고 나머지를 먼저 보낸다. 지키는 순서:

- 남겨 둔 것끼리는 넣은 순서대로 보낸다.
- `run.cancel`·`approval.respond`·`clarify.respond`는 상태 레코드의 `runId`·`approvalId`에 답하므로, 그 실행의 `run.start`는 이미 처리되었다. 앞지를 대상이 없다. 승인 응답은 커넥터의 승인 흐름(§6)을 그대로 지나며 우회 경로가 없다.
- `agent.halt`가 남겨 둔 `run.start`를 앞질러도 된다. 정지보다 먼저 보낸·받은 `run.start`는 커넥터가 재개 뒤에도 실행하지 않는다(§6 킬 스위치 "정지 전 지시"). 판단은 커넥터 한 곳에서 하고 앱 큐는 따로 처리하지 않는다.

**같은 입력의 실행은 한 번 (2026-12-21):** 커넥터는 실행을 시작한 `run.start`의 키(기기, 봉투 id)를 실행 기록(`store.Run.Input`)에 남기고, 같은 프레임을 다시 처리할 때(수신함 완료 기록 전에 죽음, 완료 기록 실패, 재전송) 그 실행이 있으면 다시 시작하지 않는다. **남는 틈:** 에이전트가 실행을 접수한 뒤 그 실행 기록이 저장되기 전에 죽거나 저장에 실패하면, 다시 처리할 때 한 번 더 실행된다(Hermes에 멱등 키를 넘길 방법이 없다).

**쪽 크기:** `thread.messages.result` 한 쪽은 `limit`과 함께 메시지 본문 합 4 MiB에서도 끊고 `nextBefore`를 준다. 한 메시지가 4 MiB보다 커도 최소 하나는 준다.

## 6C. SOUL 온보딩 (2026-12-22 승인, 커넥터 구현 2026-12-22 — DESIGN.md ADR-032)

결정 근거·요구사항·보안은 DESIGN.md ADR-032. 스키마는 `proto/schema/antee.schema.json`(`soul.*`·`SoulSession`)과 `proto/schema/soul-activity.schema.json`(기록 `content`)이 원천이고, Go·Swift 생성 코드가 함께 있다. 커넥터 구현은 `connector/session/soul.go`(진행·기록), `connector/soul/`(단계 리소스·프롬프트·검증·접근 로그), `connector/agent/persona.go`·`soulfile.go`(계약·파일 쓰기), `connector/adapters/hermes/soul.go`(Hermes 구현). 앱(2026-12-22)은 AgentKit `State/SoulStore.swift`(진행 반영·전송, 처리 메시지는 `ChatStore`의 Outbox로)와 `Shared/SoulOnboardingView.swift`(화면).

**구현하며 초안에서 바뀐 것 (2026-12-22):**
- `soul.begin`은 조회(Query)다: 응답 본문(200)에 `soul.session`이 오고 수신함에 남기지 않는다(다시 보내면 같은 진행). `locale`(선택, BCP 47, 예 `ko-KR`)을 받아 단계 문구·초안 언어를 고른다(없거나 모르면 `ko`). 앱은 기기 로캘이 아니라 앱 설정 "대화 언어"(기본 `ko`)를 보낸다(2026-12-24).
- `SoulSession`에 `texts`(확인 화면 문구·버튼 이름·동의 문구·비밀 경고·너무 김 안내)를 더했다. 앱은 문구를 하드코딩하지 않는다. 각 단계에 `keepable`(그대로 두기 가능, "일부 고치기"에서만 true)과 `kept`를 더했다.
- `phase: failed`: 첫 초안을 못 만들었을 때. `soul.revise`로 다시 시도한다(앞 초안이 있으면 `review`에 `error`).
- 오류 코드 `soul_refresh_failed`를 더했다: 저장은 됐고 `refresh-prompts`만 실패(새 대화부터 반영). 이 경우에도 `phase: done`.
- 결과 기록(`<sessionId>.result`)은 끝날 때 **한 번만** 쓴다(`pending`·`failed`와 내용 교체는 없음). 저장소의 메시지 계약(같은 id는 한 번만)을 바꾸지 않기 위해서다. 저장 실패는 `error`로만 알리고 진행은 `review`로 돌아간다.
- `soul_changed`이면 답을 버리고 바뀐 파일로 처음부터 다시 정한다(분석 또는 확인). 이때 **새 `sessionId`**를 쓴다(기록 id가 겹쳐 두 번째 질문·초안이 빠지지 않게).
- `soul.apply`에 `confirmSecret`을 더했다: 사용자가 미리보기에서 고친 전문도 비밀 모양이면 `soul_secret_like`로 거절하고, 같은 글을 `confirmSecret: true`로 다시 보내야 저장한다.
- `soul.answer`·`soul.revise`·`soul.apply`의 본문은 커넥터 수신함 파일(`inbox.jsonl`)에 남기지 않는다(봉투 id만 남겨 중복은 막는다). 수신함은 처리기가 비밀 모양 글을 거절하기 **전에** 쓰므로, 남기면 거절한 글이 디스크에 남기 때문이다. 이것으로 디스크에 남지 않는 것은 **거절한 비밀 모양 글과 SOUL.md 전문(`soul.apply`)뿐**이다. 처리를 끝내기 전에 커넥터가 꺼졌으면 본문이 없어 시작할 때 처리하지 않고, 앱이 같은 봉투를 다시 보낼 때(2xx를 못 받았으니 Outbox가 다시 보낸다) 그 본문으로 처리한다. `soul.keep`·`soul.reask`·`soul.cancel` 본문에는 그런 글이 없어 다른 메시지처럼 수신함에 남고 재시작 때 다시 처리한다. 확인을 거친 답·다시 쓰기 요청(비밀 모양을 `confirmSecret`으로 확인한 것 포함)은 온보딩 대화와 진행(아래)에 **저장**된다. 온보딩 대화 기록은 삭제 기능이 없다(ADR-032).
- 분석·초안 실행이 도구·승인·되묻기를 쓰려 하면 멈추고 `SoulSession.error`에 `soul_tool_refused`("분석/초안 중 도구 호출이 감지되어 중단")를 싣는다. 분석이면 4항목 묻기로 간다. 도구 이름(인자 제외)은 커넥터 로그와 접근 로그(`action: refused`, `tool`, `agentSession`)에 남고, 그 Hermes 세션은 흔적으로 지우지 않는다.
- 접근 로그를 쓰지 못하면 SOUL.md를 모델에 보내지 않는다(fail-closed, `error.code: store_failed`).
- 다시 쓰기 상한(10회)은 첫 초안 실패(`failed`) 뒤 재시도에도 센다(상한도 진행과 함께 저장되어 재시작해도 이어진다). 취소하면 도는 분석·초안 실행도 멈춘다. 킬 스위치 중에는 모델을 부르지 않는다.
- **진행은 커넥터 DB에 저장한다 (2026-12-22 사용자 결정, DESIGN.md ADR-032).** 단계가 바뀔 때마다(revision +1) 먼저 `connector.db`(`store` 계약 `SoulProgress`)에 쓰고 그다음 `soul.session`을 보낸다. 저장하지 못하면 진행은 바뀌지 않는다: 처리기 프레임은 `500 store_failed`(앱이 같은 봉투를 다시 보낸다). 분석·초안·파일 쓰기가 끝난 뒤의 저장 실패는 `error(store_failed)`만 보내고, 커넥터는 메모리의 진행을 버린다. 다음 `soul.begin`이 저장된 마지막 단계를 아래 "재시작" 규칙으로 되돌려 이어 간다. 진행은 `done`·`cancelled` 때만 지우고 **시간으로 버리지 않는다**(24시간 만료 없음). 지울 때는 진행 행(초안·답)을 삭제하고 SQLite `secure_delete`로 그 자리를 0으로 덮는다(WAL 파일에는 체크포인트 전까지 남을 수 있음). 온보딩 대화 기록은 남는다. SOUL.md·다른 `.md` 파일에 중간 저장하지 않는다.
  - 저장 내용: `SoulSession`(초안 전문 포함, `existing.content` 제외), 받은 답, 시작 기기, 로캘, 시작할 때 읽은 SOUL.md의 SHA-256·존재 여부, 다시 쓰기 횟수, 저장 중이면 쓰려는 글의 SHA-256, 마지막으로 반영한 봉투 id. **SOUL.md 원문과 `soul.apply`의 전문은 넣지 않는다**(이어 갈 때 파일을 다시 읽는다).
  - **재시작:** 커넥터가 시작할 때 저장된 진행을 불러 같은 `sessionId`·단계로 이어 간다. **시작할 때는 모델을 부르지 않는다**(사용자 없이 SOUL.md를 모델에 보내지 않는다). 앱은 재연결 스냅샷이나 `soul.begin` 응답으로 받는다(`purpose: edit`로 불러도 진행 중인 것을 돌려준다). 앱은 재연결 뒤 온보딩 화면을 열고 있으면 `soul.begin`을 다시 부른다(아래 다시 정하기가 이때 돈다). 실행 도중이던 단계는 이렇게 되돌린다(되돌린 것도 revision +1로 저장):
    - `applying`(파일 쓰기 도중): 지금 SOUL.md의 SHA-256이 쓰려던 글과 같으면 이미 썼으므로 `done`(기록 `result(applied)`, 끝낸 기기 = `soul.apply`를 보낸 기기, 접근 로그 `write`를 남기고 `refresh-prompts`를 다시 부른다. 로그가 한 번 더 남을 수는 있어도 빠지지 않는다), 아니면 `review`(파일은 그대로, 다시 저장하면 된다). 이 복구가 `soul.begin` 안에서 일어나면 응답은 끝난 진행(`phase: done`)이고 새 진행을 만들지 않는다.
    - 꺼진 사이 SOUL.md가 바뀜(SHA-256이 시작할 때와 다름)·`analyzing`: 시작할 때는 표시만 하고, **다음 `soul.begin`**이 그 기기 이름으로 다시 정한다(분석 또는 확인). 파일이 바뀌었으면 `soul_changed`와 같이 답·초안을 버리고 **새 `sessionId`**, `analyzing`이었고 파일이 같으면 같은 `sessionId`. 그 전에 온 `soul.cancel` 밖의 요청은 `error(soul_changed)`로 거절한다.
    - `drafting`: 앞 초안이 있으면 `review`, 없으면 `failed`, 둘 다 `error(soul_draft_failed)`를 싣는다. 모델을 저절로 다시 부르지 않고 사용자가 `soul.revise`로 다시 요청한다.
    - `asking`·`confirmExisting`·`review`·`failed`: 그대로.
  - **`expired`의 뜻이 바뀌었다:** 시간·재시작으로는 더 쓰지 않는다. 저장된 진행을 이 커넥터가 읽을 수 없을 때(모르는 저장 형식, 어댑터가 SOUL 계약을 잃음)만 `result(expired)`로 닫는다. 이전 커넥터가 남긴 기록에는 예전 뜻의 `expired`가 있을 수 있다.
  - **멱등:** 같은 봉투가 다시 와도 한 번만 적용한다. 수신함이 (기기, 봉투 id)로 막고, 처리 직후 완료를 적기 전에 꺼진 경우는 진행에 저장된 마지막 봉투 id로 막는다(오류 없이 지금 `soul.session`만 다시 보낸다). 마지막 봉투 id 하나만 기억하므로 **앱 Outbox가 기기마다 순서대로 하나씩(앞 것의 2xx를 받은 뒤 다음 것을) 보낸다**고 가정한다. 그 밖의 늦은 재전송은 `baseRevision`이 달라 `soul_conflict`(적용 안 함, 최신 `soul.session`을 다시 보냄). 진행을 끝낸 봉투(`soul.apply`·`soul.keep`·`soul.cancel`)가 성공한 뒤 다시 처리되면(완료를 적기 전에 꺼진 경우) `unknown_soul_session`이 올 수 있다. 앱은 이미 끝난 진행(`done`·`cancelled`를 받았거나 `welcome`의 `soul`이 바뀐 진행)에 대한 이 오류는 무시한다. `soul.apply`가 두 번 쓰이지는 않는다.
- 너무 긴 SOUL.md(`tooLarge`)에서 "일부 고치기"는 그대로 두기가 없다(초안에 기존 글을 넘기지 않으므로).
- 상태 레코드 id `soul`은 에이전트 루트 요약에 들어간다(§4.4).

**왜 `ch: antee`인가:** AG-UI 1.0은 실행(run) 안의 대화·도구·사람 개입을 다루고, 대화 전 설정 단계나 에이전트 설정 파일 변경 이벤트가 없다. 상태 레코드는 진행 표시만 하고 내용을 싣지 않는다. A2UI는 에이전트가 대화 안에 그리는 내용이다(GENERATIVE-UI.md §1). 그래서 온보딩 진행만 확장으로 정의하고, 진행 표시는 상태 레코드 `soul`을 쓴다.

**`welcome` 변경:** `Agent`에 두 필드를 더한다.

```jsonc
{ "id": "hermes", "kind": "hermes",
  "displayName": "모모",          // 없으면 앱은 id를 보인다
  "soul": "needed",               // needed | done | skipped | unsupported
  "soulThreadId": "Zr8…" }        // 옛 버전이 만든 "에이전트 성격 정하기" 대화(읽기 전용). 2026-12-24부터 새로 만들지 않아 새 설치에는 없음
```

재연결 스냅샷(§2)에는 진행 중인 `soul.session`이 있으면 함께 넣는다(실시간과 같이 봉투 `agentId`를 채운다).

**메시지 (`ch: antee`, `body.type`):**

| 방향 | type | 모양 | 설명 |
|---|---|---|---|
| 앱→커넥터 | `soul.begin` | `{agentId, purpose: "onboarding" \| "edit", locale?}` | 응답 본문(200)에 `soul.session`. 진행 중인 것이 있으면 그것을, 없으면 새로 만들고 분석을 시작한다(같은 에이전트에 진행은 하나). `edit`는 설정에서 고치기 |
| 커넥터→앱 | `soul.session` | `{session: SoulSession}` | 생기거나 바뀔 때 스트림으로 모든 기기에. **전체 교체** |
| 앱→커넥터 | `soul.answer` | `{sessionId, stepId, text?, keep?: true, confirmSecret?: true, baseRevision}` | 204 후 `soul.session` + 온보딩 대화에 기록. `keep`은 "그대로 두기". `text` 1~2,000자. 비밀 모양이면 저장하지 않고 `error(soul_secret_like)`, 같은 글을 `confirmSecret: true`로 다시 보내야 저장. 마지막 단계 뒤 커넥터가 초안을 만든다 |
| 앱→커넥터 | `soul.revise` | `{sessionId, instruction, confirmSecret?: true, baseRevision}` | 초안 다시 쓰기("더 짧게"). 1~500자, 진행당 10회. 기록·비밀 검사는 `soul.answer`와 같다 |
| 앱→커넥터 | `soul.apply` | `{sessionId, content, confirmSecret?: true, baseRevision}` | 사용자가 확인한(고친) 전문을 저장. 검증·백업·원자적 쓰기·`refresh-prompts`(ADR-032) 뒤 204, `phase: done` |
| 앱→커넥터 | `soul.keep` | `{sessionId, displayName?, baseRevision}` | "이대로 쓰기". 파일을 쓰지 않고 `done` |
| 앱→커넥터 | `soul.reask` | `{sessionId, baseRevision}` | "일부 고치기". 4항목을 모두 `steps`에 넣고 `asking`으로. 각 단계는 `keep`(그대로 두기)으로 넘길 수 있다 |
| 앱→커넥터 | `soul.cancel` | `{sessionId}` | "나중에 하기". `onboarding`이면 `skipped`(SOUL.md 그대로 = 기본 성격으로 대화, 다른 기기도 다시 묻지 않음, 설정에서 `soul.begin`으로 다시 시작), `edit`면 아무것도 바꾸지 않는다. 진행 삭제, 기록에 `result(skipped)` |

```jsonc
// SoulSession
{
  "sessionId": "s_7f…",
  "agentId": "hermes",
  "purpose": "onboarding",
  "phase": "asking",          // analyzing | asking | confirmExisting | drafting | review | applying | done | cancelled | failed
  "revision": 4,              // 바뀔 때마다 +1. 앱 요청의 baseRevision과 다르면 error(soul_conflict)
  "existing": { "exists": true, "isDefault": false, "chars": 1830, "tooLarge": false },
  "covered": ["persona"],     // 기존 SOUL.md에 이미 있어 묻지 않는 항목 (name | persona | user | rules)
  "steps": [                  // 커넥터 리소스의 문구(앱 로캘). 앱은 순서대로 말풍선으로 그린다
    { "id": "name", "prompt": "저를 뭐라고 부를까요?", "hint": "앱과 아바타에 보이는 이름이에요",
      "suggestions": [], "defaultAnswer": "antee", "maxChars": 40, "answer": "모모" },  // defaultAnswer: 입력칸에 미리 채울 글(2026-12-24)
    { "id": "user", "prompt": "당신에 대해 알려 주세요. 어떻게 부르면 될까요? 무슨 일을 하세요?",
      "hint": "비밀번호·API 키·카드 번호는 넣지 마세요", "suggestions": [], "maxChars": 2000 }
  ],
  "current": "user",          // 다음에 답할 단계 id. asking이 아니면 없음
  "displayName": "모모",
  "draft": { "content": "## 이름\n…", "warnings": ["secret_like"], "revisesLeft": 9 },  // review 이후
  "error": { "code": "soul_draft_failed", "message": "초안을 만들지 못했어요. 다시 시도해 주세요." }
}
```

- `confirmExisting`: 4항목이 모두 있을 때. 앱은 커넥터 문구와 버튼 둘("이대로 쓰기" = `soul.keep` / "일부 고치기" = `soul.reask`)을 그리고 기존 전문 보기를 둔다. 문구는 커넥터 리소스에 있다.
- 기존 SOUL.md 전문은 `review`·`confirmExisting`에서만 보낸다(`existing.content`). 페어링된 기기에만 가는 스트림이다.
- **진행 표시:** 분석·초안 중 상태 레코드 `{id: "soul", state: "working", msg}`, 끝나면 `clear`, 실패면 `error`(§4).
- **오류 코드**(`error`, requestId = 원 프레임 봉투 id): `unknown_agent`, `soul_unsupported`(어댑터에 SOUL 계약 없음), `unknown_soul_session`(없거나 끝남), `soul_conflict`(revision 불일치 → 최신 `soul.session`을 다시 보냄), `soul_secret_like`(답에 비밀 모양, 저장 안 함), `soul_changed`(진행 시작 뒤 파일이 바뀜 → 다시 분석), `soul_invalid`(UTF-8·제어 문자·빈 글), `soul_too_large`(20,000자 초과), `soul_invalid`는 SOUL.md를 읽지 못할 때도(일반 파일 아님·권한·4MiB 초과), `soul_limit`(다시 쓰기 횟수 초과), `soul_draft_failed`(분석 실패는 오류가 아니라 4항목 묻기로 떨어진다), `soul_backup_failed`·`soul_write_failed`(쓰지 않음), `soul_refresh_failed`(저장됨, 새 대화부터 반영), `soul_tool_refused`(`SoulSession.error`에만, 분석·초안 실행이 도구를 쓰려 해 멈춤), `soul_busy`(409, 기본 채팅에 실행이 진행 중이라 새 진행을 시작하지 않음), `halted`(킬 스위치 중에는 `soul.cancel` 외 모두 거절).
- **유실 금지:** `soul.answer`·`soul.revise`·`soul.apply`·`soul.keep`·`soul.reask`·`soul.cancel`은 다른 앱→커넥터 메시지처럼 **앱 오프라인 큐(Outbox)에 넣어 재전송한다**(예외 없음, 2026-12-22 사용자 결정). 진행이 커넥터 DB에 남아 커넥터 재시작 뒤에도 같은 진행으로 처리된다. 봉투 `id`로 멱등 처리한다(위 "멱등"). 같은 `soul.apply`가 다시 와도 한 번만 쓴다. `soul.begin`은 조회라 큐에 넣지 않고 연결될 때 다시 부른다.
- **온보딩 대화 (2026-12-21 사용자 결정: 기록을 남긴다. 2026-12-24: 기본 채팅에).** Thread 스키마와 커넥터 `store` 계약은 바꾸지 않는다. 상세 근거: DESIGN.md ADR-032 "온보딩 대화".
  - 기록은 에이전트의 기본 채팅(`main: true`)에 남는다. `soul.begin`은 사이드 채팅을 만들지 않는다(기본 채팅이 아직 없으면, 예를 들어 시작 때 만들지 못했으면 그때 만든다).
  - 기본 채팅에 진행 중인 실행이 있으면 새 진행을 만드는 `soul.begin`은 409 `error(soul_busy)`("대화가 진행 중이에요. 답이 끝난 뒤 다시 시도해 주세요.")로 거절한다: 질문 기록이 답하는 중인 실행의 메시지 사이에 끼지 않게. 이미 있는 진행을 돌려주는 `soul.begin`은 막지 않는다.
  - 이름 단계의 `defaultAnswer`(리소스 값 `antee`)는 처음 정하는 온보딩(`purpose: onboarding`)에서 이름이 아직 없을 때만 보낸다. 이름이 있으면(분석의 이름 후보·전에 정한 표시 이름) 그 이름을, 고치기(`edit`)인데 이름이 없으면 보내지 않는다(정한 이름을 antee로 덮지 않게). 대화는 사용자가 사이드 채팅을 만들거나 그쪽에서 이어 가자고 할 때만 나뉜다. 기본 채팅은 온보딩 뒤에도 쓸 수 있다(`run.start` 그대로).
  - 옛 버전이 만든 "에이전트 성격 정하기" 대화는 그대로 두고(지우지 않음) `welcome.agents[].soulThreadId`로 계속 알린다. 그 대화만 읽기 전용: Hermes 세션이 아니다. 그 `threadId`로 온 `run.start`는 `error(invalid_body)`. 그 전에 시작해 끝나지 않은 진행은 그 대화에서 이어 간다(진행에 대화 id를 저장한다).
  - 기록 메시지(§6B와 같은 저장·에코):

| 무엇 | AG-UI `Message` | id | 실시간 |
|---|---|---|---|
| 질문 | `ActivityMessage` `activityType: "antee.soul"`, `content: {kind: "question", sessionId, stepId, prompt}` | `<sessionId>.<stepId>.q` | `ACTIVITY_SNAPSHOT` |
| 답·다시 쓰기 요청 | `UserMessage` (원문) | 그 `soul.answer`·`soul.revise` 봉투 id | `TEXT_MESSAGE_START{role:user}`·`CONTENT`·`END` |
| 그대로 두기 / 기존 내용 확인 | `ActivityMessage` `content: {kind: "kept", stepId}` / `{kind: "confirmExisting"}` | `<sessionId>.<stepId>.kept` / `<sessionId>.confirm` | `ACTIVITY_SNAPSHOT` |
| 초안 | `ActivityMessage` `content: {kind: "draft", n, chars}` — **전문 없음** | `<sessionId>.draft.<n>` | `ACTIVITY_SNAPSHOT` |
| 결과 | `ActivityMessage` `content: {kind: "result", outcome, displayName?, chars?, sha256Before?, sha256After?, backupAt?}`. `outcome`: `applied`·`kept`·`skipped`·`expired` | `<sessionId>.result` (끝날 때 한 번) | `ACTIVITY_SNAPSHOT` |

  - SOUL.md 전문(초안·기존)은 기록에 넣지 않는다. 초안 전문은 `SoulSession`(`review`)과 커넥터 DB의 진행에만 있고 `done`·`cancelled` 때 진행 행과 함께 지운다(`secure_delete`, 위). 기존 전문은 진행에 저장하지 않고 보낼 때 파일에서 읽는다(`review`·`confirmExisting`).

## 7. 커넥터 ↔ 브리지

- 전송: 브리지 전용 폴더 `/Users/Shared/antee-bridge/bridge.sock`의 Unix 도메인 소켓(공유 작업 폴더 밖, 폴더는 본인 계정 소유 0711, 소켓은 0600 + `user:antee allow write` ACL. 공유 작업 폴더 안에 두면 상속 ACL의 `delete_child`로 에이전트가 소켓을 지우고 같은 경로에 가짜 소켓을 만들 수 있다), 줄 단위 JSON(JSON Lines) 요청/응답 + 브리지 발신 이벤트.
- 요청 종류: `messages.query`, `messages.watch`, `reminders.query`, `calendar.query`, `photos.query`, `shortcuts.list`, `shortcuts.run`, `files.copy`(승인 토큰 필수).
- 브리지 발신: `sensor.event`, `access.log`, `bridge.status`(로그인 세션 상태).
- 스키마는 `proto/schema/bridge/`에 둔다.

## 8. 버전 관리

- 봉투 `v`: Antee 프로토콜 버전. 깨지는 변경에만 올리고, 올리기 전에 `hello`/`welcome`으로 버전을 협상한다. 앱은 `v≠1` 프레임을 디코딩 실패로 거부한다(생성 타입 `Envelope.v`가 스키마 `const: 1`로 고정).
- `hello`/`welcome`에서 교환: `agui` 버전(예: `1.0`), `status` 의미 체계 버전(예: `osc7501-0.4`), `a2ui` 버전(예: `1.0`)과 지원 카탈로그 id.
- AG-UI·OSC 7501 스펙이 바뀌면 `proto/vendor/`의 고정 버전을 올리고, 변경 사항을 이 문서에 기록한다.

## 9. 테스트

- AG-UI: 어댑터별로 원본 캡처(`testdata/`) → AG-UI 이벤트 기대값 비교(골든 테스트).
- 상태 레코드: §4.5 정규화 표를 테이블 기반 테스트로 구현.
- OSC 7501 파서: 스펙 예시(brew, 다중 리전 배포) + 경계값(4096바이트, 8단계 id, 잘못된 base64, 제어 문자) + 퍼징.
- 수명 규칙: 프로세스 종료·OSC 133 A 수신 시 `working`·`blocked` 제거, `done`·`error` 유지.
- A2UI: 카탈로그 검증기·바인딩·action 멱등 테스트와 디코더 퍼징 (`docs/GENERATIVE-UI.md` §9).

## 10. 참고

- AG-UI: https://github.com/ag-ui-protocol/ag-ui (1.0, JSON Schema, 이벤트 8계열)
- A2UI v1.0: https://a2ui.org/specification/v1.0-a2ui/
- Program Status Protocol (OSC 7501) rev 0.4: https://www.superlogical.com/rex/docs/build/program-status
- Mitchell Hashimoto, "A Terminal Protocol for Program Status (OSC 7501)" (mitchellh.com)
