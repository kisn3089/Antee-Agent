package session

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/server"
	"antee/connector/soul"
	"antee/connector/status"
	"antee/connector/store"
)

// SOUL 온보딩(DESIGN.md ADR-032, PROTOCOL.md §6C): 질문은 커넥터가 정하고(soul.Steps), Hermes는 분석·초안만(agent.OneShot),
// 저장은 커넥터가 백업 후 원자적으로(agent.Persona). 진행(SoulSession)은 메모리에, 상태·표시 이름은 store.SoulState에,
// 질문과 답은 "에이전트 성격 정하기" 대화(평범한 Thread)에 남긴다. SOUL.md 전문은 대화 기록·로그에 넣지 않는다.
//
// 잠금: 진행 상태를 바꾸는 일은 모두 m.save를 잡고 한다(저장 순서 = 보내는 순서, 두 기기가 함께 답해도 한 번에 하나).
// 모델 실행(Once)·파일 쓰기·refresh-prompts처럼 오래 걸리는 일은 잠금 밖에서 하고, 그동안은 phase(analyzing·drafting·applying)가
// 다른 요청을 막는다. 끝나면 다시 잡고 진행이 그대로인지(sessionId·phase) 확인한 뒤 반영한다.

const (
	soulIdle    = 24 * time.Hour  // 손대지 않으면 버리는 시간(답 포함)
	onceTimeout = 3 * time.Minute // 분석·초안 실행 하나의 상한
	refreshWait = 30 * time.Second
)

// Soul은 SOUL 온보딩 처리기다. NewSoul로 만들고 Handlers·Queries를 server.Config에 더한다.
type Soul struct {
	m      *Manager
	agents []protocol.Agent // 설정 순서의 에이전트(id, kind)
	steps  soul.Steps
	access *soul.AccessLog
	idle   time.Duration
	runs   map[string]*soulRun // agentId → 진행(에이전트마다 많아야 하나). m.save로 보호
}

// soulRun은 진행 하나다. s가 앱에 보내는 모양이고 나머지는 커넥터만 안다.
type soulRun struct {
	s        protocol.SoulSession
	locale   *soul.Locale
	threadID string
	device   string     // 시작한 기기(접근 로그)
	file     agent.Soul // 진행을 시작할 때 읽은 SOUL.md. Content는 메모리에만
	answers  map[string]*string
	name     string // 분석이 찾은 이름 후보
	drafts   int    // 이 진행에서 만든 초안 수(기록 id)
	revises  int    // soul.revise를 받은 수(실패한 첫 초안 재시도 포함, 상한 soul.MaxRevisions)
	timer    *time.Timer
	cancel   context.CancelFunc // 도는 모델 실행(있으면). end가 불러 취소한 진행의 실행을 멈춘다
}

// NewSoul은 지난 실행에서 끝나지 못한 진행의 기록을 expired로 닫는다(진행은 메모리에만 있어 이어지지 않는다).
// agents는 welcome에 보낼 에이전트 목록의 바탕(id, kind)이다.
func NewSoul(m *Manager, agents []protocol.Agent, steps soul.Steps, access *soul.AccessLog) *Soul {
	s := &Soul{m: m, agents: agents, steps: steps, access: access, idle: soulIdle, runs: map[string]*soulRun{}}
	m.save.Lock()
	defer m.save.Unlock()
	ctx, cancel := m.storeCtx()
	defer cancel()
	for _, a := range agents {
		st, err := m.store.SoulState(ctx, a.ID)
		if err != nil || st.Session == "" {
			continue
		}
		r := &soulRun{s: protocol.SoulSession{SessionID: st.Session, AgentID: a.ID}, threadID: st.ThreadID}
		if err := s.activity(ctx, r, st.Session+".result", protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeExpired}); err != nil {
			m.log.Error("끝나지 못한 온보딩 기록을 닫지 못함", "agent", a.ID, "err", err)
			continue
		}
		st.Session = ""
		if err := m.store.SaveSoulState(ctx, st); err != nil {
			m.log.Error("온보딩 상태 저장 실패", "agent", a.ID, "err", err)
		}
	}
	return s
}

func (s *Soul) Handlers() map[string]server.Handler {
	return map[string]server.Handler{
		protocol.MsgSoulAnswer: s.answer,
		protocol.MsgSoulRevise: s.revise,
		protocol.MsgSoulApply:  s.apply,
		protocol.MsgSoulKeep:   s.keep,
		protocol.MsgSoulReask:  s.reask,
		protocol.MsgSoulCancel: s.cancel,
	}
}

// Volatile은 server.Config.Volatile이다: 진행은 메모리에만 있으니 soul.* 본문(답·SOUL.md 전문)을 수신함 파일에 남기지 않는다.
func (s *Soul) Volatile() map[string]bool {
	v := map[string]bool{}
	for ty := range s.Handlers() {
		v[ty] = true
	}
	return v
}

func (s *Soul) Queries() map[string]server.Query {
	return map[string]server.Query{protocol.MsgSoulBegin: s.begin}
}

// capable은 Driver가 SOUL 계약(파일 + 한 번짜리 실행)을 모두 만족하면 둘을 돌려준다.
func capable(d agent.Driver) (agent.Persona, agent.OneShot, bool) {
	p, ok1 := d.(agent.Persona)
	o, ok2 := d.(agent.OneShot)
	return p, o, ok1 && ok2
}

// state는 에이전트의 온보딩 상태다. 저장한 적 없으면 needed(기능 전에 페어링한 설치도 다음 연결 때 한 번 묻는다).
func (s *Soul) state(ctx context.Context, agentID string) (store.SoulState, error) {
	st, err := s.m.store.SoulState(ctx, agentID)
	if errors.Is(err, store.ErrNotFound) {
		return store.SoulState{AgentID: agentID, Status: protocol.SoulNeeded}, nil
	}
	return st, err
}

// Agents는 welcome의 agents다. 상태를 읽지 못한 에이전트는 soul을 비운다(앱은 온보딩을 열지 않는다).
func (s *Soul) Agents(ctx context.Context) []protocol.Agent {
	out := make([]protocol.Agent, 0, len(s.agents))
	for _, a := range s.agents {
		if _, _, ok := capable(s.m.drivers[a.ID]); !ok {
			a.Soul = protocol.SoulUnsupported
			out = append(out, a)
			continue
		}
		st, err := s.state(ctx, a.ID)
		if err != nil {
			s.m.log.Error("온보딩 상태를 읽지 못함", "agent", a.ID, "err", err)
		} else {
			a.Soul, a.DisplayName, a.SoulThreadID = st.Status, st.DisplayName, st.ThreadID
		}
		out = append(out, a)
	}
	return out
}

// Snapshot은 재연결 스냅숏에 넣을 진행 중인 soul.session들이다.
func (s *Soul) Snapshot() []any {
	s.m.save.Lock()
	defer s.m.save.Unlock()
	var out []any
	for _, a := range s.agents {
		if r := s.runs[a.ID]; r != nil {
			out = append(out, s.sessionEnvelope(r))
		}
	}
	return out
}

func newSessionID() string { return "s_" + strings.ToLower(rand.Text()) }

func reject(status int, code, msg string) error {
	return &server.Reject{Status: status, Code: code, Message: msg}
}

// begin은 진행 중인 온보딩을 돌려주거나 새로 만든다(응답 본문 soul.session). 다시 불려도 같은 진행을 돌려준다.
func (s *Soul) begin(ctx context.Context, device string, f protocol.Envelope) (any, error) {
	var b protocol.SoulBegin
	if err := decode(f.Body, &b); err != nil || b.AgentID == "" || b.Purpose != protocol.SoulPurposeOnboarding && b.Purpose != protocol.SoulPurposeEdit {
		return nil, reject(http.StatusBadRequest, protocol.CodeInvalidBody, "soul.begin에는 agentId와 purpose(onboarding|edit)가 필요합니다")
	}
	d, ok := s.m.drivers[b.AgentID]
	if !ok {
		return nil, reject(http.StatusBadRequest, protocol.CodeUnknownAgent, "모르는 agentId: "+b.AgentID)
	}
	p, _, ok := capable(d)
	if !ok {
		return nil, reject(http.StatusUnprocessableEntity, protocol.CodeSoulUnsupported, "이 에이전트는 성격 정하기를 지원하지 않습니다")
	}
	if s.m.isHalted() {
		return nil, reject(http.StatusConflict, protocol.CodeHalted, msgHalted)
	}
	s.m.save.Lock()
	defer s.m.save.Unlock()
	if r := s.runs[b.AgentID]; r != nil {
		return protocol.SoulSessionUpdate{Type: protocol.MsgSoulSession, Session: wire(r)}, nil
	}
	sctx, cancel := s.m.storeCtx()
	defer cancel()
	st, err := s.state(sctx, b.AgentID)
	if err != nil {
		return nil, err
	}
	file, err := p.ReadSoul(ctx)
	if err != nil {
		s.m.log.Error("SOUL.md를 읽지 못함", "agent", b.AgentID, "err", err)
		return nil, reject(http.StatusUnprocessableEntity, protocol.CodeSoulInvalid, "SOUL.md를 읽지 못했습니다(일반 파일이 아니거나, 권한이 없거나, 4MiB를 넘음)")
	}
	loc := s.steps.For(b.Locale)
	if st.ThreadID == "" {
		st.ThreadID = rand.Text()
	}
	r := &soulRun{locale: loc, threadID: st.ThreadID, device: device,
		s: protocol.SoulSession{SessionID: newSessionID(), AgentID: b.AgentID, Purpose: b.Purpose, Texts: loc.Texts}}
	st.Session = r.s.SessionID
	if err := s.m.store.SaveSoulState(sctx, st); err != nil {
		return nil, err
	}
	// 같은 id로 만들기는 멱등이다: 지난번에 상태만 저장되고 대화를 못 만들었어도 여기서 생긴다. 고친 제목·보관은 그대로 둔다.
	created, err := s.m.store.CreateThread(sctx, store.Thread{ID: st.ThreadID, AgentID: b.AgentID, AgentSessionID: st.ThreadID,
		Title: loc.ThreadTitle, TitleSource: protocol.TitleAuto, CreatedAt: time.Now()})
	if err != nil {
		return nil, err
	}
	if created {
		s.m.announce(sctx, st.ThreadID)
	}
	s.runs[b.AgentID] = r
	if err := s.decide(sctx, r, file); err != nil {
		delete(s.runs, b.AgentID)
		return nil, err
	}
	return protocol.SoulSessionUpdate{Type: protocol.MsgSoulSession, Session: wire(r)}, nil
}

// decide는 읽은 SOUL.md로 다음 단계를 정한다: 너무 길면 확인만, 기본 문구(또는 없음)면 LLM 없이 4항목 묻기, 사용자가 쓴 글이면 분석.
// 시작할 때와, 저장하려는데 그 사이 파일이 바뀌었을 때(soul_changed) 부른다. 답·초안은 비운다.
func (s *Soul) decide(ctx context.Context, r *soulRun, file agent.Soul) error {
	chars := utf8.RuneCountInString(file.Content)
	r.file, r.answers, r.name, r.drafts, r.revises = file, map[string]*string{}, "", 0, 0
	r.s.Existing = protocol.SoulExisting{Exists: file.Exists, IsDefault: file.IsDefault, Chars: int64(chars), TooLarge: chars > soul.MaxContentRunes}
	r.s.Covered, r.s.Steps, r.s.Current, r.s.Draft, r.s.Error = []string{}, []protocol.SoulStep{}, "", nil, nil
	switch {
	case r.s.Existing.TooLarge:
		return s.confirm(ctx, r)
	case file.IsDefault:
		return s.askAll(ctx, r, false)
	}
	r.s.Phase = protocol.SoulPhaseAnalyzing
	s.publish(r)
	s.spawn(r, r.locale.Status.Analyzing, func(ctx context.Context, o agent.OneShot) (string, error) {
		ins, in := soul.AnalyzeRun(file.Content)
		if err := s.logAccess(r, soul.Access{Action: soul.ActionRead, SHA256Before: file.SHA256, Chars: chars}); err != nil {
			return "", err // 기록 없이 모델에 보내지 않는다(fail-closed)
		}
		return o.Once(ctx, ins, in)
	}, s.analyzed)
	return nil
}

// analyzed는 분석 결과를 반영한다. 실패·형식 오류는 4항목 모두 묻기로 떨어진다(묻는 쪽이 안전, ADR-032).
func (s *Soul) analyzed(ctx context.Context, r *soulRun, out string, err error) error {
	a, ok := soul.ParseAnalysis(out)
	if err != nil || !ok {
		s.m.log.Warn("SOUL.md 분석 실패: 4항목을 모두 묻는다", "agent", r.s.AgentID, "err", err, "parsed", ok)
		a = soul.Analysis{}
	}
	r.name, r.s.DisplayName = a.NameValue, a.NameValue
	covered := a.Covered()
	if len(covered) == len(soul.Items) {
		return s.confirm(ctx, r)
	}
	r.s.Covered = append([]string{}, covered...)
	for _, id := range covered {
		r.answers[id] = nil // 이미 있는 항목은 기존 글을 유지한다
	}
	for _, id := range soul.Items {
		if !slices.Contains(covered, id) {
			r.s.Steps = append(r.s.Steps, r.locale.Step(id))
		}
	}
	r.s.Phase = protocol.SoulPhaseAsking
	return s.ask(ctx, r)
}

// confirm은 "이대로 쓰기 / 일부 고치기"를 묻는다(4항목이 모두 있거나 너무 길어 확인하지 못함).
func (s *Soul) confirm(ctx context.Context, r *soulRun) error {
	if !r.s.Existing.TooLarge {
		r.s.Covered = slices.Clone(soul.Items)
	}
	r.s.Phase, r.s.DisplayName = protocol.SoulPhaseConfirmExisting, r.name
	if err := s.activity(ctx, r, r.s.SessionID+".confirm", protocol.SoulActivity{Kind: protocol.SoulKindConfirmExisting}); err != nil {
		return err
	}
	s.publish(r)
	return nil
}

// askAll은 4항목을 모두 묻는다. keepable이면 각 단계에 "그대로 두기"를 둔다(일부 고치기).
func (s *Soul) askAll(ctx context.Context, r *soulRun, keepable bool) error {
	r.answers, r.s.Covered, r.s.Steps = map[string]*string{}, []string{}, nil
	for _, id := range soul.Items {
		st := r.locale.Step(id)
		st.Keepable = keepable
		r.s.Steps = append(r.s.Steps, st)
	}
	r.s.Phase = protocol.SoulPhaseAsking
	return s.ask(ctx, r)
}

// ask는 답하지 않은 첫 단계의 질문을 기록하고 current로 둔다. 모두 답했으면 초안을 만든다.
func (s *Soul) ask(ctx context.Context, r *soulRun) error {
	for _, st := range r.s.Steps {
		if st.Answer != "" || st.Kept != nil {
			continue
		}
		if err := s.activity(ctx, r, r.s.SessionID+"."+st.ID+".q", protocol.SoulActivity{Kind: protocol.SoulKindQuestion, StepID: st.ID, Prompt: st.Prompt}); err != nil {
			return err
		}
		r.s.Current = st.ID
		s.publish(r)
		return nil
	}
	r.s.Current = ""
	s.draft(r, "")
	return nil
}

// draft는 초안(request가 있으면 다시 쓰기) 실행을 시작한다. 고치지 않은 기본 문구·너무 긴 글은 넘기지 않고 답만으로 쓴다.
func (s *Soul) draft(r *soulRun, request string) {
	in := soul.DraftInput{Answers: r.answers}
	if !r.file.IsDefault && !r.s.Existing.TooLarge {
		in.Existing = r.file.Content
	}
	if request != "" && r.s.Draft != nil {
		in.Draft, in.Request = r.s.Draft.Content, request
	}
	r.s.Phase, r.s.Error = protocol.SoulPhaseDrafting, nil
	s.publish(r)
	s.spawn(r, r.locale.Status.Drafting, func(ctx context.Context, o agent.OneShot) (string, error) {
		if in.Existing != "" {
			if err := s.logAccess(r, soul.Access{Action: soul.ActionRead, SHA256Before: r.file.SHA256, Chars: utf8.RuneCountInString(in.Existing)}); err != nil {
				return "", err // 기록 없이 모델에 보내지 않는다(fail-closed)
			}
		}
		ins, input := soul.DraftRun(r.locale, in)
		return o.Once(ctx, ins, input)
	}, s.drafted)
}

// drafted는 초안을 반영한다. 실패하면 앞 초안이 있으면 review로, 없으면 failed로(soul.revise로 다시 시도).
func (s *Soul) drafted(ctx context.Context, r *soulRun, out string, err error) error {
	content := soul.CleanDraft(out)
	if err == nil && content == "" {
		err = errors.New("빈 초안")
	}
	if err != nil {
		s.m.log.Warn("SOUL 초안 실패", "agent", r.s.AgentID, "err", err)
		r.s.Error = &protocol.SoulError{Code: protocol.CodeSoulDraftFailed, Message: "초안을 만들지 못했어요. 다시 시도해 주세요."}
		r.s.Phase = protocol.SoulPhaseFailed
		if r.s.Draft != nil {
			r.s.Phase = protocol.SoulPhaseReview
		}
		s.setStatus(r.s.AgentID, protocol.StateError, "성격 초안을 만들지 못함")
		s.publish(r)
		return nil
	}
	warnings := []string{}
	if soul.SecretLike(content) {
		warnings = append(warnings, protocol.SoulWarningSecretLike)
	}
	chars := utf8.RuneCountInString(content)
	if chars > soul.MaxContentRunes {
		warnings = append(warnings, protocol.SoulWarningTooLarge)
	}
	left := int64(soul.MaxRevisions - r.revises)
	r.drafts++
	n, c := int64(r.drafts), int64(chars)
	if err := s.activity(ctx, r, r.s.SessionID+".draft."+strconv.Itoa(r.drafts), protocol.SoulActivity{Kind: protocol.SoulKindDraft, N: &n, Chars: &c}); err != nil {
		s.m.log.Error("초안 기록 저장 실패", "agent", r.s.AgentID, "err", err) // 표시용 기록이라 진행은 이어 간다
	}
	r.s.Draft = &protocol.SoulDraft{Content: content, Warnings: warnings, RevisesLeft: left}
	r.s.Phase = protocol.SoulPhaseReview
	s.publish(r)
	return nil
}

// spawn은 모델 실행을 잠금 밖 고루틴에서 돌리고, 끝나면 m.save를 잡고 진행이 그대로일 때만 done을 부른다.
// 진행 동안 상태 레코드 soul(working)을 두고, 끝나면 지운다(done이 error로 바꿀 수 있음).
func (s *Soul) spawn(r *soulRun, msg string, run func(context.Context, agent.OneShot) (string, error), done func(context.Context, *soulRun, string, error) error) {
	_, o, _ := capable(s.m.drivers[r.s.AgentID])
	sid, phase := r.s.SessionID, r.s.Phase
	if s.m.isHalted() { // 저장 중에 킬 스위치가 켜지고 soul_changed로 다시 분석하는 경우: 모델을 부르지 않는다(실패로 처리)
		run = func(context.Context, agent.OneShot) (string, error) { return "", errors.New("킬 스위치") }
	}
	s.setStatus(r.s.AgentID, protocol.StateWorking, msg)
	ctx, cancel := context.WithTimeout(s.m.ctx, onceTimeout)
	r.cancel = cancel
	s.m.wg.Go(func() {
		out, err := run(ctx, o)
		cancel()
		var refused *agent.RefusedError
		if errors.As(err, &refused) { // 도구가 이미 돌았을 수 있다: 이름과 남긴 세션을 남겨 사람이 확인할 수 있게
			s.m.log.Warn("분석·초안 실행에서 도구 호출을 감지해 멈춤", "agent", r.s.AgentID, "tool", refused.Tool, "agentSession", refused.Session)
			s.logAccess(r, soul.Access{Action: soul.ActionRefused, Tool: refused.Tool, AgentSession: refused.Session})
		}
		s.m.save.Lock()
		defer s.m.save.Unlock()
		if cur := s.runs[r.s.AgentID]; cur != r || r.s.SessionID != sid || r.s.Phase != phase {
			return // 그 사이 취소·만료됨. 상태 레코드는 end가 지웠고, 지금 것은 새 진행의 것이라 건드리지 않는다
		}
		r.cancel = nil
		s.clearStatus(r.s.AgentID)
		if s.m.ctx.Err() != nil {
			return // 커넥터 종료: 진행은 다음 시작 때 expired로 닫힌다
		}
		sctx, scancel := s.m.storeCtx()
		defer scancel()
		derr := done(sctx, r, out, err)
		switch {
		case derr != nil:
			s.m.log.Error("온보딩 기록 저장 실패", "agent", r.s.AgentID, "err", derr)
			r.s.Error = &protocol.SoulError{Code: protocol.CodeStoreFailed, Message: "기록을 저장하지 못했어요. 다시 시작해 주세요."}
		case refused != nil:
			what := "초안"
			if phase == protocol.SoulPhaseAnalyzing {
				what = "분석"
			}
			r.s.Error = &protocol.SoulError{Code: protocol.CodeSoulToolRefused, Message: what + " 중 도구 호출이 감지되어 중단했어요."}
		case errors.Is(err, errAccessLog):
			r.s.Error = &protocol.SoulError{Code: protocol.CodeStoreFailed, Message: "기록을 남기지 못해 진행하지 않았어요. 잠시 뒤 다시 시도해 주세요."}
		default:
			return
		}
		s.publish(r)
	})
}

// find는 진행을 찾고 revision을 맞춰 본다. 없거나 다르면 error를 보내고 nil(m.save를 잡고 부른다).
func (s *Soul) find(f protocol.Envelope, sid string, base *int64) *soulRun {
	for _, r := range s.runs {
		if r.s.SessionID != sid {
			continue
		}
		if base != nil && *base != r.s.Revision {
			s.m.fail(f, protocol.CodeSoulConflict, "다른 기기에서 먼저 바뀌었어요. 최신 내용으로 다시 보여 줍니다", nil)
			s.emitSession(r)
			return nil
		}
		return r
	}
	s.m.fail(f, protocol.CodeUnknownSoul, "끝났거나 없는 진행입니다: "+sid, nil)
	return nil
}

// enter는 처리기 공통 앞부분이다: 본문 해석, 킬 스위치, 진행 찾기. 잠금을 잡은 채로 돌려준다(ok면 호출자가 unlock).
func (s *Soul) enter(f protocol.Envelope, v any, sid func() (string, *int64), haltOK bool) (*soulRun, bool) {
	if err := decode(f.Body, v); err != nil {
		s.m.fail(f, protocol.CodeInvalidBody, "본문이 잘못되었습니다", err)
		return nil, false
	}
	if !haltOK && s.m.isHalted() {
		s.m.fail(f, protocol.CodeHalted, msgHalted, nil)
		return nil, false
	}
	s.m.save.Lock()
	id, base := sid()
	r := s.find(f, id, base)
	if r == nil {
		s.m.save.Unlock()
		return nil, false
	}
	return r, true
}

func (s *Soul) answer(device string, f protocol.Envelope, _ time.Time) error {
	var b protocol.SoulAnswer
	r, ok := s.enter(f, &b, func() (string, *int64) { return b.SessionID, &b.BaseRevision }, false)
	if !ok {
		return nil
	}
	defer s.m.save.Unlock()
	i := slices.IndexFunc(r.s.Steps, func(st protocol.SoulStep) bool { return st.ID == b.StepID })
	if r.s.Phase != protocol.SoulPhaseAsking || b.StepID != r.s.Current || i < 0 {
		return s.m.fail(f, protocol.CodeSoulInvalid, "지금 답할 단계가 아닙니다", nil)
	}
	st := &r.s.Steps[i]
	keep := b.Keep != nil && *b.Keep
	ctx, cancel := s.m.storeCtx()
	defer cancel()
	if keep {
		if !st.Keepable || b.Text != "" {
			return s.m.fail(f, protocol.CodeSoulInvalid, "이 단계는 그대로 둘 수 없습니다", nil)
		}
		if err := s.activity(ctx, r, r.s.SessionID+"."+st.ID+".kept", protocol.SoulActivity{Kind: protocol.SoulKindKept, StepID: st.ID}); err != nil {
			return err
		}
		t := true
		st.Kept, r.answers[st.ID] = &t, nil
		return s.ask(ctx, r)
	}
	if code, msg := checkText(b.Text, st.MaxChars); code != "" {
		return s.m.fail(f, code, msg, nil)
	}
	if st.ID == protocol.SoulItemName && !soul.ValidName(b.Text) {
		return s.m.fail(f, protocol.CodeSoulInvalid, "이름은 한 줄로 40자 이하입니다", nil)
	}
	if soul.SecretLike(b.Text) && (b.ConfirmSecret == nil || !*b.ConfirmSecret) {
		return s.m.fail(f, protocol.CodeSoulSecretLike, r.locale.Texts.SecretWarning, nil) // 저장하지 않는다: 기록에 남는 것은 늘 사용자의 확인 뒤
	}
	if err := s.userMessage(ctx, r, device, f.ID, b.Text); err != nil {
		return err // 500: 바꾼 것이 없으니 다시 보내면 다시 처리한다
	}
	text := b.Text
	st.Answer, r.answers[st.ID] = text, &text
	if st.ID == protocol.SoulItemName {
		r.s.DisplayName = strings.TrimSpace(text)
	}
	return s.ask(ctx, r)
}

// checkText는 soul.CheckText 결과를 오류 코드로 바꾼다.
func checkText(text string, max int) (code, msg string) {
	switch soul.CheckText(text, max) {
	case nil:
		return "", ""
	case soul.ErrTooLarge:
		return protocol.CodeSoulTooLarge, "글이 너무 깁니다(" + strconv.Itoa(max) + "자 이하)"
	}
	return protocol.CodeSoulInvalid, "빈 글이거나 쓸 수 없는 문자가 있습니다"
}

func (s *Soul) revise(device string, f protocol.Envelope, _ time.Time) error {
	var b protocol.SoulRevise
	r, ok := s.enter(f, &b, func() (string, *int64) { return b.SessionID, &b.BaseRevision }, false)
	if !ok {
		return nil
	}
	defer s.m.save.Unlock()
	if r.s.Phase != protocol.SoulPhaseReview && r.s.Phase != protocol.SoulPhaseFailed {
		return s.m.fail(f, protocol.CodeSoulInvalid, "지금은 다시 쓸 수 없습니다", nil)
	}
	if r.revises >= soul.MaxRevisions {
		return s.m.fail(f, protocol.CodeSoulLimit, "다시 쓰기는 "+strconv.Itoa(soul.MaxRevisions)+"번까지입니다", nil)
	}
	if code, msg := checkText(b.Instruction, soul.MaxRevisionRunes); code != "" {
		return s.m.fail(f, code, msg, nil)
	}
	if soul.SecretLike(b.Instruction) && (b.ConfirmSecret == nil || !*b.ConfirmSecret) {
		return s.m.fail(f, protocol.CodeSoulSecretLike, r.locale.Texts.SecretWarning, nil)
	}
	ctx, cancel := s.m.storeCtx()
	defer cancel()
	if err := s.userMessage(ctx, r, device, f.ID, b.Instruction); err != nil {
		return err
	}
	r.revises++
	if r.s.Draft != nil {
		r.s.Draft.RevisesLeft = int64(soul.MaxRevisions - r.revises)
	}
	s.draft(r, b.Instruction)
	return nil
}

// apply는 확인한 전문을 저장한다: 검증 → (잠금 밖) 백업·원자적 쓰기 → refresh-prompts → 상태 done. 실패하면 원본 그대로 review로.
func (s *Soul) apply(device string, f protocol.Envelope, _ time.Time) error {
	var b protocol.SoulApply
	r, ok := s.enter(f, &b, func() (string, *int64) { return b.SessionID, &b.BaseRevision }, false)
	if !ok {
		return nil
	}
	if r.s.Phase != protocol.SoulPhaseReview {
		s.m.save.Unlock()
		return s.m.fail(f, protocol.CodeSoulInvalid, "지금은 저장할 수 없습니다", nil)
	}
	if code, msg := checkText(b.Content, soul.MaxContentRunes); code != "" {
		s.m.save.Unlock()
		return s.m.fail(f, code, msg, nil)
	}
	if soul.SecretLike(b.Content) && (b.ConfirmSecret == nil || !*b.ConfirmSecret) { // 사용자가 미리보기에서 고친 글도 검사한다
		s.m.save.Unlock()
		return s.m.fail(f, protocol.CodeSoulSecretLike, r.locale.Texts.SecretWarning, nil)
	}
	p, _, _ := capable(s.m.drivers[r.s.AgentID])
	base := r.file.SHA256
	r.s.Phase, r.s.Error = protocol.SoulPhaseApplying, nil
	s.publish(r)
	s.m.save.Unlock()

	wctx, cancel := context.WithTimeout(context.WithoutCancel(s.m.ctx), callTimeout) // 시작한 쓰기는 종료 신호로 자르지 않는다
	w, werr := p.WriteSoul(wctx, b.Content, base)
	cancel()
	var refreshErr error
	if werr == nil {
		chars := utf8.RuneCountInString(b.Content)
		if w.BackupAt != "" {
			s.logAccess(r, soul.Access{Device: device, Action: soul.ActionBackup, SHA256Before: w.SHA256Before, BackupAt: w.BackupAt, Chars: int(r.s.Existing.Chars)})
		}
		s.logAccess(r, soul.Access{Device: device, Action: soul.ActionWrite, SHA256Before: w.SHA256Before, SHA256After: w.SHA256After, BackupAt: w.BackupAt, Chars: chars})
		rctx, cancel := context.WithTimeout(context.WithoutCancel(s.m.ctx), refreshWait)
		refreshErr = p.RefreshSoul(rctx)
		cancel()
	}

	s.m.save.Lock()
	defer s.m.save.Unlock()
	ctx, scancel := s.m.storeCtx()
	defer scancel()
	switch {
	case errors.Is(werr, agent.ErrSoulChanged):
		s.m.fail(f, protocol.CodeSoulChanged, "그 사이 다른 곳에서 SOUL.md가 바뀌었어요. 다시 확인합니다", nil)
		// 처음부터 다시 정하므로 새 진행 id를 쓴다: 기록 id(<sessionId>.<stepId>.q 등)가 겹쳐 두 번째 질문·초안이 빠지지 않게.
		r.s.SessionID = newSessionID()
		st, err := s.state(ctx, r.s.AgentID)
		if err == nil {
			st.Session = r.s.SessionID
			err = s.m.store.SaveSoulState(ctx, st)
		}
		var file agent.Soul
		if err == nil {
			file, err = p.ReadSoul(ctx)
		}
		if err == nil {
			err = s.decide(ctx, r, file)
		}
		if err != nil {
			s.m.log.Error("바뀐 SOUL.md를 다시 확인하지 못함", "agent", r.s.AgentID, "err", err)
			return s.end(ctx, r, "", protocol.SoulPhaseCancelled, "", nil)
		}
		return nil
	case werr != nil:
		code, msg := protocol.CodeSoulWriteFailed, "SOUL.md를 쓰지 못했어요. 지금 파일은 그대로입니다"
		if errors.Is(werr, agent.ErrSoulBackup) {
			code, msg = protocol.CodeSoulBackupFailed, "백업하지 못해 SOUL.md를 바꾸지 않았어요"
		}
		s.m.log.Error("SOUL.md 저장 실패", "agent", r.s.AgentID, "err", werr)
		r.s.Phase = protocol.SoulPhaseReview
		s.publish(r)
		return s.m.fail(f, code, msg, nil)
	}
	if refreshErr != nil {
		s.m.log.Warn("refresh-prompts 실패: 새 대화부터 반영", "agent", r.s.AgentID, "err", refreshErr)
		s.m.fail(f, protocol.CodeSoulRefreshFailed, "저장했어요. 이어지는 대화에는 반영하지 못해 새 대화부터 반영됩니다", nil)
	}
	chars := int64(utf8.RuneCountInString(b.Content))
	result := protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeApplied, DisplayName: r.s.DisplayName,
		Chars: &chars, Sha256Before: w.SHA256Before, Sha256After: w.SHA256After, BackupAt: w.BackupAt}
	return s.end(ctx, r, device, protocol.SoulPhaseDone, w.SHA256After, &result)
}

func (s *Soul) keep(device string, f protocol.Envelope, _ time.Time) error {
	var b protocol.SoulKeep
	r, ok := s.enter(f, &b, func() (string, *int64) { return b.SessionID, &b.BaseRevision }, false)
	if !ok {
		return nil
	}
	defer s.m.save.Unlock()
	if r.s.Phase != protocol.SoulPhaseConfirmExisting {
		return s.m.fail(f, protocol.CodeSoulInvalid, "지금은 이대로 쓸 수 없습니다", nil)
	}
	name := r.name
	if b.DisplayName != "" {
		if !soul.ValidName(b.DisplayName) {
			return s.m.fail(f, protocol.CodeSoulInvalid, "이름은 한 줄로 40자 이하입니다", nil)
		}
		name = strings.TrimSpace(b.DisplayName)
	}
	r.s.DisplayName = name
	ctx, cancel := s.m.storeCtx()
	defer cancel()
	return s.end(ctx, r, device, protocol.SoulPhaseDone, r.file.SHA256,
		&protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeKept, DisplayName: name})
}

func (s *Soul) reask(_ string, f protocol.Envelope, _ time.Time) error {
	var b protocol.SoulReask
	r, ok := s.enter(f, &b, func() (string, *int64) { return b.SessionID, &b.BaseRevision }, false)
	if !ok {
		return nil
	}
	defer s.m.save.Unlock()
	if r.s.Phase != protocol.SoulPhaseConfirmExisting {
		return s.m.fail(f, protocol.CodeSoulInvalid, "지금은 다시 물을 수 없습니다", nil)
	}
	ctx, cancel := s.m.storeCtx()
	defer cancel()
	return s.askAll(ctx, r, !r.s.Existing.TooLarge) // 너무 긴 글은 초안에 넘기지 않으므로 "그대로 두기"가 뜻이 없다
}

// cancel은 "나중에 하기"다. 킬 스위치 중에도 받는다. onboarding이고 아직 needed면 skipped, 그 밖에는 상태를 바꾸지 않는다.
func (s *Soul) cancel(_ string, f protocol.Envelope, _ time.Time) error {
	var b protocol.SoulCancel
	r, ok := s.enter(f, &b, func() (string, *int64) { return b.SessionID, nil }, true)
	if !ok {
		return nil
	}
	defer s.m.save.Unlock()
	if r.s.Phase == protocol.SoulPhaseApplying {
		return s.m.fail(f, protocol.CodeSoulInvalid, "저장하는 중에는 취소할 수 없습니다", nil)
	}
	ctx, cancel := s.m.storeCtx()
	defer cancel()
	return s.end(ctx, r, "", protocol.SoulPhaseCancelled, "",
		&protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeSkipped})
}

// end는 진행을 끝낸다: 결과 기록, 상태 저장(done이면 표시 이름·SHA·기기, skipped는 needed였던 onboarding만), 마지막 soul.session,
// 진행 삭제(초안 전문·답이 메모리에서 사라진다). 상태 저장 실패는 앱에 알리고 진행은 끝낸다(파일은 이미 바뀌었을 수 있다).
func (s *Soul) end(ctx context.Context, r *soulRun, device, phase, sha string, result *protocol.SoulActivity) error {
	if result != nil {
		if err := s.activity(ctx, r, r.s.SessionID+".result", *result); err != nil {
			s.m.log.Error("온보딩 결과 기록 저장 실패", "agent", r.s.AgentID, "err", err)
		}
	}
	st, err := s.state(ctx, r.s.AgentID)
	if err == nil {
		st.Session = ""
		switch {
		case phase == protocol.SoulPhaseDone:
			st.Status, st.SHA256, st.DoneAt, st.DoneBy = protocol.SoulDone, sha, time.Now(), device
			if r.s.DisplayName != "" { // 이름을 새로 정하지 않았으면(이름 후보 없음) 전에 정한 이름을 둔다
				st.DisplayName = r.s.DisplayName
			}
		case result != nil && result.Outcome == protocol.SoulOutcomeSkipped && r.s.Purpose == protocol.SoulPurposeOnboarding && st.Status == protocol.SoulNeeded:
			st.Status = protocol.SoulSkipped
		}
		err = s.m.store.SaveSoulState(ctx, st)
	}
	if err != nil {
		s.m.log.Error("온보딩 상태 저장 실패", "agent", r.s.AgentID, "err", err)
		env := protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: protocol.CodeStoreFailed, Message: "성격 정하기 상태를 저장하지 못했습니다"})
		env.AgentID = r.s.AgentID
		s.m.emit(env)
	}
	if r.cancel != nil {
		r.cancel() // 취소한 진행의 분석·초안 실행을 멈춘다(토큰 낭비 방지)
	}
	s.clearStatus(r.s.AgentID)
	r.s.Phase, r.s.Current = phase, ""
	if phase == protocol.SoulPhaseCancelled {
		r.s.Draft = nil
	}
	s.publish(r)
	if r.timer != nil {
		r.timer.Stop()
	}
	delete(s.runs, r.s.AgentID)
	return nil
}

// publish는 진행이 바뀌었음을 알린다: revision +1, 만료 타이머를 다시 맞추고 모든 기기에 soul.session.
func (s *Soul) publish(r *soulRun) {
	r.s.Revision++
	if r.timer != nil {
		r.timer.Stop()
	}
	if r.s.Phase != protocol.SoulPhaseDone && r.s.Phase != protocol.SoulPhaseCancelled {
		sid := r.s.SessionID
		r.timer = time.AfterFunc(s.idle, func() { s.expire(r.s.AgentID, sid) })
	}
	s.emitSession(r)
}

func (s *Soul) emitSession(r *soulRun) { s.m.emit(s.sessionEnvelope(r)) }

// sessionEnvelope는 soul.session 봉투다. 스트림과 재연결 스냅숏이 같은 모양(agentId 포함)을 쓴다.
func (s *Soul) sessionEnvelope(r *soulRun) protocol.Envelope {
	env := protocol.NewEnvelope(protocol.ChAntee, protocol.SoulSessionUpdate{Type: protocol.MsgSoulSession, Session: wire(r)})
	env.AgentID = r.s.AgentID
	return env
}

// expire는 24시간 손대지 않은 진행을 버린다(기록에 result(expired)).
func (s *Soul) expire(agentID, sid string) {
	s.m.save.Lock()
	defer s.m.save.Unlock()
	r := s.runs[agentID]
	if r == nil || r.s.SessionID != sid || r.s.Phase == protocol.SoulPhaseApplying {
		return
	}
	ctx, cancel := s.m.storeCtx()
	defer cancel()
	s.end(ctx, r, "", protocol.SoulPhaseCancelled, "", &protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeExpired})
}

// wire는 앱에 보낼 진행이다. 기존 전문은 확인·미리보기에서만, 상한 안일 때만 싣는다(PROTOCOL.md §6C).
func wire(r *soulRun) protocol.SoulSession {
	w := r.s
	w.Steps = slices.Clone(r.s.Steps)
	if (w.Phase == protocol.SoulPhaseConfirmExisting || w.Phase == protocol.SoulPhaseReview) && r.file.Exists && !w.Existing.TooLarge {
		w.Existing.Content = r.file.Content
	}
	if w.Steps == nil {
		w.Steps = []protocol.SoulStep{}
	}
	if w.Covered == nil {
		w.Covered = []string{}
	}
	return w
}

// activity는 온보딩 대화에 SOUL 기록 하나를 남기고(같은 id면 한 번만) 모든 기기에 ACTIVITY_SNAPSHOT으로 보낸다.
func (s *Soul) activity(ctx context.Context, r *soulRun, id string, c protocol.SoulActivity) error {
	c.SessionID = r.s.SessionID
	content := encode(c)
	added, err := s.m.store.AppendMessage(ctx, store.Message{ThreadID: r.threadID, ID: id, CreatedAt: time.Now(),
		Body: encode(protocol.ActivityMessage{ID: id, Role: "activity", ActivityType: protocol.ActivitySoul, Content: content})})
	if err != nil || !added {
		return err
	}
	env := protocol.NewEnvelope(protocol.ChAGUI, protocol.ActivitySnapshot{Type: protocol.TypeActivitySnapshot, MessageID: id,
		ActivityType: protocol.ActivitySoul, Content: content, Base: protocol.Base{Timestamp: time.Now().UnixMilli()}})
	env.AgentID, env.ThreadID = r.s.AgentID, r.threadID
	s.m.emit(env)
	s.m.announce(ctx, r.threadID)
	return nil
}

// userMessage는 사용자의 답(또는 다시 쓰기 요청)을 온보딩 대화에 남기고 모든 기기에 사용자 메시지로 보낸다(§6B 에코와 같다).
func (s *Soul) userMessage(ctx context.Context, r *soulRun, device, id, text string) error {
	at := time.Now()
	added, err := s.m.store.AppendMessage(ctx, store.Message{ThreadID: r.threadID, ID: id, Device: device, CreatedAt: at,
		Body: encode(protocol.UserMessage{ID: id, Role: "user", Content: text}), Preview: clip(text, previewRunes)})
	if err != nil || !added {
		return err
	}
	base := protocol.Base{Timestamp: at.UnixMilli()}
	var echo []protocol.Envelope
	for _, e := range []protocol.Event{
		protocol.TextMessageStart{Type: protocol.TypeTextMessageStart, MessageID: id, Role: "user", Base: base},
		protocol.TextMessageContent{Type: protocol.TypeTextMessageContent, MessageID: id, Delta: text, Base: base},
		protocol.TextMessageEnd{Type: protocol.TypeTextMessageEnd, MessageID: id, Base: base},
	} {
		env := protocol.NewEnvelope(protocol.ChAGUI, e)
		env.AgentID, env.ThreadID = r.s.AgentID, r.threadID
		echo = append(echo, env)
	}
	s.m.emit(echo...)
	s.m.announce(ctx, r.threadID)
	return nil
}

func (s *Soul) setStatus(agentID, state, msg string) {
	id := status.SoulID
	env := protocol.NewEnvelope(protocol.ChStatus, protocol.StatusBody{Op: protocol.OpUpsert, Record: &protocol.StatusRecord{
		AgentID: agentID, ID: &id, State: state, Msg: status.Truncate(msg, status.MaxMsg), UpdatedAt: now()}})
	env.AgentID = agentID
	s.m.emit(env)
}

// clearStatus는 soul 레코드를 지운다. 실패(error) 레코드는 남긴다: 다음 실행이 시작될 때 working으로 바뀐다.
func (s *Soul) clearStatus(agentID string) {
	id := status.SoulID
	env := protocol.NewEnvelope(protocol.ChStatus, protocol.StatusBody{Op: protocol.OpClear,
		Record: &protocol.StatusRecord{AgentID: agentID, ID: &id, State: protocol.StateIdle}}) // 스키마상 state 필수, clear에서는 의미 없음
	env.AgentID = agentID
	s.m.emit(env)
}

// errAccessLog는 접근 로그를 쓰지 못했다는 뜻이다. 읽기(모델로 보내기) 전이면 진행하지 않는다.
var errAccessLog = errors.New("접근 로그를 쓰지 못함")

func (s *Soul) logAccess(r *soulRun, a soul.Access) error {
	if s.access == nil {
		return nil
	}
	a.AgentID = r.s.AgentID
	if a.Device == "" {
		a.Device = r.device
	}
	if err := s.access.Append(a); err != nil {
		s.m.log.Error("접근 로그를 남기지 못함", "agent", r.s.AgentID, "action", a.Action, "err", err)
		return errAccessLog
	}
	return nil
}

// soulThread는 threadID가 그 에이전트의 온보딩 대화인가다. 이 대화로 온 run.start는 거절한다(Hermes 세션이 아니다).
func (m *Manager) soulThread(ctx context.Context, agentID, threadID string) (bool, error) {
	if threadID == "" {
		return false, nil
	}
	st, err := m.store.SoulState(ctx, agentID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil && st.ThreadID == threadID, err
}
