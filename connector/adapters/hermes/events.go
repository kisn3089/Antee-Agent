package hermes

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Runs API 이벤트 이름 (GET /v1/runs/{id}/events, 2026-12-15~16 캡처 기준).
const (
	EventToolStarted     = "tool.started"
	EventToolCompleted   = "tool.completed"
	EventMessageDelta    = "message.delta"
	EventApprovalRequest = "approval.request"
	EventApprovalSettled = "approval.settled"
	EventClarifyRequest  = "clarify.request"
	EventClarifySettled  = "clarify.settled"
	EventRunCompleted    = "run.completed"
	EventRunCancelled    = "run.cancelled"
)

// RunEvent는 Runs API 이벤트의 공통 필드다. 종류별 필드는 Raw를 Decode로 풀어 쓴다.
// 모르는 event 이름도 에러로 만들지 않는다: 어댑터가 AG-UI CUSTOM으로 원본을 보존해 넘긴다.
type RunEvent struct {
	Event     string          `json:"event"`
	RunID     string          `json:"run_id"`
	Timestamp float64         `json:"timestamp"`
	Seq       int             `json:"seq"`
	Raw       json.RawMessage `json:"-"`
}

// ParseRunEvent는 SSE data 한 덩어리를 RunEvent로 읽는다. event·run_id가 없으면 에러다.
func ParseRunEvent(data []byte) (RunEvent, error) {
	var e RunEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return RunEvent{}, fmt.Errorf("hermes: run event JSON: %w", err)
	}
	if e.Event == "" || e.RunID == "" {
		return RunEvent{}, errors.New("hermes: run event에 event 또는 run_id가 없음")
	}
	e.Raw = append(json.RawMessage(nil), data...)
	return e, nil
}

// Decode는 이벤트 원본을 종류별 구조체로 푼다.
func (e RunEvent) Decode(v any) error { return json.Unmarshal(e.Raw, v) }

// ApprovalRequest는 approval.request 이벤트다 → 상태 레코드 blocked(kind=permission).
type ApprovalRequest struct {
	PromptID            string   `json:"prompt_id"`
	ExecutionGeneration int      `json:"execution_generation"`
	Command             string   `json:"command"`
	Description         string   `json:"description"` // 걸린 위험 규칙
	Choices             []string `json:"choices"`     // once, deny, session, always
}

// ClarifyRequest는 clarify.request 이벤트다 → 상태 레코드 blocked(kind=question).
// 질문이 여러 개여도 질문마다 하나씩 차례로 온다. 자유 입력이면 Choices는 빈 배열.
type ClarifyRequest struct {
	PromptID            string   `json:"prompt_id"`
	ExecutionGeneration int      `json:"execution_generation"`
	Question            string   `json:"question"`
	Choices             []string `json:"choices"`
	MultiSelect         bool     `json:"multi_select"`
}

// PromptSettled는 approval.settled·clarify.settled 이벤트다. 답한 경우와 시간 초과가 구분되지 않는다.
type PromptSettled struct {
	PromptID            string `json:"prompt_id"`
	ExecutionGeneration int    `json:"execution_generation"`
}

// ApprovalResponse는 POST /v1/runs/{id}/approval 본문이다.
// 서버는 키가 정확히 이 세 개가 아니면 400 invalid_params로 거절한다.
type ApprovalResponse struct {
	RequestID           string `json:"request_id"` // = ApprovalRequest.PromptID
	ExecutionGeneration int    `json:"execution_generation"`
	Choice              string `json:"choice"`
}

// ClarifyResponse는 POST /v1/runs/{id}/clarify 본문이다. Answer는 항상 문자열:
// 다중 선택은 JSON 배열을 문자열로(`["work","urgent"]`), 건너뛰기는 "" (null은 400).
type ClarifyResponse struct {
	RequestID           string `json:"request_id"` // = ClarifyRequest.PromptID
	ExecutionGeneration int    `json:"execution_generation"`
	Answer              string `json:"answer"`
}
