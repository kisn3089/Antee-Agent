package hermes

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"antee/connector/protocol"
)

// Converter는 Hermes 실행 하나의 Runs API 이벤트를 앱으로 보낼 봉투로 바꾼다:
// AG-UI 1.0 이벤트(ch=agui)와 상태 레코드 upsert(ch=status). PROTOCOL.md §3.3 매핑과 §4.5 정규화를 여기 한 곳에서 한다.
// 실행마다 하나씩 만든다. 열린 텍스트 메시지·도구 호출을 기억해야 해서 상태가 있다. 동시에 여러 고루틴에서 부르지 않는다.
//
// Hermes의 승인·되묻기는 실행 도중에 멈췄다가 같은 실행이 이어진다. AG-UI 1.0의 interrupt는 실행을 끝내고
// 다음 실행으로 재개하는 모델이라 맞지 않는다. 그래서 AG-UI 쪽은 CUSTOM("hermes.<이벤트>")로 원본을 넘기고,
// 대기 상태는 상태 레코드 blocked로만 표현한다(§3.3 "상태 레코드 매핑").
type Converter struct {
	agentID, threadID, runID string

	n         int  // 이 실행에서 만든 봉투 수 → 봉투 id
	started   bool // RUN_STARTED를 보냈는가
	closed    bool // RUN_FINISHED·RUN_ERROR를 보냈는가 (스펙: 그 뒤엔 아무것도 보내지 않음)
	msgID     string
	msgs      int
	openTools []string // 열려 있는 toolCallId, 연 순서대로
	out       []protocol.Envelope
}

// NewConverter는 agentID(예: "hermes")와 threadID(= Hermes session_id)로 변환기를 만든다.
func NewConverter(agentID, threadID string) *Converter {
	return &Converter{agentID: agentID, threadID: threadID}
}

// clarifySuffix는 Hermes가 되묻기 질문 끝에 붙이는 채팅용 안내다(§3.3 [캡처]). API 경로에서는 의미가 없어 상태 msg에서만 뗀다.
const clarifySuffix = "\nReply \"skip\" to skip this question."

// Convert는 이벤트 하나를 봉투들로 바꾼다. 실행이 닫힌 뒤에 온 이벤트는 버린다.
func (c *Converter) Convert(e RunEvent) ([]protocol.Envelope, error) {
	if c.closed {
		return nil, nil
	}
	if c.runID == "" {
		c.runID = e.RunID
	} else if e.RunID != c.runID {
		return nil, fmt.Errorf("hermes: 변환기는 run %s 전용인데 %s 이벤트가 옴", c.runID, e.RunID)
	}
	ms := int64(math.Round(e.Timestamp * 1000)) // Hermes는 초(소수), AG-UI timestamp는 밀리초 정수
	if !c.started {
		c.started = true
		c.agui(ms, protocol.RunStarted{Type: protocol.TypeRunStarted, ThreadID: c.threadID, RunID: c.runID, ProtocolVersion: protocol.AGUIVersion, Base: protocol.Base{Timestamp: ms}})
		c.status(ms, protocol.StateWorking, "", "", "")
	}

	switch e.Event {
	case EventMessageDelta:
		var d struct {
			Delta string `json:"delta"`
		}
		if err := e.Decode(&d); err != nil {
			return nil, err
		}
		if c.msgID == "" {
			c.msgs++
			c.msgID = fmt.Sprintf("%s.m%d", c.runID, c.msgs)
			c.agui(ms, protocol.TextMessageStart{Type: protocol.TypeTextMessageStart, MessageID: c.msgID, Role: "assistant", Base: protocol.Base{Timestamp: ms}})
		}
		c.agui(ms, protocol.TextMessageContent{Type: protocol.TypeTextMessageContent, MessageID: c.msgID, Delta: d.Delta, Base: protocol.Base{Timestamp: ms}})

	case EventToolStarted:
		var d struct {
			Tool       string `json:"tool"`
			ToolCallID string `json:"tool_call_id"`
			Preview    string `json:"preview"`
		}
		if err := e.Decode(&d); err != nil {
			return nil, err
		}
		// 스펙은 메시지와 도구 호출이 겹쳐도 허용하지만, Hermes는 도구 앞뒤 텍스트가 서로 다른 응답이라 여기서 끊는다.
		c.endText(ms)
		c.openTools = append(c.openTools, d.ToolCallID)
		c.agui(ms, protocol.ToolCallStart{Type: protocol.TypeToolCallStart, ToolCallID: d.ToolCallID, ToolCallName: d.Tool, Base: protocol.Base{Timestamp: ms, RawEvent: e.Raw}})
		msg := d.Tool
		if d.Preview != "" {
			msg += ": " + d.Preview
		}
		c.status(ms, protocol.StateWorking, "", msg, "")

	case EventToolCompleted:
		var d struct {
			ToolCallID string `json:"tool_call_id"`
		}
		if err := e.Decode(&d); err != nil {
			return nil, err
		}
		// TOOL_CALL_END는 스펙상 "인자 완료"다. Hermes는 인자·결과 본문을 주지 않아 ARGS·RESULT는 만들지 않고,
		// 끝난 시점·error·duration은 rawEvent 원본으로 넘긴다.
		c.endTool(ms, d.ToolCallID, e.Raw)

	case EventApprovalRequest:
		var d ApprovalRequest
		if err := e.Decode(&d); err != nil {
			return nil, err
		}
		c.custom(ms, e)
		c.status(ms, protocol.StateBlocked, protocol.KindPermission, d.Description+": "+d.Command, d.PromptID)

	case EventClarifyRequest:
		var d ClarifyRequest
		if err := e.Decode(&d); err != nil {
			return nil, err
		}
		c.custom(ms, e)
		c.status(ms, protocol.StateBlocked, protocol.KindQuestion, strings.TrimSuffix(d.Question, clarifySuffix), "")

	case EventApprovalSettled, EventClarifySettled:
		c.custom(ms, e)
		c.status(ms, protocol.StateWorking, "", "", "")

	case EventRunCompleted:
		var d struct {
			Usage *struct {
				InputTokens  int64 `json:"input_tokens"`
				OutputTokens int64 `json:"output_tokens"`
				TotalTokens  int64 `json:"total_tokens"`
			} `json:"usage"`
		}
		if err := e.Decode(&d); err != nil {
			return nil, err
		}
		c.closeAll(ms)
		fin := protocol.RunFinished{Type: protocol.TypeRunFinished, ThreadID: c.threadID, RunID: c.runID, Base: protocol.Base{Timestamp: ms, RawEvent: e.Raw}}
		if u := d.Usage; u != nil {
			fin.Usage = []protocol.TokenUsage{{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, TotalTokens: u.TotalTokens}}
		}
		c.agui(ms, fin)
		c.status(ms, protocol.StateDone, "", "", "")
		c.closed = true

	case EventRunCancelled:
		// 스펙: 멈춘 실행은 성공으로 보고하지 않고 outcome=cancelled. 상태는 사용자 인터럽트 → idle(§4.5).
		c.closeAll(ms)
		c.agui(ms, protocol.RunFinished{Type: protocol.TypeRunFinished, ThreadID: c.threadID, RunID: c.runID,
			Outcome: &protocol.RunOutcome{Type: protocol.OutcomeCancelled}, Base: protocol.Base{Timestamp: ms, RawEvent: e.Raw}})
		c.status(ms, protocol.StateIdle, "", "", "")
		c.closed = true

	default:
		// 모르는 이벤트는 버리지 않고 원본 그대로 CUSTOM으로 넘긴다.
		c.custom(ms, e)
	}
	return c.flush(), nil
}

// Fail은 실행이 실패로 끝났을 때 부른다 → RUN_ERROR + 상태 error.
// Hermes 실패 이벤트는 아직 캡처하지 않았다(model-bogus는 이벤트 없이 GET /v1/runs/{id}의 status "failed"·output만 있음).
// 그래서 스트림이 종료 이벤트 없이 끝나면 호출자가 실행 상태를 조회해 이 함수로 넘긴다.
func (c *Converter) Fail(runID, message string, at time.Time) []protocol.Envelope {
	if c.closed {
		return nil
	}
	if c.runID == "" {
		c.runID = runID
	}
	ms := at.UnixMilli()
	// RUN_ERROR는 열린 메시지·도구 호출을 함께 끝내므로 따로 닫지 않는다. 스트림 첫 이벤트로 와도 된다(스펙).
	c.agui(ms, protocol.RunError{Type: protocol.TypeRunError, Message: message, Base: protocol.Base{Timestamp: ms}})
	c.status(ms, protocol.StateError, "", message, "")
	c.closed = true
	return c.flush()
}

func (c *Converter) endText(ms int64) {
	if c.msgID != "" {
		c.agui(ms, protocol.TextMessageEnd{Type: protocol.TypeTextMessageEnd, MessageID: c.msgID, Base: protocol.Base{Timestamp: ms}})
		c.msgID = ""
	}
}

func (c *Converter) endTool(ms int64, id string, raw json.RawMessage) {
	for i, open := range c.openTools {
		if open == id {
			c.openTools = append(c.openTools[:i], c.openTools[i+1:]...)
			c.agui(ms, protocol.ToolCallEnd{Type: protocol.TypeToolCallEnd, ToolCallID: id, Base: protocol.Base{Timestamp: ms, RawEvent: raw}})
			return
		}
	}
}

// closeAll은 RUN_FINISHED 전에 열린 것을 모두 닫는다(스펙: 끝나기 전에 연 것은 전부 닫아야 함).
func (c *Converter) closeAll(ms int64) {
	c.endText(ms)
	for len(c.openTools) > 0 {
		c.endTool(ms, c.openTools[0], nil)
	}
}

func (c *Converter) custom(ms int64, e RunEvent) {
	c.agui(ms, protocol.Custom{Type: protocol.TypeCustom, Name: "hermes." + e.Event, Value: e.Raw, Base: protocol.Base{Timestamp: ms}})
}

func (c *Converter) agui(ms int64, ev any) { c.emit(protocol.ChAGUI, ms, ev) }

func (c *Converter) status(ms int64, state, kind, msg, approvalID string) {
	c.emit(protocol.ChStatus, ms, protocol.StatusBody{Op: protocol.OpUpsert, Record: &protocol.StatusRecord{
		AgentID: c.agentID, State: state, Kind: kind, App: "hermes", Msg: msg,
		Source: "hermes", UpdatedAt: rfc3339(ms), ApprovalID: approvalID,
	}})
}

func (c *Converter) emit(ch string, ms int64, body any) {
	b, err := json.Marshal(body)
	if err != nil {
		panic(err) // 우리 구조체와 이미 JSON인 원본만 넣으므로 실패할 수 없다
	}
	c.out = append(c.out, protocol.Envelope{
		V: protocol.Version, ID: fmt.Sprintf("%s.%d", c.runID, c.n), Ch: ch, TS: rfc3339(ms),
		AgentID: c.agentID, ThreadID: c.threadID, RunID: c.runID, Body: b,
	})
	c.n++
}

func (c *Converter) flush() []protocol.Envelope {
	out := c.out
	c.out = nil
	return out
}

func rfc3339(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z07:00")
}
