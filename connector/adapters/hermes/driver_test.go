package hermes_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/adapters/hermes/hermestest"
	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/summary"
)

// pump은 Driver.Pump를 고루틴으로 돌리고, 봉투를 하나씩 받는 채널과 끝남 채널을 돌려준다.
func pump(t *testing.T, srv *hermestest.Server, scenario string) (*hermes.Driver, <-chan protocol.Envelope, <-chan struct{}) {
	t.Helper()
	c, err := hermes.NewClient(srv.URL, hermestest.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	d := hermes.NewDriver("mini", c, summary.Default(), fixedNow)
	runID, err := d.Start(ctx(t), "s", "x")
	if err != nil || runID != srv.RunID {
		t.Fatalf("Start = %q, %v", runID, err)
	}
	out, done := make(chan protocol.Envelope, 1024), make(chan struct{})
	go func() {
		defer close(done)
		d.Pump(ctx(t), "s", runID, func(envs ...protocol.Envelope) {
			for _, e := range envs {
				out <- e
			}
		})
	}()
	return d, out, done
}

// next는 조건에 맞는 상태 레코드가 올 때까지 기다린다.
func next(t *testing.T, out <-chan protocol.Envelope, ok func(protocol.StatusRecord) bool) protocol.StatusRecord {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-out:
			var b protocol.StatusBody
			if e.Ch == protocol.ChStatus && json.Unmarshal(e.Body, &b) == nil && b.Record != nil && ok(*b.Record) {
				return *b.Record
			}
		case <-timeout:
			t.Fatal("상태 레코드를 기다리다 시간 초과")
		}
	}
}

func state(s string) func(protocol.StatusRecord) bool {
	return func(r protocol.StatusRecord) bool { return r.State == s }
}

func wait(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Pump가 끝나지 않음")
	}
}

func TestDriverApproval(t *testing.T) {
	srv := hermestest.NewServer(t, "testdata", "run-approval-once")
	d, out, done := pump(t, srv, "run-approval-once")
	rec := next(t, out, state(protocol.StateBlocked))
	if rec.AgentID != "mini" || rec.ID == nil || *rec.ID != "run/"+srv.RunID || rec.ApprovalID == "" {
		t.Fatalf("승인 대기 레코드 %+v", rec)
	}
	for _, c := range []struct {
		id, decision string
		want         error
	}{
		{rec.ApprovalID, "always", agent.ErrBadDecision}, // 규칙 패턴 전체 영구 허용은 받지 않음
		{rec.ApprovalID, "maybe", agent.ErrBadDecision},
		{"nope", "once", agent.ErrUnknownPrompt},
	} {
		if err := d.Approve(ctx(t), c.id, c.decision); !errors.Is(err, c.want) {
			t.Errorf("Approve(%s, %s) = %v, %v여야 함", c.id, c.decision, err, c.want)
		}
	}
	if err := d.Clarify(ctx(t), rec.ApprovalID, "x"); !errors.Is(err, agent.ErrUnknownPrompt) {
		t.Errorf("승인 id로 Clarify = %v", err)
	}
	if err := d.Approve(ctx(t), rec.ApprovalID, "once"); err != nil {
		t.Fatal(err)
	}
	next(t, out, state(protocol.StateDone))
	wait(t, done)
	var sent map[string]any
	json.Unmarshal(<-srv.Requests, &sent)
	if sent["choice"] != "once" || sent["execution_generation"] != 1.0 {
		t.Errorf("Hermes에 보낸 본문 %v", sent)
	}
	if err := d.Approve(ctx(t), rec.ApprovalID, "once"); !errors.Is(err, agent.ErrUnknownPrompt) {
		t.Errorf("끝난 실행의 승인 = %v", err)
	}
}

func TestDriverClarify(t *testing.T) {
	srv := hermestest.NewServer(t, "testdata", "run-clarify-tool")
	d, out, done := pump(t, srv, "run-clarify-tool")
	rec := next(t, out, state(protocol.StateBlocked))
	if rec.Kind != protocol.KindQuestion || rec.ApprovalID == "" {
		t.Fatalf("되묻기 레코드 %+v", rec)
	}
	if err := d.Approve(ctx(t), rec.ApprovalID, "once"); !errors.Is(err, agent.ErrUnknownPrompt) {
		t.Errorf("되묻기 id로 Approve = %v", err)
	}
	if err := d.Clarify(ctx(t), rec.ApprovalID, "hello.md"); err != nil {
		t.Fatal(err)
	}
	next(t, out, state(protocol.StateDone))
	wait(t, done)
}

// 이벤트 스트림 없이 끝난 실패 실행: 상태 조회의 output으로 RUN_ERROR를 낸다.
func TestDriverFailedRun(t *testing.T) {
	srv := hermestest.NewServer(t, "testdata", "model-bogus")
	_, out, done := pump(t, srv, "model-bogus")
	rec := next(t, out, state(protocol.StateError))
	if !strings.Contains(rec.Msg, "not supported") {
		t.Errorf("error msg %q", rec.Msg)
	}
	wait(t, done)
}

func TestDriverCancel(t *testing.T) {
	srv := hermestest.NewServer(t, "testdata", "run-stop")
	d, out, done := pump(t, srv, "run-stop")
	next(t, out, state(protocol.StateWorking))
	if err := d.Cancel(ctx(t), srv.RunID); err != nil {
		t.Fatal(err)
	}
	next(t, out, state(protocol.StateIdle))
	wait(t, done)
}

// 1 MiB를 넘는 승인 요청은 앱에 띄우지 않으므로 300초 기다리지 않고 바로 deny하고 error로 알린다.
func TestDriverHiddenApprovalDenied(t *testing.T) {
	const sc = "run-approval-deny"
	dir := t.TempDir()
	for _, f := range []string{".create.json", ".status.json", ".events.sse"} {
		b, err := os.ReadFile(filepath.Join("testdata", sc+f))
		if err != nil {
			t.Fatal(err)
		}
		if f == ".events.sse" {
			big := `"command": "rm -rf /tmp/` + strings.Repeat("a", protocol.MaxBlockingRaw) + `"`
			b = []byte(strings.Replace(string(b), `"command": "rm -rf /Users/Shared/antee-workspace/scratch/fixture-trash-deny"`, big, 1))
		}
		if err := os.WriteFile(filepath.Join(dir, sc+f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv := hermestest.NewServer(t, dir, sc)
	_, out, done := pump(t, srv, sc)
	var notice protocol.Error
	var blocked bool
	for e := range collect(out, done) {
		var b protocol.StatusBody
		if e.Ch == protocol.ChStatus && json.Unmarshal(e.Body, &b) == nil && b.Record.State == protocol.StateBlocked {
			blocked = true
		}
		if e.Ch == protocol.ChAntee {
			json.Unmarshal(e.Body, &notice)
		}
	}
	var sent map[string]any
	json.Unmarshal(<-srv.Requests, &sent)
	if blocked || notice.Code != "approval_hidden" || sent["choice"] != "deny" {
		t.Errorf("blocked=%v notice=%+v sent=%v", blocked, notice, sent)
	}
}

// collect는 Pump가 끝날 때까지 받은 봉투를 모두 내놓는다.
func collect(out <-chan protocol.Envelope, done <-chan struct{}) <-chan protocol.Envelope {
	all := make(chan protocol.Envelope, 1024)
	go func() {
		defer close(all)
		for {
			select {
			case e := <-out:
				all <- e
			case <-done:
				for {
					select {
					case e := <-out:
						all <- e
					default:
						return
					}
				}
			}
		}
	}()
	return all
}
