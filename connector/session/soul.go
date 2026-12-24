package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
// 저장은 커넥터가 백업 후 원자적으로(agent.Persona). 진행(SoulSession·답·초안)은 store.SoulProgress에, 상태·표시 이름은
// store.SoulState에, 질문과 답은 에이전트의 기본 채팅에 남긴다(2026-12-24 사용자 결정: 따로 대화를 만들지 않는다. 그 전 설치가 만든
// "에이전트 성격 정하기" 대화는 지우지 않고 읽기 전용으로 둔다). SOUL.md 전문은 대화 기록·진행·로그에 넣지 않는다.
//
// 진행 저장(2026-12-22 사용자 결정, ADR-032): 단계가 바뀔 때마다 publish가 먼저 store에 쓰고(revision +1, 조건부) 그다음 앱에 보낸다.
// 쓰지 못하면 진행을 바꾸기 전 모양으로 되돌린다(atomic): 저장하지 못한 전이는 없던 일이다. 진행은 끝날 때(done·cancelled)만 지우고
// 시간으로 버리지 않는다. 커넥터가 다시 시작하면 resume이 저장된 진행을 불러 그 단계부터 이어 간다.
//
// 잠금: 진행 상태를 바꾸는 일은 모두 m.save를 잡고 한다(저장 순서 = 보내는 순서, 두 기기가 함께 답해도 한 번에 하나).
// 모델 실행(Once)·파일 쓰기·refresh-prompts처럼 오래 걸리는 일은 잠금 밖에서 하고, 그동안은 phase(analyzing·drafting·applying)가
// 다른 요청을 막는다. 끝나면 다시 잡고 진행이 그대로인지(sessionId·phase) 확인한 뒤 반영한다.

const (
	onceTimeout = 3 * time.Minute // 분석·초안 실행 하나의 상한
	refreshWait = 30 * time.Second
	savedV      = 1 // soulSaved 모양의 버전. 모르는 버전의 진행은 이어 가지 않고 expired로 닫는다
)

// Soul은 SOUL 온보딩 처리기다. NewSoul로 만들고 Handlers·Queries를 server.Config에 더한다.
type Soul struct {
	m      *Manager
	agents []protocol.Agent // 설정 순서의 에이전트(id, kind)
	steps  soul.Steps
	access *soul.AccessLog
	runs   map[string]*soulRun // agentId → 진행(에이전트마다 많아야 하나). store.SoulProgress를 불러 둔 것. m.save로 보호
}

// soulRun은 진행 하나다. s가 앱에 보내는 모양이고 나머지는 커넥터만 안다. cancel·file.Content 말고는 모두 store에 저장한다(soulSaved).
type soulRun struct {
	s        protocol.SoulSession
	locale   *soul.Locale
	loc      string     // soul.begin이 준 로캘(다시 불러올 때 같은 문구를 고른다)
	threadID string     // 질문·답을 남길 대화(새 진행은 기본 채팅). 저장한다: 기본 채팅이 아닌 옛 대화로 시작한 진행도 그 대화에서 이어 간다
	device   string     // 시작한 기기(접근 로그)
	file     agent.Soul // 진행을 시작할 때 읽은 SOUL.md. Content는 메모리에만(저장하지 않고 이어 갈 때 다시 읽는다)
	answers  map[string]*string
	name     string             // 분석이 찾은 이름 후보
	drafts   int                // 이 진행에서 만든 초안 수(기록 id)
	revises  int                // soul.revise를 받은 수(실패한 첫 초안 재시도 포함, 상한 soul.MaxRevisions)
	writing  string             // applying 동안 쓰려는 글의 SHA-256. 쓰는 도중 재시작되면 파일과 비교해 이미 썼는지 안다(글 자체는 저장하지 않는다)
	applier  string             // applying을 시작한 기기(soul.apply를 보낸 기기). 재시작 뒤 done으로 끝낼 때 DoneBy·접근 로그에 쓴다
	frame    string             // 마지막으로 반영한 앱 프레임의 봉투 id(같은 프레임을 다시 받으면 적용하지 않는다)
	cancel   context.CancelFunc // 도는 모델 실행(있으면). end가 불러 취소한 진행의 실행을 멈춘다
	// needsDecide는 다시 정해야 하는 진행이다(재시작 때 analyzing이었거나 꺼진 사이 SOUL.md가 바뀜). 시작할 때는 모델을 부르지 않고
	// (사용자 없이 SOUL.md를 모델에 보내지 않는다) 다음 soul.begin이 그 기기 이름으로 decide를 돌린다. 저장하지 않는 값이다.
	needsDecide bool
}

// soulSaved는 store.SoulProgress.Data의 모양이다(이 패키지만 안다). SOUL.md 원문(existing.content)은 넣지 않는다:
// SoulSession.Existing.Content는 wire에서만 채운다. 초안 전문(Session.Draft)은 review를 이어 가려면 필요해 넣는다
// (connector.db는 0600, 진행이 끝나면 지운다).
type soulSaved struct {
	V       int                  `json:"v"`
	Session protocol.SoulSession `json:"session"`
	Locale  string               `json:"locale,omitempty"`
	Thread  string               `json:"thread,omitempty"` // 비면 SoulState.ThreadID(이 값을 저장하기 전 버전의 진행)
	Device  string               `json:"device,omitempty"`
	File    struct {
		Exists    bool   `json:"exists"`
		IsDefault bool   `json:"isDefault"`
		SHA256    string `json:"sha256"`
	} `json:"file"`
	Answers map[string]*string `json:"answers"`
	Name    string             `json:"name,omitempty"`
	Drafts  int                `json:"drafts"`
	Revises int                `json:"revises"`
	Writing string             `json:"writing,omitempty"`
	Applier string             `json:"applier,omitempty"`
	Frame   string             `json:"frame,omitempty"`
}

// saved는 r을 저장할 모양으로 만든다. JSON으로 옮기므로 되돌리기(restore)에 써도 r과 메모리를 나누지 않는다.
func (r *soulRun) saved() []byte {
	v := soulSaved{V: savedV, Session: r.s, Locale: r.loc, Thread: r.threadID, Device: r.device, Answers: r.answers, Name: r.name,
		Drafts: r.drafts, Revises: r.revises, Writing: r.writing, Applier: r.applier, Frame: r.frame}
	v.File.Exists, v.File.IsDefault, v.File.SHA256 = r.file.Exists, r.file.IsDefault, r.file.SHA256
	v.Session.Existing.Content = "" // 원문은 저장하지 않는다(늘 비어 있지만 한 번 더)
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // 문자열·숫자·포인터뿐인 구조체라 실패하지 않는다
	}
	return b
}

// restore는 saved가 만든 값으로 r을 되돌린다. file.Content는 SHA가 같을 때만 그대로 둔다. 모르는 모양이면 false.
func (r *soulRun) restore(b []byte) bool {
	var v soulSaved
	if json.Unmarshal(b, &v) != nil || v.V != savedV {
		return false
	}
	content := ""
	if r.file.SHA256 == v.File.SHA256 {
		content = r.file.Content
	}
	r.s, r.loc, r.device, r.answers, r.name = v.Session, v.Locale, v.Device, v.Answers, v.Name
	if v.Thread != "" {
		r.threadID = v.Thread
	}
	r.drafts, r.revises, r.writing, r.applier, r.frame = v.Drafts, v.Revises, v.Writing, v.Applier, v.Frame
	r.file = agent.Soul{Content: content, Exists: v.File.Exists, IsDefault: v.File.IsDefault, SHA256: v.File.SHA256}
	if r.answers == nil {
		r.answers = map[string]*string{}
	}
	return true
}

// atomic은 f로 진행을 바꾼다. f가 에러를 내면(대개 저장 실패) r을 들어오기 전 모양으로 되돌린다. frame은 이 변경을 일으킨 앱 프레임 id다.
func (s *Soul) atomic(r *soulRun, frame string, f func() error) error {
	before, file := r.saved(), r.file
	r.frame = frame
	if err := f(); err != nil {
		r.restore(before)
		r.file = file
		return err
	}
	return nil
}

// NewSoul은 지난 실행에서 끝나지 못한 진행을 불러 이어 간다(resume). agents는 welcome에 보낼 에이전트 목록의 바탕(id, kind)이다.
func NewSoul(m *Manager, agents []protocol.Agent, steps soul.Steps, access *soul.AccessLog) *Soul {
	s := &Soul{m: m, agents: agents, steps: steps, access: access, runs: map[string]*soulRun{}}
	m.save.Lock()
	defer m.save.Unlock()
	ctx, cancel := m.storeCtx()
	defer cancel()
	for _, a := range agents {
		if _, err := s.resume(ctx, a.ID); err != nil {
			m.log.Error("저장된 온보딩 진행을 불러오지 못함(다음 soul.begin 때 다시 시도)", "agent", a.ID, "err", err)
		}
	}
	return s
}

// resume은 저장된 진행을 불러 s.runs에 둔다(m.save를 잡고 부른다). 진행이 없으면 nil, nil. 모델은 부르지 않는다.
// 모델 실행·파일 쓰기 도중에 꺼진 진행은 안전한 단계로 되돌린다(PROTOCOL.md §6C "재시작"):
//   - applying: 파일 SHA가 쓰려던 글과 같으면 이미 썼으므로 done(접근 로그 write, refresh-prompts. 돌려주는 r은 끝난 진행이고
//     s.runs에 없다), 아니면 review(쓰지 않음. 다시 저장하면 된다)
//   - 꺼진 사이 SOUL.md가 바뀜(SHA 다름)·analyzing: needsDecide로 표시만 한다. 다음 soul.begin이 다시 정한다(redecide)
//   - drafting: 초안이 있으면 review, 없으면 failed에 soul_draft_failed(사용자가 soul.revise로 다시 요청)
//   - 그 밖(asking·confirmExisting·review·failed): 그대로
//
// 저장된 모양을 읽지 못하면 이어 가지 않고 result(expired)로 닫는다. SOUL.md를 읽지 못하면 진행은 그대로 두고 에러다.
func (s *Soul) resume(ctx context.Context, agentID string) (*soulRun, error) {
	p, err := s.m.store.SoulProgress(ctx, agentID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st, err := s.state(ctx, agentID)
	if err != nil {
		return nil, err
	}
	r := &soulRun{threadID: st.ThreadID, s: protocol.SoulSession{SessionID: p.SessionID, AgentID: agentID, Revision: p.Revision}}
	persona, _, ok := capable(s.m.drivers[agentID])
	if !ok || !r.restore(p.Data) {
		s.m.log.Warn("이어 갈 수 없는 온보딩 진행을 닫음", "agent", agentID, "supported", ok)
		if err := s.m.store.EndSoulProgress(ctx, st); err != nil {
			return nil, err
		}
		if err := s.activity(ctx, r, p.SessionID+".result", protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeExpired}); err != nil {
			s.m.log.Error("온보딩 결과 기록 저장 실패", "agent", agentID, "err", err)
		}
		return nil, nil
	}
	r.s.Revision = p.Revision // 저장소의 revision이 원천
	r.locale = s.steps.For(r.loc)
	r.s.Texts = r.locale.Texts
	file, err := persona.ReadSoul(ctx)
	if err != nil {
		return nil, err
	}
	s.runs[agentID] = r
	reverted := false
	if r.s.Phase == protocol.SoulPhaseApplying {
		if file.SHA256 == r.writing {
			chars := utf8.RuneCountInString(file.Content)
			c64 := int64(chars)
			s.m.log.Info("저장 도중 꺼진 온보딩: SOUL.md는 이미 써졌음", "agent", agentID)
			err := s.end(ctx, r, r.applier, protocol.SoulPhaseDone, file.SHA256, &protocol.SoulActivity{Kind: protocol.SoulKindResult,
				Outcome: protocol.SoulOutcomeApplied, DisplayName: r.s.DisplayName, Chars: &c64, Sha256Before: r.file.SHA256, Sha256After: file.SHA256})
			if err != nil {
				delete(s.runs, agentID) // 저장소에는 applying이 남아 다음에 다시 시도한다
				return nil, err
			}
			// 쓰기 뒤 접근 로그·refresh-prompts 전에 꺼졌을 수 있다: 로그는 겹쳐도 빠지는 것보다 낫고, refresh는 여러 번 해도 같다.
			s.logAccess(agentID, r.applier, soul.Access{Action: soul.ActionWrite, SHA256Before: r.file.SHA256, SHA256After: file.SHA256, Chars: chars})
			s.m.wg.Go(func() {
				rctx, cancel := context.WithTimeout(s.m.ctx, refreshWait)
				defer cancel()
				if err := persona.RefreshSoul(rctx); err != nil {
					s.m.log.Warn("refresh-prompts 실패: 새 대화부터 반영", "agent", agentID, "err", err)
				}
			})
			return r, nil
		}
		r.s.Phase, r.writing, r.applier, reverted = protocol.SoulPhaseReview, "", "", true
	}
	r.needsDecide = file.SHA256 != r.file.SHA256 || r.s.Phase == protocol.SoulPhaseAnalyzing
	err = s.atomic(r, r.frame, func() error {
		switch {
		case r.needsDecide:
			// 모델은 사용자가 있을 때(다음 soul.begin) 부른다. applying에서 되돌린 review는 아래에서 저장한다
		case r.s.Phase == protocol.SoulPhaseDrafting:
			r.s.Phase, r.s.Error = protocol.SoulPhaseFailed, &protocol.SoulError{Code: protocol.CodeSoulDraftFailed, Message: "커넥터가 다시 시작되어 초안을 만들지 못했어요. 다시 시도해 주세요."}
			if r.s.Draft != nil {
				r.s.Phase = protocol.SoulPhaseReview
			}
			r.file = file
			return s.publish(ctx, r)
		default:
			r.file = file
		}
		if reverted {
			return s.publish(ctx, r)
		}
		return nil
	})
	if err != nil {
		delete(s.runs, agentID)
		return nil, err
	}
	return r, nil
}

// redecide는 needsDecide인 진행을 지금 파일로 다시 정한다(m.save를 잡고 부른다). device는 요청한 기기다(접근 로그).
// 파일이 진행을 시작할 때와 다르면 soul_changed처럼 새 진행 id를 쓴다(기록 id가 겹치지 않게).
func (s *Soul) redecide(ctx context.Context, r *soulRun, device string) error {
	p, _, _ := capable(s.m.drivers[r.s.AgentID])
	return s.atomic(r, r.frame, func() error {
		file, err := p.ReadSoul(ctx)
		if err != nil {
			return err
		}
		if file.SHA256 != r.file.SHA256 {
			r.s.SessionID = newSessionID()
		}
		r.device = device
		if err := s.decide(ctx, r, file); err != nil {
			return err
		}
		r.needsDecide = false
		return nil
	})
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

// Volatile은 server.Config.Volatile이다: 수신함 파일에 본문을 남기지 않을 type. 진행은 store에 있어 본문이 없어도 이어 가지만,
// 처리기가 거절하기 전에 수신함이 먼저 쓰므로 비밀 모양 글(답·다시 쓰기 요청·고친 전문)과 SOUL.md 전문(soul.apply)이 디스크에
// 남지 않게 이 셋만 뺀다. keep·reask·cancel 본문에는 그런 글이 없어 다른 메시지처럼 남기고 재시작 때 다시 처리한다.
func (s *Soul) Volatile() map[string]bool {
	return map[string]bool{protocol.MsgSoulAnswer: true, protocol.MsgSoulRevise: true, protocol.MsgSoulApply: true}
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
	sctx, cancel := s.m.storeCtx()
	defer cancel()
	r := s.runs[b.AgentID]
	if r == nil { // 시작할 때 불러오지 못한 진행이 있으면 다시 시도한다(새로 만들면 저장된 답을 잃는다)
		var err error
		if r, err = s.resume(sctx, b.AgentID); err != nil {
			return nil, err
		}
	}
	if r != nil && r.needsDecide {
		if err := s.redecide(sctx, r, device); err != nil {
			return nil, err
		}
	}
	if r != nil { // resume이 done으로 끝낸 진행이면 끝난 진행을 돌려준다(새로 만들지 않는다)
		return protocol.SoulSessionUpdate{Type: protocol.MsgSoulSession, Session: wire(r)}, nil
	}
	file, err := p.ReadSoul(ctx)
	if err != nil {
		s.m.log.Error("SOUL.md를 읽지 못함", "agent", b.AgentID, "err", err)
		return nil, reject(http.StatusUnprocessableEntity, protocol.CodeSoulInvalid, "SOUL.md를 읽지 못했습니다(일반 파일이 아니거나, 권한이 없거나, 4MiB를 넘음)")
	}
	loc := s.steps.For(b.Locale)
	// 질문·답은 기본 채팅에 남긴다. 대화는 사용자가 따로 만들거나 이어 가자고 할 때만 나뉜다(ADR-032).
	thread, err := s.m.mainThread(sctx, b.AgentID)
	if err != nil {
		return nil, err
	}
	if s.m.threadBusy(thread) { // 질문 기록이 답하는 중인 실행의 메시지 사이에 끼지 않게
		return nil, reject(http.StatusConflict, protocol.CodeSoulBusy, "대화가 진행 중이에요. 답이 끝난 뒤 다시 시도해 주세요.")
	}
	r = &soulRun{locale: loc, loc: b.Locale, threadID: thread, device: device, answers: map[string]*string{},
		s: protocol.SoulSession{SessionID: newSessionID(), AgentID: b.AgentID, Purpose: b.Purpose, Texts: loc.Texts}}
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
	if err := s.publish(ctx, r); err != nil {
		return err
	}
	agentID, device := r.s.AgentID, r.device // 고루틴은 잠금 밖이라 r을 읽지 않는다(restore가 통째로 덮는다)
	s.spawn(r, r.locale.Status.Analyzing, func(ctx context.Context, o agent.OneShot) (string, error) {
		ins, in := soul.AnalyzeRun(file.Content)
		if err := s.logAccess(agentID, device, soul.Access{Action: soul.ActionRead, SHA256Before: file.SHA256, Chars: chars}); err != nil {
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
			r.s.Steps = append(r.s.Steps, s.step(ctx, r, id))
		}
	}
	r.s.Phase = protocol.SoulPhaseAsking
	return s.ask(ctx, r)
}

// step은 항목 id의 단계다. 이름 입력칸 기본값(리소스의 antee)은 처음 정하는 온보딩에서 이름이 아직 없을 때만 둔다:
// 이름이 있으면(분석의 이름 후보 또는 전에 정한 표시 이름) 그 이름을 채워 고치기·일부 고치기가 정한 이름을 antee로 덮지 않게 하고,
// 고치기(edit)인데 이름이 없으면 비운다.
func (s *Soul) step(ctx context.Context, r *soulRun, id string) protocol.SoulStep {
	st := r.locale.Step(id)
	if id != protocol.SoulItemName {
		return st
	}
	name := r.name
	if name == "" {
		if saved, err := s.state(ctx, r.s.AgentID); err == nil {
			name = saved.DisplayName
		}
	}
	switch {
	case name != "":
		st.DefaultAnswer = name
	case r.s.Purpose != protocol.SoulPurposeOnboarding:
		st.DefaultAnswer = ""
	}
	return st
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
	return s.publish(ctx, r)
}

// askAll은 4항목을 모두 묻는다. keepable이면 각 단계에 "그대로 두기"를 둔다(일부 고치기).
func (s *Soul) askAll(ctx context.Context, r *soulRun, keepable bool) error {
	r.answers, r.s.Covered, r.s.Steps = map[string]*string{}, []string{}, nil
	for _, id := range soul.Items {
		st := s.step(ctx, r, id)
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
		return s.publish(ctx, r)
	}
	r.s.Current = ""
	return s.draft(ctx, r, "")
}

// draft는 초안(request가 있으면 다시 쓰기) 실행을 시작한다. 고치지 않은 기본 문구·너무 긴 글은 넘기지 않고 답만으로 쓴다.
func (s *Soul) draft(ctx context.Context, r *soulRun, request string) error {
	in := soul.DraftInput{Answers: r.answers}
	if !r.file.IsDefault && !r.s.Existing.TooLarge {
		in.Existing = r.file.Content
	}
	if request != "" && r.s.Draft != nil {
		in.Draft, in.Request = r.s.Draft.Content, request
	}
	r.s.Phase, r.s.Error = protocol.SoulPhaseDrafting, nil
	if err := s.publish(ctx, r); err != nil {
		return err
	}
	agentID, device, sha, loc := r.s.AgentID, r.device, r.file.SHA256, r.locale // 고루틴은 잠금 밖이라 r을 읽지 않는다
	s.spawn(r, r.locale.Status.Drafting, func(ctx context.Context, o agent.OneShot) (string, error) {
		if in.Existing != "" {
			if err := s.logAccess(agentID, device, soul.Access{Action: soul.ActionRead, SHA256Before: sha, Chars: utf8.RuneCountInString(in.Existing)}); err != nil {
				return "", err // 기록 없이 모델에 보내지 않는다(fail-closed)
			}
		}
		ins, input := soul.DraftRun(loc, in)
		return o.Once(ctx, ins, input)
	}, s.drafted)
	return nil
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
		return s.publish(ctx, r)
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
	return s.publish(ctx, r)
}

// spawn은 모델 실행을 잠금 밖 고루틴에서 돌리고, 끝나면 m.save를 잡고 진행이 그대로일 때만 done을 부른다.
// 진행 동안 상태 레코드 soul(working)을 두고, 끝나면 지운다(done이 error로 바꿀 수 있음).
func (s *Soul) spawn(r *soulRun, msg string, run func(context.Context, agent.OneShot) (string, error), done func(context.Context, *soulRun, string, error) error) {
	_, o, _ := capable(s.m.drivers[r.s.AgentID])
	agentID, device, sid, phase := r.s.AgentID, r.device, r.s.SessionID, r.s.Phase // 잠금 밖에서 쓸 값
	if s.m.isHalted() {                                                            // 저장 중에 킬 스위치가 켜지고 soul_changed로 다시 분석하는 경우: 모델을 부르지 않는다(실패로 처리)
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
			s.m.log.Warn("분석·초안 실행에서 도구 호출을 감지해 멈춤", "agent", agentID, "tool", refused.Tool, "agentSession", refused.Session)
			s.logAccess(agentID, device, soul.Access{Action: soul.ActionRefused, Tool: refused.Tool, AgentSession: refused.Session})
		}
		s.m.save.Lock()
		defer s.m.save.Unlock()
		if cur := s.runs[agentID]; cur != r || r.s.SessionID != sid || r.s.Phase != phase {
			return // 그 사이 취소·만료됨. 상태 레코드는 end가 지웠고, 지금 것은 새 진행의 것이라 건드리지 않는다
		}
		r.cancel = nil
		s.clearStatus(r.s.AgentID)
		if s.m.ctx.Err() != nil {
			return // 커넥터 종료: 저장된 진행(analyzing·drafting)은 다음 시작 때 resume이 되돌린다
		}
		sctx, scancel := s.m.storeCtx()
		defer scancel()
		if derr := s.atomic(r, r.frame, func() error { return done(sctx, r, out, err) }); derr != nil {
			s.storeFailed(r, derr) // 저장소의 analyzing·drafting을 다음 soul.begin이 resume으로 되돌린다
			return
		}
		switch {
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
		if err := s.atomic(r, r.frame, func() error { return s.publish(sctx, r) }); err != nil {
			s.m.log.Error("온보딩 진행 저장 실패", "agent", r.s.AgentID, "err", err) // 오류 표시만 못 함. 진행은 이미 저장된 다음 단계다
		}
	})
}

// find는 진행을 찾고 revision을 맞춰 본다. 없거나 다르면 error를 보내고 nil(m.save를 잡고 부른다).
func (s *Soul) find(f protocol.Envelope, sid string, base *int64) *soulRun {
	for _, r := range s.runs {
		if r.s.SessionID != sid {
			continue
		}
		if f.ID == r.frame { // 이미 반영한 프레임(재시작 뒤 앱이 다시 보냄): 두 번 적용하지 않고 지금 진행만 다시 보낸다
			s.emitSession(r)
			return nil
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
	if r.needsDecide && !haltOK { // haltOK = soul.cancel. 그 밖의 요청은 다시 정하기(soul.begin) 전의 낡은 단계에 대한 것이다
		s.m.fail(f, protocol.CodeSoulChanged, "SOUL.md를 다시 확인해야 해요. 성격 정하기를 다시 열어 주세요", nil)
		s.emitSession(r)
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
		return s.atomic(r, f.ID, func() error {
			if err := s.activity(ctx, r, r.s.SessionID+"."+st.ID+".kept", protocol.SoulActivity{Kind: protocol.SoulKindKept, StepID: st.ID}); err != nil {
				return err
			}
			t := true
			r.s.Steps[i].Kept, r.answers[st.ID] = &t, nil
			return s.ask(ctx, r)
		})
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
	// 실패하면 500: 진행은 되돌렸고(atomic) 기록은 id로 멱등이라 다시 보내면 다시 처리한다
	return s.atomic(r, f.ID, func() error {
		if err := s.userMessage(ctx, r, device, f.ID, b.Text); err != nil {
			return err
		}
		text := b.Text
		r.s.Steps[i].Answer, r.answers[st.ID] = text, &text
		if st.ID == protocol.SoulItemName {
			r.s.DisplayName = strings.TrimSpace(text)
		}
		return s.ask(ctx, r)
	})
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
	return s.atomic(r, f.ID, func() error {
		if err := s.userMessage(ctx, r, device, f.ID, b.Instruction); err != nil {
			return err
		}
		r.revises++
		if r.s.Draft != nil {
			d := *r.s.Draft // 복사해서 고친다: 되돌릴 때 저장 전 값이 남게
			d.RevisesLeft = int64(soul.MaxRevisions - r.revises)
			r.s.Draft = &d
		}
		return s.draft(ctx, r, b.Instruction)
	})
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
	sum := sha256.Sum256([]byte(b.Content))
	ctx, scancel := s.m.storeCtx()
	err := s.atomic(r, f.ID, func() error {
		// 쓰기 전에 applying과 쓰려는 글의 SHA를 저장한다: 쓰는 도중 꺼지면 resume이 파일과 비교해 썼는지 안다.
		r.s.Phase, r.s.Error, r.writing, r.applier = protocol.SoulPhaseApplying, nil, hex.EncodeToString(sum[:]), device
		return s.publish(ctx, r)
	})
	agentID, existingChars := r.s.AgentID, int(r.s.Existing.Chars) // 잠금 밖에서 쓸 값
	scancel()
	s.m.save.Unlock()
	if err != nil {
		return err // 500: 파일을 건드리지 않았고 진행은 review 그대로
	}

	wctx, cancel := context.WithTimeout(context.WithoutCancel(s.m.ctx), callTimeout) // 시작한 쓰기는 종료 신호로 자르지 않는다
	w, werr := p.WriteSoul(wctx, b.Content, base)
	cancel()
	var refreshErr error
	if werr == nil {
		chars := utf8.RuneCountInString(b.Content)
		if w.BackupAt != "" {
			s.logAccess(agentID, device, soul.Access{Action: soul.ActionBackup, SHA256Before: w.SHA256Before, BackupAt: w.BackupAt, Chars: existingChars})
		}
		s.logAccess(agentID, device, soul.Access{Action: soul.ActionWrite, SHA256Before: w.SHA256Before, SHA256After: w.SHA256After, BackupAt: w.BackupAt, Chars: chars})
		rctx, cancel := context.WithTimeout(context.WithoutCancel(s.m.ctx), refreshWait)
		refreshErr = p.RefreshSoul(rctx)
		cancel()
	}

	s.m.save.Lock()
	defer s.m.save.Unlock()
	ctx, scancel = s.m.storeCtx()
	defer scancel()
	switch {
	case errors.Is(werr, agent.ErrSoulChanged):
		s.m.fail(f, protocol.CodeSoulChanged, "그 사이 다른 곳에서 SOUL.md가 바뀌었어요. 다시 확인합니다", nil)
		// 처음부터 다시 정하므로 새 진행 id를 쓴다: 기록 id(<sessionId>.<stepId>.q 등)가 겹쳐 두 번째 질문·초안이 빠지지 않게.
		err := s.atomic(r, f.ID, func() error {
			r.s.SessionID, r.writing, r.applier = newSessionID(), "", ""
			file, err := p.ReadSoul(ctx)
			if err != nil {
				return err
			}
			return s.decide(ctx, r, file)
		})
		if err != nil {
			s.m.log.Error("바뀐 SOUL.md를 다시 확인하지 못함", "agent", r.s.AgentID, "err", err)
			if err := s.end(ctx, r, "", protocol.SoulPhaseCancelled, "", nil); err != nil {
				s.storeFailed(r, err) // 진행은 applying으로 저장돼 있다: 다음 soul.begin의 resume이 파일과 비교해 되돌린다
			}
		}
		return nil
	case werr != nil:
		code, msg := protocol.CodeSoulWriteFailed, "SOUL.md를 쓰지 못했어요. 지금 파일은 그대로입니다"
		if errors.Is(werr, agent.ErrSoulBackup) {
			code, msg = protocol.CodeSoulBackupFailed, "백업하지 못해 SOUL.md를 바꾸지 않았어요"
		}
		s.m.log.Error("SOUL.md 저장 실패", "agent", r.s.AgentID, "err", werr)
		if err := s.atomic(r, f.ID, func() error {
			r.s.Phase, r.writing, r.applier = protocol.SoulPhaseReview, "", ""
			return s.publish(ctx, r)
		}); err != nil {
			s.storeFailed(r, err)
		}
		return s.m.fail(f, code, msg, nil)
	}
	if refreshErr != nil {
		s.m.log.Warn("refresh-prompts 실패: 새 대화부터 반영", "agent", r.s.AgentID, "err", refreshErr)
		s.m.fail(f, protocol.CodeSoulRefreshFailed, "저장했어요. 이어지는 대화에는 반영하지 못해 새 대화부터 반영됩니다", nil)
	}
	chars := int64(utf8.RuneCountInString(b.Content))
	result := protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeApplied, DisplayName: r.s.DisplayName,
		Chars: &chars, Sha256Before: w.SHA256Before, Sha256After: w.SHA256After, BackupAt: w.BackupAt}
	if err := s.end(ctx, r, device, protocol.SoulPhaseDone, w.SHA256After, &result); err != nil {
		// 파일은 이미 썼다. 저장소에는 applying + 쓴 글의 SHA가 남아 있어 다음 soul.begin(또는 재시작)의 resume이 done으로 끝낸다.
		s.storeFailed(r, err)
	}
	return nil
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
	ctx, cancel := s.m.storeCtx()
	defer cancel()
	return s.atomic(r, f.ID, func() error {
		r.s.DisplayName = name
		return s.end(ctx, r, device, protocol.SoulPhaseDone, r.file.SHA256,
			&protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeKept, DisplayName: name})
	})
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
	return s.atomic(r, f.ID, func() error {
		return s.askAll(ctx, r, !r.s.Existing.TooLarge) // 너무 긴 글은 초안에 넘기지 않으므로 "그대로 두기"가 뜻이 없다
	})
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
	return s.atomic(r, f.ID, func() error {
		return s.end(ctx, r, "", protocol.SoulPhaseCancelled, "",
			&protocol.SoulActivity{Kind: protocol.SoulKindResult, Outcome: protocol.SoulOutcomeSkipped})
	})
}

// end는 진행을 끝낸다: 상태 저장(done이면 표시 이름·SHA·기기, skipped는 needed였던 onboarding만)과 진행 삭제를 한 번에(원자적으로)
// 하고, 결과 기록과 마지막 soul.session을 보낸다. 진행이 지워지면 초안 전문·답도 저장소에서 사라진다(온보딩 대화 기록은 남는다).
// 저장하지 못하면 아무것도 바꾸지 않고 에러다(진행은 저장된 단계 그대로).
func (s *Soul) end(ctx context.Context, r *soulRun, device, phase, sha string, result *protocol.SoulActivity) error {
	st, err := s.state(ctx, r.s.AgentID)
	if err != nil {
		return err
	}
	switch {
	case phase == protocol.SoulPhaseDone:
		st.Status, st.SHA256, st.DoneAt, st.DoneBy = protocol.SoulDone, sha, time.Now(), device
		if r.s.DisplayName != "" { // 이름을 새로 정하지 않았으면(이름 후보 없음) 전에 정한 이름을 둔다
			st.DisplayName = r.s.DisplayName
		}
	case result != nil && result.Outcome == protocol.SoulOutcomeSkipped && r.s.Purpose == protocol.SoulPurposeOnboarding && st.Status == protocol.SoulNeeded:
		st.Status = protocol.SoulSkipped
	}
	if err := s.m.store.EndSoulProgress(ctx, st); err != nil {
		return err
	}
	if result != nil {
		if err := s.activity(ctx, r, r.s.SessionID+".result", *result); err != nil {
			s.m.log.Error("온보딩 결과 기록 저장 실패", "agent", r.s.AgentID, "err", err) // 표시용 기록이라 진행은 끝낸다
		}
	}
	if r.cancel != nil {
		r.cancel() // 취소한 진행의 분석·초안 실행을 멈춘다(토큰 낭비 방지)
	}
	s.clearStatus(r.s.AgentID)
	r.s.Phase, r.s.Current = phase, ""
	if phase == protocol.SoulPhaseCancelled {
		r.s.Draft = nil
	}
	r.s.Revision++
	s.emitSession(r)
	delete(s.runs, r.s.AgentID)
	return nil
}

// storeFailed는 저장하지 못한 전이를 앱에 알린다(분석·초안·파일 쓰기 뒤라 처리기 에러로 다시 보내게 할 수 없는 경우).
// 메모리의 진행은 버린다: 저장소에 남은 마지막 단계(analyzing·drafting·applying)를 다음 soul.begin이 resume 복구 규칙으로
// 되돌리게 한다(그대로 두면 그 단계에서 재시작 전까지 멈춘다).
func (s *Soul) storeFailed(r *soulRun, err error) {
	s.m.log.Error("온보딩 진행 저장 실패", "agent", r.s.AgentID, "err", err)
	env := protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: protocol.CodeStoreFailed, Message: "성격 정하기 진행을 저장하지 못했어요. 성격 정하기를 다시 열면 이어 갑니다"})
	env.AgentID = r.s.AgentID
	s.m.emit(env)
	if s.runs[r.s.AgentID] == r {
		delete(s.runs, r.s.AgentID)
	}
}

// publish는 진행이 바뀌었음을 저장하고(revision +1, 저장소가 앞 revision을 확인) 모든 기기에 soul.session을 보낸다.
// 저장하지 못하면 보내지 않고 에러다. 호출자는 atomic 안에서 불러 진행을 되돌린다.
func (s *Soul) publish(ctx context.Context, r *soulRun) error {
	r.s.Revision++
	err := s.m.store.SaveSoulProgress(ctx, store.SoulProgress{AgentID: r.s.AgentID, SessionID: r.s.SessionID, Revision: r.s.Revision,
		Data: r.saved(), UpdatedAt: time.Now()})
	if err != nil {
		r.s.Revision--
		return err
	}
	s.emitSession(r)
	return nil
}

func (s *Soul) emitSession(r *soulRun) { s.m.emit(s.sessionEnvelope(r)) }

// sessionEnvelope는 soul.session 봉투다. 스트림과 재연결 스냅숏이 같은 모양(agentId 포함)을 쓴다.
func (s *Soul) sessionEnvelope(r *soulRun) protocol.Envelope {
	env := protocol.NewEnvelope(protocol.ChAntee, protocol.SoulSessionUpdate{Type: protocol.MsgSoulSession, Session: wire(r)})
	env.AgentID = r.s.AgentID
	return env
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

// logAccess는 접근 로그 한 줄을 쓴다. agentID·device는 값으로 받는다: 잠금 밖 고루틴에서도 부른다.
func (s *Soul) logAccess(agentID, device string, a soul.Access) error {
	if s.access == nil {
		return nil
	}
	a.AgentID, a.Device = agentID, device
	if err := s.access.Append(a); err != nil {
		s.m.log.Error("접근 로그를 남기지 못함", "agent", agentID, "action", a.Action, "err", err)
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
