package hermes_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/agent"
	"antee/connector/agent/agenttest"
	"antee/connector/protocol"
	"antee/connector/status"
	"antee/connector/summary"
)

// go test ./adapters/hermes -run Golden -update 로 testdata/golden/*.jsonl을 다시 만든다. 바뀐 부분은 눈으로 확인하고 커밋한다.
var update = flag.Bool("update", false, "testdata/golden 다시 쓰기")

// runScenarios는 이벤트 스트림 캡처가 있는 실행 시나리오다.
var runScenarios = []string{"run-basic", "run-approval-once", "run-approval-deny", "run-clarify-tool", "run-clarify-5q", "run-clarify-skip", "run-stop"}

// fixedNow는 원본에 시각이 없을 때 쓰는 시계다. 캡처에는 시각이 다 있어 골든에는 나오지 않는다.
func fixedNow() time.Time { return time.UnixMilli(1_800_000_000_000) }

// suite는 Hermes 변환기를 공용 어댑터 계약 스위트(agenttest)에 넣는다.
func suite(threadID, runID string, now func() time.Time) agenttest.Suite[hermes.RunEvent] {
	return agenttest.Suite[hermes.RunEvent]{
		New:  func() agent.Adapter[hermes.RunEvent] { return hermes.NewConverter(threadID, runID, now) },
		Meta: agent.Meta{AgentID: hermes.Name, ThreadID: threadID, RunID: runID, App: hermes.Name, Source: protocol.SourceHermes},
		Unknown: func(runID string) hermes.RunEvent {
			e, err := hermes.ParseRunEvent([]byte(`{"event":"agenttest.unknown","run_id":"` + runID + `","timestamp":1}`))
			if err != nil {
				panic(err) // 고정 문자열이라 실패하지 않는다
			}
			return e
		},
	}
}

func sessionID(t *testing.T, scenario string) string {
	t.Helper()
	var r struct {
		SessionID string `json:"session_id"`
	}
	b, err := os.ReadFile("testdata/" + scenario + ".request.json")
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	if err != nil || r.SessionID == "" {
		t.Fatalf("%s.request.json에 session_id 없음: %v", scenario, err)
	}
	return r.SessionID
}

// readEvents는 캡처한 SSE를 RunEvent 목록으로 읽는다.
func readEvents(t *testing.T, scenario string) []hermes.RunEvent {
	t.Helper()
	f, err := os.Open("testdata/" + scenario + ".events.sse")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() // defer: 함수가 끝날 때 실행(TS의 finally와 비슷)
	var evs []hermes.RunEvent
	err = hermes.ReadSSE(f, func(fr hermes.Frame) error {
		e, err := hermes.ParseRunEvent([]byte(fr.Data))
		evs = append(evs, e)
		return err
	})
	if err != nil || len(evs) == 0 {
		t.Fatalf("%s: %v (%d개)", scenario, err, len(evs))
	}
	return evs
}

func encode(t *testing.T, envs []protocol.Envelope) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // 골든 파일을 사람이 읽기 쉽게 <, >, &를 그대로 둔다
	for _, e := range envs {
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

func golden(t *testing.T, scenario string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "golden", scenario+".jsonl")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (-update로 생성)", err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("%s: 골든과 다름. 의도한 변경이면 -update", scenario)
	}
}

// 캡처 → 어댑터 계약 스위트(agenttest) → 골든.
func TestConverterGolden(t *testing.T) {
	for _, sc := range runScenarios {
		t.Run(sc, func(t *testing.T) {
			evs := readEvents(t, sc)
			sid, rid := sessionID(t, sc), evs[0].RunID
			envs := suite(sid, rid, fixedNow).Check(t, evs, "")
			golden(t, sc, encode(t, envs))
		})
	}
}

// model-bogus: 이벤트 없이 실행 상태만 failed로 남는다 → 상태 조회 결과로 Fail. 시각은 실행 생성 시각을 시계로 넣는다.
func TestConverterFailedGolden(t *testing.T) {
	var st struct {
		RunID     string  `json:"run_id"`
		Status    string  `json:"status"`
		SessionID string  `json:"session_id"`
		Output    string  `json:"output"`
		CreatedAt float64 `json:"created_at"`
	}
	b, err := os.ReadFile("testdata/model-bogus.status.json")
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	if err != nil || st.Status != "failed" {
		t.Fatalf("model-bogus.status.json: %v %q", err, st.Status)
	}
	at := time.UnixMilli(int64(math.Round(st.CreatedAt * 1000)))
	envs := suite(st.SessionID, st.RunID, func() time.Time { return at }).Check(t, nil, st.Output)
	golden(t, "model-bogus", encode(t, envs))
}

// 캡처에 없는 경계 경로. 원본 이벤트 JSON 목록 → 나와야 할 AG-UI type 순서(CUSTOM은 "CUSTOM:이름").
func TestConverterEdges(t *testing.T) {
	const run = `"run_id":"r1","timestamp":1`
	ev := func(name, rest string) string { return `{"event":"` + name + `",` + run + rest + `}` }
	toolStart := func(id string) string { return ev("tool.started", `,"tool":"terminal","tool_call_id":"`+id+`"`) }
	cases := []struct {
		name string
		in   []string
		want string
	}{
		{"모르는 이벤트 → CUSTOM", []string{ev("weird.new", ""), ev("run.completed", "")},
			"RUN_STARTED CUSTOM:hermes.weird.new RUN_FINISHED"},
		{"풀 수 없는 아는 이벤트 → CUSTOM, 앞서 만든 RUN_STARTED도 함께", []string{ev("message.delta", `,"delta":5`), ev("run.completed", "")},
			"RUN_STARTED CUSTOM:hermes.message.delta RUN_FINISHED"},
		{"풀 수 없는 approval.request → CUSTOM, blocked 없음", []string{ev("approval.request", `,"prompt_id":7`), ev("run.completed", "")},
			"RUN_STARTED CUSTOM:hermes.approval.request RUN_FINISHED"},
		{"prompt_id 없는 approval.request → CUSTOM, blocked 없음", []string{ev("approval.request", `,"command":"rm x","description":"d"`), ev("run.completed", "")},
			"RUN_STARTED CUSTOM:hermes.approval.request RUN_FINISHED"},
		{"command 없는 approval.request → CUSTOM, blocked 없음", []string{ev("approval.request", `,"prompt_id":"p","description":"d"`), ev("run.completed", "")},
			"RUN_STARTED CUSTOM:hermes.approval.request RUN_FINISHED"},
		{"prompt_id 없는 clarify.request → CUSTOM, blocked 없음", []string{ev("clarify.request", `,"question":"q?"`), ev("run.completed", "")},
			"RUN_STARTED CUSTOM:hermes.clarify.request RUN_FINISHED"},
		{"usage를 못 푸는 run.completed도 실행을 닫음", []string{ev("run.completed", `,"usage":"x"`)}, "RUN_STARTED RUN_FINISHED"},
		{"첫 이벤트가 run.cancelled", []string{ev("run.cancelled", "")}, "RUN_STARTED RUN_FINISHED"},
		{"빈 tool_call_id → CUSTOM", []string{toolStart(""), ev("run.completed", "")},
			"RUN_STARTED CUSTOM:hermes.tool.started RUN_FINISHED"},
		{"중복 tool_call_id → CUSTOM", []string{toolStart("a"), toolStart("a"), ev("run.completed", "")},
			"RUN_STARTED TOOL_CALL_START ACTIVITY_SNAPSHOT CUSTOM:hermes.tool.started TOOL_CALL_END RUN_FINISHED"},
		{"모르는 id의 tool.completed → CUSTOM", []string{ev("tool.completed", `,"tool_call_id":"zz"`), ev("run.completed", "")},
			"RUN_STARTED CUSTOM:hermes.tool.completed RUN_FINISHED"},
		{"열린 메시지·도구는 끝에서 닫힘", []string{ev("message.delta", `,"delta":"hi"`), toolStart("a"), ev("message.delta", `,"delta":"x"`), ev("run.completed", "")},
			"RUN_STARTED TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT TEXT_MESSAGE_END TOOL_CALL_START ACTIVITY_SNAPSHOT TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT TEXT_MESSAGE_END TOOL_CALL_END RUN_FINISHED"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var in []hermes.RunEvent
			for _, s := range c.in {
				e, err := hermes.ParseRunEvent([]byte(s))
				if err != nil {
					t.Fatal(err)
				}
				in = append(in, e)
			}
			envs := suite("s", "r1", fixedNow).Check(t, in, "")
			var got []string
			for _, env := range envs {
				if env.Ch != protocol.ChAGUI {
					if strings.Contains(c.name, "blocked 없음") && strings.Contains(string(env.Body), `"blocked"`) {
						t.Errorf("blocked가 나옴: %s", env.Body)
					}
					continue
				}
				var b struct{ Type, Name string }
				if err := json.Unmarshal(env.Body, &b); err != nil {
					t.Fatal(err)
				}
				if b.Name != "" {
					b.Type += ":" + b.Name
				}
				got = append(got, b.Type)
			}
			if g := strings.Join(got, " "); g != c.want {
				t.Errorf("\n got  %s\n want %s", g, c.want)
			}
		})
	}
}

// 시각 없는 원본은 1970이 아니라 주입된 시계를 쓴다.
func TestConverterMissingTimestamp(t *testing.T) {
	conv := hermes.NewConverter("s", "r1", fixedNow)
	e, err := hermes.ParseRunEvent([]byte(`{"event":"message.delta","run_id":"r1","delta":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	evs, err := conv.Convert(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if got := ev.AGUI.EventBase().Timestamp; got != fixedNow().UnixMilli() {
			t.Errorf("%T timestamp %d", ev.AGUI, got)
		}
	}
}

// 큰 원본은 상한으로 바뀌고(run.completed 원본에서는 output이 빠짐), 승인 요청 원본만 예외로 명령 전체가 앱에 간다.
// 열린 도구 호출 없이 온 승인 요청이라 문구는 Fallback("도구 실행")이다.
func TestConverterRawCaps(t *testing.T) {
	big := strings.Repeat("x", protocol.MaxRaw)
	var in []hermes.RunEvent
	for _, s := range []string{
		`{"event":"approval.request","run_id":"r1","timestamp":1,"prompt_id":"p","description":"delete in root path","command":"rm ` + big + `"}`,
		`{"event":"weird.new","run_id":"r1","timestamp":2,"blob":"y` + big + `"}`,
		`{"event":"run.completed","run_id":"r1","timestamp":3,"output":"z` + big + `","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`,
	} {
		e, err := hermes.ParseRunEvent([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		in = append(in, e)
	}
	envs := suite("s", "r1", fixedNow).Check(t, in, "")
	all := string(encode(t, envs))
	if !strings.Contains(all, `"command":"rm `+big+`"`) {
		t.Error("승인 요청 명령이 잘림: 앱 승인 시트가 명령 전체를 보여야 한다")
	}
	for _, leak := range []string{"y" + big[:100], "z" + big[:100]} {
		if strings.Contains(all, leak) {
			t.Errorf("큰 원본이 그대로 나감: %s…", leak[:10])
		}
	}
	for _, want := range []string{`"value":{"truncated":true`, `"msg":"도구 실행 승인 필요 · delete in root path"`, `"approvalId":"p"`, `"rawEvent":{"event":"run.completed"`} {
		if !strings.Contains(all, want) {
			t.Errorf("%s 없음", want)
		}
	}
}

// 목 서버 + Client + 파이프라인: 상태 레코드의 approvalId로 승인하면 골든과 같은 봉투가 끝까지 나온다.
func TestConverterApprovalEndToEnd(t *testing.T) {
	const sc = "run-approval-once"
	srv, c := newClient(t, sc)
	run := hermes.NewRun(sessionID(t, sc), srv.RunID, fixedNow)
	var all []protocol.Envelope
	err := c.Events(ctx(t), srv.RunID, func(e hermes.RunEvent) error {
		envs, err := run.Convert(e)
		if err != nil {
			return err
		}
		all = append(all, envs...)
		for _, env := range envs {
			var st protocol.StatusBody
			if env.Ch != protocol.ChStatus {
				continue
			}
			if err := json.Unmarshal(env.Body, &st); err != nil {
				return err
			}
			if st.Record == nil || st.Record.Kind != protocol.KindPermission {
				continue
			}
			// 앱의 승인 화면 대신: 상태 레코드만 보고 응답한다. execution_generation은 CUSTOM 원본에 있다.
			var req hermes.ApprovalRequest
			if err := e.Decode(&req); err != nil {
				return err
			}
			if st.Record.ApprovalID != req.PromptID {
				t.Errorf("approvalId %q != prompt_id %q", st.Record.ApprovalID, req.PromptID)
			}
			if want := "명령어 실행 승인 필요 · delete in root path"; st.Record.Msg != want {
				t.Errorf("상태 msg(푸시 본문) %q; want %q (명령 원문 없이 요약 + 위험 규칙)", st.Record.Msg, want)
			}
			if err := c.Approve(ctx(t), srv.RunID, hermes.ApprovalResponse{RequestID: st.Record.ApprovalID, ExecutionGeneration: req.ExecutionGeneration, Choice: "once"}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/golden/" + sc + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if got := encode(t, all); !bytes.Equal(got, want) {
		t.Errorf("목 서버 경유 결과가 골든과 다름\n%s", got)
	}
	// 골든 자체의 상태 흐름: 승인이 풀린 뒤 잠금 화면 문구가 비지 않고 진행 문구로 돌아간다.
	var msgs []string
	for _, env := range all {
		var st protocol.StatusBody
		if env.Ch == protocol.ChStatus && json.Unmarshal(env.Body, &st) == nil {
			msgs = append(msgs, st.Record.State+":"+st.Record.Msg)
		}
	}
	if g, w := strings.Join(msgs, "|"), "working:|working:명령어 실행 중...|blocked:명령어 실행 승인 필요 · delete in root path|working:명령어 실행 중...|done:"; g != w {
		t.Errorf("상태 흐름\n got  %s\n want %s", g, w)
	}
}

// MaxBlockingRaw를 넘는 승인 요청은 힌트를 떼고 상한을 건다: 앱에 잘린 명령으로 승인 시트를 띄우지 않는다.
func TestConverterOversizeApprovalDropsHint(t *testing.T) {
	big := strings.Repeat("x", protocol.MaxBlockingRaw)
	e, err := hermes.ParseRunEvent([]byte(`{"event":"approval.request","run_id":"r1","timestamp":1,"prompt_id":"p","description":"d","command":"rm ` + big + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	evs, err := hermes.NewConverter("s", "r1", fixedNow).Convert(e)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := evs[len(evs)-1].AGUI.(protocol.Custom)
	if !ok || evs[len(evs)-1].Hint != nil || !strings.HasPrefix(string(c.Value), `{"truncated":true`) {
		t.Errorf("마지막 이벤트 %T 힌트 %v value %.40s; want 힌트 없는 잘린 CUSTOM", evs[len(evs)-1].AGUI, evs[len(evs)-1].Hint, c.Value)
	}
}

// hintAll은 모든 CUSTOM에 승인 힌트를 붙여 상한을 피하는 잘못된 어댑터다(계약 스위트가 잡아야 한다).
type hintAll struct{ *hermes.Converter }

func (h hintAll) Convert(in hermes.RunEvent) ([]agent.Event, error) {
	evs, err := h.Converter.Convert(in)
	for i, ev := range evs {
		if c, ok := ev.AGUI.(protocol.Custom); ok {
			c.Value = in.Raw
			evs[i] = agent.Event{AGUI: c, Hint: &status.Hint{Kind: protocol.KindPermission, Msg: "m", ApprovalID: "p"}}
		}
	}
	return evs, err
}

// failRec는 실패를 기록만 하는 testing.TB다. Fatal은 runtime.Goexit로 Check를 멈춘다(testing.T와 같은 방식).
type failRec struct {
	testing.TB
	msgs []string
}

func (f *failRec) Helper()                        {}
func (f *failRec) Errorf(format string, a ...any) { f.msgs = append(f.msgs, fmt.Sprintf(format, a...)) }
func (f *failRec) Fatalf(format string, a ...any) { f.Errorf(format, a...); runtime.Goexit() }
func (f *failRec) Fatal(a ...any)                 { f.Errorf("%s", fmt.Sprint(a...)); runtime.Goexit() }

func TestSuiteCatchesBlockingRawBypass(t *testing.T) {
	e, err := hermes.ParseRunEvent([]byte(`{"event":"weird.new","run_id":"r1","timestamp":1,"blob":"` + strings.Repeat("y", protocol.MaxBlockingRaw) + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	s := suite("s", "r1", fixedNow)
	s.New = func() agent.Adapter[hermes.RunEvent] { return hintAll{hermes.NewConverter("s", "r1", fixedNow)} }
	rec := &failRec{TB: t}
	done := make(chan struct{})
	go func() { defer close(done); s.Check(rec, []hermes.RunEvent{e}, "x") }() // 고루틴: Goexit가 이 테스트 본체를 끝내지 않게
	<-done
	if !strings.Contains(strings.Join(rec.msgs, "\n"), "MaxBlockingRaw") {
		t.Errorf("상한 우회를 못 잡음: %v", rec.msgs)
	}
}

// 승인 문구는 명령이 하나든 여럿이든 "명령어 실행 승인 필요 · <규칙>"이고, 명령 원문은 value에 그대로 남는다(앱 "자세히 보기").
// 승인이 풀리면 마지막 진행 문구로 돌아간다.
func TestConverterApprovalSummary(t *testing.T) {
	for _, cmd := range []string{"rm -rf /Users/Shared/antee-workspace/scratch/x", "ls && rm -rf /", "echo hi > x; rm -rf y"} {
		t.Run(cmd, func(t *testing.T) {
			q, _ := json.Marshal(cmd)
			var in []hermes.RunEvent
			for _, s := range []string{
				`{"event":"tool.started","run_id":"r1","timestamp":1,"tool":"terminal","tool_call_id":"t1","preview":` + string(q) + `}`,
				`{"event":"approval.request","run_id":"r1","timestamp":2,"prompt_id":"p","description":"r","command":` + string(q) + `}`,
				`{"event":"approval.settled","run_id":"r1","timestamp":3,"prompt_id":"p"}`,
				`{"event":"run.completed","run_id":"r1","timestamp":4}`,
			} {
				e, err := hermes.ParseRunEvent([]byte(s))
				if err != nil {
					t.Fatal(err)
				}
				in = append(in, e)
			}
			envs := suite("s", "r1", fixedNow).Check(t, in, "")
			var msgs []string
			for _, env := range envs {
				switch env.Ch {
				case protocol.ChStatus:
					var st protocol.StatusBody
					if err := json.Unmarshal(env.Body, &st); err != nil {
						t.Fatal(err)
					}
					msgs = append(msgs, st.Record.State+":"+st.Record.Msg)
				case protocol.ChAGUI:
					var b struct {
						Name  string
						Value map[string]any
					}
					if err := json.Unmarshal(env.Body, &b); err != nil {
						t.Fatal(err)
					}
					if b.Name == "hermes.approval.request" && b.Value["command"] != cmd {
						t.Errorf("승인 value command=%v; want 원문 그대로", b.Value["command"])
					}
				}
			}
			// working(실행 시작) → working(요약) → blocked → working(요약 복귀) → done
			want := []string{"working:", "working:명령어 실행 중...", "blocked:명령어 실행 승인 필요 · r", "working:명령어 실행 중...", "done:"}
			if strings.Join(msgs, "|") != strings.Join(want, "|") {
				t.Errorf("\n got  %v\n want %v", msgs, want)
			}
		})
	}
}

// 승인 문구는 지금 열린 도구 호출의 것이고(없으면 Fallback), 끝난 도구의 진행 문구는 settled 뒤에 되살아나지 않는다.
func TestConverterApprovalUsesOpenTool(t *testing.T) {
	const (
		start = `{"event":"tool.started","run_id":"r1","timestamp":1,"tool":"%s","tool_call_id":"%s"}`
		done  = `{"event":"tool.completed","run_id":"r1","timestamp":1,"tool_call_id":"%s"}`
		req   = `{"event":"approval.request","run_id":"r1","timestamp":2,"prompt_id":"p","description":"r","command":"x"}`
		set   = `{"event":"approval.settled","run_id":"r1","timestamp":3,"prompt_id":"p"}`
		fin   = `{"event":"run.completed","run_id":"r1","timestamp":4}`
	)
	for name, c := range map[string]struct {
		lines []string
		want  []string
	}{
		"열린 write_file": {[]string{fmt.Sprintf(start, "write_file", "t1"), req, set, fin},
			[]string{"working:", "working:파일 쓰는 중...", "blocked:파일 쓰기 승인 필요 · r", "working:파일 쓰는 중...", "done:"}},
		"나중에 연 도구": {[]string{fmt.Sprintf(start, "read_file", "t1"), fmt.Sprintf(start, "terminal", "t2"), req, fin},
			[]string{"working:", "working:파일 읽는 중...", "working:명령어 실행 중...", "blocked:명령어 실행 승인 필요 · r", "done:"}},
		"도구 끝난 뒤": {[]string{fmt.Sprintf(start, "read_file", "t1"), fmt.Sprintf(done, "t1"), req, set, fin},
			[]string{"working:", "working:파일 읽는 중...", "blocked:도구 실행 승인 필요 · r", "working:", "done:"}},
	} {
		var in []hermes.RunEvent
		for _, s := range c.lines {
			e, err := hermes.ParseRunEvent([]byte(s))
			if err != nil {
				t.Fatal(err)
			}
			in = append(in, e)
		}
		var msgs []string
		for _, env := range suite("s", "r1", fixedNow).Check(t, in, "") {
			if env.Ch == protocol.ChStatus {
				var st protocol.StatusBody
				if err := json.Unmarshal(env.Body, &st); err != nil {
					t.Fatal(err)
				}
				msgs = append(msgs, st.Record.State+":"+st.Record.Msg)
			}
		}
		if !slices.Equal(msgs, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", name, msgs, c.want)
		}
	}
}

// fixedSum은 주입 확인용 요약기다.
type fixedSum struct{}

func (fixedSum) Summarize(string, string) summary.Phrase {
	return summary.Phrase{Progress: "단축어 실행 중...", Approval: "단축어 실행"}
}

// WithSummarizer로 끼운 요약기가 실제로 쓰인다(죽은 필드가 아님).
func TestConverterWithSummarizer(t *testing.T) {
	e, err := hermes.ParseRunEvent([]byte(`{"event":"tool.started","run_id":"r1","timestamp":1,"tool":"terminal","tool_call_id":"t1","preview":"rm x"}`))
	if err != nil {
		t.Fatal(err)
	}
	envs, err := hermes.NewRun("s", "r1", fixedNow, hermes.WithSummarizer(fixedSum{})).Convert(e)
	if err != nil {
		t.Fatal(err)
	}
	if last := string(envs[len(envs)-1].Body); !strings.Contains(last, `"msg":"단축어 실행 중..."`) {
		t.Errorf("주입한 요약기가 안 쓰임: %s", last)
	}
}

// 캡처한 Hermes 도구 목록(GET /v1/toolsets, 꺼진 도구 포함)의 이름마다 문구 표에 정확한 줄이 있고, 표에는 목록에 없는 도구가 없다.
// Hermes 업데이트로 도구가 늘거나 줄면 재캡처 후 이 테스트가 실패한다 → tool-phrases.json을 고친다.
func TestPhraseTableCoversToolsets(t *testing.T) {
	b, err := os.ReadFile("testdata/toolsets.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Data []struct {
			Tools []string `json:"tools"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, ts := range v.Data {
		names = append(names, ts.Tools...)
	}
	if len(names) == 0 {
		t.Fatal("도구 목록이 비었음")
	}
	if miss := summary.Missing(summary.Default(), names); len(miss) > 0 {
		t.Errorf("문구 표에 없는 도구(Fallback으로 표시됨): %v", miss)
	}
	for _, r := range summary.Default().Rules {
		if !slices.Contains(names, r.Tool) {
			t.Errorf("문구 표의 %q가 Hermes 도구 목록에 없음(지워졌으면 줄도 지울 것)", r.Tool)
		}
	}
}
