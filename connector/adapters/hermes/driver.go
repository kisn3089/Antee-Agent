package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/summary"
)

// callTimeout은 Pump 안에서 Hermes에 보내는 요청(상태 확인, 볼 수 없는 요청 자동 응답)의 상한이다.
// 응답이 없으면 그 실행의 이벤트 읽기가 멈추므로 커넥터 수명 ctx만으로 두지 않는다.
const callTimeout = 10 * time.Second

// MsgUnavailable은 Hermes와 연결이 끊겨 실행 결과를 알 수 없을 때의 RUN_ERROR message다(§4.5).
const MsgUnavailable = "에이전트 응답 없음"

// Driver는 Hermes 에이전트 하나(설정의 agents[] 항목)를 agent.Driver 계약으로 감싼다.
// 승인·되묻기 응답에 필요한 execution_generation은 앱이 몰라도 되게 여기서 기억한다(prompt_id → 대기 정보).
type Driver struct {
	id  string
	c   *Client
	sum summary.Summarizer
	now func() time.Time

	mu      sync.Mutex
	prompts map[string]prompt // prompt_id → 답을 기다리는 승인·되묻기
}

type prompt struct {
	runID   string
	gen     int
	clarify bool
	choices []string // 승인 요청에 Hermes가 제시한 선택지(요청마다 다름: 보호 파일 쓰기는 once·deny만)
}

var _ agent.Driver = (*Driver)(nil)

// NewDriver의 sum은 시작할 때 읽은 문구 표(summary.Load)다.
func NewDriver(agentID string, c *Client, sum summary.Summarizer, now func() time.Time) *Driver {
	return &Driver{id: agentID, c: c, sum: sum, now: now, prompts: map[string]prompt{}}
}

func (d *Driver) Start(ctx context.Context, threadID, input string) (string, error) {
	return d.c.StartRun(ctx, RunRequest{Input: input, SessionID: threadID})
}

// errClosed는 실행이 닫힌 뒤 스트림 읽기를 멈추는 신호다.
var errClosed = errors.New("hermes: 실행 닫힘")

func (d *Driver) Pump(ctx context.Context, threadID, runID string, emit func(...protocol.Envelope)) {
	defer d.forget(runID)
	run := NewRun(d.id, threadID, runID, d.now, WithSummarizer(d.sum))
	// 스트림 에러는 버린다: 원인과 상관없이 아래에서 실행 상태로 판단하고, 앱에는 실패 문장만 간다.
	d.c.Events(ctx, runID, func(e RunEvent) error {
		envs, _ := run.Convert(e)       // 에러는 닫힌 뒤 원본·다른 실행 원본뿐이고 둘 다 버린다(agent.Adapter 계약 3·5)
		notice := d.track(ctx, e, envs) // emit 전에: 앱이 approvalId를 받은 순간 Approve가 그 요청을 찾을 수 있게
		emit(envs...)
		if notice != nil {
			emit(*notice)
		}
		if run.Closed() {
			return errClosed
		}
		return nil
	})
	if run.Closed() || ctx.Err() != nil {
		return // 커넥터 종료면 닫지 않는다: 실행은 Hermes에서 계속되고, 결과를 모르는 채로 error라고 하지 않는다
	}
	msg := MsgUnavailable
	sctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if st, err := d.c.Run(sctx, runID); err == nil && st.Status == "failed" && st.Output != "" {
		msg = st.Output // 실패 이벤트는 캡처되지 않아 상태 조회로 안다(§3.3 차이 5)
	}
	// shortcut: 스트림만 끊기고 실행은 Hermes에서 계속 도는 경우도 error로 닫는다, 이벤트 스트림 재개 방식이 캡처되면 다시 붙기.
	emit(run.Fail(msg)...)
}

// track은 승인·되묻기 대기를 기억한다. 앱에 띄울지는 변환기가 정한다(envs에 그 prompt_id의 blocked 레코드가 있는가):
// 띄우지 않는 요청(1 MiB 초과, 명령 없음 등, agent.Adapter 계약 5·6)은 Hermes가 300초 기다리게 두지 않고 바로
// 거절(되묻기는 건너뛰기)하고, 앱에 알릴 error 봉투를 돌려준다.
func (d *Driver) track(ctx context.Context, e RunEvent, envs []protocol.Envelope) *protocol.Envelope {
	switch e.Event {
	case EventApprovalRequest, EventClarifyRequest:
		var r struct {
			PromptID            string   `json:"prompt_id"`
			ExecutionGeneration int      `json:"execution_generation"`
			Choices             []string `json:"choices"`
		}
		if e.Decode(&r) != nil || r.PromptID == "" {
			return nil // 답할 id가 없으면 Hermes 시간 초과로 정리된다
		}
		clarify := e.Event == EventClarifyRequest
		if shown(envs, r.PromptID) {
			p := prompt{runID: e.RunID, gen: r.ExecutionGeneration, clarify: clarify}
			if !clarify {
				p.choices = r.Choices
			}
			d.mu.Lock()
			d.prompts[r.PromptID] = p
			d.mu.Unlock()
			return nil
		}
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		if clarify {
			err := d.c.Clarify(cctx, e.RunID, ClarifyResponse{RequestID: r.PromptID, ExecutionGeneration: r.ExecutionGeneration, Answer: ""})
			return d.notice(e.RunID, protocol.CodeClarifyHidden, "앱에 보여 줄 수 없는 질문이라 건너뛰었습니다", err)
		}
		err := d.c.Approve(cctx, e.RunID, ApprovalResponse{RequestID: r.PromptID, ExecutionGeneration: r.ExecutionGeneration, Choice: protocol.DecisionDeny})
		return d.notice(e.RunID, protocol.CodeApprovalHidden, "앱에 보여 줄 수 없는 승인 요청이라 거절했습니다", err)
	case EventApprovalSettled, EventClarifySettled:
		var r PromptSettled
		if e.Decode(&r) == nil {
			d.mu.Lock()
			delete(d.prompts, r.PromptID)
			d.mu.Unlock()
		}
	}
	return nil
}

// shown은 envs에 approvalId가 id인 blocked 상태 레코드가 있는가다.
func shown(envs []protocol.Envelope, id string) bool {
	for _, env := range envs {
		var b protocol.StatusBody
		if env.Ch == protocol.ChStatus && json.Unmarshal(env.Body, &b) == nil && b.Record != nil &&
			b.Record.State == protocol.StateBlocked && b.Record.ApprovalID == id {
			return true
		}
	}
	return false
}

func (d *Driver) notice(runID, code, msg string, err error) *protocol.Envelope {
	if err != nil {
		msg += " (전달 실패: Hermes 대기 시간이 지나면 정리됨)" // 원문은 앱에 보내지 않는다(session.fail과 같은 방침)
	}
	env := protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: code, Message: msg})
	env.AgentID, env.RunID = d.id, runID
	return &env
}

func (d *Driver) forget(runID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, p := range d.prompts {
		if p.runID == runID {
			delete(d.prompts, id)
		}
	}
}

func (d *Driver) lookup(id string, clarify bool) (prompt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.prompts[id]
	if !ok || p.clarify != clarify {
		return prompt{}, agent.ErrUnknownPrompt
	}
	return p, nil
}

// Approve는 Hermes가 그 요청에 제시한 선택지만 받는다. deny는 제시 여부와 상관없이 늘 받는다(거절 경로는 막지 않음).
// always 거절은 어댑터 공통 규칙이라 session에서 한다(PROTOCOL.md §6).
// 기억한 대기는 settled 이벤트가 올 때 지운다. 두 기기가 함께 답하면 늦은 쪽은 Hermes가 409로 거절한다.
func (d *Driver) Approve(ctx context.Context, approvalID, decision string) error {
	p, err := d.lookup(approvalID, false)
	if err != nil {
		return err
	}
	if decision != protocol.DecisionDeny && !slices.Contains(p.choices, decision) {
		return fmt.Errorf("%w: %q (제시: %v)", agent.ErrBadDecision, decision, p.choices)
	}
	return notPending(d.c.Approve(ctx, p.runID, ApprovalResponse{RequestID: approvalID, ExecutionGeneration: p.gen, Choice: decision}))
}

func (d *Driver) Clarify(ctx context.Context, approvalID, answer string) error {
	p, err := d.lookup(approvalID, true)
	if err != nil {
		return err
	}
	return notPending(d.c.Clarify(ctx, p.runID, ClarifyResponse{RequestID: approvalID, ExecutionGeneration: p.gen, Answer: answer}))
}

func (d *Driver) Cancel(ctx context.Context, runID string) error { return d.c.Stop(ctx, runID) }

// notPending은 Hermes 409(approval_not_pending·stale_generation: 이미 답했거나 시간 초과)를 ErrUnknownPrompt로 바꾼다.
func notPending(err error) error {
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusConflict {
		return fmt.Errorf("%w: %v", agent.ErrUnknownPrompt, err)
	}
	return err
}
