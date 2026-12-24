package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/store"
)

// soulFake는 SOUL 계약(Persona + OneShot)을 갖춘 가짜 에이전트다. 파일은 실제 agent.SoulFile로 임시 폴더에 쓴다.
type soulFake struct {
	*fakeDriver
	file        agent.SoulFile
	analyze     func() (string, error) // 분석 실행의 답
	draft       func(input string) (string, error)
	calls       chan string   // "analyze" | "draft"
	beforeWrite func()        // 읽은 뒤·쓰기 전에 끼어드는 다른 편집(soul_changed)
	hold        chan struct{} // 있으면 초안 실행이 이것이 닫히거나 실행이 취소될 때까지 멈춘다(drafting 중 재시작)
	refreshErr  error
	refreshes   atomic.Int32
}

func (d *soulFake) ReadSoul(context.Context) (agent.Soul, error) { return d.file.Read() }
func (d *soulFake) WriteSoul(_ context.Context, content, base string) (agent.SoulWrite, error) {
	if d.beforeWrite != nil {
		d.beforeWrite()
	}
	return d.file.Write(content, base)
}
func (d *soulFake) RefreshSoul(context.Context) error { d.refreshes.Add(1); return d.refreshErr }
func (d *soulFake) Once(ctx context.Context, instructions, input string) (string, error) {
	if strings.HasPrefix(instructions, "You check") {
		d.calls <- "analyze"
		return d.analyze()
	}
	d.calls <- "draft"
	if d.hold != nil {
		select {
		case <-d.hold:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return d.draft(input)
}

const fakeDraft = "## 이름\n토리\n\n## 성격과 말투\n차분하게\n\n## 사용자\n개발자\n\n## 규칙\n결제 전 확인"

func allPresent(name string) func() (string, error) {
	return func() (string, error) {
		return `{"name":{"present":true,"value":"` + name + `"},"persona":{"present":true},"user":{"present":true},"rules":{"present":true}}`, nil
	}
}

type soulRig struct {
	*rig
	d    *soulFake
	dir  string
	path string
	ch   <-chan protocol.Envelope
}

// newSoulRig는 SOUL.md(content가 nil이면 없음)를 둔 커넥터를 띄우고 스트림 하나를 연다.
func newSoulRig(t *testing.T, dir string, content *string) (*soulRig, func()) {
	t.Helper()
	return newSoulRigWith(t, dir, content, nil)
}

// newSoulRigWith는 저장소를 wrap으로 감싼 newSoulRig다. content가 nil이면 이미 있는 SOUL.md를 건드리지 않는다(재시작).
func newSoulRigWith(t *testing.T, dir string, content *string, wrap func(store.Store) store.Store) (*soulRig, func()) {
	t.Helper()
	path := filepath.Join(dir, "hermes", "SOUL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if content != nil {
		if err := os.WriteFile(path, []byte(*content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := &soulFake{fakeDriver: newFake(), calls: make(chan string, 32),
		file:    agent.SoulFile{Path: path, BackupDir: filepath.Join(dir, "backup", "soul"), IsDefault: func(s string) bool { return strings.TrimSpace(s) == "" }, Now: time.Now},
		analyze: func() (string, error) { return "", errors.New("분석을 부르면 안 됨") },
		draft:   func(string) (string, error) { return fakeDraft, nil }}
	r, stop := newRig(t, dir, d, wrap)
	ch, _ := r.stream()
	return &soulRig{rig: r, d: d, dir: dir, path: path, ch: ch}, stop
}

func ptr[T any](v T) *T { return &v }

func (r *soulRig) agentInfo(id string) protocol.Agent {
	r.t.Helper()
	w := decodeReply[protocol.Welcome](r.rig, protocol.Hello{Type: protocol.MsgHello, AppVersion: "t", DeviceID: "d"})
	for _, a := range w.Agents {
		if a.ID == id {
			return a
		}
	}
	r.t.Fatalf("welcome에 %s 없음: %+v", id, w.Agents)
	return protocol.Agent{}
}

func (r *soulRig) begin(purpose string) protocol.SoulSession {
	r.t.Helper()
	return decodeReply[protocol.SoulSessionUpdate](r.rig, protocol.SoulBegin{Type: protocol.MsgSoulBegin, AgentID: "mini", Purpose: purpose}).Session
}

// session은 ok인 soul.session이 올 때까지 기다린다.
func (r *soulRig) session(ok func(protocol.SoulSession) bool) protocol.SoulSession {
	r.t.Helper()
	var s protocol.SoulSession
	until(r.t, r.ch, func(env protocol.Envelope) bool {
		var u protocol.SoulSessionUpdate
		if bodyType(env) != protocol.MsgSoulSession || json.Unmarshal(env.Body, &u) != nil {
			return false
		}
		s = u.Session
		return ok(s)
	})
	return s
}

func phase(p string) func(protocol.SoulSession) bool {
	return func(s protocol.SoulSession) bool { return s.Phase == p }
}

func asking(step string) func(protocol.SoulSession) bool {
	return func(s protocol.SoulSession) bool { return s.Phase == protocol.SoulPhaseAsking && s.Current == step }
}

// send는 처리기 프레임을 보내고 204를 기대한다.
func (r *soulRig) send(id string, body any) {
	r.t.Helper()
	if code, b := r.post(id, body); code != 204 {
		r.t.Fatalf("%s → %d %s", id, code, b)
	}
}

// failed는 id 프레임에 대한 error 코드를 기다린다.
func (r *soulRig) failed(id string) string {
	r.t.Helper()
	envs := until(r.t, r.ch, errorFor(id))
	return code(r.t, envs[len(envs)-1])
}

func (r *soulRig) answer(id string, s protocol.SoulSession, text string) {
	r.t.Helper()
	r.send(id, protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: s.Current, Text: text, BaseRevision: s.Revision})
}

// main은 기본 채팅 id다(온보딩 기록이 남는 곳).
func (r *soulRig) main() string {
	r.t.Helper()
	id, err := r.m.mainThread(context.Background(), "mini")
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

// history는 대화의 저장된 메시지 원문들이다.
func (r *soulRig) history(threadID string) []string {
	r.t.Helper()
	var out []string
	for _, m := range r.messages(protocol.ThreadMessages{ThreadID: threadID}).Messages {
		out = append(out, string(m))
	}
	return out
}

func activities(t *testing.T, raws []string) (out []protocol.SoulActivity) {
	t.Helper()
	for _, raw := range raws {
		var m struct {
			ActivityType string
			Content      protocol.SoulActivity
		}
		if json.Unmarshal([]byte(raw), &m) == nil && m.ActivityType == protocol.ActivitySoul {
			out = append(out, m.Content)
		}
	}
	return out
}

func kinds(as []protocol.SoulActivity) (out []string) {
	for _, a := range as {
		k := a.Kind
		if a.StepID != "" {
			k += ":" + a.StepID
		}
		if a.Outcome != "" {
			k += ":" + a.Outcome
		}
		out = append(out, k)
	}
	return out
}

// 성공 기준: 기본 SOUL.md(없음)인 첫 페어링은 분석 없이 4항목을 묻고, 초안을 저장하면 done이 되어 둘째 기기는 다시 묻지 않는다.
// 기록에는 질문·답·초안 표시·결과만 남고 SOUL.md 전문은 없다.
func TestSoulFirstPairing(t *testing.T) {
	r, _ := newSoulRig(t, t.TempDir(), nil)
	if a := r.agentInfo("mini"); a.Soul != protocol.SoulNeeded || a.SoulThreadID != "" {
		t.Fatalf("첫 연결: %+v", a)
	}
	if a := r.agentInfo("other"); a.Soul != protocol.SoulUnsupported {
		t.Fatalf("SOUL 계약 없는 에이전트: %+v", a)
	}
	s := r.begin("onboarding")
	if s.Phase != protocol.SoulPhaseAsking || s.Current != "name" || len(s.Steps) != 4 || s.Existing.Exists || s.Steps[0].Keepable || s.Steps[0].DefaultAnswer != "antee" {
		t.Fatalf("시작: %+v", s)
	}
	if again := r.begin("onboarding"); again.SessionID != s.SessionID {
		t.Fatal("다시 부른 soul.begin이 새 진행을 만듦")
	}
	r.answer("a1", s, "토리")
	s = r.session(asking("persona"))
	if s.DisplayName != "토리" {
		t.Errorf("표시 이름: %q", s.DisplayName)
	}
	r.answer("a2", s, "차분하게")
	s = r.session(asking("user"))
	r.answer("a3", s, "개발자")
	s = r.session(asking("rules"))
	r.answer("a4", s, "결제 전 확인")
	s = r.session(phase(protocol.SoulPhaseReview))
	if got := <-r.d.calls; got != "draft" {
		t.Fatalf("기본 SOUL.md인데 %s를 부름", got)
	}
	if s.Draft == nil || s.Draft.Content != fakeDraft || s.Draft.RevisesLeft != 10 || len(s.Draft.Warnings) != 0 {
		t.Fatalf("초안: %+v", s.Draft)
	}
	r.send("ap", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: s.SessionID, Content: s.Draft.Content, BaseRevision: s.Revision})
	r.session(phase(protocol.SoulPhaseDone))

	b, err := os.ReadFile(r.path)
	if err != nil || string(b) != fakeDraft {
		t.Fatalf("SOUL.md: %q %v", b, err)
	}
	if fi, _ := os.Stat(r.path); fi.Mode().Perm() != 0o600 {
		t.Errorf("권한 %v", fi.Mode().Perm())
	}
	if r.d.refreshes.Load() != 1 {
		t.Errorf("refresh-prompts %d번", r.d.refreshes.Load())
	}
	// 둘째 기기: welcome이 done과 이름을 알려 다시 묻지 않는다.
	a := r.agentInfo("mini")
	if a.Soul != protocol.SoulDone || a.DisplayName != "토리" || a.SoulThreadID != "" {
		t.Fatalf("저장 뒤: %+v", a)
	}
	raws := r.history(r.main()) // 따로 대화를 만들지 않고 기본 채팅에 남긴다
	want := []string{"question:name", "question:persona", "question:user", "question:rules", "draft", "result:applied"}
	if got := kinds(activities(t, raws)); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("기록 %v, 원함 %v", got, want)
	}
	if n := len(raws) - len(want); n != 4 {
		t.Errorf("사용자 답 %d개", n)
	}
	for _, raw := range raws {
		if strings.Contains(raw, "## 성격과 말투") {
			t.Errorf("기록에 SOUL.md 전문: %s", raw)
		}
	}
	if in, _ := os.ReadFile(filepath.Join(r.dir, "inbox.jsonl")); strings.Contains(string(in), "## 성격과 말투") || strings.Contains(string(in), "차분하게") {
		t.Errorf("수신함 파일에 SOUL 본문: %s", in)
	}
	log, _ := os.ReadFile(filepath.Join(r.dir, "access.jsonl"))
	if !strings.Contains(string(log), `"action":"write"`) || strings.Contains(string(log), "토리") {
		t.Errorf("접근 로그: %s", log)
	}
	if sides := r.sides(); len(sides) != 0 {
		t.Errorf("기본 채팅 말고 대화가 생김: %+v", sides)
	}
	// 고치기는 이름 입력칸에 antee가 아니라 정한 이름을 채운다(분석이 실패해 4항목을 다 물어도).
	r.d.analyze = func() (string, error) { return "", errors.New("분석 실패") }
	e := r.begin("edit")
	<-r.d.calls
	e = r.session(asking("name"))
	if e.Steps[0].DefaultAnswer != "토리" {
		t.Errorf("고치기 이름 기본값 %q", e.Steps[0].DefaultAnswer)
	}
	r.send("ce", protocol.SoulCancel{Type: protocol.MsgSoulCancel, SessionID: e.SessionID})
	r.session(phase(protocol.SoulPhaseCancelled))
	// 기본 채팅은 온보딩 뒤에도 쓸 수 있다(에이전트에 실행이 닿는다).
	r.start("rs", r.main(), "hi")
	select {
	case got := <-r.d.inputs:
		if !strings.HasSuffix(got, ": hi") {
			t.Errorf("기본 채팅 실행 입력 %q", got)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("기본 채팅 run.start가 에이전트에 닿지 않음")
	}
	// 기본 채팅에 실행이 도는 동안에는 새 진행을 시작하지 않는다(질문 기록이 실행 메시지 사이에 끼지 않게).
	if code, body := r.post("busy", protocol.SoulBegin{Type: protocol.MsgSoulBegin, AgentID: "mini", Purpose: protocol.SoulPurposeEdit}); code != 409 || !strings.Contains(string(body), protocol.CodeSoulBusy) {
		t.Errorf("실행 중 soul.begin → %d %s", code, body)
	}
	// 옛 버전이 만든 "에이전트 성격 정하기" 대화로 온 run.start는 거절한다(Hermes 세션이 아니다).
	st, _ := r.m.store.SoulState(context.Background(), "mini")
	st.ThreadID = "old-soul"
	r.m.store.SaveSoulState(context.Background(), st)
	if a := r.agentInfo("mini"); a.SoulThreadID != "old-soul" {
		t.Errorf("옛 온보딩 대화 id를 welcome에 싣지 않음: %+v", a)
	}
	r.send("rs2", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", ThreadID: "old-soul", Input: "hi"})
	if c := r.failed("rs2"); c != protocol.CodeInvalidBody {
		t.Errorf("옛 온보딩 대화 run.start → %s", c)
	}
}

// 고치기에서 정한 이름이 없으면(분석에도 없음) 이름 입력칸을 비운다: antee는 처음 온보딩에만.
func TestSoulEditWithoutNameHasNoDefault(t *testing.T) {
	user := "차분한 비서."
	r, _ := newSoulRig(t, t.TempDir(), &user)
	r.d.analyze = func() (string, error) {
		return `{"name":{"present":false},"persona":{"present":true},"user":{"present":false},"rules":{"present":false}}`, nil
	}
	r.begin("edit")
	s := r.session(asking("name"))
	if s.Steps[0].DefaultAnswer != "" {
		t.Errorf("이름 없는 고치기 기본값 %q", s.Steps[0].DefaultAnswer)
	}
}

// 이 버전 전에 시작한 진행(저장된 thread 없음)은 재시작 뒤 옛 "에이전트 성격 정하기" 대화에서 이어 간다.
// 옛 대화는 계속 run.start를 거절하고, 기본 채팅은 그대로 쓴다.
func TestSoulLegacyProgressKeepsOldThread(t *testing.T) {
	dir := t.TempDir()
	r, stop := newSoulRig(t, dir, nil)
	s := r.begin("onboarding")
	main := r.main()
	stop()
	rewriteProgress(t, dir, func(v *soulSaved, _ *store.SoulProgress) { v.Thread = "" })
	db := openStore(t, dir)
	ctx := context.Background()
	if _, err := db.CreateThread(ctx, store.Thread{ID: "old-soul", AgentID: "mini", AgentSessionID: "old-soul", Title: "에이전트 성격 정하기",
		TitleSource: protocol.TitleAuto, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveSoulState(ctx, store.SoulState{AgentID: "mini", Status: protocol.SoulNeeded, ThreadID: "old-soul"}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	r2, _ := newSoulRig(t, dir, nil)
	got := r2.begin("onboarding")
	if got.SessionID != s.SessionID || got.Current != "name" {
		t.Fatalf("재시작 뒤 %+v", got)
	}
	r2.answer("a1", got, "토리")
	r2.session(asking("persona"))
	if raws := r2.history("old-soul"); !slices.Contains(kinds(activities(t, raws)), "question:persona") {
		t.Errorf("옛 대화에 이어 가지 않음: %v", raws)
	}
	if kinds := kinds(activities(t, r2.history(main))); len(kinds) != 1 { // 이 버전에서 시작할 때 쓴 첫 질문뿐
		t.Errorf("기본 채팅 기록 %v", kinds)
	}
	r2.send("rs", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", ThreadID: "old-soul", Input: "hi"})
	if c := r2.failed("rs"); c != protocol.CodeInvalidBody {
		t.Errorf("옛 대화 run.start → %s", c)
	}
	r2.start("rs2", main, "hi")
	select {
	case <-r2.d.inputs:
	case <-time.After(15 * time.Second):
		t.Fatal("기본 채팅 run.start가 에이전트에 닿지 않음")
	}
}

// 4항목이 모두 있는 SOUL.md: 이대로 쓰기는 파일을 건드리지 않고 done, 일부 고치기는 그대로 두기가 있는 4단계를 묻는다.
func TestSoulAllPresent(t *testing.T) {
	user := "# 토리\n차분한 비서. 사용자는 개발자. 결제 전 확인."
	t.Run("keep", func(t *testing.T) {
		r, _ := newSoulRig(t, t.TempDir(), &user)
		r.d.analyze = allPresent("토리")
		r.begin("onboarding")
		s := r.session(phase(protocol.SoulPhaseConfirmExisting))
		if s.Existing.Content != user || s.DisplayName != "토리" || len(s.Covered) != 4 {
			t.Fatalf("확인: %+v", s)
		}
		r.send("k", protocol.SoulKeep{Type: protocol.MsgSoulKeep, SessionID: s.SessionID, BaseRevision: s.Revision})
		r.session(phase(protocol.SoulPhaseDone))
		if b, _ := os.ReadFile(r.path); string(b) != user {
			t.Error("이대로 쓰기가 파일을 바꿈")
		}
		if _, err := os.Stat(filepath.Join(r.dir, "backup")); !os.IsNotExist(err) {
			t.Error("이대로 쓰기가 백업을 만듦")
		}
		if a := r.agentInfo("mini"); a.Soul != protocol.SoulDone || a.DisplayName != "토리" {
			t.Errorf("상태: %+v", a)
		}
		// done 뒤 "나중에 하기"(onboarding으로 다시 열어도)는 상태를 skipped로 되돌리지 않는다.
		s = r.begin("onboarding")
		r.send("c", protocol.SoulCancel{Type: protocol.MsgSoulCancel, SessionID: s.SessionID})
		r.session(phase(protocol.SoulPhaseCancelled))
		if a := r.agentInfo("mini"); a.Soul != protocol.SoulDone {
			t.Errorf("취소가 done을 바꿈: %+v", a)
		}
	})
	t.Run("reask", func(t *testing.T) {
		r, _ := newSoulRig(t, t.TempDir(), &user)
		r.d.analyze = allPresent("토리")
		r.begin("onboarding")
		s := r.session(phase(protocol.SoulPhaseConfirmExisting))
		r.send("re", protocol.SoulReask{Type: protocol.MsgSoulReask, SessionID: s.SessionID, BaseRevision: s.Revision})
		s = r.session(asking("name"))
		if len(s.Steps) != 4 || !s.Steps[0].Keepable || s.Steps[0].DefaultAnswer != "토리" {
			t.Fatalf("일부 고치기(이름 입력칸은 지금 이름): %+v", s.Steps)
		}
		var input string
		r.d.draft = func(in string) (string, error) { input = in; return fakeDraft, nil }
		for i, step := range []string{"name", "persona", "user", "rules"} {
			if s.Current != step {
				t.Fatalf("단계 %s, 원함 %s", s.Current, step)
			}
			r.send("kp"+step, protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: step, Keep: ptr(true), BaseRevision: s.Revision})
			if i < 3 {
				s = r.session(asking([]string{"persona", "user", "rules"}[i]))
			}
		}
		r.session(phase(protocol.SoulPhaseReview))
		<-r.d.calls // analyze
		<-r.d.calls // draft
		if !strings.Contains(input, `"name":null`) || !strings.Contains(input, user) {
			t.Errorf("그대로 두기는 null로, 기존 글은 EXISTING으로 넘겨야 함: %s", input)
		}
	})
}

// 일부만 있는 SOUL.md는 빠진 항목만 묻는다.
func TestSoulPartial(t *testing.T) {
	user := "말투: 차분하게. 규칙: 결제 전 확인."
	r, _ := newSoulRig(t, t.TempDir(), &user)
	r.d.analyze = func() (string, error) {
		return `{"name":{"present":false,"value":""},"persona":{"present":true},"user":{"present":false},"rules":{"present":true}}`, nil
	}
	r.begin("onboarding")
	s := r.session(asking("name"))
	if len(s.Steps) != 2 || s.Steps[1].ID != "user" || strings.Join(s.Covered, ",") != "persona,rules" {
		t.Fatalf("빠진 항목만: %+v", s)
	}
}

// "나중에 하기": needed였던 onboarding만 skipped. edit 취소는 상태를 바꾸지 않는다. 킬 스위치 중에도 받는다.
func TestSoulSkip(t *testing.T) {
	r, _ := newSoulRig(t, t.TempDir(), nil)
	s := r.begin("onboarding")
	r.m.Halt("test")
	r.send("c", protocol.SoulCancel{Type: protocol.MsgSoulCancel, SessionID: s.SessionID})
	r.session(phase(protocol.SoulPhaseCancelled))
	if a := r.agentInfo("mini"); a.Soul != protocol.SoulSkipped {
		t.Fatalf("나중에 하기: %+v", a)
	}
	if c, _ := r.post("b2", protocol.SoulBegin{Type: protocol.MsgSoulBegin, AgentID: "mini", Purpose: "edit"}); c != 409 {
		t.Errorf("킬 스위치 중 soul.begin → %d", c)
	}
	r.send("res", protocol.AgentResume{Type: protocol.MsgAgentResume})
	s = r.begin("edit")
	r.send("c2", protocol.SoulCancel{Type: protocol.MsgSoulCancel, SessionID: s.SessionID})
	r.session(phase(protocol.SoulPhaseCancelled))
	if a := r.agentInfo("mini"); a.Soul != protocol.SoulSkipped {
		t.Errorf("edit 취소가 상태를 바꿈: %+v", a)
	}
}

// 비밀처럼 보이는 답은 confirmSecret 없이는 저장·기록하지 않는다. 확인하면 받는다. 낡은 revision은 soul_conflict.
func TestSoulSecretAndConflict(t *testing.T) {
	r, _ := newSoulRig(t, t.TempDir(), nil)
	s := r.begin("onboarding")
	r.answer("n", s, "토리")
	s = r.session(asking("persona"))
	secret := "내 키는 sk-proj-AbCdEfGhIjKlMnOpQrStUvWx0123456789"
	r.answer("sec", s, secret)
	if c := r.failed("sec"); c != protocol.CodeSoulSecretLike {
		t.Fatalf("비밀 같은 답 → %s", c)
	}
	for _, raw := range r.history(r.main()) {
		if strings.Contains(raw, "sk-proj") {
			t.Fatal("확인 전 비밀 같은 답이 기록됨")
		}
	}
	if in, _ := os.ReadFile(filepath.Join(r.dir, "inbox.jsonl")); strings.Contains(string(in), "sk-proj") {
		t.Fatal("거절한 비밀 같은 답이 수신함 파일에 남음")
	}
	r.send("old", protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: "persona", Text: "x", BaseRevision: s.Revision - 1})
	if c := r.failed("old"); c != protocol.CodeSoulConflict {
		t.Errorf("낡은 revision → %s", c)
	}
	r.send("sec2", protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: "persona", Text: secret, ConfirmSecret: ptr(true), BaseRevision: s.Revision})
	r.session(asking("user"))
}

// 저장 직전에 SOUL.md가 바뀌면 soul_changed: 다른 편집은 그대로 두고 다시 확인한다.
// 백업하지 못하면 바꾸지 않고, 쓰다 실패해도 원본은 그대로다(review로 돌아가 다시 시도).
func TestSoulApplyFailures(t *testing.T) {
	user := "# 토리\n차분한 비서. 사용자는 개발자. 결제 전 확인."
	review := func(r *soulRig) protocol.SoulSession {
		r.d.analyze = allPresent("토리")
		r.begin("edit")
		s := r.session(phase(protocol.SoulPhaseConfirmExisting))
		r.send("re", protocol.SoulReask{Type: protocol.MsgSoulReask, SessionID: s.SessionID, BaseRevision: s.Revision})
		s = r.session(asking("name"))
		for _, step := range []string{"name", "persona", "user", "rules"} {
			r.send("kp"+step, protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: step, Keep: ptr(true), BaseRevision: s.Revision})
			s = r.session(func(n protocol.SoulSession) bool {
				return n.Revision > s.Revision && n.Phase != protocol.SoulPhaseDrafting
			})
		}
		if s.Phase != protocol.SoulPhaseReview {
			r.t.Fatalf("review가 아님: %+v", s)
		}
		return s
	}
	t.Run("soul_changed", func(t *testing.T) {
		r, _ := newSoulRig(t, t.TempDir(), &user)
		s := review(r)
		other := "# 다른 곳에서 고친 글"
		r.d.beforeWrite = func() { os.WriteFile(r.path, []byte(other), 0o600) }
		r.send("ap", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: s.SessionID, Content: fakeDraft, BaseRevision: s.Revision})
		if c := r.failed("ap"); c != protocol.CodeSoulChanged {
			t.Fatalf("→ %s", c)
		}
		if b, _ := os.ReadFile(r.path); string(b) != other {
			t.Errorf("다른 편집을 덮음: %q", b)
		}
		old := s.SessionID
		s = r.session(phase(protocol.SoulPhaseConfirmExisting)) // 바뀐 글로 다시 분석
		if s.Existing.Content != other || s.SessionID == old {
			t.Errorf("다시 읽지 않았거나 같은 진행 id: %+v", s)
		}
		n := 0
		for _, k := range kinds(activities(t, r.history(r.main()))) {
			if k == protocol.SoulKindConfirmExisting {
				n++
			}
		}
		if n != 2 { // 같은 id면 두 번째 기록이 조용히 빠진다
			t.Errorf("확인 기록 %d개", n)
		}
		if a := r.agentInfo("mini"); a.Soul != protocol.SoulNeeded {
			t.Errorf("상태: %+v", a)
		}
	})
	t.Run("secret_in_edited_content", func(t *testing.T) {
		r, _ := newSoulRig(t, t.TempDir(), &user)
		s := review(r)
		edited := fakeDraft + "\n키: sk-proj-AbCdEfGhIjKlMnOpQrStUvWx0123456789"
		r.send("ap", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: s.SessionID, Content: edited, BaseRevision: s.Revision})
		if c := r.failed("ap"); c != protocol.CodeSoulSecretLike {
			t.Fatalf("→ %s", c)
		}
		if b, _ := os.ReadFile(r.path); string(b) != user {
			t.Errorf("확인 전에 씀: %q", b)
		}
		r.send("ap2", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: s.SessionID, Content: edited, ConfirmSecret: ptr(true), BaseRevision: s.Revision})
		r.session(phase(protocol.SoulPhaseDone))
	})
	t.Run("backup_failed", func(t *testing.T) {
		r, _ := newSoulRig(t, t.TempDir(), &user)
		s := review(r)
		os.MkdirAll(filepath.Join(r.dir, "backup"), 0o700)
		os.WriteFile(filepath.Join(r.dir, "backup", "soul"), nil, 0o600) // 백업 폴더 자리에 파일
		r.send("ap", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: s.SessionID, Content: fakeDraft, BaseRevision: s.Revision})
		r.session(phase(protocol.SoulPhaseReview)) // review로 돌아간 뒤 error가 온다
		if c := r.failed("ap"); c != protocol.CodeSoulBackupFailed {
			t.Fatalf("→ %s", c)
		}
		if b, _ := os.ReadFile(r.path); string(b) != user {
			t.Errorf("원본이 바뀜: %q", b)
		}
	})
	t.Run("backup_then_write", func(t *testing.T) {
		r, _ := newSoulRig(t, t.TempDir(), &user)
		s := review(r)
		r.d.refreshErr = errors.New("hermes 없음")
		r.send("ap", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: s.SessionID, Content: fakeDraft, BaseRevision: s.Revision})
		if c := r.failed("ap"); c != protocol.CodeSoulRefreshFailed {
			t.Fatalf("→ %s", c)
		}
		r.session(phase(protocol.SoulPhaseDone)) // 저장은 됐다: 새 대화부터 반영
		backups, _ := filepath.Glob(filepath.Join(r.dir, "backup", "soul", "*", "SOUL.md"))
		if len(backups) != 1 {
			t.Fatalf("백업 %v", backups)
		}
		if b, _ := os.ReadFile(backups[0]); string(b) != user {
			t.Errorf("백업 내용 %q", b)
		}
		if fi, _ := os.Stat(backups[0]); fi.Mode().Perm() != 0o600 {
			t.Errorf("백업 권한 %v", fi.Mode().Perm())
		}
		if b, _ := os.ReadFile(r.path); string(b) != fakeDraft {
			t.Errorf("SOUL.md %q", b)
		}
	})
}

// progress는 저장된 진행과 그 Data다(없으면 ok=false).
func (r *soulRig) progress() (p store.SoulProgress, v soulSaved, ok bool) {
	r.t.Helper()
	p, err := r.m.store.SoulProgress(context.Background(), "mini")
	if errors.Is(err, store.ErrNotFound) {
		return p, v, false
	}
	if err != nil || json.Unmarshal(p.Data, &v) != nil {
		r.t.Fatalf("진행 %v %s", err, p.Data)
	}
	return p, v, true
}

// rewriteProgress는 커넥터가 꺼진 동안 저장된 진행을 고친다(꺼진 시점 흉내).
func rewriteProgress(t *testing.T, dir string, f func(*soulSaved, *store.SoulProgress)) {
	t.Helper()
	db := openStore(t, dir)
	defer db.Close()
	p, err := db.SoulProgress(context.Background(), "mini")
	if err != nil {
		t.Fatal(err)
	}
	var v soulSaved
	if err := json.Unmarshal(p.Data, &v); err != nil {
		t.Fatal(err)
	}
	f(&v, &p)
	p.Revision++
	if p.Data, err = json.Marshal(v); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveSoulProgress(context.Background(), p); err != nil {
		t.Fatal(err)
	}
}

// reviewAfterAnswers는 기본 SOUL.md(없음)에서 4항목에 답해 review까지 간다.
func reviewAfterAnswers(r *soulRig) protocol.SoulSession {
	r.t.Helper()
	s := r.begin("onboarding")
	for i, text := range []string{"토리", "차분하게", "개발자", "결제 전 확인"} {
		r.answer("a"+strconv.Itoa(i), s, text)
		s = r.session(func(n protocol.SoulSession) bool {
			return n.Revision > s.Revision && n.Phase != protocol.SoulPhaseDrafting
		})
	}
	if s.Phase != protocol.SoulPhaseReview {
		r.t.Fatalf("review가 아님: %+v", s)
	}
	return s
}

// 진행은 단계마다 저장된다(revision이 앱에 보낸 것과 같고, 답이 들어 있다). 재시작 뒤 같은 단계·같은 진행 id로 이어 가고,
// 끝내면(done) 진행이 지워진다. 시간으로 버리지 않는다(이틀 지난 진행도 이어 간다).
func TestSoulResumeAsking(t *testing.T) {
	dir := t.TempDir()
	r, stop := newSoulRig(t, dir, nil)
	s := r.begin("onboarding")
	if p, v, ok := r.progress(); !ok || p.Revision != s.Revision || v.Session.Phase != protocol.SoulPhaseAsking || p.SessionID != s.SessionID {
		t.Fatalf("시작 뒤 진행 %+v %+v", p, v.Session)
	}
	r.answer("a1", s, "토리")
	s = r.session(asking("persona"))
	p, v, _ := r.progress()
	if p.Revision != s.Revision || v.Answers["name"] == nil || *v.Answers["name"] != "토리" || v.Session.Current != "persona" {
		t.Fatalf("답 뒤 진행 rev %d(앱 %d) %+v", p.Revision, s.Revision, v)
	}
	stop()
	rewriteProgress(t, dir, func(_ *soulSaved, p *store.SoulProgress) { p.UpdatedAt = time.Now().Add(-48 * time.Hour) })
	r2, _ := newSoulRig(t, dir, nil)
	got := r2.begin("edit") // 설정의 "다시 정하기"도 저장된 진행을 이어 간다
	if got.SessionID != s.SessionID || got.Phase != protocol.SoulPhaseAsking || got.Current != "persona" || got.Steps[0].Answer != "토리" ||
		got.Revision != s.Revision+1 || got.Purpose != protocol.SoulPurposeOnboarding || got.Texts.Keep == "" {
		t.Fatalf("재시작 뒤 %+v", got)
	}
	if a := r2.agentInfo("mini"); a.Soul != protocol.SoulNeeded {
		t.Errorf("상태 %+v", a)
	}
	for i, text := range []string{"차분하게", "개발자", "결제 전 확인"} {
		r2.answer("b"+strconv.Itoa(i), got, text)
		got = r2.session(func(n protocol.SoulSession) bool {
			return n.Revision > got.Revision && n.Phase != protocol.SoulPhaseDrafting
		})
	}
	if got.Phase != protocol.SoulPhaseReview || !strings.Contains(<-r2.d.calls, "draft") {
		t.Fatalf("%+v", got)
	}
	r2.send("ap", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: got.SessionID, Content: got.Draft.Content, BaseRevision: got.Revision})
	r2.session(phase(protocol.SoulPhaseDone))
	if _, _, ok := r2.progress(); ok {
		t.Error("done 뒤 진행이 남음(초안·답)")
	}
	kinds := kinds(activities(t, r2.history(r2.main())))
	if strings.Join(kinds, ",") != "question:name,question:persona,question:user,question:rules,draft,result:applied" {
		t.Errorf("기록 %v(질문이 겹치거나 빠짐)", kinds)
	}
}

// review에서 재시작하면 초안과 기존 전문을 그대로 보이고 저장할 수 있다. 저장된 진행에 SOUL.md 원문은 없다.
func TestSoulResumeReview(t *testing.T) {
	dir := t.TempDir()
	user := "# 토리\n차분한 비서. 사용자는 개발자. 결제 전 확인. 원문표시"
	r, stop := newSoulRig(t, dir, &user)
	r.d.analyze = allPresent("토리")
	r.begin("onboarding")
	s := r.session(phase(protocol.SoulPhaseConfirmExisting))
	r.send("re", protocol.SoulReask{Type: protocol.MsgSoulReask, SessionID: s.SessionID, BaseRevision: s.Revision})
	s = r.session(asking("name"))
	for _, step := range []string{"name", "persona", "user", "rules"} {
		r.send("kp"+step, protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: step, Keep: ptr(true), BaseRevision: s.Revision})
		s = r.session(func(n protocol.SoulSession) bool {
			return n.Revision > s.Revision && n.Phase != protocol.SoulPhaseDrafting
		})
	}
	if s.Phase != protocol.SoulPhaseReview {
		t.Fatalf("%+v", s)
	}
	p, _, _ := r.progress()
	if strings.Contains(string(p.Data), "원문표시") {
		t.Errorf("진행에 SOUL.md 원문: %s", p.Data)
	}
	stop()
	r2, _ := newSoulRig(t, dir, nil)
	got := r2.begin("onboarding")
	if got.Phase != protocol.SoulPhaseReview || got.Draft == nil || got.Draft.Content != fakeDraft || got.Existing.Content != user || got.Revision != s.Revision {
		t.Fatalf("재시작 뒤 %+v", got)
	}
	r2.send("ap", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: got.SessionID, Content: got.Draft.Content, BaseRevision: got.Revision})
	r2.session(phase(protocol.SoulPhaseDone))
	if b, _ := os.ReadFile(r2.path); string(b) != fakeDraft {
		t.Errorf("SOUL.md %q", b)
	}
}

// 초안 실행 도중 재시작: 첫 초안이면 failed(soul.revise로 다시 요청), 모델을 저절로 부르지 않는다.
func TestSoulResumeDrafting(t *testing.T) {
	dir := t.TempDir()
	r, stop := newSoulRig(t, dir, nil)
	r.d.hold = make(chan struct{})
	s := r.begin("onboarding")
	for i, text := range []string{"토리", "차분하게", "개발자", "결제 전 확인"} {
		r.answer("a"+strconv.Itoa(i), s, text)
		s = r.session(func(n protocol.SoulSession) bool { return n.Revision > s.Revision })
	}
	if s.Phase != protocol.SoulPhaseDrafting {
		t.Fatalf("%+v", s)
	}
	<-r.d.calls
	stop()
	r2, _ := newSoulRig(t, dir, nil)
	got := r2.begin("onboarding")
	if got.Phase != protocol.SoulPhaseFailed || got.Error == nil || got.Error.Code != protocol.CodeSoulDraftFailed || len(r2.d.calls) != 0 {
		t.Fatalf("재시작 뒤 %+v %+v", got, got.Error)
	}
	r2.send("rv", protocol.SoulRevise{Type: protocol.MsgSoulRevise, SessionID: got.SessionID, Instruction: "다시", BaseRevision: got.Revision})
	got = r2.session(phase(protocol.SoulPhaseReview))
	if got.Draft == nil || got.Draft.RevisesLeft != 9 {
		t.Errorf("초안 %+v", got.Draft)
	}
}

// 저장(applying) 도중 재시작: 파일이 이미 쓰였으면 done, 아니면 review로 돌아가 다시 저장할 수 있다.
func TestSoulResumeApplying(t *testing.T) {
	applying := func(t *testing.T, written bool) (*soulRig, protocol.SoulSession) {
		dir := t.TempDir()
		r, stop := newSoulRig(t, dir, nil)
		s := reviewAfterAnswers(r)
		stop()
		sum := sha256.Sum256([]byte(fakeDraft))
		rewriteProgress(t, dir, func(v *soulSaved, _ *store.SoulProgress) {
			v.Session.Phase, v.Writing, v.Applier = protocol.SoulPhaseApplying, hex.EncodeToString(sum[:]), "mac-applier"
			v.Device = "phone-starter" // 시작한 기기와 저장한 기기가 다르다
		})
		if written {
			if err := os.WriteFile(r.path, []byte(fakeDraft), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r2, _ := newSoulRigWith(t, dir, nil, nil)
		return r2, s
	}
	t.Run("written", func(t *testing.T) {
		r, _ := applying(t, true)
		a := r.agentInfo("mini")
		if a.Soul != protocol.SoulDone || a.DisplayName != "토리" {
			t.Fatalf("상태 %+v", a)
		}
		if _, _, ok := r.progress(); ok {
			t.Error("진행이 남음")
		}
		if got := kinds(activities(t, r.history(r.main()))); got[len(got)-1] != "result:applied" {
			t.Errorf("기록 %v", got)
		}
		if st, _ := r.m.store.SoulState(context.Background(), "mini"); st.DoneBy != "mac-applier" {
			t.Errorf("DoneBy %q(soul.apply를 보낸 기기여야 함)", st.DoneBy)
		}
		log, _ := os.ReadFile(filepath.Join(r.dir, "access.jsonl"))
		sum := sha256.Sum256([]byte(fakeDraft))
		if !strings.Contains(string(log), `"action":"write"`) || !strings.Contains(string(log), hex.EncodeToString(sum[:])) || !strings.Contains(string(log), `"device":"mac-applier"`) {
			t.Errorf("복구한 쓰기의 접근 로그: %s", log)
		}
		for i := 0; r.d.refreshes.Load() == 0; i++ {
			if i > 300 {
				t.Fatal("복구 뒤 refresh-prompts를 부르지 않음")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	// 시작할 때 복구를 저장하지 못했으면 다음 soul.begin이 다시 복구하고, 끝난 진행(done)을 돌려준다(새 진행을 만들지 않는다).
	t.Run("written_begin", func(t *testing.T) {
		dir := t.TempDir()
		r, stop := newSoulRig(t, dir, nil)
		reviewAfterAnswers(r)
		stop()
		sum := sha256.Sum256([]byte(fakeDraft))
		rewriteProgress(t, dir, func(v *soulSaved, _ *store.SoulProgress) {
			v.Session.Phase, v.Writing, v.Applier = protocol.SoulPhaseApplying, hex.EncodeToString(sum[:]), "mac-applier"
		})
		os.WriteFile(r.path, []byte(fakeDraft), 0o600)
		fs := &failSoulStore{}
		fs.fail.Store(true)
		r2, _ := newSoulRigWith(t, dir, nil, func(s store.Store) store.Store { fs.Store = s; return fs })
		fs.fail.Store(false)
		got := r2.begin("onboarding")
		if got.Phase != protocol.SoulPhaseDone {
			t.Fatalf("끝난 진행 대신 %+v", got)
		}
		if _, _, ok := r2.progress(); ok {
			t.Error("새 진행이 생기거나 진행이 남음")
		}
	})
	t.Run("not_written", func(t *testing.T) {
		r, s := applying(t, false)
		got := r.begin("onboarding")
		if got.Phase != protocol.SoulPhaseReview || got.SessionID != s.SessionID || got.Draft == nil {
			t.Fatalf("%+v", got)
		}
		if _, v, _ := r.progress(); v.Writing != "" || v.Session.Phase != protocol.SoulPhaseReview {
			t.Errorf("되돌린 진행이 저장되지 않음: %+v", v)
		}
		r.send("ap", protocol.SoulApply{Type: protocol.MsgSoulApply, SessionID: got.SessionID, Content: got.Draft.Content, BaseRevision: got.Revision})
		r.session(phase(protocol.SoulPhaseDone))
	})
}

// 꺼진 사이 SOUL.md가 바뀌었거나 분석 도중 꺼졌으면: 시작할 때는 모델을 부르지 않는다(사용자 없이 SOUL.md를 보내지 않음).
// 다시 정하기 전의 요청은 soul_changed로 거절하고, 다음 soul.begin이 분석을 돌린다. 파일이 바뀌었으면 새 진행 id다.
func TestSoulResumeNeedsDecide(t *testing.T) {
	noCall := func(t *testing.T, r *soulRig) {
		t.Helper()
		time.Sleep(100 * time.Millisecond)
		if len(r.d.calls) != 0 {
			t.Fatalf("시작할 때 모델을 부름: %s", <-r.d.calls)
		}
		if log, _ := os.ReadFile(filepath.Join(r.dir, "access.jsonl")); strings.Contains(string(log), `"action":"read"`) {
			t.Fatalf("시작할 때 SOUL.md를 읽어 보냄: %s", log)
		}
	}
	analyzed := func(t *testing.T, r *soulRig) {
		t.Helper()
		select {
		case c := <-r.d.calls:
			if c != "analyze" {
				t.Fatalf("%s를 부름", c)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("soul.begin이 다시 분석하지 않음")
		}
	}
	t.Run("file_changed", func(t *testing.T) {
		dir := t.TempDir()
		r, stop := newSoulRig(t, dir, nil)
		s := r.begin("onboarding")
		stop()
		other := "# 다른 곳에서 고친 글"
		if err := os.WriteFile(r.path, []byte(other), 0o600); err != nil {
			t.Fatal(err)
		}
		r2, _ := newSoulRig(t, dir, nil)
		noCall(t, r2)
		r2.send("old", protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: "name", Text: "토리", BaseRevision: s.Revision})
		if c := r2.failed("old"); c != protocol.CodeSoulChanged {
			t.Fatalf("다시 정하기 전 답 → %s", c)
		}
		noCall(t, r2)
		got := r2.begin("onboarding")
		analyzed(t, r2)
		if got.SessionID == s.SessionID || !got.Existing.Exists || got.Existing.Chars != int64(len([]rune(other))) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("analyzing", func(t *testing.T) {
		dir := t.TempDir()
		user := "# 토리\n차분한 비서."
		r, stop := newSoulRig(t, dir, &user)
		r.d.analyze = allPresent("토리")
		r.begin("onboarding")
		s := r.session(phase(protocol.SoulPhaseConfirmExisting))
		<-r.d.calls
		stop()
		rewriteProgress(t, dir, func(v *soulSaved, _ *store.SoulProgress) { v.Session.Phase = protocol.SoulPhaseAnalyzing })
		os.Remove(filepath.Join(dir, "access.jsonl")) // 첫 실행의 읽기 기록을 지워 재시작 뒤 것만 본다
		r2, _ := newSoulRig(t, dir, nil)
		noCall(t, r2)
		r2.d.analyze = allPresent("토리")
		r2.begin("onboarding")
		analyzed(t, r2)
		if got := r2.session(phase(protocol.SoulPhaseConfirmExisting)); got.SessionID != s.SessionID {
			t.Errorf("같은 파일인데 진행 id가 바뀜: %+v", got)
		}
	})
}

// 같은 프레임을 다시 받아도(재시작 뒤 오프라인 큐가 다시 보냄) 두 번 적용하지 않고 오류도 내지 않는다.
// 처리하고 완료를 적기 전에 꺼진 경우를 수신함의 완료 줄을 지워 흉내 낸다.
func TestSoulRetransmitHarmless(t *testing.T) {
	dir := t.TempDir()
	r, stop := newSoulRig(t, dir, nil)
	s := r.begin("onboarding")
	a1 := protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: "name", Text: "토리", BaseRevision: s.Revision}
	r.send("a1", a1)
	s = r.session(asking("persona"))
	r.send("a1", a1) // 같은 실행 안의 재전송: 수신함이 막는다
	stop()
	path := filepath.Join(dir, "inbox.jsonl")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, l := range strings.SplitAfter(string(b), "\n") {
		if !strings.Contains(l, `"done":"a1"`) {
			kept = append(kept, l)
		}
	}
	if err := os.WriteFile(path, []byte(strings.Join(kept, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	r2, _ := newSoulRig(t, dir, nil)
	r2.send("a1", a1)
	var got protocol.SoulSession
	for _, env := range until(t, r2.ch, func(e protocol.Envelope) bool { return bodyType(e) == protocol.MsgSoulSession }) {
		if errorFor("a1")(env) {
			t.Errorf("재전송에 오류(이미 반영한 프레임으로 알아보지 못함): %s", env.Body)
		}
		json.Unmarshal(env.Body, &struct{ Session *protocol.SoulSession }{&got})
	}
	if got.Current != "persona" || got.Revision != s.Revision {
		t.Fatalf("재전송이 다시 적용됨: %+v", got)
	}
	r2.answer("a2", got, "차분하게")
	r2.session(asking("user"))
	n := 0
	for _, raw := range r2.history(r2.main()) {
		if strings.Contains(raw, "토리") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("답 기록 %d개", n)
	}
}

// 두 기기가 같은 revision으로 함께 답하면 하나만 반영되고 다른 하나는 soul_conflict다.
func TestSoulTwoDevicesConflict(t *testing.T) {
	r, _ := newSoulRig(t, t.TempDir(), nil)
	s := r.begin("onboarding")
	var wg sync.WaitGroup
	for _, id := range []string{"phone", "mac"} {
		wg.Go(func() {
			r.send(id, protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: "name", Text: id, BaseRevision: s.Revision})
		})
	}
	wg.Wait()
	envs := until(t, r.ch, func(e protocol.Envelope) bool { return errorFor("phone")(e) || errorFor("mac")(e) })
	if c := code(t, envs[len(envs)-1]); c != protocol.CodeSoulConflict {
		t.Fatalf("→ %s", c)
	}
	p, v, _ := r.progress()
	if p.Revision != s.Revision+1 || v.Session.Current != "persona" {
		t.Errorf("진행 rev %d %+v", p.Revision, v.Session)
	}
}

// failSoulStore는 fail이 켜져 있으면 진행 저장·끝내기를 실패시킨다.
type failSoulStore struct {
	store.Store
	fail atomic.Bool
}

func (f *failSoulStore) SaveSoulProgress(ctx context.Context, p store.SoulProgress) error {
	if f.fail.Load() {
		return errors.New("디스크 가득")
	}
	return f.Store.SaveSoulProgress(ctx, p)
}

func (f *failSoulStore) EndSoulProgress(ctx context.Context, st store.SoulState) error {
	if f.fail.Load() {
		return errors.New("디스크 가득")
	}
	return f.Store.EndSoulProgress(ctx, st)
}

// 진행을 저장하지 못하면 500이고 진행은 그대로다(전이 없음). 저장이 되살아나면 같은 프레임을 다시 보내 이어 간다.
// 취소도 저장하지 못하면 진행이 남는다.
func TestSoulStoreFailureNoTransition(t *testing.T) {
	fs := &failSoulStore{}
	r, _ := newSoulRigWith(t, t.TempDir(), nil, func(s store.Store) store.Store { fs.Store = s; return fs })
	s := r.begin("onboarding")
	fs.fail.Store(true)
	a1 := protocol.SoulAnswer{Type: protocol.MsgSoulAnswer, SessionID: s.SessionID, StepID: "name", Text: "토리", BaseRevision: s.Revision}
	if c, _ := r.post("a1", a1); c != 500 {
		t.Fatalf("저장 실패 → %d", c)
	}
	if got := r.begin("onboarding"); got.Revision != s.Revision || got.Current != "name" || got.Steps[0].Answer != "" || got.DisplayName != "" {
		t.Fatalf("저장 실패인데 진행이 바뀜: %+v", got)
	}
	if c, _ := r.post("c", protocol.SoulCancel{Type: protocol.MsgSoulCancel, SessionID: s.SessionID}); c != 500 {
		t.Fatalf("취소 저장 실패 → %d", c)
	}
	if got := r.begin("onboarding"); got.SessionID != s.SessionID || got.Phase != protocol.SoulPhaseAsking {
		t.Fatalf("취소 저장 실패인데 진행이 끝남: %+v", got)
	}
	fs.fail.Store(false)
	r.send("a1", a1)
	if got := r.session(asking("persona")); got.Revision != s.Revision+1 {
		t.Errorf("rev %d", got.Revision)
	}
}

// 초안이 끝난 뒤 진행을 저장하지 못하면 store_failed를 알리고 메모리 진행을 버린다. 저장이 되살아나면 다음 soul.begin이
// 저장된 drafting을 복구 규칙(failed)으로 되돌려 이어 간다(재시작 전까지 drafting에 멈추지 않는다).
func TestSoulStoreFailureAfterDraft(t *testing.T) {
	fs := &failSoulStore{}
	r, _ := newSoulRigWith(t, t.TempDir(), nil, func(s store.Store) store.Store { fs.Store = s; return fs })
	r.d.hold = make(chan struct{})
	s := r.begin("onboarding")
	for i, text := range []string{"토리", "차분하게", "개발자", "결제 전 확인"} {
		r.answer("a"+strconv.Itoa(i), s, text)
		s = r.session(func(n protocol.SoulSession) bool { return n.Revision > s.Revision })
	}
	<-r.d.calls
	fs.fail.Store(true)
	close(r.d.hold)
	until(t, r.ch, func(e protocol.Envelope) bool {
		var b protocol.Error
		return bodyType(e) == protocol.MsgError && json.Unmarshal(e.Body, &b) == nil && b.Code == protocol.CodeStoreFailed
	})
	fs.fail.Store(false)
	got := r.begin("onboarding")
	if got.Phase != protocol.SoulPhaseFailed || got.Error == nil || got.Error.Code != protocol.CodeSoulDraftFailed || got.SessionID != s.SessionID {
		t.Fatalf("저장 실패 뒤 %+v", got)
	}
}

// 취소하면 진행(답)이 지워지고 기록은 남는다. 거절한 비밀 모양 답은 진행·수신함·기록 어디에도 없다.
func TestSoulCancelDeletesProgress(t *testing.T) {
	dir := t.TempDir()
	r, _ := newSoulRig(t, dir, nil)
	s := r.begin("onboarding")
	r.answer("n", s, "토리")
	s = r.session(asking("persona"))
	r.answer("sec", s, "내 키는 sk-proj-AbCdEfGhIjKlMnOpQrStUvWx0123456789")
	if c := r.failed("sec"); c != protocol.CodeSoulSecretLike {
		t.Fatalf("→ %s", c)
	}
	if p, _, _ := r.progress(); strings.Contains(string(p.Data), "sk-proj") {
		t.Error("거절한 비밀 모양 답이 진행에 저장됨")
	}
	r.send("c", protocol.SoulCancel{Type: protocol.MsgSoulCancel, SessionID: s.SessionID})
	r.session(phase(protocol.SoulPhaseCancelled))
	if _, _, ok := r.progress(); ok {
		t.Error("취소 뒤 진행이 남음")
	}
	raws := r.history(r.main())
	if strings.Join(kinds(activities(t, raws)), ",") != "question:name,question:persona,result:skipped" {
		t.Errorf("기록 %v", kinds(activities(t, raws)))
	}
	for _, f := range []string{filepath.Join(dir, "inbox.jsonl"), filepath.Join(dir, "home", "connector.db"), filepath.Join(dir, "home", "connector.db-wal")} {
		if b, _ := os.ReadFile(f); strings.Contains(string(b), "sk-proj") {
			t.Errorf("%s에 거절한 비밀 모양 답", filepath.Base(f))
		}
	}
}

// 첫 초안이 계속 실패해도(failed) 다시 시도는 진행당 soul.MaxRevisions번까지다(모델 호출 상한).
func TestSoulRetryLimit(t *testing.T) {
	r, _ := newSoulRig(t, t.TempDir(), nil)
	r.d.draft = func(string) (string, error) { return "", errors.New("모델 오류") }
	s := r.begin("onboarding")
	for i, text := range []string{"토리", "차분하게", "개발자", "결제 전 확인"} {
		r.answer("a"+strconv.Itoa(i), s, text)
		s = r.session(func(n protocol.SoulSession) bool {
			return n.Revision > s.Revision && n.Phase != protocol.SoulPhaseDrafting
		})
	}
	for i := range 11 {
		if s.Phase != protocol.SoulPhaseFailed {
			t.Fatalf("%d: %+v", i, s)
		}
		id := "rv" + strconv.Itoa(i)
		r.send(id, protocol.SoulRevise{Type: protocol.MsgSoulRevise, SessionID: s.SessionID, Instruction: "다시", BaseRevision: s.Revision})
		if i == 10 {
			if c := r.failed(id); c != protocol.CodeSoulLimit {
				t.Fatalf("11번째 → %s", c)
			}
			return
		}
		s = r.session(func(n protocol.SoulSession) bool {
			return n.Revision > s.Revision && n.Phase == protocol.SoulPhaseFailed
		})
	}
}

// 분석 실행이 도구를 쓰려 해 멈추면: 도구 이름·남긴 세션을 접근 로그에 남기고, 사용자에게 알리며 4항목 묻기로 간다.
func TestSoulToolRefused(t *testing.T) {
	user := "# 토리\n차분한 비서."
	r, _ := newSoulRig(t, t.TempDir(), &user)
	r.d.analyze = func() (string, error) { return "", &agent.RefusedError{Tool: "read_file", Session: "antee-once-x"} }
	r.begin("onboarding")
	s := r.session(func(s protocol.SoulSession) bool { return s.Error != nil })
	if s.Phase != protocol.SoulPhaseAsking || len(s.Steps) != 4 || s.Error.Code != protocol.CodeSoulToolRefused || !strings.Contains(s.Error.Message, "분석") {
		t.Fatalf("%+v %+v", s, s.Error)
	}
	log, _ := os.ReadFile(filepath.Join(r.dir, "access.jsonl"))
	if !strings.Contains(string(log), `"action":"refused"`) || !strings.Contains(string(log), `"tool":"read_file"`) || !strings.Contains(string(log), `"agentSession":"antee-once-x"`) {
		t.Errorf("접근 로그: %s", log)
	}
}

// 접근 로그를 쓰지 못하면 SOUL.md를 모델에 보내지 않는다(fail-closed).
func TestSoulAccessLogFailClosed(t *testing.T) {
	user := "# 토리\n차분한 비서."
	r, _ := newSoulRig(t, t.TempDir(), &user)
	r.d.analyze = allPresent("토리")
	if err := os.Mkdir(filepath.Join(r.dir, "access.jsonl"), 0o700); err != nil { // 파일 자리에 폴더: 쓰기 실패
		t.Fatal(err)
	}
	r.begin("onboarding")
	s := r.session(func(s protocol.SoulSession) bool { return s.Error != nil })
	if s.Error.Code != protocol.CodeStoreFailed || s.Phase != protocol.SoulPhaseAsking {
		t.Fatalf("%+v %+v", s, s.Error)
	}
	if len(r.d.calls) != 0 {
		t.Errorf("접근 로그 없이 모델을 부름: %s", <-r.d.calls)
	}
}

// 재연결 스냅숏의 soul.session도 실시간 봉투처럼 agentId를 싣는다.
func TestSoulSnapshotAgentID(t *testing.T) {
	r, _ := newSoulRig(t, t.TempDir(), nil)
	r.begin("onboarding")
	_, third := r.stream() // welcome → 상태 → soul.session → 목록
	if bodyType(third) != protocol.MsgSoulSession || third.AgentID != "mini" {
		t.Errorf("스냅숏 봉투 %s agentId=%q", third.Body, third.AgentID)
	}
}
