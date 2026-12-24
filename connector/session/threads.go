package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/server"
	"antee/connector/store"
)

// 대화 목록·기록·제목(PROTOCOL.md §6B). 저장소 값(store)을 프로토콜 모양으로 바꾸는 곳은 이 파일과 record.go뿐이다.

const (
	pageSize, maxPage = 50, 100
	maxThreadID       = 128 // 스키마 RunStart.threadId maxLength
	autoTitleRunes    = 40
	maxTitleRunes     = 100
	previewRunes      = 80
	emptyTitle        = "새 대화" // 첫 메시지가 공백뿐일 때
	mainTitle         = "기본 채팅"
)

// ensureMain은 에이전트마다 기본 채팅을 하나 둔다. 이미 있으면 저장소가 새 id를 버린다(계약 6). 실패해도 시작은 한다:
// 승인·킬 스위치는 기본 채팅 없이도 써야 한다. 다음 시작 때 다시 만든다.
func (m *Manager) ensureMain(ctx context.Context) {
	for agentID := range m.drivers {
		id := rand.Text() // 에이전트 이름에서 계산하면 다른 컴퓨터의 같은 이름과 겹친다
		if _, err := m.store.CreateThread(ctx, store.Thread{ID: id, AgentID: agentID, AgentSessionID: id, Main: true,
			Title: mainTitle, TitleSource: protocol.TitleAuto, CreatedAt: time.Now()}); err != nil {
			m.log.Error("기본 채팅을 만들지 못함(목록에 없음)", "agent", agentID, "err", err)
		}
	}
}

// mainThread는 에이전트의 기본 채팅 id다. 시작 때 만들지 못했으면 지금 만든다(계약 6: 이미 있으면 처음 것이 남는다).
func (m *Manager) mainThread(ctx context.Context, agentID string) (string, error) {
	id := rand.Text()
	if _, err := m.store.CreateThread(ctx, store.Thread{ID: id, AgentID: agentID, AgentSessionID: id, Main: true,
		Title: mainTitle, TitleSource: protocol.TitleAuto, CreatedAt: time.Now()}); err != nil {
		return "", err
	}
	p, err := m.store.Threads(ctx, store.ThreadQuery{AgentID: agentID, Limit: 1}) // 기본 채팅이 맨 앞이다
	if err != nil {
		return "", err
	}
	if len(p.Threads) == 0 || !p.Threads[0].Main {
		return "", errors.New("기본 채팅이 없음")
	}
	return p.Threads[0].ID, nil
}

// Queries는 server.Config.Queries에 넣을 읽기 요청 처리기들이다.
func (m *Manager) Queries() map[string]server.Query {
	return map[string]server.Query{
		protocol.MsgThreadList:     m.threadList,
		protocol.MsgThreadMessages: m.threadMessages,
	}
}

// Snapshot은 재연결 스냅숏의 대화 목록 첫 쪽이다. 읽지 못하면 error를 대신 보낸다:
// 기록을 못 읽어도 상태·승인·킬 스위치는 계속 쓸 수 있게 스트림을 끊지 않는다.
func (m *Manager) Snapshot(ctx context.Context) any {
	r, err := m.threads(ctx, store.ThreadQuery{Limit: pageSize})
	if err != nil {
		m.log.Error("대화 목록 읽기 실패", "err", err)
		return protocol.Error{Type: protocol.MsgError, Code: protocol.CodeStoreFailed, Message: "대화 목록을 읽지 못했습니다"}
	}
	return r
}

func invalid(msg string) error {
	return &server.Reject{Status: http.StatusBadRequest, Code: protocol.CodeInvalidBody, Message: msg}
}

// rejected는 저장소 에러 중 요청이 잘못된 것을 거절로 바꾼다. 나머지(장애)는 그대로 둔다.
func rejected(err error) error {
	switch {
	case errors.Is(err, store.ErrBadCursor):
		return invalid("before 커서가 잘못되었습니다")
	case errors.Is(err, store.ErrNotFound):
		return &server.Reject{Status: http.StatusNotFound, Code: protocol.CodeUnknownThread, Message: "없는 대화입니다"}
	}
	return err
}

func limit(n *int) (int, error) {
	switch {
	case n == nil:
		return pageSize, nil
	case *n < 1 || *n > maxPage:
		return 0, invalid(fmt.Sprintf("limit은 1~%d입니다", maxPage))
	}
	return *n, nil
}

func (m *Manager) threadList(ctx context.Context, _ string, f protocol.Envelope) (any, error) {
	var b protocol.ThreadList
	if err := decode(f.Body, &b); err != nil {
		return nil, invalid("thread.list 본문이 잘못되었습니다")
	}
	n, err := limit(b.Limit)
	if err != nil {
		return nil, err
	}
	r, err := m.threads(ctx, store.ThreadQuery{AgentID: b.AgentID, Archived: b.Archived != nil && *b.Archived, Before: store.Cursor(b.Before), Limit: n})
	return r, rejected(err)
}

func (m *Manager) threads(ctx context.Context, q store.ThreadQuery) (protocol.ThreadListResult, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	r := protocol.ThreadListResult{Type: protocol.MsgThreadListResult, Threads: []protocol.Thread{}} // nil이면 JSON null이 된다
	p, err := m.store.Threads(ctx, q)
	for _, t := range p.Threads {
		r.Threads = append(r.Threads, wireThread(t))
	}
	r.NextBefore = string(p.Next)
	return r, err
}

func (m *Manager) threadMessages(ctx context.Context, _ string, f protocol.Envelope) (any, error) {
	var b protocol.ThreadMessages
	if err := decode(f.Body, &b); err != nil || b.ThreadID == "" {
		return nil, invalid("thread.messages에는 threadId가 필요합니다")
	}
	n, err := limit(b.Limit)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	// 순번을 먼저 읽는다: 저장이 Publish보다 먼저라 seq까지의 이벤트가 만든 기록은 모두 들어 있다.
	// 나중에 읽으면 그 사이 온 메시지가 "seq 이전인데 응답에 없는" 구멍이 된다.
	r := protocol.ThreadMessagesResult{Type: protocol.MsgThreadMessagesResult, ThreadID: b.ThreadID, Messages: []json.RawMessage{}, Seq: m.hub.Seq()}
	p, err := m.store.Messages(ctx, b.ThreadID, store.Cursor(b.Before), n)
	if err != nil {
		return nil, rejected(err)
	}
	for _, msg := range p.Messages {
		body := msg.Body
		if a := msg.Approval; a != nil {
			body = encode(protocol.ActivityMessage{ID: approvalMessageID(a.ID), Role: "activity", ActivityType: protocol.ActivityApproval, Content: encode(wireApproval(*a))})
		}
		r.Messages = append(r.Messages, body)
	}
	r.NextBefore = string(p.Next)
	return r, nil
}

var errOtherAgent = errors.New("session: 다른 에이전트의 대화")

// saveInput은 run.start의 대화(없으면 만든다)와 사용자 메시지를 저장하고 모든 기기에 보낸다. 이미 저장한 메시지면
// 다시 보내지 않는다. 앱이 준 threadId가 저장소에 없으면 그 id로 만든다: 저장소가 생기기 전의 대화나 기록을 잃은
// 대화도 에이전트 쪽 맥락(세션)은 남아 있어 이어 갈 수 있다.
func (m *Manager) saveInput(device, frameID string, b protocol.RunStart) (store.Thread, error) {
	id, at := b.ThreadID, time.Now()
	if id == "" {
		id = inputKey(device, frameID)
	}
	m.save.Lock()
	defer m.save.Unlock()
	ctx, cancel := m.storeCtx()
	defer cancel()
	title := clip(b.Input, autoTitleRunes)
	if title == "" {
		title = emptyTitle
	}
	if _, err := m.store.CreateThread(ctx, store.Thread{ID: id, AgentID: b.AgentID, AgentSessionID: id, Title: title, TitleSource: protocol.TitleAuto, CreatedAt: at}); err != nil {
		return store.Thread{}, err
	}
	t, err := m.store.Thread(ctx, id)
	if err != nil {
		return t, err
	}
	if t.AgentID != b.AgentID {
		return t, errOtherAgent
	}
	added, err := m.store.AppendMessage(ctx, store.Message{ThreadID: id, ID: frameID, Device: device, CreatedAt: at,
		Body: encode(protocol.UserMessage{ID: frameID, Role: "user", Content: b.Input}), Preview: clip(b.Input, previewRunes)})
	if err != nil || !added {
		return t, err
	}
	m.announce(ctx, id)
	base := protocol.Base{Timestamp: at.UnixMilli()}
	var echo []protocol.Envelope
	for _, e := range []protocol.Event{
		protocol.TextMessageStart{Type: protocol.TypeTextMessageStart, MessageID: frameID, Role: "user", Base: base},
		protocol.TextMessageContent{Type: protocol.TypeTextMessageContent, MessageID: frameID, Delta: b.Input, Base: base},
		protocol.TextMessageEnd{Type: protocol.TypeTextMessageEnd, MessageID: frameID, Base: base},
	} {
		env := protocol.NewEnvelope(protocol.ChAGUI, e)
		env.AgentID, env.ThreadID = b.AgentID, id
		echo = append(echo, env)
	}
	m.emit(echo...)
	return t, nil
}

// threadUpdate는 제목·보관을 바꾼다. 값을 정하는 요청이라 같은 프레임으로 두 번 불려도 결과가 같다.
func (m *Manager) threadUpdate(_ string, f protocol.Envelope, _ time.Time) error {
	var b protocol.ThreadUpdate
	if err := decode(f.Body, &b); err != nil || b.ThreadID == "" || b.Title == nil && b.Archived == nil {
		return m.fail(f, protocol.CodeInvalidBody, "thread.update에는 threadId와 title·archived 중 하나가 필요합니다", err)
	}
	if b.Title != nil && !validTitle(*b.Title) {
		return m.fail(f, protocol.CodeInvalidBody, fmt.Sprintf("제목은 1~%d자이고 제어 문자를 쓸 수 없습니다", maxTitleRunes), nil)
	}
	m.save.Lock()
	defer m.save.Unlock()
	ctx, cancel := m.storeCtx()
	defer cancel()
	t, err := m.store.UpdateThread(ctx, b.ThreadID, store.ThreadPatch{Title: b.Title, TitleSource: protocol.TitleUser, Archived: b.Archived})
	if errors.Is(err, store.ErrNotFound) {
		return m.fail(f, protocol.CodeUnknownThread, "없는 대화입니다", nil)
	}
	if errors.Is(err, store.ErrMainThread) {
		return m.fail(f, protocol.CodeInvalidBody, "기본 채팅은 보관할 수 없습니다", nil)
	}
	if err != nil {
		return err
	}
	m.emit(upserted(t))
	return nil
}

// titleDelays는 실행이 끝난 뒤 에이전트 제목을 읽기 전에 기다리는 시간들이다(DESIGN.md ADR-031). 캡처(hermes testdata
// title.poll.jsonl)에서 Hermes는 실행이 끝났을 때 이미 모델 제목을 써 두었다. 30초 뒤 한 번 더 읽는 것은 제목 모델이
// 실행보다 늦게 끝날 때를 위해서다(Hermes 제목 호출 제한 시간 기본 30초). 읽기 횟수의 상한이기도 하다.
var titleDelays = []time.Duration{0, 30 * time.Second}

// titleTimeout은 제목 읽기 한 번의 상한이다.
const titleTimeout = 5 * time.Second

// retitle은 끝난 실행의 대화 제목을 에이전트에게서 읽어 저장한다. 실패해도 대화·실행에는 영향이 없고 앱에도 알리지 않는다
// (제목은 첫 메시지 앞부분으로 남는다). 제목 글은 로그에 남기지 않는다. 커넥터가 꺼지면 기다리지 않고 돌아온다.
func (m *Manager) retitle(d agent.Driver, threadID, sessionID string) {
	ctx, cancel := m.storeCtx()
	t, err := m.store.Thread(ctx, threadID)
	cancel()
	if err != nil || titleFixed(t) {
		return // 더 묻지 않는다. 읽기 실패는 저장할 때도 실패할 것이라 묻지 않는다
	}
	for _, wait := range m.titleDelays {
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(wait):
		}
		ctx, cancel := context.WithTimeout(m.ctx, titleTimeout)
		title, err := d.Title(ctx, sessionID)
		cancel()
		if m.ctx.Err() != nil {
			return // 종료 중(select는 둘 다 준비되면 아무거나 고른다)
		}
		if err != nil {
			m.log.Warn("에이전트 제목을 읽지 못함", "thread", threadID, "err", err)
			continue
		}
		if title = clip(title, maxTitleRunes); title != "" && !m.setAgentTitle(threadID, title) {
			return
		}
	}
}

// setAgentTitle은 에이전트 제목을 저장하고 바뀌었으면 모든 기기에 알린다. 더 읽을 필요가 없으면 false다:
// 사용자가 바꾼 제목(덮지 않음), 기본 채팅("기본 채팅"으로 둔다), 읽지 못한 대화.
func (m *Manager) setAgentTitle(threadID, title string) bool {
	m.save.Lock()
	defer m.save.Unlock()
	ctx, cancel := m.storeCtx()
	defer cancel()
	t, err := m.store.Thread(ctx, threadID)
	if err != nil {
		m.log.Error("대화를 읽지 못해 에이전트 제목을 저장하지 못함", "thread", threadID, "err", err)
		return false
	}
	if titleFixed(t) { // 읽는 사이 사용자가 이름을 바꿨을 수 있다
		return false
	}
	if t.Title == title && t.TitleSource == protocol.TitleAgent {
		return true
	}
	t, err = m.store.UpdateThread(ctx, threadID, store.ThreadPatch{Title: &title, TitleSource: protocol.TitleAgent})
	if err != nil {
		m.log.Error("에이전트 제목을 저장하지 못함", "thread", threadID, "err", err)
		return true
	}
	m.emit(upserted(t))
	return true
}

// titleFixed는 에이전트 제목으로 바꾸지 않는 대화인가다: 기본 채팅("기본 채팅" 유지), 사용자가 바꾼 제목.
func titleFixed(t store.Thread) bool {
	return t.Main || store.TitleRank(t.TitleSource) > store.TitleRank(protocol.TitleAgent)
}

func validTitle(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= maxTitleRunes &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || hidden(r) })
}

// hidden은 보이지 않는 서식 문자(unicode.Cf: 방향 바꾸기 U+202E, 폭 없는 공백 U+200B 등)다. 제목을 다른 글처럼 보이게
// 꾸미는 데 쓰인다. 폭 없는 이음(U+200D)은 가족·직업 이모지를 잇는 데 필요해 둔다.
func hidden(r rune) bool { return unicode.Is(unicode.Cf, r) && r != '\u200d' }

// announce는 대화의 지금 모습을 모든 기기에 알린다. m.save를 잡고 부른다: 저장 순서와 보내는 순서가 어긋나면
// 앱(전체 교체)에 옛 모습이 남는다.
func (m *Manager) announce(ctx context.Context, threadID string) {
	t, err := m.store.Thread(ctx, threadID)
	if err != nil {
		m.log.Error("대화를 읽지 못해 목록 갱신을 알리지 못함", "thread", threadID, "err", err)
		return
	}
	m.emit(upserted(t))
}

func upserted(t store.Thread) protocol.Envelope {
	env := protocol.NewEnvelope(protocol.ChAntee, protocol.ThreadUpserted{Type: protocol.MsgThreadUpserted, Thread: wireThread(t)})
	env.AgentID, env.ThreadID = t.AgentID, t.ID
	return env
}

func wireThread(t store.Thread) protocol.Thread {
	return protocol.Thread{ThreadID: t.ID, AgentID: t.AgentID, Main: t.Main, Title: t.Title, TitleSource: t.TitleSource,
		CreatedAt: stamp(t.CreatedAt), UpdatedAt: stamp(t.UpdatedAt), Archived: t.Archived, LastRunID: t.LastRunID, Preview: t.Preview}
}

func approvalMessageID(id string) string { return id + ".approval" }

func wireApproval(a store.Approval) protocol.ApprovalActivity {
	w := protocol.ApprovalActivity{ApprovalID: a.ID, RunID: a.RunID, Kind: a.Kind, Msg: a.Msg, RequestedAt: stamp(a.RequestedAt), Outcome: a.Outcome}
	if a.Outcome == protocol.ApprovalAnswered {
		w.AnsweredAt, w.Decision = stamp(a.AnsweredAt), a.Decision
		if a.Kind == protocol.KindQuestion {
			w.Answer = &a.Answer
		}
	}
	return w
}

// inputKey는 run.start 프레임의 키다: 새 대화 id이자 그 입력으로 시작한 실행의 Run.Input. 무작위로 뽑으면 같은 프레임을
// 다시 처리할 때(재시작·재전송) 대화·실행이 하나 더 생기므로, 수신함의 멱등 키(기기, 봉투 id)에서 정해진 값을 계산한다.
// 해시라 기기 id가 드러나지 않는다.
func inputKey(device, frameID string) string {
	sum := sha256.Sum256([]byte(device + "\x00" + frameID))
	return base32.StdEncoding.EncodeToString(sum[:])[:26] // 130비트, rand.Text와 같은 모양
}

// clip은 글을 목록에 보일 한 줄로 만든다: 줄바꿈·제어 문자를 공백으로, 보이지 않는 서식 문자는 지우고, 앞 n자만.
func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if hidden(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// stamp는 상태 레코드와 같은 형식(UTC, 밀리초 고정)이다(Summarize가 문자열로 비교).
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z07:00") }

func encode(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // 우리 구조체만 넣으므로 실패할 수 없다
	}
	return b
}
