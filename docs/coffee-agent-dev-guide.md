# 출근길 커피 자동 주문 에이전트 — 개발 가이드

작성일: 2026-12-13 · 작성: Stems

회사 근처 지하철역에서 올라오면 위치로 감지하고, 에어팟으로 "출근하시네요, 커피 주문할까요?"를 들려준 뒤 음성이나 고개 제스처로 답하면 스타벅스 사이렌 오더로 주문하는 개인용 에이전트입니다.

---

## 1. 결론 요약

| 항목 | 결론 | 성공 확률 |
|---|---|---|
| 스타벅스·매머드 공식/공개 주문 API | 없음. 제휴(배민 등) 전용 | — |
| iOS 단축어만으로 주문 | 불가 (앱이 주문 App Intent를 공개하지 않음) | — |
| 위치 감지 → Mac mini 트리거 | 단축어 위치 자동화 + HTTP 요청 | ~95% |
| 에어팟 읽어주기 + 음성 답장 (iMessage) | 공식 기능 조합 | ~90% |
| 에어팟 읽어주기 + 음성 답장 (자체 앱) | 커뮤니케이션 알림 + SiriKit 메시징 | ~75% (한국어 실기기 검증 필요) |
| 실제 주문 실행 | Mac mini 옆 **주문 전용 폰**(안드로이드 adb 권장) | ~70% |
| 고개 끄덕임만으로 확정 | **불가**. 끄덕임 = "답장 시작", 이후 "응" 한마디 필요 | — |

핵심 제약
- **iPhone 미러링은 이 시나리오에서 안 됨.** 아이폰이 Mac 근처(사실상 같은 방)에 있고 잠겨 있어야 하는데, 출근길 폰은 Mac mini와 멀리 있음.
- 따라서 주문은 **Mac mini 옆에 둔 별도 기기**가 수행한다.

---

## 2. 주문 경로 조사 결과

### 공개 API
- **스타벅스 코리아**: 사이렌 오더(자체 앱), 딜리버스, 배달앱 제휴(배민 2024.04~)뿐. 공개 API 없음.
  - apis.io 등의 "Starbucks Orders API" 명세는 API Evangelist가 자동 생성한 프로필이고 "authorized partners" 전용. 한국 사이렌 오더와 연결된다는 근거 없음.
  - 해외 역공학 사례(Starbucks Button, 비공식 SDK)는 있으나 인증서 피닝 우회가 필요하고 약관 위반 → 비추천.
- **매머드커피**: 매머드오더(Waldlust 개발) 앱만 있음. 개발자 문서 없음. **캡처 방지 기능** 추가됨 → 화면 기반 자동화도 막힐 수 있음.
- 참고: API로 주문 가능한 커피 브랜드는 사실상 **Terminal(terminal.shop, 미국 원두 배송)** 정도. 국내는 커피로만 MCP(체크아웃 URL까지)가 최대치.

### iOS 단축어
- 단축어가 앱 내부 기능을 실행하려면 앱이 App Intents를 공개해야 함. 확인: 단축어 앱 → 동작 추가 → 앱 이름 검색.
- 스타벅스/매머드는 "앱 열기" 수준 → 반자동(앱 열기 + Quick Order 수동 탭)만 가능.

---

## 3. 전체 아키텍처

```
┌──────────────── 출근길 (아이폰, 잠김, 에어팟 착용) ────────────────┐
│ ① 단축어 개인용 자동화: [회사역 도착] → 즉시 실행                   │
│    └ URL 콘텐츠 가져오기 (POST) ──────────────┐                      │
│                                                ▼                      │
│ ③ Siri가 알림 읽어줌 "커피봇: 출근하시네요, 커피 주문할까요?"        │
│ ④ 끄덕 → "응" / "유자 민트 티 아이스로 해줘" ──┐                    │
└────────────────────────────────────────────────│────────────────────┘
                                                  │ (Tailscale)
┌──────────────── 집 (Mac mini, 상시 구동) ───────▼────────────────────┐
│ ② /trigger 수신 → 상태 ASKED → 알림 발송                             │
│     · 단기: iMessage (봇 Apple ID)                                   │
│     · 장기: APNs → 자체 앱 (커뮤니케이션 알림)                        │
│ ⑤ 답장 수신 → LLM 파싱 → {action, menu, temp, size}                  │
│ ⑥ 안전장치 검사 (화이트리스트, 1일 1회, 금액 상한)                    │
│ ⑦ 주문 전용 폰(adb) → 스타벅스 앱 → 매장 선택 → 메뉴 → 결제           │
│ ⑧ 결과 알림 "회사앞점, 아이스 아메리카노 Tall 주문 완료" → Siri 읽어줌 │
└───────────────────────────────────────────────────────────────────────┘
```

### 구성 요소

| 구성 요소 | 위치 | 기술 |
|---|---|---|
| 트리거 | 아이폰 | 단축어 개인용 자동화 (위치 도착) |
| 네트워크 | 아이폰 ↔ Mac mini | Tailscale (tsnet 또는 Tailscale 앱) |
| 오케스트레이터 | Mac mini | Node/TypeScript (Hono 또는 Fastify), 상태 머신 |
| 알림 채널 (단기) | Mac mini → 아이폰 | Messages.app + AppleScript, `chat.db` 폴링 |
| 알림 채널 (장기) | Mac mini → 자체 앱 | APNs + Notification Service Extension + Intents Extension |
| 답장 파싱 | Mac mini | Claude API (JSON 출력) + 메뉴 화이트리스트 |
| 주문 실행기 | Mac mini + 공기계 | adb + uiautomator (안드로이드) |
| 로그/알림 | Mac mini | SQLite, 실패 시 슬랙 |

---

## 4. 트리거: 단축어 위치 자동화 → Mac mini

### 단축어 설정
1. 단축어 → 자동화 → 새로운 자동화 → **도착** → 회사역 출구 위치 지정 (반경 최소로)
2. **즉시 실행** 선택, "실행 시 알림" 끄기
3. 동작: **URL 콘텐츠 가져오기**
   - URL: `http://macmini.<tailnet>.ts.net:8787/trigger`
   - 방법: POST, 헤더 `Authorization: Bearer <토큰>`
   - 본문(JSON): `{ "event": "arrive_office_station", "ts": "<현재 날짜>" }`

주의
- 아이폰 Tailscale이 꺼져 있으면 요청 실패 → Tailscale **VPN On Demand** 켜기.
- 지오펜스는 오차가 100m 이상 날 수 있음 → 서버에서 **평일 + 07:00~10:30 + 1일 1회**로 중복 제거.

### 서버: 트리거 수신

```ts
// src/server.ts
import { Hono } from "hono";
import { serve } from "@hono/node-server";
import { onTrigger, onReply } from "./flow";

const app = new Hono();
const TOKEN = process.env.TRIGGER_TOKEN!;

app.use("*", async (c, next) => {
  if (c.req.header("authorization") !== `Bearer ${TOKEN}`) return c.text("no", 401);
  await next();
});

app.post("/trigger", async (c) => {
  const body = await c.req.json();
  await onTrigger(body.event);
  return c.json({ ok: true });
});

// 자체 앱(Intents Extension)이 음성 답장을 보내는 엔드포인트
app.post("/reply", async (c) => {
  const { text } = await c.req.json();
  await onReply(text);
  return c.json({ ok: true });
});

serve({ fetch: app.fetch, port: 8787, hostname: "0.0.0.0" });
```

### 상태 머신

```ts
// src/flow.ts
type State = "IDLE" | "ASKED" | "ORDERING";
let state: State = "IDLE";
let askedAt = 0;
let lastOrderDate = "";

const ASK_TTL_MS = 5 * 60_000;

function inWindow(d = new Date()) {
  const day = d.getDay();            // 0=일, 6=토
  const hm = d.getHours() * 60 + d.getMinutes();
  return day >= 1 && day <= 5 && hm >= 7 * 60 && hm <= 10 * 60 + 30;
}

export async function onTrigger(event: string) {
  const today = new Date().toISOString().slice(0, 10);
  if (event !== "arrive_office_station" || !inWindow() || lastOrderDate === today) return;
  if (state !== "IDLE") return;
  state = "ASKED";
  askedAt = Date.now();
  await notify("출근하시네요, 커피 주문할까요? 늘 드시던 아이스 아메리카노 톨이에요.");
  setTimeout(() => { if (state === "ASKED") state = "IDLE"; }, ASK_TTL_MS); // 무응답 = 취소
}

export async function onReply(text: string) {
  if (state !== "ASKED" || Date.now() - askedAt > ASK_TTL_MS) return;
  const intent = await parseReply(text);
  if (intent.action === "cancel") { state = "IDLE"; await notify("알겠어요, 오늘은 주문 안 할게요."); return; }
  if (intent.action === "unclear") { await notify("잘 못 알아들었어요. 메뉴 이름을 다시 말해 주세요."); return; }

  state = "ORDERING";
  try {
    const result = await placeOrder(intent);           // 6장
    lastOrderDate = new Date().toISOString().slice(0, 10);
    await notify(`${result.store}, ${intent.temp === "ice" ? "아이스" : "핫"} ${intent.menu} ${intent.size} 주문 완료했어요.`);
  } catch (e) {
    await notify("주문 중에 문제가 생겼어요. 앱에서 직접 확인해 주세요.");
    await slackAlert(String(e));
  } finally {
    state = "IDLE";
  }
}

// notify / parseReply / placeOrder / slackAlert 는 아래 장에서 구현
declare function notify(text: string): Promise<void>;
declare function parseReply(text: string): Promise<OrderIntent>;
declare function placeOrder(i: OrderIntent): Promise<{ store: string }>;
declare function slackAlert(msg: string): Promise<void>;
export type OrderIntent =
  | { action: "order"; menu: string; temp: "ice" | "hot"; size: "Tall" | "Grande" | "Venti" }
  | { action: "cancel" } | { action: "unclear" };
```

### 답장 파싱 (LLM + 화이트리스트)

```ts
// src/parse.ts
import Anthropic from "@anthropic-ai/sdk";
import type { OrderIntent } from "./flow";

const MENU = ["아메리카노", "유자 민트 티", "카페 라떼", "콜드 브루"] as const; // 화이트리스트
const DEFAULT = { menu: "아메리카노", temp: "ice", size: "Tall" } as const;
const client = new Anthropic();

export async function parseReply(text: string): Promise<OrderIntent> {
  // 짧은 긍정은 LLM 없이 처리
  if (/^(응|네|예|어|좋아|그래|확인|주문해)/.test(text.trim())) return { action: "order", ...DEFAULT };
  if (/(아니|취소|괜찮아|됐어|안 ?해)/.test(text)) return { action: "cancel" };

  const res = await client.messages.create({
    model: "claude-haiku-5-5",
    max_tokens: 200,
    system:
      `사용자의 커피 주문 답변을 JSON으로만 출력. 메뉴는 다음 중 하나로 정규화: ${MENU.join(", ")}. ` +
      `목록에 없으면 action="unclear". 온도 미지정 시 ice, 사이즈 미지정 시 Tall. ` +
      `형식: {"action":"order|cancel|unclear","menu":"...","temp":"ice|hot","size":"Tall|Grande|Venti"}`,
    messages: [{ role: "user", content: text }],
  });
  const raw = res.content[0].type === "text" ? res.content[0].text : "{}";
  try {
    const j = JSON.parse(raw);
    if (j.action === "order" && !MENU.includes(j.menu)) return { action: "unclear" };
    return j;
  } catch {
    return { action: "unclear" };
  }
}
```

받아쓰기 결과는 띄어쓰기가 흔들리므로("유자민트티") 화이트리스트 비교 전에 공백 제거 후 비교하는 것도 고려.

---

## 5. 음성 인터페이스

### 공통: iOS가 제공하는 것
- **알림 읽어주기**: 에어팟 착용 + 폰 잠김·화면 꺼짐 상태에서 앱이 알림을 **시간 민감** 또는 **다이렉트 메시지**로 분류하면 Siri가 자동으로 읽어줌.
- **음성 답장**: 답장을 지원하는 앱(메시지 등)만 가능. Siri 설정의 "확인 없이 답장"을 켜면 "보낼까요?" 단계 생략.
- **고개 제스처** (AirPods Pro 2/3, AirPods 4/5, Max 2): 끄덕임 = 수락/답장, 좌우 = 무시/거절. 알림 읽어주기가 켜져 있어야 함.
  - 끄덕임은 **답장 시작**일 뿐 "확인" 신호가 서버로 가지 않음 → "응" 한마디 필요.
  - 좌우 흔들기는 서버가 알 수 없음 → **무응답 5분 = 취소**로 처리.

설정 체크리스트
- [ ] 설정 → 알림 → 알림 읽어주기 켜기
- [ ] 에어팟 설정 → 고개 제스처 켜기
- [ ] Siri 응답 언어 한국어, "확인 없이 답장" 켜기

### 5-1. 단기안: iMessage

조건: 내 Apple ID로 나에게 보내면 읽어주지 않음 → **봇 전용 Apple ID**를 만들어 Mac mini의 메시지 앱에만 로그인(시스템 iCloud 계정과 분리 가능). 아이폰 연락처에 "커피봇"으로 저장.

발송 (AppleScript)

```ts
// src/notify-imessage.ts
import { execFile } from "node:child_process";
import { promisify } from "node:util";
const run = promisify(execFile);

const ME = process.env.MY_PHONE!; // +8210...

export async function notify(text: string) {
  const esc = text.replace(/\\/g, "\\\\").replace(/"/g, '\\"');
  const script = `
    tell application "Messages"
      set s to 1st account whose service type = iMessage
      send "${esc}" to participant "${ME}" of s
    end tell`;
  await run("osascript", ["-e", script]);
}
```

수신 (chat.db 폴링)
- 경로: `~/Library/Messages/chat.db` (SQLite). 실행 프로세스(터미널/node)에 **전체 디스크 접근 권한** 필요.
- 최신 macOS는 `text`가 NULL이고 `attributedBody`(바이너리)에만 본문이 있는 경우가 있음 → 둘 다 처리.

```ts
// src/poll-imessage.ts
import Database from "better-sqlite3";
import os from "node:os";
import { onReply } from "./flow";

const db = new Database(`${os.homedir()}/Library/Messages/chat.db`, { readonly: true });
let lastRowId = (db.prepare("SELECT MAX(ROWID) AS id FROM message").get() as any).id ?? 0;
const ME = process.env.MY_PHONE!;

function decodeAttributedBody(buf: Buffer | null): string | null {
  if (!buf) return null;
  // NSAttributedString typedstream 안의 첫 NSString 뒤 텍스트를 단순 추출 (실사용 전 검증 필요)
  const s = buf.toString("utf8");
  const m = s.match(/NSString[\s\S]{1,8}?\+([\s\S]+?)\x86/);
  return m ? m[1].replace(/^[\x00-\x1f]+/, "") : null;
}

setInterval(() => {
  const rows = db.prepare(`
    SELECT m.ROWID AS id, m.text, m.attributedBody
    FROM message m JOIN handle h ON m.handle_id = h.ROWID
    WHERE m.ROWID > ? AND m.is_from_me = 0 AND h.id = ?
    ORDER BY m.ROWID`).all(lastRowId, ME) as any[];
  for (const r of rows) {
    lastRowId = r.id;
    const text = r.text ?? decodeAttributedBody(r.attributedBody);
    if (text) onReply(text);
  }
}, 2000);
```

### 5-2. 장기안: 자체 앱 (iMessage 없이)

원리: 앱이 **메시징 앱**처럼 동작해야 Siri 음성 답장이 앱으로 들어온다.

```
Mac mini ──APNs (mutable-content, time-sensitive)──▶ 앱
  └ Notification Service Extension: INSendMessageIntent(보낸 사람=커피봇)로 커뮤니케이션 알림 변환
Siri 읽어줌 → 끄덕 → 음성 답장
  └ Intents Extension: INSendMessageIntentHandling.handle → POST /reply
```

필요 조건
- Apple Developer Program ($99/년) — APNs, Communication Notifications, SiriKit
- 개인용이면 개발 빌드/TestFlight로 충분 (앱스토어 심사 불필요)

Xcode 설정

| 타깃 | Capabilities / Info.plist |
|---|---|
| App | Push Notifications, Time Sensitive Notifications, Communication Notifications, Siri · `NSUserActivityTypes`에 `INSendMessageIntent` |
| Notification Service Extension | (기본) |
| Intents Extension | `IntentsSupported`: `INSendMessageIntent` |
| 공통 | App Group (토큰·서버 URL 공유) |

Notification Service Extension

```swift
// NotificationService.swift
import UserNotifications
import Intents

final class NotificationService: UNNotificationServiceExtension {
  override func didReceive(_ request: UNNotificationRequest,
                           withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void) {
    let body = request.content.body
    let bot = INPerson(personHandle: INPersonHandle(value: "coffee-bot", type: .unknown),
                       nameComponents: nil, displayName: "커피봇", image: nil,
                       contactIdentifier: nil, customIdentifier: "coffee-bot")
    let intent = INSendMessageIntent(recipients: nil, outgoingMessageType: .outgoingMessageText,
                                     content: body, speakableGroupName: nil,
                                     conversationIdentifier: "coffee", serviceName: nil,
                                     sender: bot, attachments: nil)
    let interaction = INInteraction(intent: intent, response: nil)
    interaction.direction = .incoming
    interaction.donate { _ in
      do {
        let updated = try request.content.updating(from: intent)
        contentHandler(updated)
      } catch {
        contentHandler(request.content)
      }
    }
  }
}
```

Intents Extension

```swift
// IntentHandler.swift
import Intents

final class IntentHandler: INExtension, INSendMessageIntentHandling {
  override func handler(for intent: INIntent) -> Any { self }

  func resolveContent(for intent: INSendMessageIntent) async -> INStringResolutionResult {
    guard let text = intent.content, !text.isEmpty else { return .needsValue() }
    return .success(with: text)
  }

  func handle(intent: INSendMessageIntent) async -> INSendMessageIntentResponse {
    guard let text = intent.content else { return .init(code: .failure, userActivity: nil) }
    var req = URLRequest(url: URL(string: "http://macmini.<tailnet>.ts.net:8787/reply")!)
    req.httpMethod = "POST"
    req.setValue("Bearer <토큰>", forHTTPHeaderField: "Authorization") // App Group/Keychain에서 읽기
    req.setValue("application/json", forHTTPHeaderField: "Content-Type")
    req.httpBody = try? JSONEncoder().encode(["text": text])
    do {
      _ = try await URLSession.shared.data(for: req)
      return .init(code: .success, userActivity: nil)
    } catch {
      return .init(code: .failure, userActivity: nil)
    }
  }
}
```

Mac mini → APNs 발송 (TypeScript)

```ts
// src/notify-apns.ts
import http2 from "node:http2";
import { SignJWT, importPKCS8 } from "jose";
import fs from "node:fs";

const TEAM_ID = process.env.APNS_TEAM_ID!;
const KEY_ID = process.env.APNS_KEY_ID!;
const BUNDLE_ID = process.env.APNS_BUNDLE_ID!;
const DEVICE_TOKEN = process.env.APNS_DEVICE_TOKEN!;
const HOST = process.env.APNS_SANDBOX ? "https://api.sandbox.push.apple.com" : "https://api.push.apple.com";

let cached: { jwt: string; at: number } | null = null;
async function token() {
  if (cached && Date.now() - cached.at < 50 * 60_000) return cached.jwt; // 1시간 이내 재사용
  const key = await importPKCS8(fs.readFileSync(process.env.APNS_P8_PATH!, "utf8"), "ES256");
  const jwt = await new SignJWT({ iss: TEAM_ID, iat: Math.floor(Date.now() / 1000) })
    .setProtectedHeader({ alg: "ES256", kid: KEY_ID })
    .sign(key);
  cached = { jwt, at: Date.now() };
  return jwt;
}

export async function notify(text: string) {
  const client = http2.connect(HOST);
  const payload = JSON.stringify({
    aps: {
      alert: { title: "커피봇", body: text },
      sound: "default",
      "mutable-content": 1,                 // NSE 실행
      "interruption-level": "time-sensitive",
    },
  });
  await new Promise<void>(async (resolve, reject) => {
    const req = client.request({
      ":method": "POST",
      ":path": `/3/device/${DEVICE_TOKEN}`,
      authorization: `bearer ${await token()}`,
      "apns-topic": BUNDLE_ID,
      "apns-push-type": "alert",
      "apns-priority": "10",
    });
    req.on("response", (h) => (h[":status"] === 200 ? resolve() : reject(new Error(`APNs ${h[":status"]}`))));
    req.on("error", reject);
    req.end(payload);
  });
  client.close();
}
```

`notify()`의 시그니처가 iMessage 버전과 같으므로 채널 교체는 import만 바꾸면 된다.

---

## 6. 주문 실행: 주문 전용 폰

### 왜 별도 기기인가
- iPhone 미러링: 아이폰이 잠겨 있고 Mac **근처**(Bluetooth 범위, 사실상 같은 방)에 있어야 함. 잠금 해제하면 미러링 종료.
- 출근길 폰은 Mac mini와 멀리 있으므로 **Mac mini 옆 기기**가 주문해야 함. 사이렌 오더는 닉네임 호출 픽업이라 주문 기기가 내 폰일 필요 없음.

### 선택지 비교

| 방식 | 장점 | 단점 | 추천 |
|---|---|---|---|
| 안드로이드 공기계 + adb + uiautomator | 공식 개발 도구, 결정적 실행, VLM 불필요, 무료 | 앱 UI 변경 시 셀렉터 수정 필요 | **권장** |
| 아이폰 공기계 + iPhone 미러링 + mirroir-mcp | 아이폰 앱 그대로 사용 | 미러링 세션 끊김, Mac 화면기록·손쉬운 사용 권한 필요, VLM 비용·속도 | 대안 |
| 안드로이드 에뮬레이터 | 기기 불필요 | 금융/결제 앱이 에뮬레이터·루팅 탐지 가능 | 비추천 |

### mirroir-mcp 정보 (아이폰 대안을 쓸 경우)
- 애플 제품 아님. 개인 개발자 **jfarcand**의 오픈소스, **Apache-2.0**, 스타 수백 개 수준.
- macOS 화면 기록 + 손쉬운 사용 권한을 요구 → Mac 화면 전체와 결제 앱이 깔린 폰을 넘겨주는 셈.
- 쓴다면: `curl | bash` 대신 **소스 직접 빌드**, 버전 고정, 업데이트 시 변경 내용 검토.

### 안드로이드 adb 실행기 (TypeScript)

사전 준비
1. 공기계 개발자 옵션 → USB 디버깅 켜기, 화면 꺼짐 방지(충전 중 켜짐 유지)
2. 스타벅스 앱 로그인, 결제수단을 **생체 인증 없이 결제되는 수단**(스타벅스 카드 충전금 등)으로 설정, 자동 충전 설정
3. 앱의 "나만의 메뉴"에 기본 음료(아이스 아메리카노 Tall) 저장, 회사 앞 매장을 자주 가는 매장으로 지정
4. 패키지명 확인: `adb shell pm list packages | grep -i starbucks`

```ts
// src/order-android.ts
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { XMLParser } from "fast-xml-parser";
import type { OrderIntent } from "./flow";

const run = promisify(execFile);
const PKG = process.env.SBUX_PKG ?? "com.starbucks.co"; // pm list packages로 확인
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function adb(...args: string[]) {
  const { stdout } = await run("adb", args, { maxBuffer: 10 * 1024 * 1024 });
  return stdout;
}

type Node = { text?: string; "content-desc"?: string; bounds?: string; node?: Node | Node[] };

async function dump(): Promise<Node[]> {
  await adb("shell", "uiautomator", "dump", "/sdcard/ui.xml");
  const xml = await adb("exec-out", "cat", "/sdcard/ui.xml");
  const root = new XMLParser({ ignoreAttributes: false, attributeNamePrefix: "" }).parse(xml);
  const out: Node[] = [];
  const walk = (n: any) => {
    if (!n) return;
    if (Array.isArray(n)) return n.forEach(walk);
    out.push(n);
    walk(n.node);
  };
  walk(root.hierarchy?.node);
  return out;
}

function center(bounds: string) {
  const [x1, y1, x2, y2] = bounds.match(/\d+/g)!.map(Number);
  return [Math.round((x1 + x2) / 2), Math.round((y1 + y2) / 2)];
}

async function tapText(label: string, timeoutMs = 8000) {
  const end = Date.now() + timeoutMs;
  while (Date.now() < end) {
    const hit = (await dump()).find((n) => (n.text ?? n["content-desc"] ?? "").replace(/\s/g, "").includes(label.replace(/\s/g, "")));
    if (hit?.bounds) {
      const [x, y] = center(hit.bounds);
      await adb("shell", "input", "tap", String(x), String(y));
      return;
    }
    await sleep(500);
  }
  throw new Error(`화면에서 "${label}"을 찾지 못함`);
}

export async function placeOrder(i: Extract<OrderIntent, { action: "order" }>) {
  await adb("shell", "input", "keyevent", "KEYCODE_WAKEUP");
  await adb("shell", "am", "force-stop", PKG);
  await adb("shell", "monkey", "-p", PKG, "-c", "android.intent.category.LAUNCHER", "1");
  await sleep(4000);

  // 아래 라벨은 실제 앱 화면을 uiautomator dump로 확인한 뒤 맞춰야 함 (예시)
  await tapText("Order");
  await tapText(process.env.SBUX_STORE ?? "회사앞");      // 매장
  await tapText(i.menu);                                   // 메뉴 검색/선택
  await tapText(i.temp === "ice" ? "ICED" : "HOT");
  await tapText(i.size);
  await tapText("주문하기");
  await tapText("결제하기");
  await sleep(3000);

  const screen = (await dump()).map((n) => n.text ?? "").join(" ");
  if (!/주문.*완료|접수/.test(screen)) throw new Error("주문 완료 화면 확인 실패");
  return { store: process.env.SBUX_STORE ?? "회사앞점" };
}
```

주의
- 스타벅스 앱 일부 화면이 WebView면 `uiautomator dump`에 텍스트가 안 잡힐 수 있음 → 그 단계만 좌표 탭 + 스크린샷(`adb exec-out screencap -p`) 비교로 대체.
- 성공한 흐름은 고정 스크립트로 두고, 실패했을 때만 VLM(Claude 스크린샷 판독)으로 넘기는 2단 구조 권장.

---

## 7. 안전장치와 제약

### 안전장치 (구현 필수)
- [ ] **메뉴 화이트리스트**: 목록 밖 메뉴는 주문하지 않고 되묻기
- [ ] **1일 1회**, 평일·시간대 제한
- [ ] **금액 상한** (예: 1건 8,000원) — 결제 화면 금액을 dump로 읽어 초과 시 중단
- [ ] **무응답 5분 = 취소**
- [ ] **킬 스위치**: `/pause` 엔드포인트 또는 슬랙 명령으로 즉시 비활성화
- [ ] 모든 단계 로그(SQLite) + 실패 시 슬랙 알림
- [ ] 초기 2주는 결제 직전에 멈추고 "결제할까요?" 2차 확인 → 안정화 후 제거

### 알려진 제약
| 제약 | 영향 | 대응 |
|---|---|---|
| 끄덕임만으로 확정 불가 | "응" 한마디 필요 | 짧은 긍정어는 정규식으로 즉시 처리 |
| 폰 사용 중이면 읽어주기 안 됨 | 알림을 놓침 | 무응답 → 취소, 앱 알림으로도 남음 |
| 받아쓰기 오인식 | 엉뚱한 메뉴 | 화이트리스트 + 공백 무시 비교 |
| 스타벅스 앱 UI 변경 | 실행기 깨짐 | 라벨 기반 탭 + 실패 알림 + VLM 폴백 |
| 계정 동시 로그인 제한 가능성 | 내 폰 로그아웃 | 1단계에서 먼저 검증 |
| 결제 생체 인증 | 자동 결제 불가 | 인증 없는 결제수단 사용 |
| 약관 (개인 계정 자동화) | 회색지대, 계정 제재 위험 낮음 | 1일 1건, 사람 수준 속도 유지 |
| 매머드오더 캡처 방지 | 화면 판독 불가 가능 | 매머드는 후순위 |

---

## 8. 로드맵과 검증 체크리스트

| 단계 | 내용 | 완료 기준 | 성공 확률 |
|---|---|---|---|
| 0. 사전 검증 | 공기계에 스타벅스 로그인 → 내 폰 로그아웃 여부, 인증 없는 결제 가능 여부 | 두 기기 동시 로그인 + 손으로 끝까지 결제 성공 | 70% |
| 1. 음성 왕복 | Mac mini 서버 + iMessage 발송/수신 | 에어팟으로 듣고 "응" → 서버 로그에 텍스트 | 90% |
| 2. 트리거 | 단축어 위치 자동화 → `/trigger` | 역 출구에서 자동으로 질문이 들림 | 95% |
| 3. 주문 실행기 | adb로 기본 메뉴 주문, 결제 직전 정지 | 3일 연속 결제 직전까지 무오류 | 75% |
| 4. 연결 | 2→1→3 연결, 2차 확인 유지 | 실제 출근길 5회 성공 | 70% |
| 5. 자율화 | 2차 확인 제거, 금액 상한·킬 스위치 | 2주 무사고 | 65% |
| 6. 자체 앱 | NSE + Intents Extension + APNs로 iMessage 대체 | 앱 알림 읽어주기 + 음성 답장 → `/reply` | 75% |

---

## 9. 참고 자료

- [Announce Notifications with Siri on AirPods or Beats — Apple](https://support.apple.com/102536)
- [Use controls and gestures with your AirPods (고개 제스처) — Apple](https://support.apple.com/guide/airpods/devb2c431317)
- [iPhone Mirroring: Use your iPhone from your Mac (요구 조건) — Apple](https://support.apple.com/120421)
- [Communication Notifications / INSendMessageIntent — Apple Developer](https://developer.apple.com/documentation/usernotifications/implementing-communication-notifications)
- [Sending notification requests to APNs — Apple Developer](https://developer.apple.com/documentation/usernotifications/sending-notification-requests-to-apns)
- [mirroir-mcp — GitHub (jfarcand)](https://github.com/jfarcand/mirroir-mcp)
- [phone-harness SKILL.md — GitHub](https://raw.githubusercontent.com/ShawnPana/phone-harness/master/SKILL.md)
- [iphoneclaw — GitHub](https://github.com/noedgeai/iphoneclaw)
- [스타벅스 배민 입점 기사 — 뉴스핌](https://newspim.com/news/view/20240403000119)
- [매머드오더 — App Store](https://apps.apple.com/kr/app/%EB%A7%A4%EB%A8%B8%EB%93%9C%EC%98%A4%EB%8D%94/id1486263787)
- [Starbucks Button (역공학 사례) — Ryan Pickren](https://www.ryanpickren.com/starbucks-button)
- [Terminal Shop API 프로필 — API Evangelist](https://providers.apievangelist.com/providers/terminal-shop/)
- [Square Orders API order-ahead 사용 사례](https://developer.squareup.com/docs/orders-api/order-ahead-usecase)
