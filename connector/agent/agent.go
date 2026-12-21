// Package agent는 에이전트 어댑터 계약(PROTOCOL.md §3.3 "어댑터 계약")과, 어댑터 출력을 앱으로 보낼 봉투로
// 바꾸는 공용 단계(Run)다. 어댑터는 AG-UI 이벤트(+상태 힌트)만 만들고, 봉투 조립·§4.5 상태 정규화는 여기서 한 번만 한다.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"antee/connector/protocol"
	"antee/connector/status"
)

// Event는 어댑터가 내놓는 단위: AG-UI 이벤트 하나와, AG-UI로 표현할 수 없는 상태 힌트(없으면 nil).
type Event struct {
	AGUI protocol.Event
	Hint *status.Hint
}

// ErrRunClosed는 RUN_FINISHED·RUN_ERROR를 낸 뒤 들어온 원본에 대한 에러다. 버리되 호출자가 기록할 수 있게 알린다.
var ErrRunClosed = errors.New("agent: 이미 끝난 실행")

// Adapter는 에이전트 실행 하나의 원본을 AG-UI 1.0 이벤트로 옮기는 계약이다. 실행마다 하나 만든다.
// In은 에이전트 원본 한 덩어리의 타입이다(Hermes RunEvent, Chat Completions chunk …). [In any]는 TS의 <In>과 같은 제네릭.
// 구현: hermes.Converter. 계약 테스트: agenttest.Suite.Check (모든 구현이 같은 스위트를 돌린다).
//
// 계약:
//  1. 첫 이벤트는 RUN_STARTED 또는 RUN_ERROR. 모든 이벤트의 Timestamp(epoch ms)를 채운다(원본에 없으면 주입된 시계).
//  2. 연 TEXT_MESSAGE·TOOL_CALL은 RUN_FINISHED 전에 닫는다. END는 열린 것만 닫는다.
//  3. 끝난 뒤 Convert는 (nil, ErrRunClosed), Fail은 nil.
//  4. 원본을 버리지 않는다: 모르거나 풀 수 없거나 AG-UI로 옮길 수 없는 원본은 CUSTOM(value=원본)으로 넘기고 에러를 내지 않는다.
//     예외: 종료 원본(완료·취소)은 부속 필드(usage 등)를 못 풀어도 그 필드만 버리고 실행을 닫는다(CUSTOM이면 실행이 영영 안 닫힘).
//  5. 원본은 protocol.CapRaw로 상한을 건다(사람 개입 요청 원본은 protocol.MaxBlockingRaw까지 예외, 넘으면 힌트를 떼고 CapRaw). 다른 실행의 원본이면 에러.
//  6. AG-UI로 표현 못 하는 대기(실행 도중 승인·되묻기)와 진행 문구는 CUSTOM·ACTIVITY_SNAPSHOT에만 Hint를 붙여 알린다(다른 이벤트에는 붙이지 않음).
//     ACTIVITY_SNAPSHOT에는 Kind=status.KindWorking 힌트만(사람 개입 대기는 원본을 실은 CUSTOM으로). 대기 해제도 KindWorking. Hint.Msg에는 명령 원문 같은 상세를 넣지 않는다.
//     승인 요청은 승인 id와 사람이 볼 명령이 둘 다 있을 때만 힌트를 낸다(없으면 CUSTOM만 → 보이지 않는 명령을 승인하는 일이 없다).
//  7. 도구 호출을 열면(TOOL_CALL_START) 바로 뒤에 ACTIVITY_SNAPSHOT{messageId "<toolCallId>.summary",
//     activityType protocol.ActivityToolSummary, content {toolCallId, summary}}를 Hint{Kind: status.KindWorking, Msg: summary}와
//     함께 낸다. summary는 summary.Summarizer가 만든 문구 표 안의 진행 문구다(명령 원문 금지). 대기 해제 힌트 Msg는 마지막 요약을 다시 쓴다.
type Adapter[In any] interface {
	Convert(in In) ([]Event, error)
	// Fail은 실패를 스트림 밖(실행 상태 조회 등)에서 알았을 때 부른다 → RUN_ERROR.
	Fail(message string) []Event
}

// Meta는 실행 하나의 봉투·상태 레코드 공통 값이다.
type Meta struct {
	AgentID, ThreadID, RunID string
	App                      string // 상태 레코드 app
	Source                   string // 상태 레코드 source (protocol.Source*)
}

// Run은 어댑터 하나와 실행 하나를 묶는다: 원본 → 어댑터 → AG-UI 봉투(ch=agui) + 정규화된 상태 봉투(ch=status).
// 상태 레코드 id는 run/<runId>다(실행별 자식 레코드, §4.4). 루트는 server.Hub가 자식들을 요약해 만든다.
// 동시에 여러 고루틴(가벼운 스레드)에서 부르지 않는다.
type Run[In any] struct {
	a      Adapter[In]
	m      Meta
	n      int // 이 실행에서 만든 봉투 수 → 봉투 id
	closed bool
}

func NewRun[In any](a Adapter[In], m Meta) *Run[In] { return &Run[In]{a: a, m: m} }

// Convert는 원본 하나를 봉투들로 바꾼다. 어댑터가 에러를 내도 그 전에 만든 봉투는 함께 돌려준다.
func (r *Run[In]) Convert(in In) ([]protocol.Envelope, error) {
	evs, err := r.a.Convert(in)
	return r.wrap(evs), err
}

// Fail은 실행을 실패로 닫는다(Adapter.Fail).
func (r *Run[In]) Fail(message string) []protocol.Envelope { return r.wrap(r.a.Fail(message)) }

// Closed는 RUN_FINISHED·RUN_ERROR를 냈는가다. 원본 스트림이 이것 없이 끝나면 호출자가 Fail로 닫는다.
func (r *Run[In]) Closed() bool { return r.closed }

func (r *Run[In]) wrap(evs []Event) []protocol.Envelope {
	var out []protocol.Envelope
	for _, ev := range evs {
		switch ev.AGUI.(type) {
		case protocol.RunFinished, protocol.RunError:
			r.closed = true
		}
		ts := time.UnixMilli(ev.AGUI.EventBase().Timestamp).UTC().Format("2006-01-02T15:04:05.000Z07:00") // Go 날짜 형식은 예시 시각으로 쓴다
		out = append(out, r.envelope(protocol.ChAGUI, ts, ev.AGUI))
		if rec, ok := status.Normalize(ev.AGUI, ev.Hint); ok {
			id := status.RunPrefix + r.m.RunID
			rec.ID, rec.AgentID, rec.App, rec.Source, rec.UpdatedAt = &id, r.m.AgentID, r.m.App, r.m.Source, ts
			out = append(out, r.envelope(protocol.ChStatus, ts, protocol.StatusBody{Op: protocol.OpUpsert, Record: &rec}))
		}
	}
	return out
}

func (r *Run[In]) envelope(ch, ts string, body any) protocol.Envelope {
	b, err := json.Marshal(body)
	if err != nil {
		panic(err) // 우리 구조체와 이미 검증된 JSON 원본만 넣으므로 실패할 수 없다
	}
	env := protocol.Envelope{V: protocol.Version, ID: fmt.Sprintf("%s.%d", r.m.RunID, r.n), Ch: ch, TS: ts,
		AgentID: r.m.AgentID, ThreadID: r.m.ThreadID, RunID: r.m.RunID, Body: b}
	r.n++
	return env
}

// Driver는 에이전트 하나(설정의 agents[] 항목)를 세션 관리자가 다루는 제네릭이 아닌 경계다.
// Run[In]은 원본 타입(In)마다 다른 타입이라 한 지도에 담을 수 없으므로, 어댑터마다 이 계약으로 감싼다.
// 구현: hermes.Driver. 실패는 앱에 error로 알릴 수 있게 에러로 돌려준다.
// shortcut: 계약 테스트는 hermes/driver_test.go에만 있다, 두 번째 Driver를 붙일 때 agenttest의 공용 스위트로 옮긴다.
type Driver interface {
	// Start는 실행을 접수하고 runId를 돌려준다. 이벤트는 Pump로 받는다.
	Start(ctx context.Context, threadID, input string) (runID string, err error)
	// Pump는 실행이 닫힐 때까지 이벤트를 봉투로 바꿔 emit에 넘긴다. 원본 스트림이 닫힘 없이 끊기면
	// RUN_ERROR로 닫는다(§4.5 "커넥터가 에이전트와 연결 끊김"). ctx 취소(커넥터 종료)면 닫지 않고 돌아온다.
	Pump(ctx context.Context, threadID, runID string, emit func(...protocol.Envelope))
	// Approve·Clarify는 상태 레코드의 approvalId로 사람 응답을 넘긴다. 모르는 id는 ErrUnknownPrompt.
	Approve(ctx context.Context, approvalID, decision string) error
	Clarify(ctx context.Context, approvalID, answer string) error
	Cancel(ctx context.Context, runID string) error
	// Halt·Resume은 킬 스위치다(PROTOCOL.md §6). Halt는 에이전트 런타임 자체를 내려 진행 중·심어 둔 실행을 모두 멈추고,
	// Resume은 다시 켠다. 둘 다 여러 번 불러도 같은 결과여야 한다(같은 런타임을 쓰는 Driver가 여럿일 수 있음).
	Halt(ctx context.Context) error
	Resume(ctx context.Context) error
	// Title은 에이전트가 그 대화에 붙인 제목이다(DESIGN.md ADR-031). 아직 없거나 에이전트가 그 대화를 모르면 "", nil이고,
	// 에러는 묻지 못했을 때만이다. 돌려준 글은 믿지 않는 글자라 다듬기(제어 문자·길이)는 호출자가 한다.
	// 호출 조건: 커넥터는 실행이 끝난 뒤 실행마다 최대 2번(끝날 때·30초 뒤), 한 번에 5초 상한 ctx로 부른다.
	// ctx가 취소되면 바로 에러로 돌아와야 한다. 제목을 얻는 데 모델 호출 등 비용이 크면 구현이 직접 캐시하거나 대화당 1번만 만든다.
	// 계약 테스트: agenttest.TitleSuite.
	Title(ctx context.Context, threadID string) (string, error)
}

var (
	// ErrUnknownPrompt는 이 에이전트가 기다리는 승인·되묻기가 아닌 approvalId다(이미 답했거나 시간 초과 포함).
	ErrUnknownPrompt = errors.New("agent: 기다리는 요청이 아님")
	// ErrBadDecision은 그 승인 요청에 제시되지 않은 decision이다(deny는 늘 받음).
	ErrBadDecision = errors.New("agent: 받을 수 없는 승인 선택")
)
