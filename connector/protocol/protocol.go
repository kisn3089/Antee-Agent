// Package protocol은 앱 ↔ 커넥터 프레임 타입이다: 봉투(PROTOCOL.md §2), 커넥터가 내보내는 AG-UI 1.0 이벤트(§3),
// 상태 레코드(§4, OSC 7501 의미 체계).
//
// shortcut: 손으로 쓴 타입, proto/schema와 테스트로 대조 — Swift 쪽 생성 도입 시 코드 생성으로 교체.
// (ADR-006 목표는 proto/의 JSON Schema에서 생성. 지금은 생성 도구 의존성을 들이지 않고 protocol_test.go가 필드 이름을 대조한다.)
package protocol

import (
	"crypto/rand"
	"encoding/json"
	"strconv"
	"time"
)

// Version은 봉투 v 값이다(§8).
const Version = 1

// 봉투 채널(§2).
const (
	ChAGUI   = "agui"
	ChStatus = "status"
	ChAntee  = "antee"
)

// Envelope는 모든 프레임의 공통 봉투다 (proto/schema/envelope.schema.json).
// Body는 채널마다 모양이 달라 원본 JSON으로 둔다. ch=agui면 AG-UI 이벤트를 수정 없이 싣는다.
type Envelope struct {
	V        int             `json:"v"`
	ID       string          `json:"id"`
	Ch       string          `json:"ch"`
	TS       string          `json:"ts"` // RFC 3339
	AgentID  string          `json:"agentId,omitempty"`
	ThreadID string          `json:"threadId,omitempty"`
	RunID    string          `json:"runId,omitempty"`
	Body     json.RawMessage `json:"body"`
}

// AG-UI 1.0 이벤트 type 값 (proto/vendor/ag-ui/1.0/schema.json#/$defs/EventType). 커넥터가 지금 내보내는 것만.
const (
	TypeRunStarted         = "RUN_STARTED"
	TypeRunFinished        = "RUN_FINISHED"
	TypeRunError           = "RUN_ERROR"
	TypeTextMessageStart   = "TEXT_MESSAGE_START"
	TypeTextMessageContent = "TEXT_MESSAGE_CONTENT"
	TypeTextMessageEnd     = "TEXT_MESSAGE_END"
	TypeToolCallStart      = "TOOL_CALL_START"
	TypeToolCallEnd        = "TOOL_CALL_END"
	TypeCustom             = "CUSTOM"
	TypeActivitySnapshot   = "ACTIVITY_SNAPSHOT"
)

// AGUIVersion은 RUN_STARTED.protocolVersion에 싣는 커넥터 자신의 AG-UI 버전이다.
const AGUIVersion = "1.0"

// Base는 모든 AG-UI 이벤트의 공통 필드다($defs/BaseEvent). 구조체에 이름 없이 넣으면(embedding)
// 필드가 바깥 JSON 객체에 펼쳐져 들어간다.
type Base struct {
	Timestamp int64           `json:"timestamp,omitempty"` // 유닉스 epoch 밀리초 (스펙 관례)
	RawEvent  json.RawMessage `json:"rawEvent,omitempty"`  // 변환 전 에이전트 원본 이벤트 (CapRaw로 상한 적용)
}

// EventBase는 공통 필드를 돌려준다. Base를 넣은 구조체는 이 메서드도 물려받아(promoted) Event를 만족한다.
func (b Base) EventBase() Base { return b }

// Event는 아래 AG-UI 이벤트 구조체들의 공통 모양이다. 어댑터는 포인터가 아닌 값으로 넣는다
// (정규화기가 값 타입으로 분기한다, connector/status).
type Event interface{ EventBase() Base } // Go 인터페이스는 implements 선언 없이 메서드만 맞으면 만족한다

// MaxRaw는 rawEvent·CUSTOM value에 싣는 에이전트 원본 하나의 상한(바이트)이다(PROTOCOL.md §3.3).
// 앱·푸시 경로로 무제한 원본이 흘러가지 않게 한다.
// 예외: 사람 개입 요청(상태 힌트 blocked를 붙인 CUSTOM, 예: Hermes approval.request·clarify.request)의 value는
// MaxRaw 대신 MaxBlockingRaw까지 허용한다. 앱 승인 시트가 명령 전체를 보여야 하기 때문이다(잘린 명령을 승인하게 하지 않음).
const MaxRaw = 64 << 10 // 64 KiB (<<는 비트 시프트: 64×1024)

// MaxBlockingRaw는 사람 개입 요청 value의 상한이다. 넘으면 어댑터는 힌트를 떼고 CapRaw로 줄인다(볼 수 없는 명령을 승인하게 하지 않음).
// 1 MiB = macOS ARG_MAX(명령줄 전체 상한)라 실제 명령은 다 들어가고, Hermes ReadSSE 프레임 상한 4 MiB보다 작다.
const MaxBlockingRaw = 1 << 20

// CapRaw는 MaxRaw를 넘는 원본을 {"truncated":true,"bytes":N}으로 바꾼다. 중간을 자르면 JSON이 깨지므로 통째로 바꾼다.
func CapRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) <= MaxRaw {
		return raw
	}
	return json.RawMessage(`{"truncated":true,"bytes":` + strconv.Itoa(len(raw)) + `}`)
}

type RunStarted struct {
	Type            string `json:"type"`
	ThreadID        string `json:"threadId"`
	RunID           string `json:"runId"`
	ProtocolVersion string `json:"protocolVersion,omitempty"`
	Base
}

// RunFinished는 실패하지 않은 실행의 끝이다. Outcome이 없으면 성공.
type RunFinished struct {
	Type     string       `json:"type"`
	ThreadID string       `json:"threadId"`
	RunID    string       `json:"runId"`
	Outcome  *RunOutcome  `json:"outcome,omitempty"`
	Usage    []TokenUsage `json:"usage,omitempty"`
	Base
}

// RunOutcome은 RUN_FINISHED.outcome이다. 지금은 type만 쓴다("cancelled"). interrupt는 Hermes 매핑에서 쓰지 않는다.
type RunOutcome struct {
	Type string `json:"type"`
}

const OutcomeCancelled = "cancelled"

// TokenUsage는 공급자·모델 하나의 토큰 수다. 받은 값만 채운다(스펙: 데이터 없는 수를 0으로 보내지 않음).
type TokenUsage struct {
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
	TotalTokens  int64 `json:"totalTokens"`
}

type RunError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Base
}

type TextMessageStart struct {
	Type      string `json:"type"`
	MessageID string `json:"messageId"`
	Role      string `json:"role,omitempty"`
	Base
}

type TextMessageContent struct {
	Type      string `json:"type"`
	MessageID string `json:"messageId"`
	Delta     string `json:"delta"`
	Base
}

type TextMessageEnd struct {
	Type      string `json:"type"`
	MessageID string `json:"messageId"`
	Base
}

type ToolCallStart struct {
	Type         string `json:"type"`
	ToolCallID   string `json:"toolCallId"`
	ToolCallName string `json:"toolCallName"`
	Base
}

type ToolCallEnd struct {
	Type       string `json:"type"`
	ToolCallID string `json:"toolCallId"`
	Base
}

// Custom은 AG-UI 확장 지점이다. 표준 이벤트가 없는 에이전트 고유 이벤트를 Name으로 구분해 Value에 싣는다.
type Custom struct {
	Type  string          `json:"type"`
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
	Base
}

// ActivitySnapshot은 대화 본문이 아닌 진행 정보다. content는 activityType마다 형식이 다르다.
type ActivitySnapshot struct {
	Type         string          `json:"type"`
	MessageID    string          `json:"messageId"`
	ActivityType string          `json:"activityType"`
	Content      json.RawMessage `json:"content"`
	Base
}

// ActivityToolSummary는 도구 호출 진행 문구의 activityType이다(§3.3, proto/schema/tool-summary.schema.json).
// AG-UI 스키마가 TOOL_CALL_START에 필드 추가를 막아서(unevaluatedProperties: false) 표준 ACTIVITY_SNAPSHOT으로 보낸다.
// messageId는 "<toolCallId>.summary". 앱 타임라인은 content.toolCallId로 짝지어 기본 표시에 쓴다(앱에서 요약을 계산하지 않음).
const ActivityToolSummary = "antee.tool.summary"

// ToolSummary는 ActivityToolSummary의 content다.
type ToolSummary struct {
	ToolCallID string `json:"toolCallId"`
	Summary    string `json:"summary"`
}

// 상태 프레임 op(§4.7).
const (
	OpUpsert   = "upsert"
	OpClear    = "clear"
	OpSnapshot = "snapshot"
)

// 상태 값(§4.2)과 blocked의 kind.
const (
	StateIdle    = "idle"
	StateWorking = "working"
	StateBlocked = "blocked"
	StateDone    = "done"
	StateError   = "error"

	KindPermission = "permission"
	KindQuestion   = "question"
)

// 상태 레코드 source 값(§4.3). 지금 쓰는 것만.
const SourceHermes = "hermes"

// StatusBody는 ch=status 봉투의 body다 (proto/schema/status.schema.json).
type StatusBody struct {
	Op      string         `json:"op"`
	Record  *StatusRecord  `json:"record,omitempty"`
	Records []StatusRecord `json:"records,omitzero"` // omitzero: nil만 빼고 빈 목록은 []로 보낸다(snapshot의 "레코드 없음")
}

// StatusRecord는 OSC 7501 의미 체계의 상태 레코드다(§4.3). 갱신은 전체 교체라 매번 모든 키를 채운다.
// ID가 nil이면 JSON null = 루트 레코드(에이전트 전체 상태). 포인터라서 "없음"과 빈 문자열을 구분할 수 있다.
type StatusRecord struct {
	AgentID    string  `json:"agentId,omitempty"`
	ID         *string `json:"id"`
	State      string  `json:"state"`
	Kind       string  `json:"kind,omitempty"`
	Progress   *int    `json:"progress,omitempty"` // nil = 진행률 미정
	App        string  `json:"app,omitempty"`
	Title      string  `json:"title,omitempty"`
	Msg        string  `json:"msg,omitempty"`
	Source     string  `json:"source,omitempty"`
	UpdatedAt  string  `json:"updatedAt,omitempty"`
	SeenAt     *string `json:"seenAt,omitempty"`
	ApprovalID string  `json:"approvalId,omitempty"`
}

// Antee 확장 메시지(ch=antee) body의 type 값 (§6, proto/schema/antee.schema.json).
const (
	MsgHello   = "hello"
	MsgWelcome = "welcome"
	MsgError   = "error"

	MsgRunStart        = "run.start"
	MsgRunCancel       = "run.cancel"
	MsgApprovalRespond = "approval.respond"
	MsgClarifyRespond  = "clarify.respond"
)

// StatusVersion은 welcome에 싣는 상태 의미 체계 버전이다(§8).
const StatusVersion = "osc7501-0.4"

// Hello는 앱이 연결할 때 보내는 첫 메시지다.
type Hello struct {
	Type       string `json:"type"`
	AppVersion string `json:"appVersion"`
	DeviceID   string `json:"deviceId"`
	AGUI       string `json:"agui,omitempty"`
	Status     string `json:"status,omitempty"`
}

// Welcome은 hello의 응답이자 이어받을 수 없는 스트림의 첫 이벤트다. 서버 시각은 봉투 ts다.
type Welcome struct {
	Type             string  `json:"type"`
	ConnectorVersion string  `json:"connectorVersion"`
	AGUI             string  `json:"agui"`
	Status           string  `json:"status"`
	Agents           []Agent `json:"agents"`
}

type Agent struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type Error struct {
	Type      string `json:"type"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"requestId,omitempty"`
}

// approval.respond의 decision 값. always(영구 허용)는 없다: Hermes는 경로가 아니라 규칙 패턴 전체를 영구 허용한다(§6).
const (
	DecisionOnce    = "once"
	DecisionSession = "session"
	DecisionDeny    = "deny"
)

// 커넥터가 앱에 보내는 error 코드(§6 "세션 경계").
const (
	CodeInvalidBody    = "invalid_body"
	CodeUnknownAgent   = "unknown_agent"
	CodeUnknownRun     = "unknown_run"
	CodeUnknownPrompt  = "unknown_prompt" // 이미 답했거나 시간 초과된 요청 포함
	CodeBadDecision    = "bad_decision"
	CodeAgentFailed    = "agent_failed"
	CodeApprovalHidden = "approval_hidden" // 앱에 보여 줄 수 없는 승인이라 커넥터가 거절함
	CodeClarifyHidden  = "clarify_hidden"  // 앱에 보여 줄 수 없는 질문이라 커넥터가 건너뜀
)

// RunStart는 사용자 메시지로 실행을 시작한다. runId는 에이전트가 정하고 RUN_STARTED로 알린다.
type RunStart struct {
	Type     string `json:"type"`
	AgentID  string `json:"agentId"`
	ThreadID string `json:"threadId,omitempty"` // 없으면 커넥터가 새로 만든다
	Input    string `json:"input"`
}

type RunCancel struct {
	Type  string `json:"type"`
	RunID string `json:"runId"`
}

// ApprovalRespond는 blocked(kind=permission) 레코드의 approvalId에 답한다. Decision은 once·session·deny(always는 받지 않음).
type ApprovalRespond struct {
	Type       string `json:"type"`
	ApprovalID string `json:"approvalId"`
	Decision   string `json:"decision"`
}

// ClarifyRespond는 blocked(kind=question) 레코드의 approvalId에 답한다. 건너뛰기는 Answer "".
type ClarifyRespond struct {
	Type       string `json:"type"`
	ApprovalID string `json:"approvalId"`
	Answer     string `json:"answer"`
}

// NewEnvelope는 커넥터가 직접 만드는 봉투다(id는 무작위, ts는 지금). 앱은 이 봉투를 순번(seq)으로 이어 받으므로
// id는 겹치지만 않으면 된다. body를 JSON으로 만들 수 없으면 panic: 우리 구조체만 넣는다.
func NewEnvelope(ch string, body any) Envelope {
	b, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return Envelope{V: Version, ID: rand.Text(), Ch: ch, TS: time.Now().UTC().Format(time.RFC3339Nano), Body: b}
}
