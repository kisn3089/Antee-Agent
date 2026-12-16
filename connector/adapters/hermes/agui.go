package hermes

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/status"
	"antee/connector/summary"
)

// Name은 Hermes 어댑터의 agentId·상태 레코드 app 값이다.
const Name = "hermes"

// NewRun은 Hermes 실행 하나의 파이프라인(Runs API 이벤트 → 봉투)을 만든다. 커넥터가 Hermes를 붙이는 지점은 여기 하나다.
// threadID는 Hermes session_id, runID는 POST /v1/runs가 돌려준 run_id. now는 시계(테스트에서 고정값을 넣는다).
func NewRun(threadID, runID string, now func() time.Time, opts ...Option) *agent.Run[RunEvent] {
	return agent.NewRun[RunEvent](NewConverter(threadID, runID, now, opts...),
		agent.Meta{AgentID: Name, ThreadID: threadID, RunID: runID, App: Name, Source: protocol.SourceHermes})
}

// Converter는 Hermes 실행 하나의 Runs API 이벤트를 AG-UI 1.0 이벤트로 바꾼다(agent.Adapter 구현, PROTOCOL.md §3.3).
// 상태 레코드는 만들지 않는다: AG-UI로 표현 못 하는 승인·되묻기 대기만 status.Hint로 알리고, 정규화는 connector/status가 한다.
// 열린 텍스트 메시지·도구 호출을 기억해야 해서 상태가 있다. 동시에 여러 고루틴에서 부르지 않는다.
type Converter struct {
	threadID, runID string
	now             func() time.Time
	sum             summary.Summarizer
	lastSummary     string // 마지막 도구 진행 문구: 승인·되묻기가 풀린 뒤 잠금 화면이 비지 않게 다시 쓴다

	started   bool // RUN_STARTED를 보냈는가
	closed    bool // RUN_FINISHED·RUN_ERROR를 보냈는가 (스펙: 그 뒤엔 아무것도 보내지 않음)
	msgID     string
	msgs      int
	openTools []string        // 열려 있는 toolCallId, 연 순서대로
	seenTools map[string]bool // 한 번이라도 연 toolCallId (같은 id로 두 번 열지 않음)
	out       []agent.Event
}

// 컴파일러가 Converter가 agent.Adapter 계약을 만족하는지 확인하게 한다(값은 버림).
var _ agent.Adapter[RunEvent] = (*Converter)(nil)

// Option은 NewConverter·NewRun의 선택 설정이다(Go의 "함수형 옵션" 관용구: TS의 옵션 객체 대신 설정 함수를 받는다).
type Option func(*Converter)

// WithSummarizer는 도구 진행 문구 요약기를 바꾼다(기본 summary.Default()). 로컬 모델 요약기 등을 끼우는 지점.
func WithSummarizer(s summary.Summarizer) Option { return func(c *Converter) { c.sum = s } }

func NewConverter(threadID, runID string, now func() time.Time, opts ...Option) *Converter {
	c := &Converter{threadID: threadID, runID: runID, now: now, sum: summary.Default(), seenTools: map[string]bool{}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// clarifySuffix는 Hermes가 되묻기 질문 끝에 붙이는 채팅용 안내다(§3.3 [캡처]). API 경로에서는 의미가 없어 상태 msg에서만 뗀다.
const clarifySuffix = "\nReply \"skip\" to skip this question."

// Convert는 이벤트 하나를 AG-UI 이벤트들로 바꾼다.
func (c *Converter) Convert(e RunEvent) ([]agent.Event, error) {
	if c.closed {
		return nil, agent.ErrRunClosed
	}
	if e.RunID != c.runID {
		return nil, fmt.Errorf("hermes: 변환기는 run %s 전용인데 %s 이벤트가 옴", c.runID, e.RunID)
	}
	ms := c.now().UnixMilli()
	if e.Timestamp > 0 {
		ms = int64(math.Round(e.Timestamp * 1000)) // Hermes는 초(소수), AG-UI timestamp는 밀리초 정수
	}
	if !c.started {
		c.started = true
		c.emit(protocol.RunStarted{Type: protocol.TypeRunStarted, ThreadID: c.threadID, RunID: c.runID, ProtocolVersion: protocol.AGUIVersion, Base: protocol.Base{Timestamp: ms}}, nil)
	}
	if !c.convert(e, ms) {
		// 모르거나, 풀 수 없거나, AG-UI로 옮기면 깨지는 원본(빈·중복 tool_call_id 등)은 버리지 않고 CUSTOM으로 넘긴다.
		c.custom(ms, e, nil)
	}
	return c.flush(), nil
}

// convert는 아는 이벤트를 옮긴다. 옮기지 못하면 아무것도 바꾸지 않고 false(→ CUSTOM). 그래서 디코드·검사를 먼저 한다.
func (c *Converter) convert(e RunEvent, ms int64) bool {
	switch e.Event {
	case EventMessageDelta:
		var d struct {
			Delta string `json:"delta"`
		}
		if e.Decode(&d) != nil {
			return false
		}
		if c.msgID == "" {
			c.msgs++
			c.msgID = fmt.Sprintf("%s.m%d", c.runID, c.msgs)
			c.emit(protocol.TextMessageStart{Type: protocol.TypeTextMessageStart, MessageID: c.msgID, Role: "assistant", Base: protocol.Base{Timestamp: ms}}, nil)
		}
		c.emit(protocol.TextMessageContent{Type: protocol.TypeTextMessageContent, MessageID: c.msgID, Delta: d.Delta, Base: protocol.Base{Timestamp: ms}}, nil)

	case EventToolStarted:
		var d struct {
			Tool       string `json:"tool"`
			ToolCallID string `json:"tool_call_id"`
			Preview    string `json:"preview"`
		}
		if e.Decode(&d) != nil || d.Tool == "" || d.ToolCallID == "" || c.seenTools[d.ToolCallID] {
			return false
		}
		// 스펙은 메시지와 도구 호출이 겹쳐도 허용하지만, Hermes는 도구 앞뒤 텍스트가 서로 다른 응답이라 여기서 끊는다.
		c.endText(ms)
		c.seenTools[d.ToolCallID] = true
		c.openTools = append(c.openTools, d.ToolCallID)
		// preview(명령 원문일 수 있음)는 rawEvent 원본에만 있다. 타임라인 기본 표시·상태 msg에는 요약 문구만 간다(계약 7).
		c.emit(protocol.ToolCallStart{Type: protocol.TypeToolCallStart, ToolCallID: d.ToolCallID, ToolCallName: d.Tool, Base: protocol.Base{Timestamp: ms, RawEvent: protocol.CapRaw(e.Raw)}}, nil)
		s, _ := c.sum.Summarize(d.Tool, d.Preview) // 진행 표시는 확신 여부와 무관(확신 없으면 이미 일반 문구)
		c.lastSummary = s
		v, _ := json.Marshal(protocol.ToolSummary{ToolCallID: d.ToolCallID, Summary: s}) // 문자열 두 개짜리 구조체라 실패하지 않는다
		c.emit(protocol.ActivitySnapshot{Type: protocol.TypeActivitySnapshot, MessageID: d.ToolCallID + ".summary", ActivityType: protocol.ActivityToolSummary,
			Content: v, Base: protocol.Base{Timestamp: ms}}, &status.Hint{Kind: status.KindWorking, Msg: s})

	case EventToolCompleted:
		var d struct {
			ToolCallID string `json:"tool_call_id"`
		}
		if e.Decode(&d) != nil || !slices.Contains(c.openTools, d.ToolCallID) {
			return false
		}
		// TOOL_CALL_END는 스펙상 "인자 완료"다. Hermes는 인자·결과 본문을 주지 않아 ARGS·RESULT는 만들지 않고,
		// 끝난 시점·error·duration은 rawEvent 원본으로 넘긴다.
		c.endTool(ms, d.ToolCallID, protocol.CapRaw(e.Raw))

	case EventApprovalRequest:
		var d ApprovalRequest
		// 못 풀거나, 승인 id나 사람이 볼 명령이 없으면 blocked를 만들지 않는다 → CUSTOM만(계약 6).
		// Hermes는 300초 뒤 시간 초과로 정리한다(실행되지 않음).
		if e.Decode(&d) != nil || d.PromptID == "" || d.Command == "" {
			return false
		}
		// 상태 msg(=푸시·잠금 화면·워치, §4.8)는 "<요약> 승인 필요 · <걸린 위험 규칙>". 명령 원문은 CUSTOM 원본으로
		// 앱 승인 시트에만 간다. 요약을 확신하지 못하면 "명령 실행 승인 필요"로 쓰고 시트가 원문을 펼치게 한다
		// (KeyShowCommand). "폴더 확인"만 보고 "ls && rm -rf /"를 승인하는 일이 없게.
		// Hermes 승인은 위험한 터미널 명령 검사에서만 나오므로(approval.request에 tool 필드 없음) terminal로 요약한다.
		phrase, sure := c.sum.Summarize("terminal", d.Command)
		if !sure {
			phrase = summary.Generic // 구현이 계약을 어겨도 승인 문구는 일반 문구로
		}
		raw, err := withKey(e.Raw, protocol.KeyShowCommand, !sure)
		if err != nil {
			return false
		}
		e.Raw = raw // e는 값 복사본이라 호출자의 원본은 그대로다
		c.custom(ms, e, &status.Hint{Kind: protocol.KindPermission, Msg: approvalMsg(phrase, d.Description), ApprovalID: d.PromptID})

	case EventClarifyRequest:
		var d ClarifyRequest
		if e.Decode(&d) != nil || d.PromptID == "" {
			return false
		}
		c.custom(ms, e, &status.Hint{Kind: protocol.KindQuestion, Msg: strings.TrimSuffix(d.Question, clarifySuffix)})

	case EventApprovalSettled, EventClarifySettled:
		// 도구는 아직 돌고 있으니 마지막 진행 문구를 다시 쓴다(잠금 화면이 도구 도중 빈 문구가 되지 않게).
		c.custom(ms, e, &status.Hint{Kind: status.KindWorking, Msg: c.lastSummary})

	case EventRunCompleted:
		var d struct {
			Usage *struct {
				InputTokens  int64 `json:"input_tokens"`
				OutputTokens int64 `json:"output_tokens"`
				TotalTokens  int64 `json:"total_tokens"`
			} `json:"usage"`
		}
		raw, err := withoutKey(e.Raw, "output") // output은 message.delta를 이어 붙인 것과 같아(중복·무제한) 원본에서 뺀다
		if err != nil {
			raw = e.Raw
		}
		if e.Decode(&d) != nil {
			d.Usage = nil // 종료 이벤트는 usage를 못 풀어도 실행을 닫는다(계약 4 예외). 원본은 rawEvent에 남는다.
		}
		c.closeAll(ms)
		fin := protocol.RunFinished{Type: protocol.TypeRunFinished, ThreadID: c.threadID, RunID: c.runID, Base: protocol.Base{Timestamp: ms, RawEvent: protocol.CapRaw(raw)}}
		if u := d.Usage; u != nil {
			fin.Usage = []protocol.TokenUsage{{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, TotalTokens: u.TotalTokens}}
		}
		c.emit(fin, nil)
		c.closed = true

	case EventRunCancelled:
		// 스펙: 멈춘 실행은 성공으로 보고하지 않고 outcome=cancelled. 상태는 사용자 인터럽트 → idle(§4.5).
		c.closeAll(ms)
		c.emit(protocol.RunFinished{Type: protocol.TypeRunFinished, ThreadID: c.threadID, RunID: c.runID,
			Outcome: &protocol.RunOutcome{Type: protocol.OutcomeCancelled}, Base: protocol.Base{Timestamp: ms, RawEvent: protocol.CapRaw(e.Raw)}}, nil)
		c.closed = true

	default:
		return false
	}
	return true
}

// Fail은 실행이 실패로 끝났을 때 부른다 → RUN_ERROR.
// Hermes 실패 이벤트는 아직 캡처하지 않았다(model-bogus는 이벤트 없이 GET /v1/runs/{id}의 status "failed"·output만 있음).
// 그래서 스트림이 종료 이벤트 없이 끝나면 호출자가 실행 상태를 조회해 이 함수로 넘긴다. 시각은 주입된 시계.
func (c *Converter) Fail(message string) []agent.Event {
	if c.closed {
		return nil
	}
	// RUN_ERROR는 열린 메시지·도구 호출을 함께 끝내므로 따로 닫지 않는다. 스트림 첫 이벤트로 와도 된다(스펙).
	c.emit(protocol.RunError{Type: protocol.TypeRunError, Message: message, Base: protocol.Base{Timestamp: c.now().UnixMilli()}}, nil)
	c.closed = true
	return c.flush()
}

func (c *Converter) endText(ms int64) {
	if c.msgID != "" {
		c.emit(protocol.TextMessageEnd{Type: protocol.TypeTextMessageEnd, MessageID: c.msgID, Base: protocol.Base{Timestamp: ms}}, nil)
		c.msgID = ""
	}
}

// endTool은 열린 도구 호출 id를 닫는다. 호출자가 열려 있는 id인지 먼저 확인한다.
func (c *Converter) endTool(ms int64, id string, raw json.RawMessage) {
	c.openTools = slices.DeleteFunc(c.openTools, func(open string) bool { return open == id })
	c.emit(protocol.ToolCallEnd{Type: protocol.TypeToolCallEnd, ToolCallID: id, Base: protocol.Base{Timestamp: ms, RawEvent: raw}}, nil)
}

// closeAll은 RUN_FINISHED 전에 열린 것을 모두 닫는다(스펙: 끝나기 전에 연 것은 전부 닫아야 함).
func (c *Converter) closeAll(ms int64) {
	c.endText(ms)
	for len(c.openTools) > 0 {
		c.endTool(ms, c.openTools[0], nil)
	}
}

func (c *Converter) custom(ms int64, e RunEvent, h *status.Hint) {
	v := protocol.CapRaw(e.Raw)
	if h != nil && h.Kind != status.KindWorking {
		if len(e.Raw) <= protocol.MaxBlockingRaw {
			v = e.Raw // 사람 개입 요청은 MaxBlockingRaw까지 통째로: 앱 승인 시트가 명령 전체를 보여야 한다
		} else {
			h = nil // 너무 크면 승인 요청으로 띄우지 않는다: 잘린 명령을 승인하게 하지 않음(protocol.MaxBlockingRaw)
		}
	}
	c.emit(protocol.Custom{Type: protocol.TypeCustom, Name: "hermes." + e.Event, Value: v, Base: protocol.Base{Timestamp: ms}}, h)
}

// approvalMsg는 승인 대기 상태 msg다. 예: "폴더 제거 승인 필요 · delete in root path".
func approvalMsg(phrase, rule string) string {
	msg := summary.Stem(phrase) + " 승인 필요"
	if rule != "" {
		msg += " · " + rule
	}
	return msg
}

func (c *Converter) emit(ev protocol.Event, h *status.Hint) {
	c.out = append(c.out, agent.Event{AGUI: ev, Hint: h})
}

func (c *Converter) flush() []agent.Event {
	out := c.out
	c.out = nil
	return out
}

// withKey는 JSON 객체 원본에 키 하나를 덧붙인다. 키는 이름순으로 다시 쓴다(Go map 인코딩 규칙).
func withKey(raw json.RawMessage, key string, v any) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	m[key] = b
	return json.Marshal(m)
}

// withoutKey는 JSON 객체 원본에서 키 하나를 뺀다. 나머지 키는 이름순으로 다시 쓴다(Go map 인코딩 규칙).
func withoutKey(raw json.RawMessage, key string) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	delete(m, key)
	return json.Marshal(m)
}
