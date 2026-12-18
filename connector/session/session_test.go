package session

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/adapters/hermes/hermestest"
	"antee/connector/agent"
	"antee/connector/agent/agenttest"
	"antee/connector/protocol"
	"antee/connector/summary"
)

// newManager는 가짜 Hermes(scenario 캡처 재생)에 붙은 관리자와, 내보낸 봉투를 받는 채널을 만든다.
func newManager(t *testing.T, scenario string) (*Manager, <-chan protocol.Envelope) {
	t.Helper()
	srv := hermestest.NewServer(t, "../adapters/hermes/testdata", scenario)
	c, err := hermes.NewClient(srv.URL, hermestest.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan protocol.Envelope, 1024)
	var mu sync.Mutex
	var all []protocol.Envelope
	t.Cleanup(func() { agenttest.CheckSchema(t, all) }) // 정리는 거꾸로 돈다: Wait 뒤에 검사
	m := New(ctx, func(envs ...protocol.Envelope) error {
		mu.Lock()
		all = append(all, envs...)
		mu.Unlock()
		for _, e := range envs {
			out <- e
		}
		return nil
	}, map[string]agent.Driver{"mini": hermes.NewDriver("mini", c, summary.Default(), time.Now)}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { cancel(); m.Wait() })
	return m, out
}

func frame(id string, body any) protocol.Envelope {
	b, _ := json.Marshal(body)
	return protocol.Envelope{V: 1, ID: id, Ch: protocol.ChAntee, TS: "2026-12-18T00:00:00Z", Body: b}
}

func (m *Manager) send(f protocol.Envelope) {
	var b struct{ Type string }
	json.Unmarshal(f.Body, &b)
	m.Handlers()[b.Type]("dev-a", f)
}

// next는 조건에 맞는 상태 레코드나 error가 올 때까지 기다린다.
func next(t *testing.T, out <-chan protocol.Envelope, ok func(protocol.Envelope) bool) protocol.Envelope {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-out:
			if ok(e) {
				return e
			}
		case <-timeout:
			t.Fatal("봉투를 기다리다 시간 초과")
		}
	}
}

func record(state string) func(protocol.Envelope) bool {
	return func(e protocol.Envelope) bool {
		var b protocol.StatusBody
		return e.Ch == protocol.ChStatus && json.Unmarshal(e.Body, &b) == nil && b.Record != nil && b.Record.State == state
	}
}

func errorFor(id string) func(protocol.Envelope) bool {
	return func(e protocol.Envelope) bool {
		var b protocol.Error
		return e.Ch == protocol.ChAntee && json.Unmarshal(e.Body, &b) == nil && b.RequestID == id
	}
}

func code(t *testing.T, e protocol.Envelope) string {
	var b protocol.Error
	if err := json.Unmarshal(e.Body, &b); err != nil {
		t.Fatal(err)
	}
	return b.Code
}

// run.start → 승인 대기 → always는 거절(bad_decision) → once → done.
func TestRunStartAndApprove(t *testing.T) {
	m, out := newManager(t, "run-approval-once")
	m.send(frame("f1", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}))
	var b protocol.StatusBody
	json.Unmarshal(next(t, out, record(protocol.StateBlocked)).Body, &b)
	id := b.Record.ApprovalID

	m.send(frame("f2", protocol.ApprovalRespond{Type: protocol.MsgApprovalRespond, ApprovalID: id, Decision: "always"}))
	if c := code(t, next(t, out, errorFor("f2"))); c != protocol.CodeBadDecision {
		t.Errorf("always → %s", c)
	}
	m.send(frame("f3", protocol.ApprovalRespond{Type: protocol.MsgApprovalRespond, ApprovalID: id, Decision: "once"}))
	next(t, out, record(protocol.StateDone))
	agenttest.CheckSchema(t, []protocol.Envelope{ // 앱이 보낼 프레임 모양도 proto/schema와 맞는지
		frame("a", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", ThreadID: "t", Input: "x"}),
		frame("b", protocol.RunCancel{Type: protocol.MsgRunCancel, RunID: "r"}),
		frame("c", protocol.ApprovalRespond{Type: protocol.MsgApprovalRespond, ApprovalID: "p", Decision: "session"}),
		frame("d", protocol.ClarifyRespond{Type: protocol.MsgClarifyRespond, ApprovalID: "p"}),
	})
}

func TestRunCancel(t *testing.T) {
	m, out := newManager(t, "run-stop")
	m.send(frame("f1", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}))
	e := next(t, out, record(protocol.StateWorking))
	m.send(frame("f2", protocol.RunCancel{Type: protocol.MsgRunCancel, RunID: e.RunID}))
	next(t, out, record(protocol.StateIdle))
}

func TestFrameErrors(t *testing.T) {
	m, out := newManager(t, "run-basic")
	for _, c := range []struct {
		body any
		want string
	}{
		{map[string]any{"type": "run.start", "agentId": "mini", "input": "x", "extra": 1}, protocol.CodeInvalidBody},
		{protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini"}, protocol.CodeInvalidBody},
		{protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "other", Input: "x"}, protocol.CodeUnknownAgent},
		{protocol.RunCancel{Type: protocol.MsgRunCancel, RunID: "r"}, protocol.CodeUnknownRun},
		{protocol.ApprovalRespond{Type: protocol.MsgApprovalRespond, ApprovalID: "p", Decision: "once"}, protocol.CodeUnknownPrompt},
		{protocol.ClarifyRespond{Type: protocol.MsgClarifyRespond, ApprovalID: "p"}, protocol.CodeUnknownPrompt},
	} {
		b, _ := json.Marshal(c.body)
		m.send(frame(string(b), c.body))
		if got := code(t, next(t, out, errorFor(string(b)))); got != c.want {
			t.Errorf("%s → %s, %s여야 함", b, got, c.want)
		}
	}
}

// 끝난 실행 레코드는 에이전트마다 keepFinished개만 남는다.
func TestEndPrunesOldRuns(t *testing.T) {
	m, out := newManager(t, "run-basic")
	for i := range keepFinished + 2 {
		m.end("mini", string(rune('a'+i)))
	}
	for _, want := range []string{"run/a", "run/b"} {
		var b protocol.StatusBody
		json.Unmarshal((<-out).Body, &b)
		if b.Op != protocol.OpClear || *b.Record.ID != want {
			t.Errorf("%+v, %s clear여야 함", b, want)
		}
	}
	if len(out) != 0 || len(m.finished["mini"]) != keepFinished {
		t.Errorf("남은 봉투 %d, 기록 %d", len(out), len(m.finished["mini"]))
	}
}
