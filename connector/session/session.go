// Package session은 앱 프레임(run.start·run.cancel·approval.respond·clarify.respond·agent.halt·agent.resume·thread.*)을 에이전트 Driver로 잇는
// 세션 경계다(PROTOCOL.md §6). 실행 결과는 Driver.Pump가 만든 봉투로 스트림에 나가고, 처리 실패는 원 프레임 id를
// requestId로 단 error 봉투로 알린다. 앱은 HTTP 응답(204 = 저장됨)이 아니라 이 error와 상태 레코드로 결과를 안다.
// 대화 기록은 저장소(connector/store)에 먼저 쓰고 그다음 내보낸다(§6B, record.go·threads.go).
package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/server"
	"antee/connector/status"
	"antee/connector/store"
)

// callTimeout은 프레임 하나를 처리하며 에이전트에 보내는 요청(응답·중단)의 상한이다.
const callTimeout = 30 * time.Second

// startTimeout은 실행 시작 요청의 상한이다. 종료 신호가 와도 이 요청은 자르지 않고 Wait가 기다리므로, 종료 예산
// (HTTP Shutdown 5초 + 이 값)이 launchd 기본 ExitTimeOut 20초 안에 들어가게 정한다(cmd/connector shutdownTimeout).
const startTimeout = 10 * time.Second

// errClosing은 Wait를 부른 뒤 온 run.start다. 처리하지 않은 프레임으로 남아 다음 시작 때 처리된다.
var errClosing = errors.New("session: 커넥터 종료 중")

// keepFinished는 에이전트마다 남겨 둘 끝난 실행 레코드 수다. 넘으면 오래된 것부터 지운다(레코드 상한 256, §4.3).
const keepFinished = 16

// Hub는 세션이 쓰는 스트림 쪽 기능이다(구현: server.Hub).
type Hub interface {
	Publish(...protocol.Envelope) error
	Seq() int64 // 마지막으로 매긴 순번
}

type Manager struct {
	ctx     context.Context
	hub     Hub
	store   store.Store
	drivers map[string]agent.Driver // agentId → Driver
	log     *slog.Logger
	wg      sync.WaitGroup

	haltPath string
	ctl      sync.Mutex // Halt와 resume을 차례로: 재개 도중 들어온 감지가 지워지지 않게

	titleDelays []time.Duration // 실행이 끝난 뒤 에이전트 제목을 읽는 간격(threads.go retitle). 테스트가 줄인다

	save sync.Mutex // 저장 + Publish를 한 묶음으로: 기록의 순서와 기기들이 받는 순서를 같게 한다. mu보다 먼저 잡는다

	calls  sync.WaitGroup // 진행 중인 start. Wait가 이것을 먼저 기다려 그 뒤 wg.Go가 불리지 않게 한다
	closed bool           // Wait를 불렀다(mu)

	mu         sync.Mutex
	lastHalt   time.Time          // 마지막으로 정지한 시각(재개 뒤에도 남는다). 이보다 먼저 보낸·받은 run.start는 실행하지 않는다
	runs       map[string]string  // 진행 중인 runId → agentId
	runThreads map[string]string  // 진행 중인 runId → threadId(온보딩 기록이 실행과 섞이지 않게 soul.begin이 본다)
	cancelling map[string]bool    // 앱이 중단을 요청한 runId
	answers    map[string]*answer // approvalId → 앱이 보낸(보내는 중인) 응답. 기록으로 옮기면 지운다
	finished   map[string][]string
	halted     *haltState // nil이 아니면 킬 스위치가 켜져 있다
}

// haltState는 킬 스위치 상태 파일(haltPath)의 내용이다. 파일이 있고 resumedAt이 없으면 정지 상태이고 재시작해도 유지된다.
// 재개하면 파일을 지우지 않고 resumedAt을 적는다: 마지막 정지 시각(at)이 재시작 뒤에도 남아야 정지 전 지시를 가린다.
// resumedAt이 없는 옛 파일은 정지 상태로 읽힌다.
type haltState struct {
	Reason    string `json:"reason"`
	At        string `json:"at"`
	ResumedAt string `json:"resumedAt,omitempty"`
}

// New의 ctx는 커넥터 수명이다. 취소하면 진행 중인 Pump가 돌아오고 Wait가 끝난다.
// hub는 보통 server.Hub다. 이전 실행이 답을 못 받고 남긴 승인 기록은 여기서 expired로 닫는다(기다리는 승인은 메모리에만 있다).
// 에이전트마다 기본 채팅이 없으면 만든다(PROTOCOL.md §6B).
// haltPath는 킬 스위치 상태 파일이다. 정지 상태이거나 읽지 못하면 정지 상태로 시작해 에이전트 런타임을 다시 내린다:
// 커넥터가 꺼진 사이 누가 게이트웨이를 켰을 수 있다.
func New(ctx context.Context, hub Hub, st store.Store, drivers map[string]agent.Driver, log *slog.Logger, haltPath string) *Manager {
	m := &Manager{ctx: ctx, hub: hub, store: st, drivers: drivers, log: log, haltPath: haltPath, titleDelays: titleDelays,
		runs: map[string]string{}, runThreads: map[string]string{}, cancelling: map[string]bool{}, answers: map[string]*answer{}, finished: map[string][]string{}}
	sctx, cancel := m.storeCtx()
	defer cancel()
	if err := st.ExpireApprovals(sctx); err != nil {
		log.Error("남은 승인 기록을 닫지 못함(기록에 대기로 보임)", "err", err) // 표시용 기록이라 킬 스위치 복원·시작을 막지 않는다
	}
	m.ensureMain(sctx)
	b, err := os.ReadFile(haltPath)
	if errors.Is(err, fs.ErrNotExist) {
		return m
	}
	var h haltState
	valid := err == nil && json.Unmarshal(b, &h) == nil && h.Reason != ""
	if !valid {
		h = haltState{Reason: "킬 스위치 상태 파일을 읽지 못함"} // 놓치는 쪽보다 멈추는 쪽
	}
	at, err := time.Parse(time.RFC3339, h.At)
	if err != nil {
		at = time.Now() // 정지 시각을 모르면 지금: 지금까지 보낸 지시를 모두 가린다
		h.At = stamp(at)
	}
	m.lastHalt = at
	if _, err := time.Parse(time.RFC3339, h.ResumedAt); valid && err == nil {
		return m // 재개한 뒤에 꺼졌다
	}
	h.ResumedAt = ""
	m.halted = &h
	m.stop(h, nil)
	return m
}

// Handlers는 server.Config.Handlers에 넣을 처리기들이다.
func (m *Manager) Handlers() map[string]server.Handler {
	return map[string]server.Handler{
		protocol.MsgRunStart:        m.start,
		protocol.MsgRunCancel:       m.cancel,
		protocol.MsgApprovalRespond: m.approve,
		protocol.MsgClarifyRespond:  m.clarify,
		protocol.MsgAgentHalt:       m.haltFrame,
		protocol.MsgAgentResume:     m.resume,
		protocol.MsgThreadUpdate:    m.threadUpdate,
	}
}

// Wait는 진행 중인 Pump가 모두 돌아올 때까지 기다린다. ctx를 취소하고 HTTP 서버를 먼저 멈춘 뒤 부른다
// (처리기가 Wait와 겹쳐 새 Pump를 띄우면 WaitGroup 오용이다).
//
// shortcut: 진행 중인 실행·기다리는 승인은 메모리에만 있다. 재시작하면 Hermes 실행은 계속 돌지만 다시 붙지 않아
// 보이지 않고, 그 승인 응답은 unknown_prompt가 된다. 진행 중인 runId를 Inbox처럼 디스크에 두고 시작할 때 Pump를 다시 붙일 때 해결.
// 종료 순서(cmd/connector): HTTP Shutdown → (늦으면 Close) → Wait. Wait는 진행 중인 start(실행 시작 요청 포함)를 먼저 기다리고,
// 그 뒤 온 start는 errClosing으로 돌려보내 Pump가 새로 생기지 않게 한다.
func (m *Manager) Wait() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.calls.Wait()
	m.wg.Wait()
}

// enter는 start 하나를 시작한다. Wait 뒤면 false.
func (m *Manager) enter() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	m.calls.Add(1)
	return true
}

// beforeHalt는 run.start가 마지막 정지보다 먼저 보낸(봉투 ts, 기기 시계) 것이거나 먼저 받은(received, 커넥터 시계) 것인가다.
// 받은 시각은 기기 시계와 상관없이 수신함 재처리를 막고, 봉투 ts는 정지 전에 기기 큐에 쌓였다 늦게 온 것을 막는다.
// 받은 시각을 모르면(0, 옛 수신함 기록) 정지 전으로 본다.
func (m *Manager) beforeHalt(f protocol.Envelope, received time.Time) bool {
	m.mu.Lock()
	last := m.lastHalt
	m.mu.Unlock()
	if last.IsZero() {
		return false
	}
	ts, err := time.Parse(time.RFC3339, f.TS)
	return err != nil || ts.Before(last) || received.Before(last)
}

// start는 사용자 메시지를 저장해 모든 기기에 보이고, 실행 접수까지만 기다린다. 이벤트는 고루틴에서 받는다.
// 저장하지 못하면 실행을 시작하지 않고 에러를 돌려준다(→ 500, 앱이 큐에 두고 다시 보낸다).
// 두 번 불려도(재시작·재전송) 대화·메시지·실행은 하나다: 실행은 입력 키(Run.Input)로 저장해 두고 이미 있으면 건너뛴다.
// shortcut: 접수와 그 실행의 저장(recorder.begin) 사이에 죽거나 저장에 실패하면 다시 처리할 때 한 번 더 실행된다
// (멱등 키를 Hermes에 넘길 방법이 없음), Hermes가 요청 키를 받게 되면 그것으로 막는다. 접수한 뒤에는 에러를 돌려주지 않는다.
func (m *Manager) start(device string, f protocol.Envelope, received time.Time) error {
	if !m.enter() {
		return errClosing
	}
	defer m.calls.Done()
	var b protocol.RunStart
	if err := decode(f.Body, &b); err != nil || b.AgentID == "" || b.Input == "" || len(b.ThreadID) > maxThreadID {
		return m.fail(f, protocol.CodeInvalidBody, "run.start에는 agentId와 input이 필요합니다", err)
	}
	d, ok := m.drivers[b.AgentID]
	if !ok {
		return m.fail(f, protocol.CodeUnknownAgent, "모르는 agentId: "+b.AgentID, nil)
	}
	sctx, scancel := m.storeCtx()
	onboarding, err := m.soulThread(sctx, b.AgentID, b.ThreadID)
	scancel()
	if err != nil {
		return err // 500: 판단하지 못한 채 실행하지 않는다
	}
	if onboarding { // 커넥터의 질문을 남긴 읽기 전용 대화다(Hermes 세션 아님, PROTOCOL.md §6C)
		return m.fail(f, protocol.CodeInvalidBody, "성격 정하기 대화에는 메시지를 보낼 수 없습니다. 성격을 다시 정하려면 버튼을 쓰세요", nil)
	}
	if m.isHalted() {
		return m.fail(f, protocol.CodeHalted, msgHalted, nil)
	}
	if m.beforeHalt(f, received) {
		return m.fail(f, protocol.CodeHalted, "정지 전에 보낸 메시지라 실행하지 않았습니다. 필요하면 다시 보내세요", nil)
	}
	thread, err := m.saveInput(device, f.ID, b)
	if errors.Is(err, errOtherAgent) {
		return m.fail(f, protocol.CodeInvalidBody, "다른 에이전트의 대화입니다", nil)
	}
	if err != nil {
		return err
	}
	input := inputKey(device, f.ID)
	sctx, scancel = m.storeCtx()
	_, err = m.store.RunByInput(sctx, input)
	scancel()
	switch {
	case err == nil:
		return nil // 이미 실행을 시작한 입력(접수 뒤 완료 기록 전에 죽어 다시 처리됨)
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	if err := m.ctx.Err(); err != nil {
		return err // 종료 중: 처리하지 않은 프레임으로 남겨 다음 시작 때 실행한다(204로 잃지 않게)
	}
	if m.isHalted() { // 저장하는 사이 정지했을 수 있다
		return m.fail(f, protocol.CodeHalted, msgHalted, nil)
	}
	// 커넥터 수명 ctx를 떼어 낸다: 종료 신호가 보낸 요청을 중간에 잘라 접수 여부를 모르게 만들지 않게. Wait가 이 요청을 기다린다.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), startTimeout)
	defer cancel()
	runID, err := d.Start(ctx, thread.AgentSessionID, b.Input)
	if err != nil {
		return m.fail(f, protocol.CodeAgentFailed, "실행을 시작하지 못했습니다", err)
	}
	m.mu.Lock()
	m.runs[runID] = b.AgentID
	m.runThreads[runID] = thread.ID
	m.mu.Unlock()
	rec := &recorder{m: m, agentID: b.AgentID, threadID: thread.ID, runID: runID, input: input, started: time.Now()}
	rec.begin()
	m.wg.Go(func() { // Go 1.25+: Add(1) + go + Done을 한 번에
		d.Pump(m.ctx, thread.ID, runID, rec.emit)
		m.end(b.AgentID, runID)
		m.retitle(d, thread.ID, thread.AgentSessionID)
	})
	return nil
}

// threadBusy는 threadID 대화에 진행 중인 실행이 있는가다.
func (m *Manager) threadBusy(threadID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(slices.Collect(maps.Values(m.runThreads)), threadID)
}

const msgHalted = "킬 스위치가 켜져 있습니다. 확인 후 재개하세요"

func (m *Manager) cancel(_ string, f protocol.Envelope, _ time.Time) error {
	var b protocol.RunCancel
	if err := decode(f.Body, &b); err != nil || b.RunID == "" {
		return m.fail(f, protocol.CodeInvalidBody, "run.cancel에는 runId가 필요합니다", err)
	}
	m.mu.Lock()
	agentID, ok := m.runs[b.RunID]
	m.mu.Unlock()
	if !ok {
		return m.fail(f, protocol.CodeUnknownRun, "진행 중인 실행이 아닙니다: "+b.RunID, nil)
	}
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	m.mu.Lock()
	m.cancelling[b.RunID] = true // 보내기 전에: 에이전트가 요청을 정리하는 이벤트가 응답보다 먼저 올 수 있다
	m.mu.Unlock()
	if err := m.drivers[agentID].Cancel(ctx, b.RunID); err != nil {
		m.mu.Lock()
		delete(m.cancelling, b.RunID)
		m.mu.Unlock()
		return m.fail(f, protocol.CodeAgentFailed, "실행을 중단하지 못했습니다", err)
	}
	return nil
}

func (m *Manager) approve(device string, f protocol.Envelope, _ time.Time) error {
	var b protocol.ApprovalRespond
	if err := decode(f.Body, &b); err != nil || b.ApprovalID == "" || b.Decision == "" {
		return m.fail(f, protocol.CodeInvalidBody, "approval.respond에는 approvalId와 decision이 필요합니다", err)
	}
	switch b.Decision {
	case protocol.DecisionOnce, protocol.DecisionSession, protocol.DecisionDeny:
	default: // always 등은 어떤 에이전트든 여기서 막는다(§6). Driver는 그 요청에 제시된 선택인지만 본다
		return m.fail(f, protocol.CodeBadDecision, "고를 수 없는 선택입니다: "+b.Decision, nil)
	}
	return m.respond(f, b.ApprovalID, &answer{decision: b.Decision, device: device}, func(ctx context.Context, d agent.Driver) error { return d.Approve(ctx, b.ApprovalID, b.Decision) })
}

func (m *Manager) clarify(device string, f protocol.Envelope, _ time.Time) error {
	var b protocol.ClarifyRespond
	if err := decode(f.Body, &b); err != nil || b.ApprovalID == "" {
		return m.fail(f, protocol.CodeInvalidBody, "clarify.respond에는 approvalId와 answer가 필요합니다", err)
	}
	return m.respond(f, b.ApprovalID, &answer{answer: b.Answer, device: device}, func(ctx context.Context, d agent.Driver) error { return d.Clarify(ctx, b.ApprovalID, b.Answer) })
}

// respond는 approvalId를 기다리는 Driver를 찾아 응답을 넘긴다. 레코드에 agentId가 있지만 앱 값을 믿지 않고 Driver에 묻는다.
// a는 대화 기록에 남길 답이다. 기록은 실행의 이벤트 순서에 맞춰 recorder가 쓴다.
func (m *Manager) respond(f protocol.Envelope, id string, a *answer, call func(context.Context, agent.Driver) error) error {
	const gone = "기다리는 요청이 아닙니다(이미 답했거나 시간 초과): "
	if !m.claim(id, a) {
		return m.fail(f, protocol.CodeUnknownPrompt, gone+id, nil)
	}
	ok := false
	defer func() { m.release(id, a, ok) }()
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	for _, d := range m.drivers {
		err := call(ctx, d)
		switch {
		case err == nil:
			ok = true
			return nil
		case errors.Is(err, agent.ErrUnknownPrompt):
			continue
		case errors.Is(err, agent.ErrBadDecision):
			return m.fail(f, protocol.CodeBadDecision, "이 요청에 고를 수 없는 선택입니다", err)
		default:
			return m.fail(f, protocol.CodeAgentFailed, "응답을 전달하지 못했습니다", err)
		}
	}
	return m.fail(f, protocol.CodeUnknownPrompt, gone+id, nil)
}

// Halt는 킬 스위치를 당긴다: 상태를 파일에 남기고, 진행 중인 실행을 취소하고, 모든 Driver의 런타임을 내린 뒤
// 상태 레코드 halt(error)와 error(halted)를 보낸다. 이미 켜져 있으면 아무것도 하지 않는다.
// 앱의 agent.halt와 Driver의 앱 밖 응답 감지(hermes.Driver.Breach)가 부른다. 재개는 앱의 agent.resume으로만 한다.
func (m *Manager) Halt(reason string) {
	m.ctl.Lock()
	defer m.ctl.Unlock()
	m.mu.Lock()
	if m.halted != nil {
		m.mu.Unlock()
		return
	}
	t := time.Now()
	h := haltState{Reason: reason, At: stamp(t)}
	m.halted, m.lastHalt = &h, t
	runs := maps.Clone(m.runs)
	m.mu.Unlock()
	m.log.Error("킬 스위치 작동", "reason", reason)
	if err := writeHalt(m.haltPath, h); err != nil {
		m.log.Error("킬 스위치 상태 저장 실패(재시작하면 풀림)", "err", err) // 이번 수명 동안은 메모리 상태로 막는다
	}
	m.stop(h, runs)
}

// writeHalt는 상태 파일을 임시 파일 + rename으로 원자적으로 쓴다(0600).
func writeHalt(path string, h haltState) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".halted-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // rename 뒤에는 없는 파일이라 무해
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// haltCtx는 킬 스위치 단계 하나의 시간 예산이다. 커넥터가 종료 중이어도(m.ctx 취소) 정지는 끝까지 시도한다.
func (m *Manager) haltCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(m.ctx), callTimeout)
}

// stop은 런타임을 먼저 내리고 앱에 알린다. 런타임이 멈추면 실행도 끝나므로(스트림이 끊겨 RUN_ERROR) 취소는
// 런타임을 내리지 못한 에이전트의 실행에만 보낸다. 단계마다 예산을 따로 둬 한 단계가 멈춰도 다음이 돈다.
// 정지에 실패한 에이전트는 레코드 msg에 적는다: 사용자가 멈췄다고 잘못 믿지 않게.
func (m *Manager) stop(h haltState, runs map[string]string) {
	var failed []string
	for agentID, d := range m.drivers {
		ctx, cancel := m.haltCtx()
		if err := d.Halt(ctx); err != nil {
			m.log.Error("킬 스위치: 에이전트 런타임을 내리지 못함", "agent", agentID, "err", err)
			failed = append(failed, agentID)
		}
		cancel()
	}
	for runID, agentID := range runs {
		if !slices.Contains(failed, agentID) {
			continue
		}
		ctx, cancel := m.haltCtx()
		if err := m.drivers[agentID].Cancel(ctx, runID); err != nil {
			m.log.Warn("킬 스위치: 실행 취소 실패", "run", runID, "err", err)
		}
		cancel()
	}
	msg := "킬 스위치 작동: " + h.Reason
	if len(failed) > 0 {
		msg += " / 정지 실패: " + fmt.Sprint(failed) + " — 맥미니에서 직접 확인 필요"
	}
	envs := []protocol.Envelope{protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: protocol.CodeHalted, Message: msg})}
	for agentID := range m.drivers {
		text := "킬 스위치: " + h.Reason
		if slices.Contains(failed, agentID) {
			text = "정지 실패(맥미니에서 직접 확인 필요) — " + text
		}
		id := status.HaltID
		env := protocol.NewEnvelope(protocol.ChStatus, protocol.StatusBody{Op: protocol.OpUpsert, Record: &protocol.StatusRecord{
			AgentID: agentID, ID: &id, State: protocol.StateError, Msg: status.Truncate(text, status.MaxMsg), UpdatedAt: h.At}})
		env.AgentID = agentID
		envs = append(envs, env)
	}
	m.emit(envs...)
}

func (m *Manager) isHalted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.halted != nil
}

func (m *Manager) haltFrame(_ string, f protocol.Envelope, _ time.Time) error {
	var b protocol.AgentHalt
	if err := decode(f.Body, &b); err != nil {
		return m.fail(f, protocol.CodeInvalidBody, "agent.halt 본문이 잘못되었습니다", err)
	}
	m.Halt("사용자가 앱에서 정지함")
	return nil
}

// resume은 런타임을 다시 켜고 상태 파일과 halt 레코드를 지운다. 하나라도 실패하면 이미 켠 런타임을 다시 내리고
// 정지 상태를 유지한다(켜진 런타임과 "정지됨" 표시가 어긋나지 않게).
func (m *Manager) resume(_ string, f protocol.Envelope, _ time.Time) error {
	var b protocol.AgentResume
	if err := decode(f.Body, &b); err != nil {
		return m.fail(f, protocol.CodeInvalidBody, "agent.resume 본문이 잘못되었습니다", err)
	}
	m.ctl.Lock()
	defer m.ctl.Unlock()
	if !m.isHalted() {
		return nil
	}
	undo := func(msg string, err error) error {
		for agentID, d := range m.drivers {
			ctx, cancel := m.haltCtx()
			if herr := d.Halt(ctx); herr != nil {
				m.log.Error("재개 실패 뒤 다시 내리지 못함", "agent", agentID, "err", herr)
			}
			cancel()
		}
		return m.fail(f, protocol.CodeAgentFailed, msg, err)
	}
	for _, d := range m.drivers {
		ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
		err := d.Resume(ctx)
		cancel()
		if err != nil {
			return undo("에이전트를 다시 켜지 못했습니다", err)
		}
	}
	m.mu.Lock()
	h := *m.halted
	m.mu.Unlock()
	h.ResumedAt = now()
	if err := writeHalt(m.haltPath, h); err != nil { // 지우지 않는다: 정지 시각을 남긴다(haltState)
		return undo("킬 스위치 상태 파일을 쓰지 못했습니다", err)
	}
	m.mu.Lock()
	m.halted = nil
	m.mu.Unlock()
	var envs []protocol.Envelope
	for agentID := range m.drivers {
		id := status.HaltID
		env := protocol.NewEnvelope(protocol.ChStatus, protocol.StatusBody{Op: protocol.OpClear,
			Record: &protocol.StatusRecord{AgentID: agentID, ID: &id, State: protocol.StateIdle}}) // 스키마상 state 필수, clear에서는 의미 없음
		env.AgentID = agentID
		envs = append(envs, env)
	}
	m.emit(envs...)
	return nil
}

func now() string { return stamp(time.Now()) }

func (m *Manager) emit(envs ...protocol.Envelope) {
	if err := m.hub.Publish(envs...); err != nil {
		m.log.Error("봉투 보내기 실패", "err", err)
	}
}

// end는 끝난 실행을 기록하고, 에이전트마다 keepFinished개를 넘으면 오래된 실행 레코드를 지운다(루트는 Hub가 다시 요약).
func (m *Manager) end(agentID, runID string) {
	m.mu.Lock()
	delete(m.runs, runID)
	delete(m.runThreads, runID)
	delete(m.cancelling, runID)
	done := append(m.finished[agentID], runID)
	var drop []string
	if len(done) > keepFinished {
		drop, done = done[:len(done)-keepFinished], done[len(done)-keepFinished:]
	}
	m.finished[agentID] = done
	m.mu.Unlock()
	for _, id := range drop {
		rid := status.RunPrefix + id
		env := protocol.NewEnvelope(protocol.ChStatus, protocol.StatusBody{Op: protocol.OpClear,
			Record: &protocol.StatusRecord{AgentID: agentID, ID: &rid, State: protocol.StateIdle}}) // 스키마상 state 필수, clear에서는 의미 없음
		env.AgentID = agentID
		m.emit(env)
	}
}

// fail은 처리 실패를 원 프레임 id를 단 error 봉투로 모든 기기에 알린다. err는 로그에만 남긴다(앱 문장에는 넣지 않음).
// 늘 nil을 돌려준다: 다시 보내도 같은 실패라 처리기는 이 값을 그대로 돌려줘 프레임을 완료로 만든다(server.Handler).
func (m *Manager) fail(f protocol.Envelope, code, msg string, err error) error {
	m.log.Warn("앱 프레임 처리 실패", "id", f.ID, "code", code, "err", err)
	env := protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: code, Message: msg, RequestID: f.ID})
	env.AgentID = f.AgentID
	m.emit(env)
	return nil
}

// decode는 모르는 키를 거절한다(proto/schema의 additionalProperties: false).
func decode(body json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("body: %w", err)
	}
	return nil
}
