package session

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/adapters/hermes/hermestest"
	"antee/connector/agent"
	"antee/connector/agent/agenttest"
	"antee/connector/protocol"
	"antee/connector/status"
	"antee/connector/store/sqlite"
	"antee/connector/summary"
)

// newManager는 가짜 Hermes(scenario 캡처 재생)에 붙은 관리자와, 내보낸 봉투를 받는 채널을 만든다.
func newManager(t *testing.T, scenario string) (*Manager, <-chan protocol.Envelope) {
	t.Helper()
	m, out, _ := newManagerIn(t, scenario, t.TempDir())
	return m, out
}

// newManagerIn은 dir에 킬 스위치 상태 파일(halted.json)과 가짜 hermes CLI(hermes, 부른 인자를 hermes.log에 남김)를 둔다.
func newManagerIn(t *testing.T, scenario, dir string) (*Manager, <-chan protocol.Envelope, *hermestest.Server) {
	t.Helper()
	bin := filepath.Join(dir, "hermes")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> "+filepath.Join(dir, "hermes.log")+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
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
	hd := hermes.NewDriver("mini", c, summary.Default(), time.Now)
	hd.Bin = bin
	db, err := sqlite.Open(filepath.Join(dir, "db", "connector.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := New(ctx, hubFunc(func(envs ...protocol.Envelope) error {
		mu.Lock()
		all = append(all, envs...)
		mu.Unlock()
		for _, e := range envs {
			out <- e
		}
		return nil
	}), db, map[string]agent.Driver{"mini": hd}, slog.New(slog.NewTextHandler(io.Discard, nil)), filepath.Join(dir, "halted.json"))
	hd.Breach = m.Halt
	t.Cleanup(func() { cancel(); m.Wait() })
	return m, out, srv
}

// hubFunc는 순번 없이 봉투만 받는 Hub다.
type hubFunc func(...protocol.Envelope) error

func (f hubFunc) Publish(envs ...protocol.Envelope) error { return f(envs...) }
func (f hubFunc) Seq() int64                              { return 7 }

func frame(id string, body any) protocol.Envelope {
	b, _ := json.Marshal(body)
	return protocol.Envelope{V: 1, ID: id, Ch: protocol.ChAntee, TS: time.Now().UTC().Format(time.RFC3339), Body: b}
}

func (m *Manager) send(f protocol.Envelope) error {
	var b struct{ Type string }
	json.Unmarshal(f.Body, &b)
	return m.Handlers()[b.Type]("dev-a", f, time.Now())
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

// haltRecord는 킬 스위치 레코드(id=halt)의 op 봉투다.
func haltRecord(op string) func(protocol.Envelope) bool {
	return func(e protocol.Envelope) bool {
		var b protocol.StatusBody
		return e.Ch == protocol.ChStatus && json.Unmarshal(e.Body, &b) == nil && b.Op == op &&
			b.Record != nil && b.Record.ID != nil && *b.Record.ID == status.HaltID
	}
}

func gatewayCalls(t *testing.T, dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "hermes.log"))
	return strings.TrimSpace(string(b))
}

// agent.halt → 게이트웨이 정지·halt 레코드·run.start 거절 → agent.resume → 게이트웨이 시작·레코드 지움·실행 가능.
func TestHaltAndResume(t *testing.T) {
	dir := t.TempDir()
	m, out, _ := newManagerIn(t, "run-basic", dir)
	m.send(frame("h", protocol.AgentHalt{Type: protocol.MsgAgentHalt}))
	next(t, out, haltRecord(protocol.OpUpsert))
	if _, err := os.Stat(filepath.Join(dir, "halted.json")); err != nil {
		t.Errorf("상태 파일: %v", err)
	}
	m.send(frame("h2", protocol.AgentHalt{Type: protocol.MsgAgentHalt})) // 이미 켜져 있으면 다시 내리지 않는다
	m.send(frame("f1", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}))
	if c := code(t, next(t, out, errorFor("f1"))); c != protocol.CodeHalted {
		t.Errorf("정지 중 run.start → %s", c)
	}
	m.send(frame("r", protocol.AgentResume{Type: protocol.MsgAgentResume}))
	next(t, out, haltRecord(protocol.OpClear))
	var h haltState
	if b, err := os.ReadFile(filepath.Join(dir, "halted.json")); err != nil || json.Unmarshal(b, &h) != nil || h.ResumedAt == "" || h.At == "" {
		t.Errorf("재개 뒤 상태 파일(정지 시각을 남기고 resumedAt): %+v, %v", h, err)
	}
	time.Sleep(time.Second) // 봉투 ts는 초 단위라, 정지와 같은 초에 보낸 메시지는 정지 전으로 본다
	if got := gatewayCalls(t, dir); got != "gateway stop\ngateway start" {
		t.Errorf("게이트웨이 호출 %q", got)
	}
	m.send(frame("f2", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}))
	next(t, out, record(protocol.StateDone))
	agenttest.CheckSchema(t, []protocol.Envelope{frame("a", protocol.AgentHalt{Type: protocol.MsgAgentHalt}), frame("b", protocol.AgentResume{Type: protocol.MsgAgentResume})})
}

// 상태 파일이 있으면(읽지 못해도) 정지 상태로 시작하고 게이트웨이를 다시 내린다.
func TestHaltSurvivesRestart(t *testing.T) {
	for _, body := range []string{`{"reason":"앱 밖 승인","at":"2026-12-18T00:00:00.000Z"}`, `깨짐`,
		`{"reason":"x","at":"2026-12-18T00:00:00.000Z","resumedAt":"깨짐"}`, `{"at":"2026-12-18T00:00:00.000Z","resumedAt":"2026-12-18T00:00:01.000Z"}`} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "halted.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		m, out, _ := newManagerIn(t, "run-basic", dir)
		next(t, out, haltRecord(protocol.OpUpsert))
		m.send(frame("f1", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}))
		if c := code(t, next(t, out, errorFor("f1"))); c != protocol.CodeHalted {
			t.Errorf("%s: run.start → %s", body, c)
		}
		if got := gatewayCalls(t, dir); got != "gateway stop" {
			t.Errorf("%s: 게이트웨이 호출 %q", body, got)
		}
	}
}

// 앱을 거치지 않은 승인(에이전트가 키를 읽어 스스로 승인)이 보이면 킬 스위치가 당겨진다.
func TestBreachHalts(t *testing.T) {
	dir := t.TempDir()
	m, out, srv := newManagerIn(t, "run-approval-once", dir)
	m.send(frame("f1", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}))
	var b protocol.StatusBody
	json.Unmarshal(next(t, out, record(protocol.StateBlocked)).Body, &b)
	srv.Bypass(b.Record.ApprovalID, true)
	json.Unmarshal(next(t, out, haltRecord(protocol.OpUpsert)).Body, &b)
	if !strings.Contains(b.Record.Msg, "앱을 거치지 않은") || b.Record.State != protocol.StateError {
		t.Errorf("halt 레코드 %+v", b.Record)
	}
	if got := gatewayCalls(t, dir); got != "gateway stop" {
		t.Errorf("게이트웨이 호출 %q", got)
	}
}

// 게이트웨이를 내리지 못하면 halt 레코드에 그렇게 적는다: 사용자가 멈췄다고 잘못 믿지 않게.
func TestHaltReportsFailure(t *testing.T) {
	dir := t.TempDir()
	m, out, _ := newManagerIn(t, "run-basic", dir)
	if err := os.WriteFile(filepath.Join(dir, "hermes"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	m.Halt("테스트")
	var b protocol.StatusBody
	json.Unmarshal(next(t, out, haltRecord(protocol.OpUpsert)).Body, &b)
	if !strings.Contains(b.Record.Msg, "정지 실패") {
		t.Errorf("msg %q", b.Record.Msg)
	}
}
