# Antee 권한 설계 (스키마 기반 설정 화면)

- 작성: 2026-12-11
- 상태: 초안 v0.1
- 관련: `docs/SENSORS.md` §4(소스별 권한 단계), `docs/PROTOCOL.md` §6(Antee 확장 채널), `docs/DESIGN.md` ADR-011·ADR-012

이 문서는 에이전트가 사용자 데이터·도구·네트워크에 대해 **무엇을 할 수 있는지**를 정하는 권한 체계와, 그 설정 화면을 **JSON 스키마로 선언하고 앱이 범용 렌더러로 그리는 방식**을 정의한다.

---

## 1. 원칙

1. **권한 정의와 원본은 커넥터에 있다.** 각 데이터 소스·도구·네트워크 범주가 자기 권한 항목을 JSON 매니페스트로 선언한다. 앱은 받아서 그리기만 한다(앱 = 표현 단말 원칙).
2. **앱 업데이트 없이 권한 항목을 추가할 수 있어야 한다.** 새 데이터 소스나 어댑터가 생겨도 매니페스트만 추가하면 iPhone·Mac·Watch 설정 화면에 바로 나타난다.
3. **강제는 커넥터·브리지에서 한다.** 앱 화면은 표시일 뿐이다. 모든 요청은 커넥터(또는 센서 브리지)가 현재 권한 값과 대조한다.
4. **항목은 "영향 범위" 기준으로 나눈다.** Muse의 Google Drive 권한 화면처럼, 나만 보는 비공개 파일 만들기는 허용하고 공유될 수 있는 파일 생성은 요청하기로 두는 식이다. 결과가 나에게만 미치는지, 다른 사람에게 미치는지를 기준으로 쪼갠다.
5. **되돌릴 수 없는 동작에는 하한선(floor)이 있다.** 메시지·메일 발송, 결제, 영구 삭제처럼 되돌릴 수 없는 동작은 커넥터가 정한 하한선(`ask`) 아래로 사용자가 낮출 수 없다(CLAUDE.md 하드 룰). 휴지통 이동처럼 되돌릴 수 있는 동작은 `allow`도 가능하다.

### 참고: Meta Muse의 권한 화면

- **커넥터별 권한 (예: Google Drive):** 읽기 권한(파일 액세스, 공유 권한 보기) / 쓰기 및 삭제 권한(비공개 파일 만들기, 공유될 수 있는 파일 생성, 파일 삭제, 휴지통 이동, 비공개·공유 파일 업데이트, 공유 권한 관리) / 백그라운드 작업(백그라운드 동기화). 항목마다 "허용" 또는 "요청하기"를 고르고, 하단에 기본값으로 재설정과 연결 해제가 있다.
- **직접 네트워크 프로토콜:** SSH, SMTP, IMAP/POP3, 데이터베이스, FTP, 외부 DNS, 기타 TCP, 기타 UDP를 각각 켜고 끈다. 꺼두면 차단, 켜면 연결마다 승인을 요청한다(DNS만 예외로 승인 없이 실행).
- **파일 시스템 액세스 (예: Messages.app):** 읽기 전용 / 읽기 및 상호 작용 / 해제, 그리고 "새로운 메시지 공유" 토글.

Antee는 이 구조를 따르되 세 가지를 더한다: **영향 범위 기준 분리를 원칙화**, **되돌릴 수 없는 동작의 하한선**, **모든 판정의 접근 로그 기록**.

## 2. 권한 값

| 값 | 표시 | 의미 |
|---|---|---|
| `allow` | 허용 | 승인 없이 실행. 접근 로그에는 남는다 |
| `ask` | 요청하기 | 실행 전에 상태 레코드 `blocked(kind=permission)` → 폰·워치·맥에서 승인 |
| `deny` | 차단 | 요청 자체를 거절. 에이전트 스킬 문서에도 "할 수 없음"으로 표시 |

- 항목에 따라 선택지를 줄일 수 있다(예: 되돌릴 수 없는 동작은 `ask`/`deny`만).
- 네트워크 프로토콜처럼 켜고 끄는 항목은 `deny`(꺼짐) / `ask`(켜짐, 연결마다 승인) 두 값을 토글로 표현한다.

## 3. 매니페스트 스키마

### 3.1 구조

```json
{
  "schema": "antee.permissions/v1",
  "source": {
    "id": "google-drive",
    "kind": "connector",
    "title": "Google Drive",
    "subtitle": "파일과 문서 검색 및 관리",
    "icon": { "type": "asset", "name": "google-drive" },
    "status": "connected"
  },
  "sections": [
    {
      "id": "read",
      "title": "읽기 권한",
      "items": [
        {
          "id": "drive.files.read",
          "type": "permission",
          "title": "파일 액세스",
          "description": "Drive의 파일 목록과 내용을 읽습니다",
          "options": ["allow", "ask", "deny"],
          "default": "allow",
          "value": "allow",
          "impact": "self",
          "reversible": true
        }
      ]
    }
  ],
  "actions": [
    { "id": "reset", "title": "기본값으로 재설정", "style": "destructive-text" },
    { "id": "disconnect", "title": "연결 해제", "style": "destructive", "confirm": "Google Drive 연결을 해제할까요? 에이전트가 더 이상 Drive에 접근할 수 없습니다." }
  ],
  "revision": 7
}
```

### 3.2 필드

**source**

| 필드 | 설명 |
|---|---|
| `id` | 소스 식별자. 권한 항목 id의 접두사로도 쓴다 |
| `kind` | `connector`(외부 서비스) / `local`(센서 브리지 데이터 소스: 메시지, 메일, 사진…) / `network`(직접 네트워크) / `agent`(에이전트별 정책) / `device`(폰 센서·단축어) |
| `title`, `subtitle`, `icon` | 표시용. `icon.type`은 `sf`(SF Symbol 이름), `asset`(앱 내장 에셋), `url`(커넥터 제공 이미지) |
| `status` | `connected` / `disconnected` / `unavailable`(예: 브리지 오프라인) / `needs_setup` |

**item 공통**

| 필드 | 설명 |
|---|---|
| `id` | 전역 고유 id (`<sourceId>.<영역>.<동작>`). 커넥터가 판정할 때 쓰는 키 |
| `type` | 렌더링 타입 (§3.3) |
| `title`, `description` | 표시 문구. 커넥터가 사용자 로캘로 내려준다(§3.5) |
| `default`, `value` | 기본값과 현재 값 |
| `impact` | `self`(나에게만 영향) / `shared`(공유 대상에게 보이거나 영향) / `external`(외부 발송·결제 등) |
| `reversible` | 되돌릴 수 있는가 |
| `floor` | 사용자가 낮출 수 있는 하한. 예: `"ask"`면 `allow` 선택 불가. 되돌릴 수 없는 동작은 커넥터가 반드시 지정 |
| `visibleIf` | 다른 항목 값에 따른 표시 조건. 예: `{ "item": "messages.access", "notIn": ["deny"] }` |
| `badge` | 선택. `recommended`, `risky` 등 표시용 배지 |

### 3.3 항목 타입 (렌더러가 지원하는 것)

| type | 렌더링 | 값 | 예 |
|---|---|---|---|
| `permission` | 오른쪽에 값 메뉴(허용 ▾) | `allow`/`ask`/`deny` 중 `options` | Drive 파일 삭제 |
| `toggle` | 스위치 | `true`/`false` (권한이면 `ask`/`deny`로 매핑) | 네트워크 SSH, 새 메시지 실시간 공유 |
| `level` | 체크 표시 목록(단일 선택, 각 선택지에 설명) | 선택지 id | 메시지: 해제 / 읽기 전용 / 읽기 및 발송 |
| `enum` | 값 메뉴 | 선택지 id | 과거 기록 범위: 없음 / 30일 / 1년 / 전체 |
| `number` | 스테퍼(단위 표시) | 숫자 + `min`·`max`·`step`·`unit` | 승인 대기 만료(분) |
| `list` | 항목 목록 + 추가·삭제 | 문자열 배열 | 차단 발신자, 허용 호스트 |
| `scope` | 체크박스 목록(다중 선택) | 선택된 id 배열 | Mail에서 에이전트에 노출할 계정 |
| `info` | 설명 문단(값 없음) | — | 섹션 하단 안내문 |
| `link` | 탭하면 다른 화면·외부로 이동 | — | "macOS 전체 디스크 접근 권한 열기" |

`level`·`enum`·`scope`의 선택지 형식:

```json
"choices": [
  { "id": "off", "title": "해제" },
  { "id": "read", "title": "읽기 전용", "description": "에이전트가 메시지를 읽을 수 있습니다" },
  { "id": "read_send", "title": "읽기 및 발송", "description": "에이전트가 대신 메시지를 읽고 보낼 수 있습니다. 발송은 매번 승인이 필요합니다" }
]
```

렌더러는 **모르는 `type`을 만나면 그 항목을 건너뛰고 "앱을 업데이트하면 볼 수 있는 설정이 있어요"를 섹션 하단에 표시**한다. 커넥터는 `hello`에서 앱이 지원하는 타입 목록을 받아, 가능하면 지원되는 타입으로 대체해 내려준다.

### 3.4 앱 화면 구조

- 설정 루트: 매니페스트 목록을 `kind`별로 묶어 보여준다.
  - 에이전트 / 커넥터(외부 서비스) / 데이터 소스(맥) / 기기 센서·단축어 / 네트워크 / 승인 정책 / 접근 기록 / 기기 / 데이터 관리
- 소스 상세: 헤더(아이콘·제목·부제) → 섹션들 → 액션(재설정·연결 해제).
- 공통 렌더러는 `AgentKit`의 `PermissionsRenderer`(SwiftUI) 하나로 iPhone·iPad·Mac에서 쓴다. Watch는 `permission`·`toggle`만 지원하는 축약 렌더러.

### 3.5 문구와 현지화

- 커넥터가 `hello`에서 받은 앱 로캘로 `title`·`description`을 내려준다.
- 매니페스트 원본은 커넥터 저장소의 `manifests/<sourceId>.json`에 두고, 문구는 `manifests/i18n/<locale>/<sourceId>.json`으로 분리한다.

### 3.6 동기화 프로토콜 (`ch: "antee"`)

| 방향 | type | 설명 |
|---|---|---|
| 커넥터→앱 | `permissions.list` | 소스 요약 목록 (id, title, icon, status, 요약 문구) |
| 앱→커넥터 | `permissions.get` | 특정 소스의 전체 매니페스트 요청 |
| 커넥터→앱 | `permissions.manifest` | 매니페스트 (`revision` 포함) |
| 앱→커넥터 | `permissions.update` | `{ sourceId, itemId, value, baseRevision }` |
| 앱→커넥터 | `permissions.action` | `{ sourceId, actionId }` (reset, disconnect) |
| 커넥터→앱 | `permissions.changed` | 다른 기기에서 바뀌었을 때 갱신 알림 |

- `baseRevision`이 현재와 다르면 커넥터는 거절하고 최신 매니페스트를 다시 보낸다(동시 수정 충돌 방지).
- 커넥터는 `floor`·`options`·`visibleIf`를 다시 검증한다. 앱이 보낸 값을 그대로 믿지 않는다.
- 모든 변경은 접근 로그에 `source: "permissions"`로 기록한다(누가, 어느 기기에서, 무엇을 무엇으로).

## 4. 판정 흐름

```
에이전트 도구 호출 (예: drive.delete)
   │
   ▼
커넥터 정책 엔진: itemId 매핑 → 현재 값 조회 (floor 적용)
   ├─ deny  → 거절, 에이전트에 "권한 없음" 반환, 접근 로그
   ├─ allow → 실행, 접근 로그
   └─ ask   → 상태 레코드 blocked(kind=permission, approvalId)
                → 폰·워치·맥 승인 UI ("Drive에서 '보고서.pdf'를 삭제하려고 해요")
                → approval.respond → 실행 또는 거절, 접근 로그
```

- 도구 → 권한 항목 매핑은 어댑터·커넥터 모듈이 정적으로 선언한다(`manifests/<sourceId>.json`의 각 항목에 `tools: ["drive.delete", …]`).
- 매핑되지 않은 도구 호출은 기본 `ask`로 처리하고 경고를 로그에 남긴다.
- 승인 화면에서 "이번만 허용" 외에 "**앞으로 항상 허용**"을 고르면 해당 항목 값을 `allow`로 바꾼다(`floor` 위반이면 이 선택지를 숨긴다).

## 5. 매니페스트 예시

### 5.1 Mail (센서 브리지 로컬 소스)

```json
{
  "schema": "antee.permissions/v1",
  "source": { "id": "mail", "kind": "local", "title": "Mail", "subtitle": "macOS Mail 앱에 연결된 모든 메일 계정", "icon": { "type": "sf", "name": "envelope" }, "status": "connected" },
  "sections": [
    {
      "id": "accounts",
      "title": "계정",
      "items": [
        { "id": "mail.accounts", "type": "scope", "title": "에이전트에 보여줄 계정",
          "choices": [ { "id": "naver", "title": "kisn3089@naver.com" }, { "id": "gmail", "title": "kisn3089@gmail.com" } ],
          "default": [], "value": ["naver"] }
      ]
    },
    {
      "id": "read",
      "title": "읽기 권한",
      "items": [
        { "id": "mail.read", "type": "permission", "title": "메일 읽기", "options": ["allow", "ask", "deny"], "default": "allow", "value": "allow", "impact": "self", "reversible": true },
        { "id": "mail.realtime", "type": "toggle", "title": "새 메일 실시간 공유", "description": "새 메일이 도착하는 대로 에이전트에 전달합니다. 이전 메일은 포함되지 않습니다", "default": false, "value": true },
        { "id": "mail.history", "type": "enum", "title": "과거 메일 범위",
          "choices": [ { "id": "none", "title": "없음" }, { "id": "30d", "title": "최근 30일" }, { "id": "1y", "title": "최근 1년" }, { "id": "all", "title": "전체" } ],
          "default": "30d", "value": "30d" },
        { "id": "mail.attachments.read", "type": "permission", "title": "첨부파일 열기", "options": ["allow", "ask", "deny"], "default": "ask", "value": "ask", "impact": "self", "reversible": true }
      ]
    },
    {
      "id": "write",
      "title": "쓰기 및 정리",
      "items": [
        { "id": "mail.draft", "type": "permission", "title": "임시 보관함에 초안 만들기", "options": ["allow", "ask", "deny"], "default": "allow", "value": "allow", "impact": "self", "reversible": true },
        { "id": "mail.organize", "type": "permission", "title": "읽음 표시·이동·보관", "options": ["allow", "ask", "deny"], "default": "ask", "value": "ask", "impact": "self", "reversible": true },
        { "id": "mail.trash", "type": "permission", "title": "휴지통으로 이동", "options": ["allow", "ask", "deny"], "default": "ask", "value": "ask", "impact": "self", "reversible": true },
        { "id": "mail.send", "type": "permission", "title": "메일 보내기", "description": "보내기 전에 항상 승인을 요청합니다", "options": ["ask", "deny"], "default": "ask", "value": "ask", "impact": "external", "reversible": false, "floor": "ask" }
      ]
    },
    {
      "id": "privacy",
      "title": "개인정보",
      "items": [
        { "id": "mail.redact.otp", "type": "toggle", "title": "인증번호 가리기", "default": true, "value": true },
        { "id": "mail.blocked_senders", "type": "list", "title": "에이전트에 숨길 발신자", "default": [], "value": [] }
      ]
    }
  ],
  "actions": [ { "id": "reset", "title": "기본값으로 재설정", "style": "destructive-text" } ],
  "revision": 1
}
```

### 5.2 직접 네트워크 (에이전트 계정 외부 연결)

```json
{
  "schema": "antee.permissions/v1",
  "source": { "id": "network", "kind": "network", "title": "직접 네트워크 프로토콜", "icon": { "type": "sf", "name": "network" }, "status": "connected" },
  "sections": [
    {
      "id": "protocols",
      "items": [
        { "id": "network.ssh", "type": "toggle", "title": "아웃바운드 SSH", "description": "원격 서버 셸 연결 (포트 22, SFTP 포함)", "default": false, "value": false },
        { "id": "network.smtp", "type": "toggle", "title": "발신 이메일 (SMTP)", "description": "포트 25, 465, 587. Mail 소스로 보내는 메일은 이 설정이 필요 없습니다", "default": false, "value": false },
        { "id": "network.imap", "type": "toggle", "title": "메일함 액세스 (IMAP, POP3)", "description": "포트 110, 143, 993, 995", "default": false, "value": false },
        { "id": "network.db", "type": "toggle", "title": "데이터베이스 연결", "description": "PostgreSQL, MySQL, MongoDB, Redis, SQL Server", "default": false, "value": false },
        { "id": "network.ftp", "type": "toggle", "title": "파일 전송 (FTP)", "description": "포트 21, 990", "default": false, "value": false },
        { "id": "network.dns", "type": "toggle", "title": "외부 DNS 조회", "description": "켜면 연결마다 승인 없이 실행됩니다", "default": false, "value": false, "mapsTo": { "true": "allow", "false": "deny" } },
        { "id": "network.tcp.other", "type": "toggle", "title": "기타 TCP 연결", "default": false, "value": false },
        { "id": "network.udp.other", "type": "toggle", "title": "기타 UDP 트래픽", "description": "QUIC, VPN, 음성·영상 통화 등", "default": false, "value": false },
        { "id": "network.allowed_hosts", "type": "list", "title": "항상 허용할 호스트", "description": "예: db.example.com:5432", "default": [], "value": [] },
        { "id": "network.note", "type": "info", "title": "꺼두면 해당 프로토콜이 차단되고, 켜면 연결할 때마다 승인을 요청합니다. HTTP/HTTPS와 에이전트 모델 API는 항상 허용됩니다." }
      ]
    }
  ],
  "revision": 1
}
```

- 토글 기본 매핑: `true` → `ask`, `false` → `deny`. DNS처럼 예외는 `mapsTo`로 지정한다.
- **강제 방식:** Antee macOS 앱에 Network Extension 콘텐츠 필터(`NEFilterDataProvider`)를 넣어 **에이전트 macOS 계정의 프로세스에서 나가는 연결만** 판정한다. `ask`면 연결을 잠시 보류하고 승인 요청을 띄운다(LuLu·Little Snitch와 같은 방식). 보류 시간 초과 시 거절.
- 모든 연결 시도(허용·거절·승인)를 접근 로그에 남긴다.

### 5.3 그 외 소스 (요약)

| source.id | kind | 주요 항목 |
|---|---|---|
| `messages` | local | 접근 단계(해제/읽기 전용/읽기 및 발송), 새 메시지 실시간 공유, 과거 기록 범위, 발송(floor=ask), 인증번호 가리기, 숨길 발신자 |
| `reminders`, `calendar` | local | 읽기, 만들기, 수정, 삭제(되돌릴 수 없으면 floor=ask), 사용할 목록·캘린더(scope) |
| `photos` | local | 접근 단계(해제/메타데이터만/미리보기 포함), 인물 정보 사용, 기간 범위 |
| `shortcuts` | local | Antee 폴더 단축어 실행, 단축어별 승인 여부(list/permission 묶음) |
| `files` | local | 공유 작업 폴더 읽기·쓰기, 승인 후 복사(ask 고정), 차단 경로(list) |
| `device-sensors` | device | 센서 레지스트리 항목별 사용 여부, 위치 이벤트 정밀도 |
| `hermes` | agent | 에이전트별: 사용할 소스(scope), 승인 대기 만료, 백그라운드 실행 허용 |

## 6. 에이전트 스킬 문서와의 연결

- 커넥터가 생성하는 스킬 문서(`docs/SENSORS.md` §10.3)에 권한 값을 반영한다.
  - `deny` → "할 수 없음" 목록
  - `ask` → "승인 필요" 표시
  - `allow` → 그대로 사용 가능
- 권한이 바뀌면 스킬 문서를 즉시 다시 생성한다.

## 7. 테스트

- 매니페스트 JSON Schema 검증(`proto/schema/permissions/`).
- 렌더러 스냅샷 테스트: 타입별·상태별(연결 끊김, 미지원 타입 포함).
- 정책 엔진: floor 위반 거절, visibleIf 숨김 항목 무시, revision 충돌, 매핑 없는 도구의 기본 `ask`.
