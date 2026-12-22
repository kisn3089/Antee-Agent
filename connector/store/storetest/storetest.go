// Package storetest는 store.Store 계약 테스트다. 모든 구현(SQLite, 추후 클라우드 DB)이 같은 스위트를 돌린다.
package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"antee/connector/protocol"
	"antee/connector/store"
)

// Open은 place의 저장소를 연다. 같은 place를 닫고 다시 열면 같은 내용이어야 한다. place는 테스트마다 새 임시 폴더다
// (파일을 쓰지 않는 구현은 이름표로만 쓴다).
type Open func(t *testing.T, place string) store.Store

var t0 = time.Date(2026, 12, 21, 9, 0, 0, 123e6, time.FixedZone("KST", 9*3600)) // UTC가 아닌 시각을 넣어 변환도 본다

func at(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

func thread(id string, sec int) store.Thread {
	return store.Thread{ID: id, AgentID: "mini", AgentSessionID: id, Title: "제목", TitleSource: protocol.TitleAuto, CreatedAt: at(sec)}
}

func message(thread, id string, sec int) store.Message {
	return store.Message{ThreadID: thread, ID: id, Body: json.RawMessage(`{"id":"` + id + `"}`), Preview: "글 " + id, CreatedAt: at(sec)}
}

// Check는 계약(store 패키지 문서)을 검사한다.
func Check(t *testing.T, open Open) {
	for name, f := range map[string]func(*testing.T, store.Store, func() store.Store){
		"스레드":          threads,
		"제목 우선순위":      titles,
		"메시지 멱등·순서":    messages,
		"메시지 쪽 나누기":    messagePages,
		"스레드 쪽 나누기":    threadPages,
		"기본 채팅":        mainThreads,
		"승인 기록":        approvals,
		"실행":           runs,
		"실행 입력":        runInputs,
		"SOUL 상태":      soulStates,
		"SOUL 진행":      soulProgress,
		"쪽 바이트 상한":     pageBytes,
		"없는 id·잘못된 커서": missing,
		"동시 쓰기":        concurrent,
		"ctx 취소":       cancelled,
	} {
		t.Run(name, func(t *testing.T) {
			place := t.TempDir()
			s := open(t, place)
			t.Cleanup(func() { s.Close() })
			f(t, s, func() store.Store { // 닫고 다시 열기
				must(t, s.Close())
				s = open(t, place)
				return s
			})
		})
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func create(t *testing.T, s store.Store, ids ...string) {
	t.Helper()
	for i, id := range ids {
		_, err := s.CreateThread(t.Context(), thread(id, i))
		must(t, err)
	}
}

func add(t *testing.T, s store.Store, m store.Message) {
	t.Helper()
	added, err := s.AppendMessage(t.Context(), m)
	must(t, err)
	if !added {
		t.Fatalf("%s가 더해지지 않음", m.ID)
	}
}

func get(t *testing.T, s store.Store, id string) store.Thread {
	t.Helper()
	th, err := s.Thread(t.Context(), id)
	must(t, err)
	return th
}

func ids(p store.MessagePage) (out []string) {
	for _, m := range p.Messages {
		out = append(out, m.ID)
	}
	return out
}

func threads(t *testing.T, s store.Store, reopen func() store.Store) {
	create(t, s, "a")
	again := thread("a", 9)
	again.Title = "다른 제목"
	if created, err := s.CreateThread(t.Context(), again); created || err != nil {
		t.Errorf("같은 id 다시 만들기 = %v, %v", created, err)
	}
	yes, run := true, "run_1"
	_, err := s.UpdateThread(t.Context(), "a", store.ThreadPatch{Archived: &yes})
	must(t, err)
	got, err := s.UpdateThread(t.Context(), "a", store.ThreadPatch{LastRunID: &run}) // 준 값만 바꾼다
	must(t, err)
	want := thread("a", 0)
	want.CreatedAt = want.CreatedAt.UTC()
	want.UpdatedAt, want.Archived, want.LastRunID = want.CreatedAt, true, run
	if !reflect.DeepEqual(got, want) {
		t.Errorf("UpdateThread\n got  %+v\n want %+v", got, want)
	}
	if got := get(t, reopen(), "a"); !reflect.DeepEqual(got, want) {
		t.Errorf("다시 연 뒤\n got  %+v\n want %+v", got, want)
	}
}

func titles(t *testing.T, s store.Store, _ func() store.Store) {
	create(t, s, "a")
	for _, step := range []struct{ title, source, want string }{
		{"에이전트", protocol.TitleAgent, "에이전트"},
		{"자동", protocol.TitleAuto, "에이전트"},
		{"사용자", protocol.TitleUser, "사용자"},
		{"에이전트 2", protocol.TitleAgent, "사용자"},
		{"사용자 2", protocol.TitleUser, "사용자 2"},
	} {
		got, err := s.UpdateThread(t.Context(), "a", store.ThreadPatch{Title: &step.title, TitleSource: step.source})
		must(t, err)
		if got.Title != step.want {
			t.Errorf("%s(%s) 뒤 제목 %q, want %q", step.title, step.source, got.Title, step.want)
		}
	}
	title := "x"
	if _, err := s.UpdateThread(t.Context(), "a", store.ThreadPatch{Title: &title, TitleSource: "누구"}); err == nil {
		t.Error("모르는 제목 출처를 받음")
	}
}

func messages(t *testing.T, s store.Store, reopen func() store.Store) {
	create(t, s, "a", "b")
	add(t, s, message("a", "1", 5))
	m := message("a", "2", 4) // 시각이 앞서도 순서는 저장 순, 갱신 시각은 뒤로 가지 않는다
	m.RunID, m.Device, m.Preview = "run_1", "dev", ""
	add(t, s, m)
	add(t, s, message("b", "1", 6)) // 다른 대화의 같은 id는 별개다
	dup := message("a", "1", 99)
	dup.Body = json.RawMessage(`{"id":"1","x":1}`)
	if added, err := s.AppendMessage(t.Context(), dup); added || err != nil {
		t.Errorf("같은 id 다시 = %v, %v", added, err)
	}
	for range 2 {
		p, err := s.Messages(t.Context(), "a", "", 10)
		must(t, err)
		if got := ids(p); !slices.Equal(got, []string{"1", "2"}) || p.Next != "" || string(p.Messages[0].Body) != `{"id":"1"}` {
			t.Errorf("기록 %v, 다음 %q, %s", got, p.Next, p.Messages[0].Body)
		}
		if g := p.Messages[1]; g.RunID != "run_1" || g.Device != "dev" || !g.CreatedAt.Equal(at(4)) || g.CreatedAt.Location() != time.UTC || g.Approval != nil {
			t.Errorf("메시지 %+v", g)
		}
		if th := get(t, s, "a"); !th.UpdatedAt.Equal(at(5)) || th.Preview != "글 1" {
			t.Errorf("대화 갱신 %v %q", th.UpdatedAt, th.Preview)
		}
		s = reopen()
	}
}

// 쪽을 넘기는 사이 새 메시지가 와도 빠짐·중복이 없다.
func messagePages(t *testing.T, s store.Store, _ func() store.Store) {
	create(t, s, "a")
	var want []string
	for i := range 7 {
		want = append(want, fmt.Sprint(i))
		add(t, s, message("a", want[i], i))
	}
	var got []string
	var before store.Cursor
	for page := 0; ; page++ {
		p, err := s.Messages(t.Context(), "a", before, 3)
		must(t, err)
		got = append(ids(p), got...)
		add(t, s, message("a", fmt.Sprint("new", page), 10+page))
		if before = p.Next; before == "" {
			break
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("쪽을 이은 기록 %v, want %v", got, want)
	}
	if p, err := s.Messages(t.Context(), "a", "", 10); err != nil || p.Next != "" || len(p.Messages) != 10 {
		t.Errorf("딱 맞는 쪽: %d개, 다음 %q, %v", len(p.Messages), p.Next, err)
	}
}

func threadPages(t *testing.T, s store.Store, _ func() store.Store) {
	for _, id := range []string{"a", "b", "c", "d", "e"} { // 시각이 모두 같아도 빠짐이 없어야 한다
		_, err := s.CreateThread(t.Context(), thread(id, 0))
		must(t, err)
	}
	add(t, s, message("b", "m", 1))
	yes := true
	_, err := s.UpdateThread(t.Context(), "c", store.ThreadPatch{Archived: &yes})
	must(t, err)
	other := thread("z", 0)
	other.AgentID = "other"
	_, err = s.CreateThread(t.Context(), other)
	must(t, err)
	list := func(q store.ThreadQuery) (out []string) {
		for {
			p, err := s.Threads(t.Context(), q)
			must(t, err)
			for _, th := range p.Threads {
				out = append(out, th.ID)
			}
			if q.Before = p.Next; q.Before == "" {
				return out
			}
		}
	}
	got := list(store.ThreadQuery{AgentID: "mini", Limit: 2})
	if got[0] != "b" {
		t.Errorf("최근 활동이 맨 앞이 아님: %v", got)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"a", "b", "d", "e"}) {
		t.Errorf("목록 %v", got)
	}
	if got := list(store.ThreadQuery{Archived: true, Limit: 2}); !slices.Equal(got, []string{"c"}) {
		t.Errorf("보관함 %v", got)
	}
	if got := list(store.ThreadQuery{Limit: 2}); len(got) != 5 {
		t.Errorf("모든 에이전트 %v", got)
	}
}

func mainThreads(t *testing.T, s store.Store, reopen func() store.Store) {
	mk := func(id, agent string, sec int) store.Thread {
		th := thread(id, sec)
		th.AgentID, th.Main = agent, true
		return th
	}
	// 동시에 만들어도 에이전트마다 하나만 남는다.
	var wg sync.WaitGroup
	made := make(chan string, 10)
	for i := range 10 {
		wg.Go(func() {
			created, err := s.CreateThread(t.Context(), mk(fmt.Sprint("main", i), "mini", 0))
			if err != nil {
				t.Error(err)
			}
			if created {
				made <- fmt.Sprint("main", i)
			}
		})
	}
	wg.Wait()
	if len(made) != 1 {
		t.Fatalf("기본 채팅이 %d개 생김", len(made))
	}
	id := <-made
	if created, err := s.CreateThread(t.Context(), mk("other-main", "other", 1)); !created || err != nil {
		t.Errorf("다른 에이전트의 기본 채팅 = %v, %v", created, err)
	}
	for i := range 5 { // 사이드 채팅은 여러 개, 모두 기본 채팅보다 최근
		_, err := s.CreateThread(t.Context(), thread(fmt.Sprint("side", i), 10+i))
		must(t, err)
	}
	s = reopen()
	if created, err := s.CreateThread(t.Context(), mk("again", "mini", 99)); created || err != nil {
		t.Errorf("다시 연 뒤 또 만들기 = %v, %v", created, err)
	}
	yes, no, title := true, false, "x"
	if _, err := s.UpdateThread(t.Context(), id, store.ThreadPatch{Archived: &yes, Title: &title, TitleSource: protocol.TitleUser}); !errors.Is(err, store.ErrMainThread) {
		t.Errorf("기본 채팅 보관 → %v", err)
	}
	if got, err := s.UpdateThread(t.Context(), id, store.ThreadPatch{Archived: &no}); err != nil || !got.Main || got.Archived || got.Title != "제목" {
		t.Errorf("거절한 보관이 남음 %+v, %v", got, err)
	}
	// 오래돼도 맨 앞이고, 쪽 경계가 어디든 빠짐·중복이 없다.
	for limit := 1; limit <= 8; limit++ {
		var got []string
		q := store.ThreadQuery{Limit: limit}
		for {
			p, err := s.Threads(t.Context(), q)
			must(t, err)
			for _, th := range p.Threads {
				got = append(got, th.ID)
			}
			if q.Before = p.Next; q.Before == "" {
				break
			}
		}
		if want := []string{"other-main", id, "side4", "side3", "side2", "side1", "side0"}; !slices.Equal(got, want) {
			t.Errorf("limit %d: 목록 %v, want %v", limit, got, want)
		}
	}
}

func approvals(t *testing.T, s store.Store, reopen func() store.Store) {
	create(t, s, "a")
	pending := store.Approval{ThreadID: "a", ID: "p1", RunID: "run_1", Kind: protocol.KindPermission, Msg: "승인 필요",
		RequestedAt: at(1), Outcome: protocol.ApprovalPending}
	left := pending
	left.ID, left.Kind = "p2", protocol.KindQuestion
	must(t, s.SaveApproval(t.Context(), pending))
	add(t, s, message("a", "p1", 2)) // 메시지 id와 승인 id가 같아도 별개다
	must(t, s.SaveApproval(t.Context(), left))
	done := pending
	done.Outcome, done.Decision, done.Device, done.AnsweredAt = protocol.ApprovalAnswered, protocol.DecisionOnce, "dev", at(3)
	must(t, s.SaveApproval(t.Context(), done))
	must(t, s.SaveApproval(t.Context(), pending)) // 끝난 기록은 되돌아가지 않는다
	s = reopen()
	must(t, s.ExpireApprovals(t.Context()))
	p, err := s.Messages(t.Context(), "a", "", 10)
	must(t, err)
	if got := ids(p); !slices.Equal(got, []string{"p1", "p1", "p2"}) || p.Messages[1].Approval != nil {
		t.Fatalf("기록 %v", got)
	}
	done.RequestedAt, done.AnsweredAt = done.RequestedAt.UTC(), done.AnsweredAt.UTC()
	if got := p.Messages[0].Approval; got == nil || !reflect.DeepEqual(*got, done) {
		t.Errorf("답한 기록\n got  %+v\n want %+v", got, done)
	}
	if got := p.Messages[2].Approval; got == nil || got.Outcome != protocol.ApprovalExpired || got.Kind != protocol.KindQuestion {
		t.Errorf("남은 기록 %+v", got)
	}
}

func runs(t *testing.T, s store.Store, reopen func() store.Store) {
	create(t, s, "a")
	r := store.Run{ID: "run_1", ThreadID: "a", StartedAt: at(0).UTC()}
	must(t, s.SaveRun(t.Context(), r))
	end := r
	end.EndedAt, end.Outcome, end.Error, end.Usage = at(5).UTC(), "error", "끊김", json.RawMessage(`[{"inputTokens":1}]`)
	must(t, s.SaveRun(t.Context(), end))
	must(t, s.SaveRun(t.Context(), r)) // 끝난 기록은 되돌아가지 않는다
	if got, err := reopen().Run(t.Context(), "run_1"); err != nil || !reflect.DeepEqual(got, end) {
		t.Errorf("실행 %+v, %v", got, err)
	}
}

// 같은 입력으로 실행이 두 번 저장되지 않는다(계약 8).
func runInputs(t *testing.T, s store.Store, reopen func() store.Store) {
	create(t, s, "a")
	r := store.Run{ID: "run_1", ThreadID: "a", Input: "k", StartedAt: at(0).UTC()}
	must(t, s.SaveRun(t.Context(), r))
	must(t, s.SaveRun(t.Context(), store.Run{ID: "run_2", ThreadID: "a", Input: "k", StartedAt: at(1)}))
	must(t, s.SaveRun(t.Context(), store.Run{ID: "run_3", ThreadID: "a", StartedAt: at(2)})) // 입력 없는 실행은 여럿이어도 된다
	must(t, s.SaveRun(t.Context(), store.Run{ID: "run_4", ThreadID: "a", StartedAt: at(3)}))
	s = reopen()
	if got, err := s.RunByInput(t.Context(), "k"); err != nil || !reflect.DeepEqual(got, r) {
		t.Errorf("입력 k의 실행 %+v, %v", got, err)
	}
	if _, err := s.Run(t.Context(), "run_2"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("같은 입력의 둘째 실행이 저장됨: %v", err)
	}
	for _, in := range []string{"없음", ""} {
		if _, err := s.RunByInput(t.Context(), in); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("입력 %q → %v", in, err)
		}
	}
}

// SOUL 온보딩 상태는 에이전트마다 하나이고 통째로 바뀐다. 저장한 적 없으면 ErrNotFound(계약 9).
func soulStates(t *testing.T, s store.Store, reopen func() store.Store) {
	if _, err := s.SoulState(t.Context(), "mini"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("저장한 적 없는 상태 → %v", err)
	}
	first := store.SoulState{AgentID: "mini", Status: protocol.SoulNeeded, ThreadID: "t", DisplayName: "옛 이름"}
	must(t, s.SaveSoulState(t.Context(), first))
	done := store.SoulState{AgentID: "mini", Status: protocol.SoulDone, DisplayName: "모모", ThreadID: "t", SHA256: "ab", DoneAt: at(3).UTC(), DoneBy: "phone"}
	must(t, s.SaveSoulState(t.Context(), done)) // 통째로 바뀐다
	must(t, s.SaveSoulState(t.Context(), store.SoulState{AgentID: "other", Status: protocol.SoulSkipped}))
	s = reopen()
	if got, err := s.SoulState(t.Context(), "mini"); err != nil || !reflect.DeepEqual(got, done) {
		t.Errorf("상태 %+v, %v; want %+v", got, err, done)
	}
	if got, err := s.SoulState(t.Context(), "other"); err != nil || got.Status != protocol.SoulSkipped || !got.DoneAt.IsZero() {
		t.Errorf("다른 에이전트 상태 %+v, %v", got, err)
	}
}

// SOUL 진행은 에이전트마다 하나이고, 저장된 revision의 다음 값으로만 바뀐다. 끝내면 진행이 지워지고 상태가 함께 저장된다(계약 10).
func soulProgress(t *testing.T, s store.Store, reopen func() store.Store) {
	ctx := t.Context()
	if _, err := s.SoulProgress(ctx, "mini"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("저장한 적 없는 진행 → %v", err)
	}
	p := func(sid string, rev int64, data string) store.SoulProgress {
		return store.SoulProgress{AgentID: "mini", SessionID: sid, Revision: rev, Data: json.RawMessage(data), UpdatedAt: at(int(rev)).UTC()}
	}
	if err := s.SaveSoulProgress(ctx, p("s1", 2, `{}`)); !errors.Is(err, store.ErrConflict) {
		t.Errorf("없는 진행을 revision 2로 → %v", err)
	}
	must(t, s.SaveSoulProgress(ctx, p("s1", 1, `{"a":1}`)))
	if err := s.SaveSoulProgress(ctx, p("s9", 1, `{}`)); !errors.Is(err, store.ErrConflict) {
		t.Errorf("둘째 진행 만들기 → %v", err)
	}
	must(t, s.SaveSoulProgress(ctx, p("s1", 2, `{"a":2}`)))
	for _, rev := range []int64{2, 4, 1} { // 같은 revision 두 번·건너뛰기·되돌리기
		if err := s.SaveSoulProgress(ctx, p("s1", rev, `{"bad":true}`)); !errors.Is(err, store.ErrConflict) {
			t.Errorf("revision %d → %v", rev, err)
		}
	}
	must(t, s.SaveSoulProgress(ctx, p("s2", 3, `{"a":3}`))) // 진행 id가 바뀌어도(soul_changed) revision은 이어진다
	must(t, s.SaveSoulProgress(ctx, store.SoulProgress{AgentID: "other", SessionID: "o", Revision: 1, Data: json.RawMessage(`{}`), UpdatedAt: at(0)}))
	s = reopen()
	want := p("s2", 3, `{"a":3}`)
	if got, err := s.SoulProgress(ctx, "mini"); err != nil || got.SessionID != want.SessionID || got.Revision != 3 || !got.UpdatedAt.Equal(want.UpdatedAt) || got.UpdatedAt.Location() != time.UTC {
		t.Errorf("진행 %+v, %v", got, err)
	} else {
		var v map[string]int
		if json.Unmarshal(got.Data, &v) != nil || v["a"] != 3 {
			t.Errorf("Data %s", got.Data)
		}
	}
	// 동시에 같은 revision을 쓰면 하나만 이긴다.
	var wg sync.WaitGroup
	var wins sync.Map
	for i := range 8 {
		wg.Go(func() {
			if s.SaveSoulProgress(ctx, p("s2", 4, fmt.Sprintf(`{"w":%d}`, i))) == nil {
				wins.Store(i, true)
			}
		})
	}
	wg.Wait()
	n := 0
	wins.Range(func(any, any) bool { n++; return true })
	if n != 1 {
		t.Errorf("같은 revision을 쓴 동시 요청 %d개가 성공", n)
	}
	done := store.SoulState{AgentID: "mini", Status: protocol.SoulDone, DisplayName: "모모", ThreadID: "t", SHA256: "ab", DoneAt: at(5).UTC(), DoneBy: "phone"}
	must(t, s.EndSoulProgress(ctx, done))
	must(t, s.EndSoulProgress(ctx, done)) // 진행이 없어도 에러가 아니다
	s = reopen()
	if _, err := s.SoulProgress(ctx, "mini"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("끝낸 진행 → %v", err)
	}
	if got, err := s.SoulState(ctx, "mini"); err != nil || !reflect.DeepEqual(got, done) {
		t.Errorf("끝내며 저장한 상태 %+v, %v", got, err)
	}
	if _, err := s.SoulProgress(ctx, "other"); err != nil {
		t.Errorf("다른 에이전트 진행이 지워짐: %v", err)
	}
	must(t, s.SaveSoulProgress(ctx, p("s3", 1, `{}`))) // 끝낸 뒤 새 진행은 1부터
}

// 한 쪽은 MaxPageBytes를 넘지 않고, 그보다 큰 한 줄도 혼자 나온다(계약 7).
func pageBytes(t *testing.T, s store.Store, _ func() store.Store) {
	create(t, s, "a")
	big := func(id string, n int) store.Message {
		m := message("a", id, 0)
		m.Body = json.RawMessage(`{"id":"` + id + `","pad":"` + strings.Repeat("x", n) + `"}`)
		return m
	}
	third := store.MaxPageBytes * 3 / 8
	for _, m := range []store.Message{big("1", third), big("2", store.MaxPageBytes+1), big("3", third), big("4", third)} {
		add(t, s, m)
	}
	var pages [][]string
	var before store.Cursor
	for {
		p, err := s.Messages(t.Context(), "a", before, 100)
		must(t, err)
		pages = append(pages, ids(p))
		if before = p.Next; before == "" {
			break
		}
	}
	if want := [][]string{{"3", "4"}, {"2"}, {"1"}}; !reflect.DeepEqual(pages, want) {
		t.Errorf("쪽 %v, want %v", pages, want)
	}
}

func missing(t *testing.T, s store.Store, _ func() store.Store) {
	create(t, s, "a")
	ctx := t.Context()
	_, e1 := s.Thread(ctx, "x")
	_, e2 := s.UpdateThread(ctx, "x", store.ThreadPatch{})
	_, e3 := s.AppendMessage(ctx, message("x", "1", 0))
	_, e4 := s.Messages(ctx, "x", "", 1)
	_, e5 := s.Run(ctx, "x")
	e6 := s.SaveApproval(ctx, store.Approval{ThreadID: "x", ID: "p", Outcome: protocol.ApprovalPending})
	e7 := s.SaveRun(ctx, store.Run{ID: "r", ThreadID: "x"})
	for i, err := range []error{e1, e2, e3, e4, e5, e6, e7} {
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("#%d 없는 id → %v", i+1, err)
		}
	}
	for _, c := range []store.Cursor{"!", "YQ", "1"} {
		if _, err := s.Messages(ctx, "a", c, 1); !errors.Is(err, store.ErrBadCursor) {
			t.Errorf("메시지 커서 %q → %v", c, err)
		}
		if _, err := s.Threads(ctx, store.ThreadQuery{Before: c, Limit: 1}); !errors.Is(err, store.ErrBadCursor) {
			t.Errorf("대화 커서 %q → %v", c, err)
		}
	}
}

// 제목 변경과 메시지 추가가 겹쳐도 서로 덮지 않고, 겹친 추가도 순서 하나로 모두 남는다.
func concurrent(t *testing.T, s store.Store, _ func() store.Store) {
	create(t, s, "a")
	const n = 20
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if _, err := s.AppendMessage(t.Context(), message("a", fmt.Sprint(i), i)); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			title := fmt.Sprint("제목 ", i)
			if _, err := s.UpdateThread(t.Context(), "a", store.ThreadPatch{Title: &title, TitleSource: protocol.TitleUser}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	p, err := s.Messages(t.Context(), "a", "", 100)
	must(t, err)
	th := get(t, s, "a")
	if len(p.Messages) != n || !th.UpdatedAt.Equal(at(n-1)) || th.TitleSource != protocol.TitleUser || th.Preview == "" {
		t.Errorf("메시지 %d개, 대화 %+v", len(p.Messages), th)
	}
}

func cancelled(t *testing.T, s store.Store, _ func() store.Store) {
	create(t, s, "a")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.AppendMessage(ctx, message("a", "1", 0)); !errors.Is(err, context.Canceled) {
		t.Errorf("취소한 ctx로 쓰기 → %v", err)
	}
	add(t, s, message("a", "1", 0)) // 취소한 쓰기는 남지 않고, 저장소는 계속 쓸 수 있다
}
