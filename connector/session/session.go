// Package session은 앱 프레임(run.start·run.cancel·approval.respond·clarify.respond)을 에이전트 Driver로 잇는
// 세션 경계다(PROTOCOL.md §6). 실행 결과는 Driver.Pump가 만든 봉투로 스트림에 나가고, 처리 실패는 원 프레임 id를
// requestId로 단 error 봉투로 알린다. 앱은 HTTP 응답(204 = 저장됨)이 아니라 이 error와 상태 레코드로 결과를 안다.
package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/server"
	"antee/connector/status"
)

// callTimeout은 프레임 하나를 처리하며 에이전트에 보내는 요청(실행 시작·응답·중단)의 상한이다.
const callTimeout = 30 * time.Second

// keepFinished는 에이전트마다 남겨 둘 끝난 실행 레코드 수다. 넘으면 오래된 것부터 지운다(레코드 상한 256, §4.3).
const keepFinished = 16

type Manager struct {
	ctx     context.Context
	publish func(...protocol.Envelope) error
	drivers map[string]agent.Driver // agentId → Driver
	log     *slog.Logger
	wg      sync.WaitGroup

	mu       sync.Mutex
	runs     map[string]string // 진행 중인 runId → agentId
	finished map[string][]string
}

// New의 ctx는 커넥터 수명이다. 취소하면 진행 중인 Pump가 돌아오고 Wait가 끝난다.
// publish는 보통 server.Hub.Publish다.
func New(ctx context.Context, publish func(...protocol.Envelope) error, drivers map[string]agent.Driver, log *slog.Logger) *Manager {
	return &Manager{ctx: ctx, publish: publish, drivers: drivers, log: log, runs: map[string]string{}, finished: map[string][]string{}}
}

// Handlers는 server.Config.Handlers에 넣을 처리기들이다.
func (m *Manager) Handlers() map[string]server.Handler {
	return map[string]server.Handler{
		protocol.MsgRunStart:        m.start,
		protocol.MsgRunCancel:       m.cancel,
		protocol.MsgApprovalRespond: m.approve,
		protocol.MsgClarifyRespond:  m.clarify,
	}
}

// Wait는 진행 중인 Pump가 모두 돌아올 때까지 기다린다. ctx를 취소하고 HTTP 서버를 먼저 멈춘 뒤 부른다
// (처리기가 Wait와 겹쳐 새 Pump를 띄우면 WaitGroup 오용이다).
//
// shortcut: 진행 중인 실행·기다리는 승인은 메모리에만 있다. 재시작하면 Hermes 실행은 계속 돌지만 다시 붙지 않아
// 보이지 않고, 그 승인 응답은 unknown_prompt가 된다. 진행 중인 runId를 Inbox처럼 디스크에 두고 시작할 때 Pump를 다시 붙일 때 해결.
func (m *Manager) Wait() { m.wg.Wait() }

// start는 실행 접수까지만 기다리고 이벤트는 고루틴에서 받는다. 접수 전에 커넥터가 죽으면 프레임이 다시 오고(server 재전달),
// 접수 뒤 Done 전에 죽으면 같은 입력으로 실행이 한 번 더 시작될 수 있다(멱등 키를 Hermes에 넘길 방법이 없음).
func (m *Manager) start(_ string, f protocol.Envelope) {
	var b protocol.RunStart
	if err := decode(f.Body, &b); err != nil || b.AgentID == "" || b.Input == "" {
		m.fail(f, protocol.CodeInvalidBody, "run.start에는 agentId와 input이 필요합니다", err)
		return
	}
	d, ok := m.drivers[b.AgentID]
	if !ok {
		m.fail(f, protocol.CodeUnknownAgent, "모르는 agentId: "+b.AgentID, nil)
		return
	}
	thread := b.ThreadID
	if thread == "" {
		thread = rand.Text()
	}
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	runID, err := d.Start(ctx, thread, b.Input)
	if err != nil {
		m.fail(f, protocol.CodeAgentFailed, "실행을 시작하지 못했습니다", err)
		return
	}
	m.mu.Lock()
	m.runs[runID] = b.AgentID
	m.mu.Unlock()
	m.wg.Go(func() { // Go 1.25+: Add(1) + go + Done을 한 번에
		d.Pump(m.ctx, thread, runID, m.emit)
		m.end(b.AgentID, runID)
	})
}

func (m *Manager) cancel(_ string, f protocol.Envelope) {
	var b protocol.RunCancel
	if err := decode(f.Body, &b); err != nil || b.RunID == "" {
		m.fail(f, protocol.CodeInvalidBody, "run.cancel에는 runId가 필요합니다", err)
		return
	}
	m.mu.Lock()
	agentID, ok := m.runs[b.RunID]
	m.mu.Unlock()
	if !ok {
		m.fail(f, protocol.CodeUnknownRun, "진행 중인 실행이 아닙니다: "+b.RunID, nil)
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	if err := m.drivers[agentID].Cancel(ctx, b.RunID); err != nil {
		m.fail(f, protocol.CodeAgentFailed, "실행을 중단하지 못했습니다", err)
	}
}

func (m *Manager) approve(_ string, f protocol.Envelope) {
	var b protocol.ApprovalRespond
	if err := decode(f.Body, &b); err != nil || b.ApprovalID == "" || b.Decision == "" {
		m.fail(f, protocol.CodeInvalidBody, "approval.respond에는 approvalId와 decision이 필요합니다", err)
		return
	}
	switch b.Decision {
	case protocol.DecisionOnce, protocol.DecisionSession, protocol.DecisionDeny:
	default: // always 등은 어떤 에이전트든 여기서 막는다(§6). Driver는 그 요청에 제시된 선택인지만 본다
		m.fail(f, protocol.CodeBadDecision, "고를 수 없는 선택입니다: "+b.Decision, nil)
		return
	}
	m.respond(f, b.ApprovalID, func(ctx context.Context, d agent.Driver) error { return d.Approve(ctx, b.ApprovalID, b.Decision) })
}

func (m *Manager) clarify(_ string, f protocol.Envelope) {
	var b protocol.ClarifyRespond
	if err := decode(f.Body, &b); err != nil || b.ApprovalID == "" {
		m.fail(f, protocol.CodeInvalidBody, "clarify.respond에는 approvalId와 answer가 필요합니다", err)
		return
	}
	m.respond(f, b.ApprovalID, func(ctx context.Context, d agent.Driver) error { return d.Clarify(ctx, b.ApprovalID, b.Answer) })
}

// respond는 approvalId를 기다리는 Driver를 찾아 응답을 넘긴다. 레코드에 agentId가 있지만 앱 값을 믿지 않고 Driver에 묻는다.
func (m *Manager) respond(f protocol.Envelope, id string, call func(context.Context, agent.Driver) error) {
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	for _, d := range m.drivers {
		err := call(ctx, d)
		switch {
		case err == nil:
			return
		case errors.Is(err, agent.ErrUnknownPrompt):
			continue
		case errors.Is(err, agent.ErrBadDecision):
			m.fail(f, protocol.CodeBadDecision, "이 요청에 고를 수 없는 선택입니다", err)
		default:
			m.fail(f, protocol.CodeAgentFailed, "응답을 전달하지 못했습니다", err)
		}
		return
	}
	m.fail(f, protocol.CodeUnknownPrompt, "기다리는 요청이 아닙니다(이미 답했거나 시간 초과): "+id, nil)
}

func (m *Manager) emit(envs ...protocol.Envelope) {
	if err := m.publish(envs...); err != nil {
		m.log.Error("봉투 보내기 실패", "err", err)
	}
}

// end는 끝난 실행을 기록하고, 에이전트마다 keepFinished개를 넘으면 오래된 실행 레코드를 지운다(루트는 Hub가 다시 요약).
func (m *Manager) end(agentID, runID string) {
	m.mu.Lock()
	delete(m.runs, runID)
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
func (m *Manager) fail(f protocol.Envelope, code, msg string, err error) {
	m.log.Warn("앱 프레임 처리 실패", "id", f.ID, "code", code, "err", err)
	env := protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: code, Message: msg, RequestID: f.ID})
	env.AgentID = f.AgentID
	m.emit(env)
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
