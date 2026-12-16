// Package protocol은 앱 ↔ 커넥터 프레임 타입이다: 봉투(PROTOCOL.md §2), 커넥터가 내보내는 AG-UI 1.0 이벤트(§3),
// 상태 레코드(§4, OSC 7501 의미 체계).
//
// shortcut: 손으로 쓴 타입, proto/schema와 테스트로 대조 — Swift 쪽 생성 도입 시 코드 생성으로 교체.
// (ADR-006 목표는 proto/의 JSON Schema에서 생성. 지금은 생성 도구 의존성을 들이지 않고 protocol_test.go가 필드 이름을 대조한다.)
package protocol

import "encoding/json"

// Version은 봉투 v 값이다(§8).
const Version = 1

// 봉투 채널(§2).
const (
	ChAGUI   = "agui"
	ChStatus = "status"
	ChA2UI   = "a2ui"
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
)

// AGUIVersion은 RUN_STARTED.protocolVersion에 싣는 커넥터 자신의 AG-UI 버전이다.
const AGUIVersion = "1.0"

// Base는 모든 AG-UI 이벤트의 공통 필드다($defs/BaseEvent). 구조체에 이름 없이 넣으면(embedding)
// 필드가 바깥 JSON 객체에 펼쳐져 들어간다.
type Base struct {
	Timestamp int64           `json:"timestamp,omitempty"` // 유닉스 epoch 밀리초 (스펙 관례)
	RawEvent  json.RawMessage `json:"rawEvent,omitempty"`  // 변환 전 에이전트 원본 이벤트 그대로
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
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	InputTokens  int64  `json:"inputTokens"`
	OutputTokens int64  `json:"outputTokens"`
	TotalTokens  int64  `json:"totalTokens"`
}

type RunError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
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
	Type            string `json:"type"`
	ToolCallID      string `json:"toolCallId"`
	ToolCallName    string `json:"toolCallName"`
	ParentMessageID string `json:"parentMessageId,omitempty"`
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
	KindAuth       = "auth"
)

// StatusBody는 ch=status 봉투의 body다 (proto/schema/status.schema.json).
type StatusBody struct {
	Op      string         `json:"op"`
	Record  *StatusRecord  `json:"record,omitempty"`
	Records []StatusRecord `json:"records,omitempty"`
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
