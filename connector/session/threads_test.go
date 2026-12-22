package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/adapters/hermes/hermestest"
	"antee/connector/agent"
	"antee/connector/agent/agenttest"
	"antee/connector/protocol"
	"antee/connector/server"
	"antee/connector/soul"
	"antee/connector/store"
	"antee/connector/store/sqlite"
	"antee/connector/summary"
)

// rig는 앱이 보는 커넥터 전체다: HTTP 서버 + Hub + 수신함 + 세션 + SQLite. dir가 설정 폴더 역할을 한다.
type rig struct {
	t        *testing.T
	url      string
	m        *Manager
	soul     *Soul
	shutdown context.CancelFunc // 커넥터 수명 ctx 취소(SIGTERM)만. HTTP 서버는 그대로 둔다
}

func openStore(t *testing.T, dir string) *sqlite.SQLite {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(dir, "home", "connector.db"))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// newRig의 stop은 커넥터를 끈다(진행 중인 실행은 그대로 두고). st가 nil이면 dir의 SQLite.
func newRig(t *testing.T, dir string, d agent.Driver, wrap func(store.Store) store.Store) (*rig, func()) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	db := openStore(t, dir)
	var st store.Store = db
	if wrap != nil {
		st = wrap(db)
	}
	in, err := server.OpenInbox(filepath.Join(dir, "inbox.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	hub := server.NewHub(8 << 20)
	m := New(ctx, hub, st, map[string]agent.Driver{"mini": d, "other": otherDriver()}, log, filepath.Join(dir, "halted.json"))
	sl := NewSoul(m, []protocol.Agent{{ID: "mini", Kind: "hermes"}, {ID: "other", Kind: "hermes"}}, soul.Default(),
		&soul.AccessLog{Path: filepath.Join(dir, "access.jsonl")})
	handlers, queries := m.Handlers(), m.Queries()
	maps.Copy(handlers, sl.Handlers())
	maps.Copy(queries, sl.Queries())
	h, err := server.New(server.Config{
		Identify: func(r *http.Request) (string, error) { return "node-secret-id", nil },
		Hub:      hub, Inbox: in, Handlers: handlers, Queries: queries, Log: log,
		Snapshot: func(ctx context.Context) []any { return append(sl.Snapshot(), m.Snapshot(ctx)) },
		Agents:   sl.Agents, Volatile: sl.Volatile(),
		Welcome: protocol.Welcome{ConnectorVersion: "test", AGUI: protocol.AGUIVersion, Status: protocol.StatusVersion},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Start()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		srv.CloseClientConnections()
		srv.Close()
		m.Wait()
		db.Close()
		in.Close()
	}
	t.Cleanup(stop)
	return &rig{t, srv.URL, m, sl, cancel}, stop
}

// post는 프레임을 보내고 응답 코드와 응답 본문(body)을 돌려준다.
func (r *rig) post(id string, body any) (int, json.RawMessage) {
	r.t.Helper()
	f := frame(id, body)
	agenttest.CheckSchema(r.t, []protocol.Envelope{f})
	return r.raw(f)
}

func (r *rig) raw(f protocol.Envelope) (int, json.RawMessage) {
	r.t.Helper()
	resp, err := http.Post(r.url+"/v1/frames", "application/json", bytes.NewReader(encode(f)))
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if len(b) == 0 {
		return resp.StatusCode, nil
	}
	var env protocol.Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		r.t.Fatal(err)
	}
	agenttest.CheckSchema(r.t, []protocol.Envelope{env})
	return resp.StatusCode, env.Body
}

func (r *rig) start(id, thread, input string) {
	r.t.Helper()
	if code, body := r.post(id, protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", ThreadID: thread, Input: input}); code != 204 {
		r.t.Fatalf("run.start → %d %s", code, body)
	}
}

func (r *rig) threads(q protocol.ThreadList) protocol.ThreadListResult {
	r.t.Helper()
	q.Type = protocol.MsgThreadList
	return decodeReply[protocol.ThreadListResult](r, q)
}

// sides는 첫 쪽의 사이드 채팅이다. 기본 채팅은 TestMainThread가 본다.
func (r *rig) sides() []protocol.Thread {
	r.t.Helper()
	return slices.DeleteFunc(r.threads(protocol.ThreadList{}).Threads, func(th protocol.Thread) bool { return th.Main })
}

func (r *rig) messages(q protocol.ThreadMessages) protocol.ThreadMessagesResult {
	r.t.Helper()
	q.Type = protocol.MsgThreadMessages
	return decodeReply[protocol.ThreadMessagesResult](r, q)
}

func decodeReply[T any](r *rig, q any) (out T) {
	r.t.Helper()
	code, body := r.post("q", q)
	if code != 200 {
		r.t.Fatalf("%+v → %d %s", q, code, body)
	}
	if err := json.Unmarshal(body, &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// stream은 기기 하나의 SSE다. 스냅숏(welcome·상태·목록)은 확인하고 목록을 돌려준다.
func (r *rig) stream() (<-chan protocol.Envelope, protocol.Envelope) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	r.t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", r.url+"/v1/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	ch := make(chan protocol.Envelope, 4096)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		hermes.ReadSSE(resp.Body, func(f hermes.Frame) error {
			var env protocol.Envelope
			if err := json.Unmarshal([]byte(f.Data), &env); err != nil {
				return err
			}
			ch <- env
			return nil
		})
	}()
	var last protocol.Envelope
	for range 3 {
		last = <-ch
		agenttest.CheckSchema(r.t, []protocol.Envelope{last})
	}
	return ch, last
}

// until은 ok인 봉투까지 받은 것을 모두 돌려준다.
func until(t *testing.T, ch <-chan protocol.Envelope, ok func(protocol.Envelope) bool) (out []protocol.Envelope) {
	t.Helper()
	defer func() { agenttest.CheckSchema(t, out) }()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case env, open := <-ch:
			if !open {
				t.Fatal("스트림이 끝남")
			}
			out = append(out, env)
			if ok(env) {
				return out
			}
		case <-timeout:
			t.Fatal("봉투를 기다리다 시간 초과")
		}
	}
}

func bodyType(env protocol.Envelope) string {
	var b struct{ Type string }
	json.Unmarshal(env.Body, &b)
	return b.Type
}

func ofType(ty string) func(protocol.Envelope) bool {
	return func(env protocol.Envelope) bool { return bodyType(env) == ty }
}

// entry는 기록 메시지에서 테스트가 보는 값이다.
type entry struct {
	ID, Role, Content string
	ToolCalls         []protocol.ToolCall
	ActivityType      string
	Approval          protocol.ApprovalActivity
}

func entries(t *testing.T, r protocol.ThreadMessagesResult) (out []entry) {
	t.Helper()
	for _, raw := range r.Messages {
		var m struct {
			ID, Role, ActivityType string
			Content                json.RawMessage
			ToolCalls              []protocol.ToolCall
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		e := entry{ID: m.ID, Role: m.Role, ToolCalls: m.ToolCalls, ActivityType: m.ActivityType}
		if m.ActivityType == protocol.ActivityApproval {
			json.Unmarshal(m.Content, &e.Approval)
		} else {
			json.Unmarshal(m.Content, &e.Content)
		}
		out = append(out, e)
	}
	return out
}

func entryIDs(es []entry) (out []string) {
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

func hermesDriver(t *testing.T, scenario string) agent.Driver {
	t.Helper()
	srv := hermestest.NewServer(t, "../adapters/hermes/testdata", scenario)
	c, err := hermes.NewClient(srv.URL, hermestest.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	return hermes.NewDriver("mini", c, summary.Default(), time.Now)
}

// fakeDriver는 테스트가 봉투를 하나씩 넣는 에이전트다. 앱 세션 경계만 흉내 낸다.
type fakeDriver struct {
	agent.Driver // 쓰지 않는 메서드(Halt 등)를 부르면 nil이라 panic
	inputs       chan string
	events       chan []protocol.Envelope // 닫으면 실행 스트림이 끝남
	respond      func() error
	gate         chan struct{}               // nil이 아니면 Start가 닫힐 때까지 접수를 미룬다
	startErr     chan error                  // gate를 지난 뒤 Start ctx의 상태
	title        func(n int) (string, error) // n번째(0부터) 제목 읽기의 답. nil이면 "", nil
	titleCalls   chan string                 // nil이 아니면 Title이 받은 세션 id를 넣는다
	titleN       atomic.Int32                // 실행마다 retitle 고루틴이 따로 돈다
}

func newFake() *fakeDriver {
	return &fakeDriver{inputs: make(chan string, 16), events: make(chan []protocol.Envelope), respond: func() error { return nil }}
}

// otherDriver는 기다리는 요청이 하나도 없는 둘째 에이전트다.
func otherDriver() *fakeDriver {
	return &fakeDriver{respond: func() error { return agent.ErrUnknownPrompt }}
}

func (d *fakeDriver) Start(ctx context.Context, session, input string) (string, error) {
	d.inputs <- session + ": " + input
	if d.gate != nil {
		<-d.gate
		d.startErr <- ctx.Err()
	}
	return "run_1", nil
}

func (d *fakeDriver) Pump(ctx context.Context, _, _ string, emit func(...protocol.Envelope)) {
	for {
		select {
		case envs, ok := <-d.events:
			if !ok {
				return
			}
			emit(envs...)
		case <-ctx.Done():
			return
		}
	}
}
func (d *fakeDriver) Approve(context.Context, string, string) error { return d.respond() }
func (d *fakeDriver) Clarify(context.Context, string, string) error { return d.respond() }
func (d *fakeDriver) Cancel(context.Context, string) error          { return nil }
func (d *fakeDriver) Halt(context.Context) error                    { return nil }
func (d *fakeDriver) Resume(context.Context) error                  { return nil }
func (d *fakeDriver) Title(_ context.Context, session string) (string, error) {
	n := int(d.titleN.Add(1) - 1)
	select { // 가득 차도 막지 않는다: 상한을 넘는 읽기를 테스트가 실패로 보고 끝낼 수 있게
	case d.titleCalls <- session:
	default:
	}
	if d.title == nil {
		return "", nil
	}
	return d.title(n)
}

func agui(ev any) protocol.Envelope {
	env := protocol.NewEnvelope(protocol.ChAGUI, ev)
	env.AgentID, env.RunID = "mini", "run_1"
	return env
}

func record1(state, kind, approvalID string) protocol.Envelope {
	id := "run/run_1"
	env := protocol.NewEnvelope(protocol.ChStatus, protocol.StatusBody{Op: protocol.OpUpsert, Record: &protocol.StatusRecord{
		AgentID: "mini", ID: &id, State: state, Kind: kind, ApprovalID: approvalID, Msg: "물음", UpdatedAt: now()}})
	env.AgentID, env.RunID = "mini", "run_1"
	return env
}

// 성공 기준(ADR-030): 한 기기에서 보낸 메시지·응답·도구 줄을 두 기기가 같은 순서로 받고, 기록과 재시작 뒤 기록도 같다.
func TestTwoDevicesAndHistory(t *testing.T) {
	dir := t.TempDir()
	r, stop := newRig(t, dir, hermesDriver(t, "run-approval-once"), nil)
	a, _ := r.stream()
	b, list := r.stream()
	if strings.Count(string(list.Body), `"threadId"`) != 2 || strings.Count(string(list.Body), `"main":true`) != 2 {
		t.Errorf("첫 목록은 에이전트 둘의 기본 채팅뿐이어야 함: %s", list.Body)
	}
	r.start("msg-1", "", "첫 줄\n둘째 줄")
	blocked := until(t, a, record(protocol.StateBlocked))
	var st protocol.StatusBody
	json.Unmarshal(blocked[len(blocked)-1].Body, &st)
	if code, _ := r.post("ans", protocol.ApprovalRespond{Type: protocol.MsgApprovalRespond, ApprovalID: st.Record.ApprovalID, Decision: "once"}); code != 204 {
		t.Fatal(code)
	}
	// 상태 레코드는 저장을 기다리지 않아 같은 묶음의 이벤트보다 먼저 올 수 있다. 실행의 끝은 RUN_FINISHED로 본다.
	gotA := append(blocked, until(t, a, ofType(protocol.TypeRunFinished))...)
	gotB := until(t, b, ofType(protocol.TypeRunFinished))
	if !slices.EqualFunc(gotA, gotB, func(x, y protocol.Envelope) bool { return x.ID == y.ID }) {
		t.Error("두 기기가 받은 순서가 다름")
	}
	// thread.upserted → 사용자 메시지 에코 → (lastRunId) thread.upserted → RUN_STARTED (상태 레코드 빼고)
	var order []string
	for _, e := range gotA {
		if e.Ch != protocol.ChStatus && len(order) < 6 {
			order = append(order, bodyType(e))
		}
	}
	if want := []string{"thread.upserted", "TEXT_MESSAGE_START", "TEXT_MESSAGE_CONTENT", "TEXT_MESSAGE_END", "thread.upserted", "RUN_STARTED"}; !slices.Equal(order, want) {
		t.Errorf("순서 %v", order)
	}

	ths := r.sides()
	if len(ths) != 1 || ths[0].Title != "첫 줄 둘째 줄" || ths[0].TitleSource != "auto" || !strings.HasPrefix(ths[0].LastRunID, "run_") || ths[0].AgentID != "mini" {
		t.Fatalf("목록 %+v", ths)
	}
	tid := ths[0].ThreadID
	hist := r.messages(protocol.ThreadMessages{ThreadID: tid})
	es := entries(t, hist)
	// 스트림에서 메시지가 끝난 순서 = 기록 순서(승인 기록은 처음 요청한 자리)
	var live []string
	for _, env := range gotA {
		var e struct{ Type, MessageID, ToolCallID string }
		json.Unmarshal(env.Body, &e)
		id := ""
		switch e.Type {
		case protocol.TypeTextMessageEnd, protocol.TypeActivitySnapshot:
			id = e.MessageID
		case protocol.TypeToolCallStart:
			id = e.ToolCallID + ".call"
		}
		if id != "" && !slices.Contains(live, id) {
			live = append(live, id)
		}
	}
	if got := entryIDs(es); !slices.Equal(got, live) || len(got) < 5 {
		t.Errorf("기록 순서\n got  %v\n live %v", got, live)
	}
	if es[0].ID != "msg-1" || es[0].Role != "user" || es[0].Content != "첫 줄\n둘째 줄" {
		t.Errorf("사용자 메시지 %+v", es[0])
	}
	i := slices.IndexFunc(es, func(e entry) bool { return e.ActivityType == protocol.ActivityApproval })
	if i < 0 || es[i].Approval.Outcome != "answered" || es[i].Approval.Decision != "once" || es[i].Approval.AnsweredAt == "" || es[i].Approval.Answer != nil {
		t.Errorf("승인 기록 %+v", es)
	}
	stop()

	// 승인한 명령 원문("rm -rf …")과 Hermes 키는 DB 파일 어디에도 없다. 실시간 이벤트에는 원문이 있어야 한다(승인 시트).
	if !strings.Contains(string(encode(gotA)), "rm -rf") {
		t.Error("캡처에 명령 원문이 없어 아래 검사가 무의미함")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "home", "connector.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"rm -rf", "rm -r", hermestest.Key} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("DB 파일에 %q가 있음", secret)
		}
	}

	r, _ = newRig(t, dir, newFake(), nil)
	again := r.messages(protocol.ThreadMessages{ThreadID: tid})
	if !slices.EqualFunc(hist.Messages, again.Messages, func(x, y json.RawMessage) bool { return bytes.Equal(x, y) }) || again.Seq <= hist.Seq {
		t.Errorf("재시작 뒤 기록이 다름\n%s\n%s", hist.Messages, again.Messages)
	}
	if _, list := r.stream(); !strings.Contains(string(list.Body), tid) {
		t.Errorf("재연결 스냅숏에 대화가 없음: %s", list.Body)
	}
}

// 같은 run.start를 다시 처리해도(수신함 재처리) 대화와 메시지는 하나다.
func TestReplayDoesNotDuplicate(t *testing.T) {
	dir := t.TempDir()
	r, stop := newRig(t, dir, newFake(), nil)
	f := frame("msg-1", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "안녕"})
	d := r.m.drivers["mini"].(*fakeDriver)
	for range 2 { // 처리기를 직접 불러 수신함의 중복 검사를 건너뛴다
		if err := r.m.Handlers()[protocol.MsgRunStart]("dev", f, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if len(d.inputs) != 1 {
		t.Errorf("같은 입력으로 실행 %d번", len(d.inputs))
	}
	stop()
	// Done을 적기 전에 죽은 것처럼 수신함에 프레임만 남긴다. 다시 시작하면 같은 기기 id로 재처리하지만 실행은 이미 있다.
	if err := os.WriteFile(filepath.Join(dir, "inbox.jsonl"), append(encode(map[string]any{"device": "dev", "frame": f}), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := newFake()
	r, _ = newRig(t, dir, fake, nil) // server.New가 남은 프레임을 처리한 뒤 돌아온다
	if len(fake.inputs) != 0 {
		t.Errorf("재처리가 실행을 또 시작함: %s", <-fake.inputs)
	}
	ths := r.sides()
	if len(ths) != 1 {
		t.Fatalf("대화 %d개", len(ths))
	}
	if n := len(r.messages(protocol.ThreadMessages{ThreadID: ths[0].ThreadID}).Messages); n != 1 {
		t.Errorf("메시지 %d개", n)
	}
	if strings.Contains(ths[0].ThreadID, "dev") || inputKey("dev", "msg-1") == inputKey("dev2", "msg-1") {
		t.Errorf("threadId %s", ths[0].ThreadID)
	}
}

// 종료 신호(SIGTERM) 뒤 온 run.start는 204로 잃지 않고 500으로 남아, 다시 시작하면 실행된다.
func TestShutdownKeepsFrame(t *testing.T) {
	dir := t.TempDir()
	d := newFake()
	r, stop := newRig(t, dir, d, nil)
	r.shutdown()
	f := frame("late", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", ThreadID: "t", Input: "꺼지는 중"})
	if code, body := r.raw(f); code != 500 || len(d.inputs) != 0 {
		t.Fatalf("종료 중 run.start → %d %s, 실행 %d번", code, body, len(d.inputs))
	}
	stop()
	fake := newFake()
	newRig(t, dir, fake, nil)
	select {
	case got := <-fake.inputs:
		if got != "t: 꺼지는 중" {
			t.Errorf("실행 %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("다시 시작한 뒤 실행되지 않음")
	}
}

// slowStore는 gate가 닫힐 때까지 승인 기록 저장을 붙잡는다.
type slowStore struct {
	store.Store
	gate chan struct{}
}

func (s *slowStore) SaveApproval(ctx context.Context, a store.Approval) error {
	<-s.gate
	return s.Store.SaveApproval(ctx, a)
}

// 저장이 느려도 승인 요청(blocked 레코드)은 저장을 기다리지 않고 먼저 나간다. 기록은 저장 뒤에 나간다.
func TestStatusBeforeSlowSave(t *testing.T) {
	d := newFake()
	slow := &slowStore{gate: make(chan struct{})}
	r, _ := newRig(t, t.TempDir(), d, func(s store.Store) store.Store { slow.Store = s; return slow })
	var once sync.Once
	open := func() { once.Do(func() { close(slow.gate) }) }
	t.Cleanup(open) // 회귀로 아래에서 멈춰도 정리(stop)가 저장을 기다리며 멈추지 않게: 이 정리가 stop보다 먼저 돈다
	ch, _ := r.stream()
	r.start("m", "t", "x")
	go func() { d.events <- []protocol.Envelope{record1(protocol.StateBlocked, protocol.KindPermission, "p1")} }()
	for _, env := range until(t, ch, record(protocol.StateBlocked)) {
		if bodyType(env) == protocol.TypeActivitySnapshot {
			t.Error("저장 전에 승인 기록이 나감")
		}
	}
	open()
	until(t, ch, ofType(protocol.TypeActivitySnapshot))
}

// 요청 둘을 기다릴 때 풀린 요청(working의 approvalId)만 닫고, 나머지는 실행이 끝날 때 닫는다.
func TestSettleOnlyResolvedPrompt(t *testing.T) {
	d := newFake()
	r, _ := newRig(t, t.TempDir(), d, nil)
	ch, _ := r.stream()
	r.start("m", "t", "x")
	settled := record1(protocol.StateWorking, "", "")
	var b protocol.StatusBody
	json.Unmarshal(settled.Body, &b)
	b.Record.ApprovalID = "p1"
	settled.Body = encode(b)
	d.events <- []protocol.Envelope{record1(protocol.StateBlocked, protocol.KindPermission, "p1"), record1(protocol.StateBlocked, protocol.KindQuestion, "p2")}
	d.events <- []protocol.Envelope{settled}
	until(t, ch, func(e protocol.Envelope) bool {
		return bodyType(e) == protocol.TypeActivitySnapshot && strings.Contains(string(e.Body), "expired")
	})
	outcomes := func() (out []string) {
		for _, e := range entries(t, r.messages(protocol.ThreadMessages{ThreadID: "t"})) {
			if e.ActivityType == protocol.ActivityApproval {
				out = append(out, e.Approval.ApprovalID+" "+e.Approval.Outcome)
			}
		}
		return out
	}
	if got := outcomes(); !slices.Equal(got, []string{"p1 expired", "p2 pending"}) {
		t.Errorf("풀린 뒤 %v", got)
	}
	d.events <- []protocol.Envelope{agui(protocol.RunFinished{Type: protocol.TypeRunFinished, ThreadID: "t", RunID: "run_1"})}
	until(t, ch, ofType(protocol.TypeRunFinished))
	if got := outcomes(); !slices.Equal(got, []string{"p1 expired", "p2 cancelled"}) {
		t.Errorf("끝난 뒤 %v", got)
	}
}

func TestApprovalLifecycle(t *testing.T) {
	settled := record1(protocol.StateWorking, "", "")
	done := agui(protocol.RunFinished{Type: protocol.TypeRunFinished, ThreadID: "t", RunID: "run_1"})
	respond := func(r *rig, decision string) {
		r.post("ans-"+decision, protocol.ApprovalRespond{Type: protocol.MsgApprovalRespond, ApprovalID: "p1", Decision: decision})
	}
	for name, c := range map[string]struct {
		kind string
		act  func(*rig, *fakeDriver)
		want protocol.ApprovalActivity
	}{
		"승인": {protocol.KindPermission, func(r *rig, d *fakeDriver) {
			respond(r, "deny")
			respond(r, "once") // 늦은 기기의 답은 기록을 바꾸지 않는다
			d.events <- []protocol.Envelope{settled}
		}, protocol.ApprovalActivity{Outcome: "answered", Decision: "deny"}},
		"되묻기 건너뛰기": {protocol.KindQuestion, func(r *rig, d *fakeDriver) {
			r.post("ans", protocol.ClarifyRespond{Type: protocol.MsgClarifyRespond, ApprovalID: "p1"})
			d.events <- []protocol.Envelope{settled}
		}, protocol.ApprovalActivity{Outcome: "answered", Answer: new("")}},
		"풀림이 응답보다 먼저 옴": {protocol.KindPermission, func(r *rig, d *fakeDriver) {
			in, out := make(chan struct{}), make(chan struct{})
			d.respond = func() error { close(in); <-out; return nil }
			go respond(r, "once")
			<-in
			d.events <- []protocol.Envelope{settled}
			close(out)
		}, protocol.ApprovalActivity{Outcome: "answered", Decision: "once"}},
		"앱 밖 응답": {protocol.KindPermission, func(r *rig, d *fakeDriver) {
			d.respond = func() error { return agent.ErrUnknownPrompt }
			respond(r, "once")
			d.events <- []protocol.Envelope{settled}
		}, protocol.ApprovalActivity{Outcome: "expired"}},
		"시간 초과": {protocol.KindPermission, func(r *rig, d *fakeDriver) {
			d.events <- []protocol.Envelope{settled}
		}, protocol.ApprovalActivity{Outcome: "expired"}},
		"중단": {protocol.KindPermission, func(r *rig, d *fakeDriver) {
			r.post("c", protocol.RunCancel{Type: protocol.MsgRunCancel, RunID: "run_1"})
			d.events <- []protocol.Envelope{settled}
		}, protocol.ApprovalActivity{Outcome: "cancelled"}},
		"실행이 먼저 끝남": {protocol.KindPermission, func(*rig, *fakeDriver) {}, protocol.ApprovalActivity{Outcome: "cancelled"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := newFake()
			r, _ := newRig(t, t.TempDir(), d, nil)
			ch, _ := r.stream()
			r.start("m", "t", "x")
			d.events <- []protocol.Envelope{record1(protocol.StateBlocked, c.kind, "p1")}
			last := func(envs []protocol.Envelope) protocol.Envelope { return envs[len(envs)-1] }
			var ev protocol.ActivitySnapshot
			json.Unmarshal(last(until(t, ch, ofType(protocol.TypeActivitySnapshot))).Body, &ev)
			if !strings.Contains(string(ev.Content), `"pending"`) || ev.MessageID != "p1.approval" {
				t.Fatalf("요청 기록 %+v", ev)
			}
			c.act(r, d)
			d.events <- []protocol.Envelope{done}
			// 닫힌 기록은 RUN_FINISHED보다 먼저 나간다.
			for _, env := range until(t, ch, ofType(protocol.TypeRunFinished)) {
				if bodyType(env) == protocol.TypeActivitySnapshot {
					json.Unmarshal(env.Body, &ev)
				}
			}
			var live protocol.ApprovalActivity
			json.Unmarshal(ev.Content, &live)
			got := entries(t, r.messages(protocol.ThreadMessages{ThreadID: "t"}))[1].Approval
			for _, a := range []protocol.ApprovalActivity{live, got} {
				if a.Outcome != c.want.Outcome || a.Decision != c.want.Decision || (a.Answer == nil) != (c.want.Answer == nil) ||
					a.Kind != c.kind || a.Msg != "물음" || (a.AnsweredAt != "") != (a.Outcome == "answered") {
					t.Errorf("%+v, want %+v", a, c.want)
				}
			}
		})
	}
	t.Run("재시작", func(t *testing.T) {
		dir := t.TempDir()
		d := newFake()
		r, stop := newRig(t, dir, d, nil)
		ch, _ := r.stream()
		r.start("m", "t", "x")
		d.events <- []protocol.Envelope{record1(protocol.StateBlocked, protocol.KindPermission, "p1")}
		until(t, ch, ofType(protocol.TypeActivitySnapshot))
		stop()
		r, _ = newRig(t, dir, newFake(), nil)
		if got := entries(t, r.messages(protocol.ThreadMessages{ThreadID: "t"}))[1].Approval; got.Outcome != "expired" {
			t.Errorf("%+v", got)
		}
	})
}

// 실패로 끝난 실행의 열린 글과 실행 결과도 남고, 원문이 든 값(rawEvent·모르는 활동·CUSTOM)은 남지 않는다.
func TestRecorderStoresOnlySafeParts(t *testing.T) {
	d := newFake()
	r, _ := newRig(t, t.TempDir(), d, nil)
	ch, _ := r.stream()
	r.start("m", "t", "x")
	raw := protocol.Base{Timestamp: 1, RawEvent: json.RawMessage(`{"preview":"SECRET"}`)}
	d.events <- []protocol.Envelope{
		agui(protocol.ToolCallStart{Type: protocol.TypeToolCallStart, ToolCallID: "c1", ToolCallName: "terminal", Base: raw}),
		agui(protocol.ActivitySnapshot{Type: protocol.TypeActivitySnapshot, MessageID: "x", ActivityType: "모름", Content: json.RawMessage(`{"a":"SECRET"}`)}),
		agui(protocol.Custom{Type: protocol.TypeCustom, Name: "hermes.approval.request", Value: json.RawMessage(`{"command":"SECRET"}`)}),
		agui(protocol.TextMessageStart{Type: protocol.TypeTextMessageStart, MessageID: "run_1.m1"}),
		agui(protocol.TextMessageContent{Type: protocol.TypeTextMessageContent, MessageID: "run_1.m1", Delta: "쓰다"}),
		agui(protocol.TextMessageContent{Type: protocol.TypeTextMessageContent, MessageID: "run_1.m1", Delta: " 만 글"}),
		agui(protocol.RunError{Type: protocol.TypeRunError, Message: "끊김"}),
	}
	until(t, ch, ofType(protocol.TypeRunError))
	until(t, ch, ofType(protocol.MsgThreadUpserted))
	got := r.messages(protocol.ThreadMessages{ThreadID: "t"})
	es := entries(t, got)
	if !slices.Equal(entryIDs(es), []string{"m", "c1.call", "run_1.m1"}) || es[2].Content != "쓰다 만 글" || es[1].ToolCalls[0].Function.Name != "terminal" {
		t.Errorf("기록 %+v", es)
	}
	if strings.Contains(string(encode(got)), "SECRET") {
		t.Errorf("원문이 남음: %s", encode(got))
	}
	if run, err := r.m.store.Run(t.Context(), "run_1"); err != nil || run.Outcome != "error" || run.Error != "끊김" || run.StartedAt.IsZero() || run.EndedAt.IsZero() {
		t.Errorf("실행 %+v, %v", run, err)
	}
	if th := r.sides()[0]; th.Preview != "쓰다 만 글" {
		t.Errorf("미리보기 %q", th.Preview)
	}
}

func TestThreadUpdateAndPaging(t *testing.T) {
	r, _ := newRig(t, t.TempDir(), newFake(), nil)
	ch, _ := r.stream()
	for _, id := range []string{"1", "2", "3"} {
		r.start(id, "t", "글 "+id)
	}
	r.start("4", "t2", strings.Repeat("가", 200))
	one := 1
	var got []string
	q := protocol.ThreadMessages{ThreadID: "t", Limit: &one}
	for i := 0; ; i++ {
		p := r.messages(q)
		got = append(entryIDs(entries(t, p)), got...)
		if i == 0 {
			r.start("late", "t", "쪽을 넘기는 사이 온 메시지")
		}
		if q.Before = p.NextBefore; q.Before == "" {
			break
		}
	}
	if !slices.Equal(got, []string{"1", "2", "3"}) {
		t.Errorf("기록 %v", got)
	}
	p := r.threads(protocol.ThreadList{AgentID: "mini", Limit: &one})
	if len(p.Threads) != 1 || !p.Threads[0].Main {
		t.Errorf("첫 줄이 기본 채팅이 아님 %+v", p)
	}
	p = r.threads(protocol.ThreadList{AgentID: "mini", Limit: &one, Before: p.NextBefore})
	p2 := r.threads(protocol.ThreadList{AgentID: "mini", Limit: &one, Before: p.NextBefore})
	if len(p.Threads) != 1 || len(p2.Threads) != 1 || p.Threads[0].ThreadID != "t" || p2.Threads[0].ThreadID != "t2" || p2.NextBefore != "" {
		t.Errorf("목록 쪽 %+v %+v", p, p2)
	}
	if th := p2.Threads[0]; len([]rune(th.Title)) != 40 || len([]rune(th.Preview)) != 80 {
		t.Errorf("자른 제목 %q, 미리보기 %q", th.Title, th.Preview)
	}

	title, yes := "새 제목", true
	if code, _ := r.post("u", protocol.ThreadUpdate{Type: protocol.MsgThreadUpdate, ThreadID: "t", Title: &title, Archived: &yes}); code != 204 {
		t.Fatal(code)
	}
	var up protocol.ThreadUpserted
	envs := until(t, ch, func(e protocol.Envelope) bool {
		return bodyType(e) == protocol.MsgThreadUpserted && json.Unmarshal(e.Body, &up) == nil && up.Thread.Archived
	})
	if up.Thread.Title != title || up.Thread.TitleSource != "user" || len(envs) == 0 {
		t.Errorf("%+v", up)
	}
	if l := r.sides(); len(l) != 1 || l[0].ThreadID != "t2" {
		t.Errorf("보관한 대화가 목록에 남음 %+v", l)
	}
	if l := r.threads(protocol.ThreadList{Archived: &yes}).Threads; len(l) != 1 || l[0] != up.Thread {
		t.Errorf("보관함 %+v", l)
	}
}

// 기본 채팅: 에이전트마다 하나, 재시작해도 같은 대화, 명시한 threadId로만 이어 쓰고, 보관할 수 없다.
func TestMainThread(t *testing.T) {
	dir := t.TempDir()
	r, stop := newRig(t, dir, newFake(), nil)
	before := r.threads(protocol.ThreadList{}).Threads
	stop()
	d := newFake()
	r, _ = newRig(t, dir, d, nil)
	after := r.threads(protocol.ThreadList{}).Threads
	if len(after) != 2 || after[0].AgentID == after[1].AgentID || !after[0].Main || !after[1].Main || !slices.Equal(before, after) {
		t.Fatalf("재시작 전 %+v\n재시작 뒤 %+v", before, after)
	}
	i := slices.IndexFunc(after, func(th protocol.Thread) bool { return th.AgentID == "mini" })
	id := after[i].ThreadID
	if got := r.messages(protocol.ThreadMessages{ThreadID: id}); len(got.Messages) != 0 {
		t.Errorf("빈 기본 채팅의 기록 %s", got.Messages)
	}
	ch, _ := r.stream()
	r.start("m1", id, "기본에게")
	if got := <-d.inputs; got != id+": 기본에게" {
		t.Errorf("세션 %q", got)
	}
	r.start("m2", "", "새 대화로")
	if s := r.sides(); len(s) != 1 || s[0].ThreadID == id || s[0].Title != "새 대화로" {
		t.Errorf("threadId 없는 run.start는 사이드 채팅이어야 함 %+v", s)
	}
	yes := true
	if code, _ := r.post("arch", protocol.ThreadUpdate{Type: protocol.MsgThreadUpdate, ThreadID: id, Archived: &yes}); code != 204 {
		t.Fatal(code)
	}
	envs := until(t, ch, errorFor("arch"))
	if last := envs[len(envs)-1]; !errorCode(last, protocol.CodeInvalidBody) || !strings.Contains(string(last.Body), "기본 채팅") {
		t.Errorf("보관 거절 %s", last.Body)
	}
	th := r.threads(protocol.ThreadList{AgentID: "mini"}).Threads[0]
	if !th.Main || th.ThreadID != id || th.Title != "기본 채팅" || th.Preview != "기본에게" || th.Archived {
		t.Errorf("기본 채팅 %+v", th)
	}
}

func TestInvalidInput(t *testing.T) {
	r, _ := newRig(t, t.TempDir(), newFake(), nil)
	ch, _ := r.stream()
	r.start("m", "t", "x")
	for body, want := range map[string]struct {
		status int
		code   string
	}{
		`{"type":"thread.list","limit":0}`:                                                                {400, protocol.CodeInvalidBody},
		`{"type":"thread.list","limit":101}`:                                                              {400, protocol.CodeInvalidBody},
		`{"type":"thread.list","before":"!"}`:                                                             {400, protocol.CodeInvalidBody},
		`{"type":"thread.list","extra":1}`:                                                                {400, protocol.CodeInvalidBody},
		`{"type":"thread.messages"}`:                                                                      {400, protocol.CodeInvalidBody},
		`{"type":"thread.messages","threadId":"t","before":"zz"}`:                                         {400, protocol.CodeInvalidBody},
		`{"type":"thread.messages","threadId":"없음"}`:                                                      {404, protocol.CodeUnknownThread},
		`{"type":"thread.update","threadId":"t"}`:                                                         {204, protocol.CodeInvalidBody},
		`{"type":"thread.update","threadId":"t","title":""}`:                                              {204, protocol.CodeInvalidBody},
		`{"type":"thread.update","threadId":"t","title":"  "}`:                                            {204, protocol.CodeInvalidBody},
		`{"type":"thread.update","threadId":"t","title":"a\nb"}`:                                          {204, protocol.CodeInvalidBody},
		`{"type":"thread.update","title":"a"}`:                                                            {204, protocol.CodeInvalidBody},
		`{"type":"thread.update","threadId":"없음","archived":true}`:                                        {204, protocol.CodeUnknownThread},
		`{"type":"run.start","agentId":"other","threadId":"t","input":"x"}`:                               {204, protocol.CodeInvalidBody},
		`{"type":"thread.update","threadId":"t","title":"` + strings.Repeat("가", 101) + `"}`:              {204, protocol.CodeInvalidBody},
		`{"type":"run.start","agentId":"mini","threadId":"` + strings.Repeat("x", 129) + `","input":"x"}`: {204, protocol.CodeInvalidBody},
	} {
		f := protocol.Envelope{V: 1, ID: body, Ch: protocol.ChAntee, TS: "2026-12-21T00:00:00Z", Body: json.RawMessage(body)}
		status, reply := r.raw(f)
		if status == 204 { // 처리 실패는 스트림의 error로 온다(§6)
			envs := until(t, ch, errorFor(body))
			reply = envs[len(envs)-1].Body
		}
		var e protocol.Error
		json.Unmarshal(reply, &e)
		if status != want.status || e.Code != want.code || e.RequestID != body {
			t.Errorf("%s → %d %+v, want %+v", body, status, e, want)
		}
	}
	if th := r.sides()[0]; th.Title != "x" || th.TitleSource != "auto" {
		t.Errorf("거절한 요청이 대화를 바꿈 %+v", th)
	}
}

// brokenStore는 켜져 있는 동안 모든 쓰기와 목록 읽기가 실패하는 저장소다(디스크 가득).
type brokenStore struct {
	store.Store
	broken bool
}

var errDisk = errors.New("디스크 가득")

func (s *brokenStore) AppendMessage(ctx context.Context, m store.Message) (bool, error) {
	if s.broken {
		return false, errDisk
	}
	return s.Store.AppendMessage(ctx, m)
}

func (s *brokenStore) UpdateThread(ctx context.Context, id string, p store.ThreadPatch) (store.Thread, error) {
	if s.broken {
		return store.Thread{}, errDisk
	}
	return s.Store.UpdateThread(ctx, id, p)
}

func (s *brokenStore) Threads(ctx context.Context, q store.ThreadQuery) (store.ThreadPage, error) {
	if s.broken {
		return store.ThreadPage{}, errDisk
	}
	return s.Store.Threads(ctx, q)
}

// 저장하지 못한 사용자 메시지에는 2xx도 에코도 없고 실행도 시작하지 않는다. 다시 보내면 한 번만 처리한다.
// 실행 도중의 저장 실패는 실시간 전송을 막지 않고 store_failed를 한 번 알린다.
func TestStoreFailure(t *testing.T) {
	d := newFake()
	bs := &brokenStore{broken: true}
	r, _ := newRig(t, t.TempDir(), d, func(s store.Store) store.Store { bs.Store = s; return bs })
	ch, list := r.stream()
	if !errorCode(list, protocol.CodeStoreFailed) {
		t.Errorf("목록을 못 읽은 스냅숏 %s", list.Body)
	}
	title := "제목"
	for id, body := range map[string]any{
		"m": protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", ThreadID: "t", Input: "x"},
		"u": protocol.ThreadUpdate{Type: protocol.MsgThreadUpdate, ThreadID: "t", Title: &title},
		"l": protocol.ThreadList{Type: protocol.MsgThreadList},
	} {
		if code, reply := r.post(id, body); code != 500 || !strings.Contains(string(reply), protocol.CodeStoreFailed) {
			t.Errorf("%s → %d %s", id, code, reply)
		}
	}
	if len(d.inputs) != 0 || len(ch) != 0 {
		t.Errorf("저장하지 못했는데 실행 %d번, 이벤트 %d개", len(d.inputs), len(ch))
	}
	bs.broken = false
	r.start("m", "t", "x") // 앱 큐가 같은 id로 다시 보냄
	r.start("m", "t", "x")
	if got := <-d.inputs; got != "t: x" || len(d.inputs) != 0 {
		t.Errorf("실행 %q, 남은 %d", got, len(d.inputs))
	}
	until(t, ch, ofType(protocol.TypeTextMessageEnd))
	bs.broken = true
	call := func(id string) protocol.Envelope {
		return agui(protocol.ToolCallStart{Type: protocol.TypeToolCallStart, ToolCallID: id, ToolCallName: "x"})
	}
	d.events <- []protocol.Envelope{call("a"), call("b")}
	d.events <- []protocol.Envelope{call("c"), agui(protocol.RunFinished{Type: protocol.TypeRunFinished, ThreadID: "t", RunID: "run_1"})}
	failed, calls := 0, 0
	for _, env := range until(t, ch, ofType(protocol.TypeRunFinished)) {
		if errorCode(env, protocol.CodeStoreFailed) {
			failed++
			if env.ThreadID != "t" || env.RunID != "run_1" {
				t.Errorf("어느 대화인지 없음 %+v", env)
			}
		} else if bodyType(env) == protocol.TypeToolCallStart {
			calls++
		}
	}
	if failed != 1 || calls != 3 {
		t.Errorf("store_failed %d번, 도구 %d개", failed, calls)
	}
}

// 종료 신호가 와도 접수 중인 실행 시작 요청은 자르지 않고 Wait가 끝나길 기다린다. Wait 뒤 온 run.start는 처리하지 않는다.
func TestWaitWaitsForStart(t *testing.T) {
	d := newFake()
	d.gate, d.startErr = make(chan struct{}), make(chan error, 1)
	r, _ := newRig(t, t.TempDir(), d, nil)
	done := make(chan error, 1)
	go func() {
		done <- r.m.Handlers()[protocol.MsgRunStart]("dev", frame("m", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}), time.Now())
	}()
	<-d.inputs // Start 안
	r.shutdown()
	waited := make(chan struct{})
	go func() { r.m.Wait(); close(waited) }()
	select {
	case <-waited:
		t.Fatal("Wait가 진행 중인 실행 시작을 기다리지 않음")
	case <-time.After(200 * time.Millisecond):
	}
	close(d.gate)
	<-waited
	if err := <-d.startErr; err != nil {
		t.Errorf("종료 신호가 실행 시작 요청을 자름: %v", err)
	}
	if err := <-done; err != nil {
		t.Errorf("접수한 run.start → %v", err)
	}
	if err := r.m.Handlers()[protocol.MsgRunStart]("dev", frame("m2", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}), time.Now()); !errors.Is(err, errClosing) || len(d.inputs) != 0 {
		t.Errorf("Wait 뒤 run.start → %v, 실행 %d번", err, len(d.inputs))
	}
}

// 정지 → 재개 뒤에도 정지 전에 보낸(봉투 ts) 것이나 받은(수신함) run.start는 실행하지 않는다. 재시작해도 같다.
func TestNoRunFromBeforeHalt(t *testing.T) {
	dir := t.TempDir()
	d := newFake()
	bs := &brokenStore{broken: true}
	r, stop := newRig(t, dir, d, func(s store.Store) store.Store { bs.Store = s; return bs })
	ch, _ := r.stream()
	future := frame("fast-clock", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "정지 전 받음"})
	future.TS = time.Now().Add(time.Hour).UTC().Format(time.RFC3339) // 기기 시계가 빨라도 받은 시각으로 막는다
	if code, _ := r.raw(future); code != 500 {
		t.Fatalf("저장 실패 → %d", code) // 수신함에 남아 다음 시작 때 다시 처리된다
	}
	early := frame("offline", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "정지 전 보냄"}) // 기기 큐에 있다가 늦게 옴
	early.TS = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	bs.broken = false
	for _, id := range []string{"h", "r"} {
		var body any = protocol.AgentHalt{Type: protocol.MsgAgentHalt}
		if id == "r" {
			body = protocol.AgentResume{Type: protocol.MsgAgentResume}
		}
		if code, _ := r.post(id, body); code != 204 {
			t.Fatalf("%s → %d", id, code)
		}
	}
	if code, _ := r.raw(early); code != 204 {
		t.Fatalf("늦게 온 run.start → %d", code)
	}
	envs := until(t, ch, errorFor("offline"))
	if e := envs[len(envs)-1]; !errorCode(e, protocol.CodeHalted) || !strings.Contains(string(e.Body), "정지 전") {
		t.Errorf("늦게 온 run.start %s", e.Body)
	}
	stop()
	fake := newFake()
	r, _ = newRig(t, dir, fake, nil) // 부팅 재처리: fast-clock
	if len(fake.inputs) != 0 || len(d.inputs) != 0 {
		t.Fatal("정지 전 run.start가 재개·재시작 뒤 실행됨")
	}
	time.Sleep(time.Second)      // 봉투 ts는 초 단위
	r.start("after", "", "재개 뒤") // 재개 뒤 보낸 것은 실행된다(재시작해도 정지 상태가 아님)
	select {
	case got := <-fake.inputs:
		if !strings.HasSuffix(got, "재개 뒤") {
			t.Errorf("실행 %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("재개 뒤 보낸 run.start가 실행되지 않음")
	}
}

// 정지 중이면 저장소가 고장 나도 run.start는 저장 전에 error(halted)로 끝나 처리 완료가 된다(500이 아님).
// 앱 큐는 정지 직후 남겨 둔 run.start를 다시 보내 이렇게 끝낸다(Outbox.flush): 재개 뒤 늦게 실행되지 않게.
func TestHaltedStartSkipsStore(t *testing.T) {
	d := newFake()
	bs := &brokenStore{broken: true}
	r, _ := newRig(t, t.TempDir(), d, func(s store.Store) store.Store { bs.Store = s; return bs })
	ch, _ := r.stream()
	if code, _ := r.post("m", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}); code != 500 {
		t.Fatalf("저장 실패 → %d", code)
	}
	if code, _ := r.post("h", protocol.AgentHalt{Type: protocol.MsgAgentHalt}); code != 204 {
		t.Fatalf("정지 → %d", code)
	}
	if code, _ := r.post("m", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", Input: "x"}); code != 204 {
		t.Fatalf("정지 중 다시 보낸 run.start → %d", code)
	}
	if envs := until(t, ch, errorFor("m")); !errorCode(envs[len(envs)-1], protocol.CodeHalted) || len(d.inputs) != 0 {
		t.Errorf("%s, 실행 %d번", envs[len(envs)-1].Body, len(d.inputs))
	}
}

func errorCode(env protocol.Envelope, code string) bool {
	var e protocol.Error
	return json.Unmarshal(env.Body, &e) == nil && e.Type == protocol.MsgError && e.Code == code
}

// fastTitles는 실행이 끝난 뒤 제목 읽기를 기다림 없이 n번 하게 한다. 첫 run.start 전에 부른다.
func (r *rig) fastTitles(n int) { r.m.titleDelays = make([]time.Duration, n) }

// titleCalls는 Title 호출을 정확히 n번 받는다(그 뒤 100ms 안에 더 오면 실패).
func titleCalls(t *testing.T, ch <-chan string, n int) []string {
	t.Helper()
	var got []string
	for len(got) < n {
		select {
		case s := <-ch:
			got = append(got, s)
		case <-time.After(5 * time.Second):
			t.Fatalf("제목 읽기 %d번; want %d", len(got), n)
		}
	}
	select {
	case <-ch:
		t.Fatalf("제목 읽기가 %d번을 넘음", n)
	case <-time.After(100 * time.Millisecond):
	}
	return got
}

// 에이전트 제목(DESIGN.md ADR-031): 실행이 끝나면 읽어 다듬어 저장하고 알린다. 늦게 생기면 다음 읽기에서 잡는다.
func TestAgentTitle(t *testing.T) {
	d := newFake()
	d.titleCalls = make(chan string, 16)
	d.title = func(n int) (string, error) {
		if n == 0 {
			return "", nil // 아직 없음
		}
		return " 오늘 날씨\n이야기\x07 ", nil
	}
	r, _ := newRig(t, t.TempDir(), d, nil)
	r.fastTitles(3)
	ch, _ := r.stream()
	r.start("1", "t", "오늘 날씨 이야기를 짧게 해줘")
	close(d.events)
	if got := titleCalls(t, d.titleCalls, 3); got[0] != "t" {
		t.Errorf("Title 세션 %q; want 대화의 AgentSessionID", got[0])
	}
	var up protocol.ThreadUpserted
	until(t, ch, func(e protocol.Envelope) bool {
		return bodyType(e) == protocol.MsgThreadUpserted && json.Unmarshal(e.Body, &up) == nil && up.Thread.TitleSource == protocol.TitleAgent
	})
	if up.Thread.Title != "오늘 날씨 이야기" {
		t.Errorf("다듬은 제목 %q", up.Thread.Title)
	}
	if l := r.sides(); len(l) != 1 || l[0] != up.Thread {
		t.Errorf("목록 %+v", l)
	}
	// 같은 제목을 다시 읽어도(셋째 읽기) 또 알리지 않는다.
	drain := time.After(100 * time.Millisecond)
	for {
		select {
		case e := <-ch:
			if bodyType(e) == protocol.MsgThreadUpserted {
				t.Errorf("바뀌지 않은 제목을 또 알림: %s", e.Body)
			}
			continue
		case <-drain:
		}
		break
	}
}

// 사용자가 바꾼 제목과 기본 채팅 제목은 덮지 않고, 에이전트에게 묻지도 않는다.
func TestAgentTitleKeepsUserAndMain(t *testing.T) {
	for _, c := range []struct {
		name string
		user bool // 실행이 끝나기 전에 사용자가 이름을 바꿈
		main bool
		want string
	}{{"user", true, false, "내 제목"}, {"main", false, true, mainTitle}} {
		t.Run(c.name, func(t *testing.T) {
			d := newFake()
			d.titleCalls = make(chan string, 16)
			d.title = func(int) (string, error) { return "에이전트 제목", nil }
			r, _ := newRig(t, t.TempDir(), d, nil)
			r.fastTitles(3)
			thread := "t"
			if c.main {
				thread = r.threads(protocol.ThreadList{AgentID: "mini"}).Threads[0].ThreadID
			}
			r.start("1", thread, "글")
			if c.user {
				title := c.want
				if code, _ := r.post("u", protocol.ThreadUpdate{Type: protocol.MsgThreadUpdate, ThreadID: thread, Title: &title}); code != 204 {
					t.Fatal(code)
				}
			}
			close(d.events)
			titleCalls(t, d.titleCalls, 0)
			for _, th := range r.threads(protocol.ThreadList{AgentID: "mini"}).Threads {
				if th.ThreadID == thread && th.Title != c.want {
					t.Errorf("제목 %q (%s); want %q", th.Title, th.TitleSource, c.want)
				}
			}
		})
	}
}

// 제목을 읽지 못해도 횟수 상한까지만 읽고, 대화는 첫 메시지 제목으로 남으며 앱에 오류를 보내지 않는다.
func TestAgentTitleFailureIsHarmless(t *testing.T) {
	d := newFake()
	d.titleCalls = make(chan string, 16)
	d.title = func(int) (string, error) { return "", errors.New("hermes: HTTP 500") }
	r, _ := newRig(t, t.TempDir(), d, nil)
	r.fastTitles(3)
	ch, _ := r.stream()
	r.start("1", "t", "글")
	close(d.events)
	titleCalls(t, d.titleCalls, 3)
	for len(ch) > 0 {
		if e := <-ch; bodyType(e) == protocol.MsgError {
			t.Errorf("앱에 오류를 보냄: %s", e.Body)
		}
	}
	if l := r.sides(); len(l) != 1 || l[0].Title != "글" || l[0].TitleSource != protocol.TitleAuto {
		t.Errorf("목록 %+v", l)
	}
	r.start("2", "t", "다음 글") // 대화는 그대로 이어진다
}

// 보이지 않는 서식 문자(방향 바꾸기·폭 없는 공백)는 자동·에이전트 제목에서 지우고, 사용자 제목으로는 받지 않는다.
// 이모지를 잇는 폭 없는 이음(U+200D)은 둔다.
func TestHiddenFormatChars(t *testing.T) {
	family := "👨\u200d👩\u200d👧"
	if got := clip("a\u202eb\u200bc\ufeff "+family, 40); got != "abc "+family {
		t.Errorf("clip = %q", got)
	}
	for s, want := range map[string]bool{"\u202e가나": false, "가\u200b나": false, "가\u2066나": false, family + " 가족": true, "가나": true} {
		if validTitle(s) != want {
			t.Errorf("validTitle(%q) = %v", s, !want)
		}
	}
}
