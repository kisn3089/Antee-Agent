package session

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"antee/connector/protocol"
	"antee/connector/store"
)

// storeTimeout은 저장소 요청 묶음 하나의 상한이다.
const storeTimeout = 10 * time.Second

// storeCtx는 저장용 ctx다. 커넥터가 종료 중이어도(m.ctx 취소) 이미 받은 내용의 저장은 끝낸다.
func (m *Manager) storeCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(m.ctx), storeTimeout)
}

// recorder는 실행 하나의 봉투를 저장한 뒤 내보낸다(Driver.Pump의 emit). 어떤 어댑터인지 모르고 AG-UI 이벤트와
// 상태 레코드만 본다. Pump의 고루틴 하나에서만 부른다.
//
// 저장하는 것은 아래 step이 고른 값뿐이다. 봉투를 통째로 저장하지 않는다: rawEvent·CUSTOM value에는 명령 원문
// (Hermes preview·command)이 있다(ADR-030).
//
// 저장에 실패해도 실시간 전송은 막지 않고 error(store_failed)를 실행마다 한 번 보낸다: 승인·상태는 기록보다 급하다.
// shortcut: 실패한 저장은 다시 시도하지 않아 그 부분은 기록에 없다, 클라우드 저장소처럼 끊김이 흔한 구현을 붙일 때 재시도 큐를 둔다.
type recorder struct {
	m                        *Manager
	agentID, threadID, runID string
	input                    string // 이 실행을 시작한 입력 키(Run.Input)
	started                  time.Time
	texts                    []*text          // 아직 END가 오지 않은 글, 연 순서대로
	waiting                  []store.Approval // 답을 기다리는 승인·되묻기
	failed                   bool             // store_failed를 이미 보냄
}

type text struct{ id, role, body string }

// batch는 봉투 묶음 하나를 처리한 결과다: 먼저 writes를 모두 저장하고 out을 보낸다.
type batch struct {
	out     []protocol.Envelope
	writes  []func(context.Context) error
	touched bool // 대화의 마지막 활동이 바뀜 → thread.upserted
}

func (r *recorder) emit(envs ...protocol.Envelope) {
	var b batch
	for _, env := range envs {
		r.step(&b, env) // 잠금 밖에서: 응답이 끝나길 기다릴 수 있다(settle)
	}
	if len(b.writes) == 0 {
		r.m.emit(b.out...)
		return
	}
	// 상태 레코드는 기록에 남지 않으므로 저장을 기다리지 않고 먼저 보낸다: 저장이 느려도 승인 요청(blocked)이 늦게 뜨지 않게.
	// 같은 묶음의 승인 기록(ACTIVITY_SNAPSHOT)보다 먼저 가도 된다: 앱은 승인을 레코드로만 판단하고 기록은 표시용이다.
	var rest []protocol.Envelope
	for _, env := range b.out {
		if env.Ch == protocol.ChStatus {
			r.m.emit(env)
		} else {
			rest = append(rest, env)
		}
	}
	b.out = rest
	r.m.save.Lock()
	defer r.m.save.Unlock()
	ctx, cancel := r.m.storeCtx() // 잠금을 기다린 시간은 상한에 넣지 않는다
	defer cancel()
	for _, w := range b.writes {
		if err := w(ctx); err != nil {
			r.fail(err)
		}
	}
	r.m.emit(b.out...)
	if b.touched {
		r.m.announce(ctx, r.threadID)
	}
}

func (r *recorder) address(env protocol.Envelope) protocol.Envelope {
	env.AgentID, env.ThreadID, env.RunID = r.agentID, r.threadID, r.runID
	return env
}

// begin은 접수된 실행을 기록하고 대화의 마지막 실행으로 알린다. Pump보다 먼저 부른다.
func (r *recorder) begin() {
	r.m.save.Lock()
	defer r.m.save.Unlock()
	ctx, cancel := r.m.storeCtx() // 잠금을 기다린 시간은 상한에 넣지 않는다
	defer cancel()
	// 실행 기록을 먼저, 따로: 입력 키(Run.Input)가 남아야 같은 run.start를 다시 처리할 때 실행이 또 시작되지 않는다.
	if err := r.m.store.SaveRun(ctx, store.Run{ID: r.runID, ThreadID: r.threadID, Input: r.input, StartedAt: r.started}); err != nil {
		r.fail(err)
	}
	if t, err := r.m.store.UpdateThread(ctx, r.threadID, store.ThreadPatch{LastRunID: &r.runID}); err != nil {
		r.fail(err)
	} else {
		r.m.emit(upserted(t))
	}
}

// fail은 저장 실패를 로그에 남기고, 이 실행에서 처음이면 앱에 알린다.
func (r *recorder) fail(err error) {
	r.m.log.Error("대화 기록 저장 실패", "thread", r.threadID, "run", r.runID, "err", err)
	if r.failed {
		return
	}
	r.failed = true
	r.m.emit(r.address(protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: protocol.CodeStoreFailed,
		Message: "이 응답의 일부를 기록에 저장하지 못했습니다. 대화를 다시 열면 보이지 않을 수 있습니다"})))
}

// step은 봉투 하나를 보낼 목록에 넣고, 기록에 남길 것을 고른다.
func (r *recorder) step(b *batch, env protocol.Envelope) {
	at, err := time.Parse(time.RFC3339, env.TS)
	if err != nil {
		at = time.Now()
	}
	switch env.Ch {
	case protocol.ChStatus:
		b.out = append(b.out, env)
		var s protocol.StatusBody
		if json.Unmarshal(env.Body, &s) == nil && s.Record != nil {
			r.status(b, *s.Record, at)
		}
	case protocol.ChAGUI:
		var head struct{ Type string }
		json.Unmarshal(env.Body, &head) // 실패하면 Type이 비어 아래에서 그냥 넘어간다
		if head.Type == protocol.TypeRunFinished || head.Type == protocol.TypeRunError {
			r.settle(b, protocol.ApprovalCancelled, "") // 실행이 닫힌 뒤에는 그 실행의 이벤트를 보낼 수 없어 먼저 닫는다
		}
		b.out = append(b.out, env)
		r.agui(b, head.Type, env.Body, at)
	default:
		b.out = append(b.out, env)
	}
}

func (r *recorder) agui(b *batch, ty string, body json.RawMessage, at time.Time) {
	switch ty {
	case protocol.TypeTextMessageStart:
		var e protocol.TextMessageStart
		if json.Unmarshal(body, &e) == nil {
			if e.Role == "" {
				e.Role = "assistant" // AG-UI: role이 없으면 assistant
			}
			r.texts = append(r.texts, &text{id: e.MessageID, role: e.Role})
		}
	case protocol.TypeTextMessageContent:
		var e protocol.TextMessageContent
		if json.Unmarshal(body, &e) == nil {
			if i := r.text(e.MessageID); i >= 0 {
				r.texts[i].body += e.Delta
			}
		}
	case protocol.TypeTextMessageEnd:
		var e protocol.TextMessageEnd
		if json.Unmarshal(body, &e) == nil {
			if i := r.text(e.MessageID); i >= 0 {
				r.saveText(b, r.texts[i], at)
				r.texts = slices.Delete(r.texts, i, i+1)
			}
		}
	case protocol.TypeToolCallStart:
		var e protocol.ToolCallStart
		if json.Unmarshal(body, &e) == nil {
			// arguments는 AG-UI 필수 값이라 빈 글로 둔다: 인자는 명령 원문일 수 있어 저장하지 않는다.
			id := e.ToolCallID + ".call"
			r.append(b, id, protocol.AssistantMessage{ID: id, Role: "assistant",
				ToolCalls: []protocol.ToolCall{{ID: e.ToolCallID, Type: "function", Function: protocol.FunctionCall{Name: e.ToolCallName}}}}, "", at)
		}
	case protocol.TypeActivitySnapshot:
		var e protocol.ActivitySnapshot
		// 아는 활동(요약 문구)만 남긴다. 모르는 활동의 content에는 원문이 있을 수 있다.
		if json.Unmarshal(body, &e) == nil && e.ActivityType == protocol.ActivityToolSummary {
			r.append(b, e.MessageID, protocol.ActivityMessage{ID: e.MessageID, Role: "activity", ActivityType: e.ActivityType, Content: e.Content}, "", at)
		}
	case protocol.TypeRunFinished:
		var e protocol.RunFinished
		if json.Unmarshal(body, &e) != nil {
			return
		}
		outcome := protocol.StateDone
		if e.Outcome != nil {
			outcome = e.Outcome.Type
		}
		r.end(b, store.Run{Outcome: outcome, EndedAt: at}, e.Usage)
	case protocol.TypeRunError:
		var e protocol.RunError
		if json.Unmarshal(body, &e) != nil {
			return
		}
		for _, t := range r.texts { // RUN_ERROR는 열린 글을 END 없이 함께 닫는다
			r.saveText(b, t, at)
		}
		r.texts = nil
		r.end(b, store.Run{Outcome: protocol.StateError, Error: e.Message, EndedAt: at}, e.Usage)
	}
}

func (r *recorder) text(id string) int {
	return slices.IndexFunc(r.texts, func(t *text) bool { return t.id == id })
}

func (r *recorder) saveText(b *batch, t *text, at time.Time) {
	if t.body != "" {
		r.append(b, t.id, protocol.AssistantMessage{ID: t.id, Role: t.role, Content: t.body}, clip(t.body, previewRunes), at)
	}
}

// append는 AG-UI Message 하나를 기록에 더한다. 같은 id가 다시 오면 저장소가 무시한다.
func (r *recorder) append(b *batch, id string, msg any, preview string, at time.Time) {
	rec := store.Message{ThreadID: r.threadID, ID: id, RunID: r.runID, Body: encode(msg), Preview: preview, CreatedAt: at}
	b.touched = true
	b.writes = append(b.writes, func(ctx context.Context) error {
		_, err := r.m.store.AppendMessage(ctx, rec)
		return err
	})
}

func (r *recorder) end(b *batch, run store.Run, usage []protocol.TokenUsage) {
	run.ID, run.ThreadID, run.Input, run.StartedAt = r.runID, r.threadID, r.input, r.started
	if usage != nil {
		run.Usage = encode(usage)
	}
	b.writes = append(b.writes, func(ctx context.Context) error { return r.m.store.SaveRun(ctx, run) })
}

// status는 상태 레코드에서 사람 개입의 시작(blocked)과 끝(working)을 읽는다. working에 approvalId가 있으면 그 요청만,
// 없으면(어느 요청인지 모르는 해제) 이 실행이 기다리던 요청을 모두 닫는다.
func (r *recorder) status(b *batch, rec protocol.StatusRecord, at time.Time) {
	switch rec.State {
	case protocol.StateBlocked:
		if rec.ApprovalID == "" || slices.ContainsFunc(r.waiting, func(a store.Approval) bool { return a.ID == rec.ApprovalID }) {
			return
		}
		a := store.Approval{ThreadID: r.threadID, ID: rec.ApprovalID, RunID: r.runID, Kind: rec.Kind, Msg: rec.Msg,
			RequestedAt: at, Outcome: protocol.ApprovalPending}
		r.waiting = append(r.waiting, a)
		r.saveApproval(b, a)
		b.touched = true
	case protocol.StateWorking:
		outcome := protocol.ApprovalExpired // 앱이 답하지 않았는데 끝남(시간 초과, 앱 밖 응답)
		if r.m.isCancelling(r.runID) {
			outcome = protocol.ApprovalCancelled // 중단하면 에이전트가 기다리던 요청부터 정리한다
		}
		r.settle(b, outcome, rec.ApprovalID)
	}
}

// settle은 기다리던 요청 id(비면 모두)를 닫는다. 앱이 답했으면 answered, 아니면 outcome이다.
func (r *recorder) settle(b *batch, outcome, id string) {
	var left []store.Approval
	for _, a := range r.waiting {
		if id != "" && a.ID != id {
			left = append(left, a)
			continue
		}
		a.Outcome = outcome
		if ans := r.m.takeAnswer(a.ID); ans != nil {
			a.Outcome, a.Decision, a.Answer, a.Device, a.AnsweredAt = protocol.ApprovalAnswered, ans.decision, ans.answer, ans.device, ans.at
		}
		r.saveApproval(b, a)
	}
	r.waiting = left
}

// saveApproval은 기록을 저장하고 같은 내용을 ACTIVITY_SNAPSHOT(같은 messageId면 교체)으로 보낸다.
func (r *recorder) saveApproval(b *batch, a store.Approval) {
	b.writes = append(b.writes, func(ctx context.Context) error { return r.m.store.SaveApproval(ctx, a) })
	b.out = append(b.out, r.address(protocol.NewEnvelope(protocol.ChAGUI, protocol.ActivitySnapshot{
		Type: protocol.TypeActivitySnapshot, MessageID: approvalMessageID(a.ID), ActivityType: protocol.ActivityApproval,
		Content: encode(wireApproval(a)), Base: protocol.Base{Timestamp: time.Now().UnixMilli()}})))
}

// answer는 앱이 보낸 승인·되묻기 응답이다. 에이전트가 받았는지는 done이 닫힌 뒤에 안다.
type answer struct {
	decision, answer, device string
	at                       time.Time
	done                     chan struct{}
	ok                       bool
}

// claim은 요청 id에 답하는 중이라고 적는다. 이미 답했거나 답하는 중이면 false(두 기기가 함께 답함).
func (m *Manager) claim(id string, a *answer) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.answers[id] != nil {
		return false
	}
	a.done, a.at = make(chan struct{}), time.Now()
	m.answers[id] = a
	return true
}

// release는 claim의 결과를 적는다. 에이전트가 받지 않았으면 다시 답할 수 있게 지운다.
func (m *Manager) release(id string, a *answer, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.ok = ok; !ok {
		delete(m.answers, id)
	}
	close(a.done)
}

// takeAnswer는 요청 id에 앱이 한 답을 꺼낸다. 답하는 중이면 끝나길 기다린다(길어야 callTimeout): 에이전트의 "풀림"
// 이벤트가 응답 요청의 200보다 먼저 올 수 있고, 앱 밖 응답이면 우리 요청은 실패한다.
func (m *Manager) takeAnswer(id string) *answer {
	m.mu.Lock()
	a := m.answers[id]
	m.mu.Unlock()
	if a == nil {
		return nil
	}
	<-a.done
	if !a.ok {
		return nil
	}
	m.mu.Lock()
	delete(m.answers, id)
	m.mu.Unlock()
	return a
}

func (m *Manager) isCancelling(runID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cancelling[runID]
}
