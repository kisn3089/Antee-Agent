package hermes

import (
	"context"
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

// statusTimeout은 이벤트 스트림이 끊긴 뒤 실행 상태를 확인하는 요청의 상한이다.
const statusTimeout = 10 * time.Second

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
		notice := d.track(ctx, e)
		envs, _ := run.Convert(e) // 에러는 닫힌 뒤 원본·다른 실행 원본뿐이고 둘 다 버린다(agent.Adapter 계약 3·5)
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
	sctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	if st, err := d.c.Run(sctx, runID); err == nil && st.Status == "failed" && st.Output != "" {
		msg = st.Output // 실패 이벤트는 캡처되지 않아 상태 조회로 안다(§3.3 차이 5)
	}
	// shortcut: 스트림만 끊기고 실행은 Hermes에서 계속 도는 경우도 error로 닫는다, 이벤트 스트림 재개 방식이 캡처되면 다시 붙기.
	emit(run.Fail(msg)...)
}

// track은 승인·되묻기 대기를 기억한다. 앱이 볼 수 없는 요청(1 MiB 초과, 명령 없음)은 변환기가 승인 요청으로 띄우지 않으므로
// Hermes가 300초 기다리게 두지 않고 바로 거절(되묻기는 건너뛰기)하고, 앱에 알릴 error 봉투를 돌려준다.
func (d *Driver) track(ctx context.Context, e RunEvent) *protocol.Envelope {
	switch e.Event {
	case EventApprovalRequest:
		var r ApprovalRequest
		if e.Decode(&r) != nil || r.PromptID == "" {
			return nil
		}
		if r.Command == "" || len(e.Raw) > protocol.MaxBlockingRaw {
			err := d.c.Approve(ctx, e.RunID, ApprovalResponse{RequestID: r.PromptID, ExecutionGeneration: r.ExecutionGeneration, Choice: "deny"})
			return d.notice(e.RunID, "approval_hidden", "앱에 보여 줄 수 없는 승인 요청이라 거절했습니다", err)
		}
		d.remember(r.PromptID, prompt{runID: e.RunID, gen: r.ExecutionGeneration, choices: r.Choices})
	case EventClarifyRequest:
		var r ClarifyRequest
		if e.Decode(&r) != nil || r.PromptID == "" {
			return nil
		}
		if len(e.Raw) > protocol.MaxBlockingRaw {
			err := d.c.Clarify(ctx, e.RunID, ClarifyResponse{RequestID: r.PromptID, ExecutionGeneration: r.ExecutionGeneration, Answer: ""})
			return d.notice(e.RunID, "clarify_hidden", "앱에 보여 줄 수 없는 질문이라 건너뛰었습니다", err)
		}
		d.remember(r.PromptID, prompt{runID: e.RunID, gen: r.ExecutionGeneration, clarify: true})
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

func (d *Driver) notice(runID, code, msg string, err error) *protocol.Envelope {
	if err != nil {
		msg += fmt.Sprintf(" (응답 실패: %v, Hermes 시간 초과로 정리됨)", err)
	}
	env := protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: code, Message: msg})
	env.AgentID, env.RunID = d.id, runID
	return &env
}

func (d *Driver) remember(id string, p prompt) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prompts[id] = p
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

// Approve는 Hermes가 그 요청에 제시한 선택지만 받되 always는 받지 않는다: Hermes는 경로가 아니라 규칙 패턴 전체
// (예: 모든 rm -r)를 config.yaml에 영구 허용하기 때문이다(PROTOCOL.md §6, 2026-12-18 결정).
// 기억한 대기는 settled 이벤트가 올 때 지운다. 두 기기가 함께 답하면 늦은 쪽은 Hermes가 409로 거절한다.
func (d *Driver) Approve(ctx context.Context, approvalID, decision string) error {
	p, err := d.lookup(approvalID, false)
	if err != nil {
		return err
	}
	if decision == "always" || !slices.Contains(p.choices, decision) {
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
