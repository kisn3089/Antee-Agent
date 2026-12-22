// Package status는 PROTOCOL.md §4.5 정규화 한 곳이다: AG-UI 이벤트(+어댑터 힌트) → 상태 레코드.
// 어떤 어댑터(Hermes, Chat Completions, Claude SDK …)에도 의존하지 않는다. 아바타·알림·워치는 이 결과만 본다.
package status

import (
	"strings"
	"unicode/utf8"

	"antee/connector/protocol"
)

// MaxMsg는 상태 레코드 msg의 상한(바이트)이다. OSC 7501 msg 한도와 같다(§4.3, §5.4).
const MaxMsg = 4096

// Hint는 AG-UI 1.0으로 표현할 수 없는 사람 개입 대기를 어댑터가 알려 주는 값이다.
// 예: Hermes 승인·되묻기는 실행 도중 멈췄다가 같은 실행이 이어지는데, AG-UI interrupt는 실행을 끝내는 모델이라
// 맞지 않는다(§3.3 "AG-UI 1.0 스펙과 이 문서의 차이" 1). 그래서 이벤트는 CUSTOM으로 넘기고 대기는 힌트로 알린다.
// 힌트는 CUSTOM·ACTIVITY_SNAPSHOT에만 붙인다(agent.Adapter 계약 6). 다른 이벤트에 붙은 힌트는 무시한다: 이벤트의 의미가 우선이다.
// ACTIVITY_SNAPSHOT(진행 표시)에는 KindWorking 힌트만 받는다. 사람 개입 대기(blocked)는 원본을 실은 CUSTOM에서만 온다.
type Hint struct {
	// Kind는 protocol.KindPermission·KindQuestion(→ blocked) 또는 KindWorking(→ working)이다.
	Kind string
	// Msg는 잠금 화면·푸시·워치에 그대로 나간다(§4.8). 명령 원문 같은 상세는 넣지 않는다:
	// permission은 작업 요약 + 걸린 위험 규칙, question은 질문 문장, working은 작업 요약(summary 패키지 문구)만.
	Msg        string
	ApprovalID string // permission·question이면 응답에 쓸 요청 id(approval.respond·clarify.respond), working(대기 해제)이면 풀린 요청 id
}

// KindWorking은 working으로 두라는 힌트 Kind다: 대기 해제(승인·되묻기가 답을 받았거나 시간 초과, Msg 없음)
// 또는 도구 진행 문구(protocol.ActivityToolSummary, Msg=요약). 값은 상태 값 그대로다.
const KindWorking = protocol.StateWorking

// Normalize는 AG-UI 이벤트 하나(+힌트)를 실행 하나의 상태 레코드로 바꾼다. 상태가 바뀌지 않는 이벤트면 ok=false.
// 돌려주는 레코드는 state·kind·msg·approvalId만 채운다. id(run/<runId>)·agentId·app·source·updatedAt은 호출자(agent.Run)가 채운다.
// 루트 레코드는 실행별 레코드들의 요약이다(Summarize).
func Normalize(ev protocol.Event, h *Hint) (rec protocol.StatusRecord, ok bool) {
	_, custom := ev.(protocol.Custom) // 타입 단언: ev에 담긴 값이 protocol.Custom인지만 본다
	_, activity := ev.(protocol.ActivitySnapshot)
	switch {
	case h != nil && (custom || activity) && h.Kind == KindWorking:
		rec = protocol.StatusRecord{State: protocol.StateWorking, Msg: h.Msg, ApprovalID: h.ApprovalID}
	case h != nil && custom:
		rec = protocol.StatusRecord{State: protocol.StateBlocked, Kind: h.Kind, Msg: h.Msg, ApprovalID: h.ApprovalID}
	default:
		// 타입 스위치: ev에 실제로 담긴 구조체 타입에 따라 갈라진다(TS의 discriminated union 분기와 비슷).
		switch e := ev.(type) {
		case protocol.RunStarted:
			rec.State = protocol.StateWorking
		case protocol.RunFinished:
			switch {
			case e.Outcome == nil:
				rec.State = protocol.StateDone
			case e.Outcome.Type == protocol.OutcomeCancelled:
				rec.State = protocol.StateIdle // 스펙: 사용자 인터럽트는 idle
			default:
				// shortcut: interrupt outcome은 내보내는 어댑터가 아직 없어 상태를 바꾸지 않는다,
				// AG-UI interrupt를 말하는 어댑터(Claude SDK)를 붙일 때 interrupts[]에서 kind를 골라 blocked로.
				return rec, false
			}
		case protocol.RunError:
			rec = protocol.StatusRecord{State: protocol.StateError, Msg: e.Message}
		default:
			// TEXT_MESSAGE_*·TOOL_CALL_*·CUSTOM(힌트 없음): working 유지.
			// TOOL_CALL_START도 바꾸지 않는다: 도구 이름("terminal")은 사람이 읽을 문구가 아니라서,
			// 진행 문구는 바로 뒤 ACTIVITY_SNAPSHOT(antee.tool.summary)의 KindWorking 힌트로 온다(§4.5).
			return rec, false
		}
	}
	rec.Msg = Truncate(rec.Msg, MaxMsg)
	return rec, true
}

// Truncate는 s를 n바이트 이하로 자른다. UTF-8 글자 중간에서 끊지 않는다.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) { // s[n]이 글자의 첫 바이트가 될 때까지 뒤로
		n--
	}
	return s[:n]
}

// RunPrefix는 실행별 자식 레코드 id의 앞부분이다: run/<runId> (§4.4).
const RunPrefix = "run/"

// HaltID는 킬 스위치가 켜져 있는 동안의 error 레코드 id다. 루트 요약에 실행별 레코드와 함께 들어간다(PROTOCOL.md §6 킬 스위치).
const HaltID = "halt"

// SoulID는 SOUL 온보딩의 분석·초안 실행 동안의 레코드 id다(working, 실패면 error, 끝나면 clear. PROTOCOL.md §6C).
// 아바타가 "성격을 정리하는 중"을 보이도록 루트 요약에 들어간다.
const SoulID = "soul"

// Summarized는 루트 레코드 요약(Summarize)에 넣을 자식 레코드 id인가다.
func Summarized(id string) bool {
	return strings.HasPrefix(id, RunPrefix) || id == HaltID || id == SoulID
}

// rank는 루트 요약의 우선순위다. 클수록 사람이 먼저 봐야 한다(모르는 state는 0).
var rank = map[string]int{protocol.StateIdle: 1, protocol.StateDone: 2, protocol.StateWorking: 3, protocol.StateError: 4, protocol.StateBlocked: 5}

// Summarize는 에이전트 하나의 실행별 레코드들로 루트 레코드(id null)를 만든다(§4.4).
// 가장 급한 상태(blocked > error > working > done > idle)의 레코드를 고르고, 같으면 최근 갱신된 것.
// 그래서 다른 실행이 끝나도 승인 대기가 가려지지 않는다. 실행이 하나도 없으면 ok=false.
func Summarize(runs []protocol.StatusRecord) (root protocol.StatusRecord, ok bool) {
	for _, r := range runs {
		// updatedAt은 agent.Run이 같은 형식(UTC, 밀리초 고정)으로 쓰므로 문자열 비교가 곧 시각 비교다.
		if !ok || rank[r.State] > rank[root.State] || rank[r.State] == rank[root.State] && r.UpdatedAt > root.UpdatedAt {
			root, ok = r, true
		}
	}
	root.ID = nil
	return root, ok
}
