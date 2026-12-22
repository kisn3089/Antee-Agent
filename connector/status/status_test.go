package status

import (
	"strings"
	"testing"
	"unicode/utf8"

	"antee/connector/protocol"
)

// PROTOCOL.md §4.5 정규화 표를 행마다 옮긴 테이블 테스트(§9).
// 아직 입력이 없는 행은 빠져 있다: ACTIVITY_* progress, hermes.tool.progress(Chat Completions 어댑터),
// 터미널 OSC 7501(§5, 정규화 없이 그대로), antee_ui ask(P2.5).
func TestNormalizeTable(t *testing.T) {
	cases := []struct {
		row  string
		ev   protocol.Event
		hint *Hint
		want *protocol.StatusRecord // nil = 상태 변화 없음
	}{
		{"RUN_STARTED → 루트 working", protocol.RunStarted{}, nil, &protocol.StatusRecord{State: "working"}},
		{"TEXT_MESSAGE_START → working 유지", protocol.TextMessageStart{}, nil, nil},
		{"TEXT_MESSAGE_CONTENT → working 유지", protocol.TextMessageContent{Delta: "x"}, nil, nil},
		{"TEXT_MESSAGE_END → working 유지", protocol.TextMessageEnd{}, nil, nil},
		{"TOOL_CALL_START → 변화 없음(문구는 antee.tool.summary 힌트)", protocol.ToolCallStart{ToolCallName: "terminal"}, nil, nil},
		{"TOOL_CALL_END → 변화 없음", protocol.ToolCallEnd{}, nil, nil},
		{"RUN_FINISHED 정상 → done", protocol.RunFinished{}, nil, &protocol.StatusRecord{State: "done"}},
		{"사용자 중단(RUN_FINISHED cancelled) → idle", protocol.RunFinished{Outcome: &protocol.RunOutcome{Type: protocol.OutcomeCancelled}}, nil, &protocol.StatusRecord{State: "idle"}},
		{"RUN_FINISHED interrupt → (shortcut) 변화 없음", protocol.RunFinished{Outcome: &protocol.RunOutcome{Type: "interrupt"}}, nil, nil},
		{"RUN_ERROR → error", protocol.RunError{Message: "boom"}, nil, &protocol.StatusRecord{State: "error", Msg: "boom"}},
		{"에이전트 연결 끊김(RUN_ERROR) → error", protocol.RunError{Message: "에이전트 응답 없음"}, nil, &protocol.StatusRecord{State: "error", Msg: "에이전트 응답 없음"}},
		{"CUSTOM 힌트 없음 → 변화 없음", protocol.Custom{Name: "hermes.x"}, nil, nil},
		{"힌트 permission → blocked(permission)", protocol.Custom{}, &Hint{Kind: protocol.KindPermission, Msg: "delete in root path", ApprovalID: "p1"},
			&protocol.StatusRecord{State: "blocked", Kind: "permission", Msg: "delete in root path", ApprovalID: "p1"}},
		{"힌트 question → blocked(question)", protocol.Custom{}, &Hint{Kind: protocol.KindQuestion, Msg: "어느 파일?"}, &protocol.StatusRecord{State: "blocked", Kind: "question", Msg: "어느 파일?"}},
		{"힌트 대기 해제 → working", protocol.Custom{}, &Hint{Kind: KindWorking}, &protocol.StatusRecord{State: "working"}},
		{"도구 요약 힌트(ACTIVITY_SNAPSHOT) → working, msg=요약", protocol.ActivitySnapshot{ActivityType: protocol.ActivityToolSummary}, &Hint{Kind: KindWorking, Msg: "명령어 실행 중..."},
			&protocol.StatusRecord{State: "working", Msg: "명령어 실행 중..."}},
		{"ACTIVITY_SNAPSHOT 힌트 없음 → 변화 없음", protocol.ActivitySnapshot{}, nil, nil},
		{"ACTIVITY_SNAPSHOT의 blocked 힌트는 무시(사람 개입은 CUSTOM에서만)", protocol.ActivitySnapshot{}, &Hint{Kind: protocol.KindPermission, ApprovalID: "p1"}, nil},
		{"CUSTOM 아닌 이벤트의 힌트는 무시(RUN_FINISHED → done)", protocol.RunFinished{}, &Hint{Kind: protocol.KindPermission}, &protocol.StatusRecord{State: "done"}},
	}
	for _, c := range cases {
		got, ok := Normalize(c.ev, c.hint)
		switch {
		case c.want == nil && ok:
			t.Errorf("%s: 변화 없어야 하는데 %+v", c.row, got)
		case c.want != nil && (!ok || got != *c.want):
			t.Errorf("%s: %+v, %v; want %+v", c.row, got, ok, *c.want)
		}
	}
}

func TestNormalizeCapsMsg(t *testing.T) {
	long := strings.Repeat("가", MaxMsg) // 한 글자 3바이트
	for _, rec := range []protocol.StatusRecord{
		must(Normalize(protocol.RunError{Message: long}, nil)),
		must(Normalize(protocol.Custom{}, &Hint{Kind: protocol.KindQuestion, Msg: long})),
	} {
		if len(rec.Msg) > MaxMsg || !utf8.ValidString(rec.Msg) || len(rec.Msg) < MaxMsg-3 {
			t.Errorf("msg %d바이트, UTF-8 %v", len(rec.Msg), utf8.ValidString(rec.Msg))
		}
	}
}

func must(r protocol.StatusRecord, ok bool) protocol.StatusRecord {
	if !ok {
		panic("변화 없음")
	}
	return r
}

func TestTruncate(t *testing.T) {
	for _, c := range []struct {
		s    string
		n    int
		want string
	}{{"abc", 3, "abc"}, {"abcd", 3, "abc"}, {"a가", 2, "a"}, {"a가", 3, "a"}, {"a가", 4, "a가"}, {"가", 0, ""}} {
		if got := Truncate(c.s, c.n); got != c.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", c.s, c.n, got, c.want)
		}
	}
}

func TestSummarize(t *testing.T) {
	rec := func(state, at string) protocol.StatusRecord {
		id := RunPrefix + state + at
		return protocol.StatusRecord{ID: &id, State: state, UpdatedAt: at, Msg: state + at}
	}
	cases := []struct {
		name string
		runs []protocol.StatusRecord
		want string // 고른 레코드의 msg, "" = 없음
	}{
		{"없음", nil, ""},
		{"뒤에 끝난 실행이 승인 대기를 가리지 않음", []protocol.StatusRecord{rec("blocked", "1"), rec("done", "2")}, "blocked1"},
		{"error > working", []protocol.StatusRecord{rec("working", "2"), rec("error", "1")}, "error1"},
		{"working > done > idle", []protocol.StatusRecord{rec("idle", "3"), rec("done", "2"), rec("working", "1")}, "working1"},
		{"같은 상태면 최근 것", []protocol.StatusRecord{rec("done", "1"), rec("done", "3"), rec("done", "2")}, "done3"},
	}
	for _, c := range cases {
		got, ok := Summarize(c.runs)
		if c.want == "" {
			if ok {
				t.Errorf("%s: 루트 %+v, 없어야 함", c.name, got)
			}
			continue
		}
		if !ok || got.Msg != c.want || got.ID != nil {
			t.Errorf("%s: %+v (ok=%v), msg %q·id null이어야 함", c.name, got, ok, c.want)
		}
	}
}

func TestSummarized(t *testing.T) {
	for id, want := range map[string]bool{"run/r1": true, HaltID: true, SoulID: true, "soul/x": false, "sub/a": false, "halt/x": false, "": false} {
		if Summarized(id) != want {
			t.Errorf("Summarized(%q) != %v", id, want)
		}
	}
}
