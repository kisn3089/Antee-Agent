package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"antee/connector/agent"
	"antee/connector/protocol"
)

// soulFake는 SOUL 계약(Persona + OneShot)을 갖춘 가짜 에이전트다. 파일은 실제 agent.SoulFile로 임시 폴더에 쓴다.
type soulFake struct {
	*fakeDriver
	file        agent.SoulFile
	analyze     func() (string, error) // 분석 실행의 답
	draft       func(input string) (string, error)
	calls       chan string // "analyze" | "draft"
	beforeWrite func()      // 읽은 뒤·쓰기 전에 끼어드는 다른 편집(soul_changed)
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
func (d *soulFake) Once(_ context.Context, instructions, input string) (string, error) {
	if strings.HasPrefix(instructions, "You check") {
		d.calls <- "analyze"
		return d.analyze()
	}
	d.calls <- "draft"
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
	r, stop := newRig(t, dir, d, nil)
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

// history는 온보딩 대화의 저장된 메시지 원문들이다.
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
	if s.Phase != protocol.SoulPhaseAsking || s.Current != "name" || len(s.Steps) != 4 || s.Existing.Exists || s.Steps[0].Keepable {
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
	if a.Soul != protocol.SoulDone || a.DisplayName != "토리" || a.SoulThreadID == "" {
		t.Fatalf("저장 뒤: %+v", a)
	}
	raws := r.history(a.SoulThreadID)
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
	// 온보딩 대화로 온 run.start는 거절한다(Hermes 세션이 아니다).
	r.send("rs", protocol.RunStart{Type: protocol.MsgRunStart, AgentID: "mini", ThreadID: a.SoulThreadID, Input: "hi"})
	if c := r.failed("rs"); c != protocol.CodeInvalidBody {
		t.Errorf("온보딩 대화 run.start → %s", c)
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
		if len(s.Steps) != 4 || !s.Steps[0].Keepable {
			t.Fatalf("일부 고치기: %+v", s.Steps)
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
	st, err := r.m.store.SoulState(context.Background(), "mini")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range r.history(st.ThreadID) {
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
		for _, k := range kinds(activities(t, r.history(r.agentInfo("mini").SoulThreadID))) {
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

// 진행은 메모리에만 있다: 재시작하면 남은 진행을 expired로 닫고 다음 연결에서 다시 needed로 묻는다.
func TestSoulExpiresOnRestart(t *testing.T) {
	dir := t.TempDir()
	r, stop := newSoulRig(t, dir, nil)
	s := r.begin("onboarding")
	stop()
	r2, _ := newSoulRig(t, dir, nil)
	a := r2.agentInfo("mini")
	if a.Soul != protocol.SoulNeeded {
		t.Fatalf("재시작 뒤: %+v", a)
	}
	got := kinds(activities(t, r2.history(a.SoulThreadID)))
	if strings.Join(got, ",") != "question:name,result:expired" {
		t.Errorf("기록 %v", got)
	}
	if s2 := r2.begin("onboarding"); s2.SessionID == s.SessionID {
		t.Error("지난 진행을 이어 감")
	}
	st, _ := r2.m.store.SoulState(context.Background(), "mini")
	if st.ThreadID != a.SoulThreadID {
		t.Errorf("온보딩 대화가 바뀜: %s → %s", a.SoulThreadID, st.ThreadID)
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
