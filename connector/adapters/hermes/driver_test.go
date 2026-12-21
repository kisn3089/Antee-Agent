package hermes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/adapters/hermes/hermestest"
	"antee/connector/agent"
	"antee/connector/agent/agenttest"
	"antee/connector/protocol"
	"antee/connector/summary"
)

// pump은 Driver.Pump를 고루틴으로 돌리고, 봉투를 하나씩 받는 채널과 끝남 채널을 돌려준다.
// setup은 Pump 전에 Driver 필드(Breach·PromptTimeout)를 고친다.
func pump(t *testing.T, srv *hermestest.Server, scenario string, setup ...func(*hermes.Driver)) (*hermes.Driver, <-chan protocol.Envelope, <-chan struct{}) {
	t.Helper()
	return pumpCtx(t, ctx(t), srv, setup...)
}

func pumpCtx(t *testing.T, pctx context.Context, srv *hermestest.Server, setup ...func(*hermes.Driver)) (*hermes.Driver, <-chan protocol.Envelope, <-chan struct{}) {
	t.Helper()
	c, err := hermes.NewClient(srv.URL, hermestest.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	d := hermes.NewDriver("mini", c, summary.Default(), fixedNow)
	for _, f := range setup {
		f(d)
	}
	runID, err := d.Start(ctx(t), "s", "x")
	if err != nil || runID != srv.RunID {
		t.Fatalf("Start = %q, %v", runID, err)
	}
	out, done := make(chan protocol.Envelope, 1024), make(chan struct{})
	go func() {
		defer close(done)
		d.Pump(pctx, "s", runID, func(envs ...protocol.Envelope) {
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
	d, out, done := pump(t, srv, "run-approval-once", noBreach(t))
	rec := next(t, out, state(protocol.StateBlocked))
	if rec.AgentID != "mini" || rec.ID == nil || *rec.ID != "run/"+srv.RunID || rec.ApprovalID == "" {
		t.Fatalf("승인 대기 레코드 %+v", rec)
	}
	for _, c := range []struct {
		id, decision string
		want         error
	}{
		{rec.ApprovalID, "maybe", agent.ErrBadDecision}, // always 거절은 session의 공통 규칙(session_test)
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
	d, out, done := pump(t, srv, "run-clarify-tool", noBreach(t))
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

// fixture는 캡처 시나리오를 임시 폴더에 복사하며 edit로 고친다(없는 파일은 건너뜀).
func fixture(t *testing.T, sc string, edit func(name, body string) string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{".create.json", ".status.json", ".events.sse"} {
		b, err := os.ReadFile(filepath.Join("testdata", sc+f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sc+f), []byte(edit(f, string(b))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// 변환기가 앱에 띄우지 않는 요청(1 MiB 초과, 명령 없음)은 300초 기다리지 않고 바로 거절·건너뛰고 error로 알린다.
func TestDriverHiddenPrompts(t *testing.T) {
	const deny = `"command": "rm -rf /Users/Shared/antee-workspace/scratch/fixture-trash-deny"`
	question := `"question": "\uba54\ubaa8`
	for _, c := range []struct {
		name, sc, old, new, code, field, want string
	}{
		{"1 MiB 넘는 승인", "run-approval-deny", deny, `"command": "rm -rf /tmp/` + strings.Repeat("a", protocol.MaxBlockingRaw) + `"`, protocol.CodeApprovalHidden, "choice", "deny"},
		{"명령 없는 승인", "run-approval-deny", deny, `"command": ""`, protocol.CodeApprovalHidden, "choice", "deny"},
		{"1 MiB 넘는 질문", "run-clarify-tool", question, `"question": "` + strings.Repeat("a", protocol.MaxBlockingRaw) + `\uba54\ubaa8`, protocol.CodeClarifyHidden, "answer", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := fixture(t, c.sc, func(name, b string) string {
				if name == ".events.sse" {
					if !strings.Contains(b, c.old) {
						t.Fatalf("캡처에 %q 없음", c.old)
					}
					b = strings.Replace(b, c.old, c.new, 1)
				}
				return b
			})
			srv := hermestest.NewServer(t, dir, c.sc)
			_, out, done := pump(t, srv, c.sc)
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
			if blocked || notice.Code != c.code || sent[c.field] != c.want {
				t.Errorf("blocked=%v notice=%+v sent=%v", blocked, notice, sent)
			}
		})
	}
}

// 스트림이 종료 이벤트 없이 끊기고 실행 상태도 실패가 아니면 "에이전트 응답 없음"으로 닫는다.
func TestDriverStreamCut(t *testing.T) {
	const sc = "run-basic"
	dir := fixture(t, sc, func(name, b string) string {
		switch name {
		case ".events.sse":
			return b[:strings.Index(b, "id: 2\n")]
		case ".status.json":
			return strings.Replace(b, `"status": "completed"`, `"status": "running"`, 1)
		}
		return b
	})
	srv := hermestest.NewServer(t, dir, sc)
	_, out, done := pump(t, srv, sc)
	if rec := next(t, out, state(protocol.StateError)); rec.Msg != hermes.MsgUnavailable {
		t.Errorf("msg %q", rec.Msg)
	}
	wait(t, done)
}

// 커넥터 종료(ctx 취소)로 끊긴 실행은 error로 닫지 않는다: Hermes에서는 계속 돌고 있다.
func TestDriverShutdownLeavesRunOpen(t *testing.T) {
	srv := hermestest.NewServer(t, "testdata", "run-approval-once")
	pctx, cancel := context.WithCancel(ctx(t))
	_, out, done := pumpCtx(t, pctx, srv)
	next(t, out, state(protocol.StateBlocked))
	cancel()
	for e := range collect(out, done) {
		var b protocol.StatusBody
		if e.Ch == protocol.ChStatus && json.Unmarshal(e.Body, &b) == nil && b.Record.State == protocol.StateError {
			t.Errorf("종료 때 error로 닫음: %+v", b.Record)
		}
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

// noBreach는 커넥터가 답한 요청을 앱 밖 응답으로 오판하면 실패하게 한다.
func noBreach(t *testing.T) func(*hermes.Driver) {
	return func(d *hermes.Driver) { d.Breach = func(r string) { t.Errorf("오판한 Breach: %s", r) } }
}

// 커넥터가 답하지 않은 요청이 처리되면(같은 uid의 에이전트가 키로 스스로 승인) Breach를 부른다.
func TestDriverBreach(t *testing.T) {
	for _, c := range []struct {
		name      string
		release   bool   // true: settled가 온다. false: 스트림은 멈춘 채 커넥터 응답이 Duplicate
		duplicate string // hermestest.Server.Duplicate
		breach    bool
	}{
		{"앱 밖 응답 뒤 settled", true, "", true},
		{"앱 밖 응답 뒤 커넥터 응답 409", false, "", true},
		{"앱 밖 응답 뒤 커넥터 응답 already_resolved", false, "already_resolved", true},
		{"stale_generation은 침입 아님", false, "stale_generation", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := hermestest.NewServer(t, "testdata", "run-approval-once")
			srv.Duplicate = c.duplicate
			breaches := make(chan string, 4)
			d, out, _ := pump(t, srv, "run-approval-once", func(d *hermes.Driver) { d.Breach = func(r string) { breaches <- r } })
			rec := next(t, out, state(protocol.StateBlocked))
			srv.Bypass(rec.ApprovalID, c.release)
			if !c.release {
				if err := d.Approve(ctx(t), rec.ApprovalID, "once"); err == nil {
					t.Error("이미 처리된 요청에 Approve 성공")
				}
			}
			if !c.breach {
				select {
				case r := <-breaches:
					t.Errorf("오판한 Breach: %s", r)
				case <-time.After(100 * time.Millisecond):
				}
				return
			}
			select {
			case r := <-breaches:
				if !strings.Contains(r, rec.ApprovalID) {
					t.Errorf("reason %q에 요청 id 없음", r)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Breach를 부르지 않음")
			}
		})
	}
}

// 답이 없으면 Hermes 시간 초과(300초)보다 먼저 커넥터가 거절·건너뛴다. 이 settled는 앱 밖 응답이 아니다.
func TestDriverExpire(t *testing.T) {
	for _, c := range []struct{ sc, field, want string }{
		{"run-approval-once", "choice", "deny"},
		{"run-clarify-tool", "answer", ""},
	} {
		t.Run(c.sc, func(t *testing.T) {
			srv := hermestest.NewServer(t, "testdata", c.sc)
			_, _, done := pump(t, srv, c.sc, noBreach(t), func(d *hermes.Driver) { d.PromptTimeout = 10 * time.Millisecond })
			wait(t, done)
			var sent map[string]any
			json.Unmarshal(<-srv.Requests, &sent)
			if sent[c.field] != c.want {
				t.Errorf("보낸 본문 %v", sent)
			}
		})
	}
}

// Halt·Resume은 hermes CLI의 gateway stop·start를 부른다.
func TestDriverHaltResume(t *testing.T) {
	dir := t.TempDir()
	bin, log := filepath.Join(dir, "hermes"), filepath.Join(dir, "log")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	c, _ := hermes.NewClient("http://127.0.0.1:1", hermestest.Key, nil)
	d := hermes.NewDriver("mini", c, summary.Default(), fixedNow)
	if err := d.Halt(ctx(t)); err == nil {
		t.Error("Bin 없이 Halt가 성공함")
	}
	d.Bin = bin
	if err := d.Halt(ctx(t)); err != nil {
		t.Fatal(err)
	}
	if err := d.Resume(ctx(t)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(log); string(b) != "gateway stop\ngateway start\n" {
		t.Errorf("부른 명령 %q", b)
	}
}

// 사용자가 승인 대기 중에 실행을 취소하면 Hermes가 그 요청을 settled로 정리한다. 앱 밖 응답이 아니다.
func TestDriverCancelDuringApproval(t *testing.T) {
	const sc = "run-approval-once"
	dir := fixture(t, sc, func(_, b string) string { return b })
	stop, err := os.ReadFile(filepath.Join("testdata", "run-stop.stop-response.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sc+".stop-response.json"), stop, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := hermestest.NewServer(t, dir, sc)
	d, out, done := pump(t, srv, sc, noBreach(t))
	rec := next(t, out, state(protocol.StateBlocked))
	if err := d.Cancel(ctx(t), srv.RunID); err != nil {
		t.Fatal(err)
	}
	if err := d.Approve(ctx(t), rec.ApprovalID, "once"); !errors.Is(err, agent.ErrUnknownPrompt) {
		t.Errorf("취소한 실행의 승인 = %v", err)
	}
	srv.Bypass(rec.ApprovalID, true) // Hermes가 중단하며 내는 settled
	wait(t, done)
}

// Title은 캡처한 GET /api/sessions/{id} 응답(testdata/title.*)에서 session.title을 읽는다. 제목이 null인 세션은 캡처에
// 없어(Hermes가 실행 시작 때 임시 제목을 바로 씀) 캡처를 고쳐 만든다.
func TestDriverTitle(t *testing.T) {
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	titled := read("title.session.json")
	var sess struct {
		Session map[string]any `json:"session"`
	}
	if err := json.Unmarshal(titled, &sess); err != nil {
		t.Fatal(err)
	}
	id := sess.Session["id"].(string)
	sess.Session["title"] = nil
	untitled, _ := json.Marshal(sess)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Header.Get("Authorization") != "Bearer "+hermestest.Key || r.Method != http.MethodGet:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/api/sessions/"+id:
			w.Write(titled)
		case r.URL.Path == "/api/sessions/untitled":
			w.Write(untitled)
		case r.URL.Path == "/api/sessions/other404": // 경로가 없는 옛 Hermes 등
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error": {"code": "not_found", "message": "x"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write(read("title.unknown.json"))
		}
	}))
	t.Cleanup(srv.Close)
	driver := func(url string) agent.Driver {
		c, err := hermes.NewClient(url, hermestest.Key, nil)
		if err != nil {
			t.Fatal(err)
		}
		return hermes.NewDriver("mini", c, summary.Default(), fixedNow)
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	t.Cleanup(down.Close)
	agenttest.TitleSuite{Driver: driver(srv.URL), Titled: id, Want: "오늘 날씨 이야기 짧게 하기", Untitled: "untitled",
		Unknown: "AAAAAAAAAAAAAAAAAAAAAAAAAA", Down: driver(down.URL)}.Check(t)
	if _, err := driver(srv.URL).Title(context.Background(), "other404"); err == nil {
		t.Error("session_not_found가 아닌 404가 에러 없음")
	}
}
