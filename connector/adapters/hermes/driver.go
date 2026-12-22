package hermes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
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

// DefaultPromptTimeout은 사람 응답이 없을 때 커넥터가 먼저 거절(되묻기는 건너뛰기)하는 시간이다.
// Hermes 대기 시간 300초(approvals·agent.clarify_timeout, SETUP-MACMINI.md §4·§5-1)보다 짧아야 한다:
// 그래야 커넥터가 답하지 않은 settled는 늘 앱 밖 응답이고, Hermes 시간 초과와 구분할 필요가 없다(킬 스위치, PROTOCOL.md §6).
const DefaultPromptTimeout = 280 * time.Second

// MsgUnavailable은 Hermes와 연결이 끊겨 실행 결과를 알 수 없을 때의 RUN_ERROR message다(§4.5).
const MsgUnavailable = "에이전트 응답 없음"

// Driver는 Hermes 에이전트 하나(설정의 agents[] 항목)를 agent.Driver 계약으로 감싼다.
// 승인·되묻기 응답에 필요한 execution_generation은 앱이 몰라도 되게 여기서 기억한다(prompt_id → 대기 정보).
type Driver struct {
	id  string
	c   *Client
	sum summary.Summarizer
	now func() time.Time

	// Bin은 hermes CLI 경로다. Halt·Resume이 `hermes gateway stop|start`를 부른다(내장 기능, AGENTS.md).
	Bin string
	// Breach는 커넥터가 답하지 않은 승인·되묻기가 처리됐을 때(앱 밖 응답) 부른다. 보통 session.Manager.Halt.
	// 같은 uid의 에이전트 도구가 Hermes API 키를 읽어 스스로 승인할 수 있어서 둔다(PROTOCOL.md §2 남은 위협).
	// Bin·Breach·PromptTimeout은 Pump·Halt를 부르기 전에 설정한다.
	Breach        func(reason string)
	PromptTimeout time.Duration

	// SOUL 온보딩(soul.go). Soul은 SOUL.md 읽기·쓰기(경로는 SoulPath), Profile은 Hermes 프로필 이름(""=기본, refresh-prompts의 -p),
	// SoulModel은 분석·초안 실행의 model(""면 에이전트 기본, 설정 agents[].soul_model).
	Soul      agent.SoulFile
	Profile   string
	SoulModel string

	mu      sync.Mutex
	prompts map[string]prompt // prompt_id → 답을 기다리는 승인·되묻기
}

type prompt struct {
	runID   string
	gen     int
	clarify bool
	choices []string // 승인 요청에 Hermes가 제시한 선택지(요청마다 다름: 보호 파일 쓰기는 once·deny만)
	// answered는 커넥터가 응답을 보냈거나 보내는 중인가다. Hermes에 보내기 전에 켠다: 응답과 settled 이벤트가
	// 엇갈려도 settled가 이 값을 보고 앱 밖 응답으로 오판하지 않게.
	answered bool
	timer    *time.Timer // PromptTimeout 뒤 expire
}

var _ agent.Driver = (*Driver)(nil)

// NewDriver의 sum은 시작할 때 읽은 문구 표(summary.Load)다.
func NewDriver(agentID string, c *Client, sum summary.Summarizer, now func() time.Time) *Driver {
	return &Driver{id: agentID, c: c, sum: sum, now: now, PromptTimeout: DefaultPromptTimeout, prompts: map[string]prompt{}}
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
			id := r.PromptID
			ttl := d.PromptTimeout
			if ttl <= 0 {
				ttl = DefaultPromptTimeout
			}
			d.mu.Lock()
			p.timer = time.AfterFunc(ttl, func() { d.expire(id) })
			d.prompts[id] = p
			d.mu.Unlock()
			return nil
		}
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		if clarify {
			err := d.c.Clarify(cctx, e.RunID, ClarifyResponse{RequestID: r.PromptID, ExecutionGeneration: r.ExecutionGeneration, Answer: ""})
			d.conflict(e.RunID, r.PromptID, err)
			return d.notice(e.RunID, protocol.CodeClarifyHidden, "앱에 보여 줄 수 없는 질문이라 건너뛰었습니다", err)
		}
		err := d.c.Approve(cctx, e.RunID, ApprovalResponse{RequestID: r.PromptID, ExecutionGeneration: r.ExecutionGeneration, Choice: protocol.DecisionDeny})
		d.conflict(e.RunID, r.PromptID, err)
		return d.notice(e.RunID, protocol.CodeApprovalHidden, "앱에 보여 줄 수 없는 승인 요청이라 거절했습니다", err)
	case EventApprovalSettled, EventClarifySettled:
		var r PromptSettled
		if e.Decode(&r) != nil {
			return nil
		}
		d.mu.Lock()
		p, ok := d.prompts[r.PromptID]
		if ok {
			p.timer.Stop()
			delete(d.prompts, r.PromptID)
		}
		d.mu.Unlock()
		if ok && !p.answered {
			d.breach(e.RunID, r.PromptID)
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
			p.timer.Stop()
			delete(d.prompts, id)
		}
	}
}

// claim은 기다리는 요청을 "커넥터가 답하는 중"으로 표시하고 돌려준다. 이미 답하는 중이면 ErrUnknownPrompt:
// 두 기기가 함께 답하면 늦은 쪽은 여기서 거절된다(Hermes 409까지 가면 앱 밖 응답과 구분이 안 됨).
func (d *Driver) claim(id string, clarify bool) (prompt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.prompts[id]
	if !ok || p.clarify != clarify || p.answered {
		return prompt{}, agent.ErrUnknownPrompt
	}
	p.answered = true
	d.prompts[id] = p
	return p, nil
}

// sent는 claim한 요청에 보낸 응답 결과를 정리한다. 409(이미 처리됨)는 커넥터가 아닌 누군가가 먼저 답했다는 뜻이라
// 킬 스위치를 당긴다. 그 밖의 실패는 표시를 풀어 다시 답할 수 있게 한다(Hermes가 실제로는 받았다면 settled가
// 앱 밖 응답으로 보여 킬 스위치가 당겨진다: 놓치는 쪽보다 잘못 멈추는 쪽을 택함).
func (d *Driver) sent(p prompt, id string, err error) error {
	if err == nil {
		return nil
	}
	if d.conflict(p.runID, id, err) {
		return fmt.Errorf("%w: %v", agent.ErrUnknownPrompt, err)
	}
	d.release(id)
	return err
}

// release는 claim 표시를 풀어 다시 답할 수 있게 한다.
func (d *Driver) release(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p, ok := d.prompts[id]; ok {
		p.answered = false
		d.prompts[id] = p
	}
}

// conflict는 커넥터가 보낸 응답이 "이미 다른 쪽이 답함"(409 approval_not_pending 등, 200 already_resolved)인지 보고,
// 그러면 킬 스위치를 당긴다. 커넥터는 한 요청에 한 번만 답하므로(claim) 앱 밖 응답이 먼저 처리됐다는 뜻이다.
// 409 stale_generation은 실행이 중단·재시작됐다는 뜻이라(사용자의 run.cancel 포함) 침입 증거로 보지 않는다.
func (d *Driver) conflict(runID, id string, err error) bool {
	var ae *APIError
	switch {
	case errors.Is(err, ErrNotResolved):
	case errors.As(err, &ae) && ae.Status == http.StatusConflict && ae.Code != "stale_generation":
	default:
		return false
	}
	d.breach(runID, id)
	return true
}

func (d *Driver) breach(runID, id string) {
	if d.Breach != nil {
		d.Breach(fmt.Sprintf("앱을 거치지 않은 승인·질문 응답이 처리됨 (에이전트 %s, 실행 %s, 요청 %s)", d.id, runID, id))
	}
}

// expire는 PromptTimeout 동안 답이 없는 요청을 거절(되묻기는 건너뛰기)한다. Hermes 시간 초과보다 먼저 답해 두어야
// settled를 앱 밖 응답으로 오판하지 않는다. 타이머 고루틴에서 돌므로 커넥터 수명 ctx 대신 callTimeout만 건다.
func (d *Driver) expire(id string) {
	d.mu.Lock()
	p, ok := d.prompts[id]
	d.mu.Unlock()
	if !ok {
		return
	}
	p, err := d.claim(id, p.clarify)
	if err != nil {
		return // 사람이 방금 답하는 중
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if p.clarify {
		err = d.c.Clarify(ctx, p.runID, ClarifyResponse{RequestID: id, ExecutionGeneration: p.gen, Answer: ""})
	} else {
		err = d.c.Approve(ctx, p.runID, ApprovalResponse{RequestID: id, ExecutionGeneration: p.gen, Choice: protocol.DecisionDeny})
	}
	d.sent(p, id, err)
}

// Approve는 Hermes가 그 요청에 제시한 선택지만 받는다. deny는 제시 여부와 상관없이 늘 받는다(거절 경로는 막지 않음).
// always 거절은 어댑터 공통 규칙이라 session에서 한다(PROTOCOL.md §6).
// 기억한 대기는 settled 이벤트가 올 때 지운다.
func (d *Driver) Approve(ctx context.Context, approvalID, decision string) error {
	p, err := d.claim(approvalID, false)
	if err != nil {
		return err
	}
	if decision != protocol.DecisionDeny && !slices.Contains(p.choices, decision) {
		d.release(approvalID)
		return fmt.Errorf("%w: %q (제시: %v)", agent.ErrBadDecision, decision, p.choices)
	}
	return d.sent(p, approvalID, d.c.Approve(ctx, p.runID, ApprovalResponse{RequestID: approvalID, ExecutionGeneration: p.gen, Choice: decision}))
}

func (d *Driver) Clarify(ctx context.Context, approvalID, answer string) error {
	p, err := d.claim(approvalID, true)
	if err != nil {
		return err
	}
	return d.sent(p, approvalID, d.c.Clarify(ctx, p.runID, ClarifyResponse{RequestID: approvalID, ExecutionGeneration: p.gen, Answer: answer}))
}

// Cancel은 실행을 중단한다. Hermes는 중단된 실행의 대기 요청을 settled로 정리하므로, 보내기 전에 그 요청들을
// 커넥터가 답한 것으로 표시한다(사용자의 취소가 킬 스위치를 당기지 않게). 실패하면 표시를 푼다.
func (d *Driver) Cancel(ctx context.Context, runID string) error {
	var ids []string
	d.mu.Lock()
	for id, p := range d.prompts {
		if p.runID == runID && !p.answered {
			p.answered = true
			d.prompts[id] = p
			ids = append(ids, id)
		}
	}
	d.mu.Unlock()
	err := d.c.Stop(ctx, runID)
	if err != nil {
		for _, id := range ids {
			d.release(id)
		}
	}
	return err
}

// Title은 Hermes가 세션에 붙인 제목을 읽는다. 제목을 만드는 모델 호출은 Hermes가 대화와 따로 하므로 커넥터는 읽기만 한다.
func (d *Driver) Title(ctx context.Context, threadID string) (string, error) {
	return d.c.SessionTitle(ctx, threadID)
}

// Halt는 Hermes 게이트웨이를 내린다. 실행 취소(Cancel)와 달리 앱 밖에서 시작된 실행·다른 플랫폼 세션도 멈춘다.
// shortcut: 도구가 띄운 백그라운드 프로세스(nohup 등)는 남고, 같은 uid라 에이전트 쪽에서 게이트웨이를 다시 켤 수 있다,
// 도구 명령을 격리 실행(terminal.backend docker 등)할 때 함께 막기.
func (d *Driver) Halt(ctx context.Context) error { return d.gateway(ctx, "stop") }

func (d *Driver) Resume(ctx context.Context) error { return d.gateway(ctx, "start") }

func (d *Driver) gateway(ctx context.Context, verb string) error {
	if d.Bin == "" {
		return errors.New("hermes: Bin(hermes CLI 경로)이 비어 있음")
	}
	out, err := exec.CommandContext(ctx, d.Bin, "gateway", verb).CombinedOutput()
	if err != nil {
		return fmt.Errorf("hermes gateway %s: %w: %s", verb, err, bytes.TrimSpace(out[:min(len(out), 512)]))
	}
	return nil
}
