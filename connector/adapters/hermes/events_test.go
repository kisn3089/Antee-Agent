package hermes

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// 캡처에서 본 이벤트 이름. 새 이름이 testdata에 생기면 이 테스트가 실패해 매핑 추가를 알린다.
var knownEvents = map[string]bool{
	EventToolStarted: true, EventToolCompleted: true, EventMessageDelta: true,
	EventApprovalRequest: true, EventApprovalSettled: true,
	EventClarifyRequest: true, EventClarifySettled: true,
	EventRunCompleted: true, EventRunCancelled: true,
}

func readEvents(t *testing.T, path string) []RunEvent {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var evs []RunEvent
	err = ReadSSE(f, func(fr Frame) error {
		e, err := ParseRunEvent([]byte(fr.Data))
		if err != nil {
			return err
		}
		evs = append(evs, e)
		return nil
	})
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return evs
}

func TestRunEventFixtures(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.events.sse")
	if len(files) == 0 {
		t.Fatal("testdata/*.events.sse 가 없음")
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			evs := readEvents(t, path)
			if len(evs) == 0 {
				t.Fatal("이벤트 없음")
			}
			for i, e := range evs {
				if e.Seq != i {
					t.Errorf("seq: %d번째 이벤트의 seq=%d (0부터 1씩 증가해야 함)", i, e.Seq)
				}
				if e.RunID != evs[0].RunID {
					t.Errorf("run_id가 섞임: %s / %s", e.RunID, evs[0].RunID)
				}
				if !knownEvents[e.Event] {
					t.Errorf("모르는 이벤트 %q: 캡처를 확인하고 매핑을 추가할 것", e.Event)
				}
			}
			if last := evs[len(evs)-1].Event; last != EventRunCompleted && last != EventRunCancelled {
				t.Errorf("마지막 이벤트가 종료 이벤트가 아님: %s", last)
			}
		})
	}
}

func TestApprovalRequestFixture(t *testing.T) {
	for _, e := range readEvents(t, "testdata/run-approval-once.events.sse") {
		if e.Event != EventApprovalRequest {
			continue
		}
		var r ApprovalRequest
		if err := e.Decode(&r); err != nil {
			t.Fatal(err)
		}
		want := []string{"once", "deny", "session", "always"}
		if r.PromptID == "" || r.ExecutionGeneration < 1 || r.Command == "" || !reflect.DeepEqual(r.Choices, want) {
			t.Fatalf("approval.request 필드가 캡처와 다름: %+v", r)
		}
		return
	}
	t.Fatal("approval.request 이벤트가 없음")
}

func TestClarifyRequestFixture(t *testing.T) {
	var got []ClarifyRequest
	for _, e := range readEvents(t, "testdata/run-clarify-5q.events.sse") {
		if e.Event == EventClarifyRequest {
			var r ClarifyRequest
			if err := e.Decode(&r); err != nil {
				t.Fatal(err)
			}
			got = append(got, r)
		}
	}
	// 도구 한 번 호출에 질문 5개 → clarify.request 5개가 차례로
	if len(got) != 5 {
		t.Fatalf("clarify.request %d개, 5개여야 함", len(got))
	}
	if !got[1].MultiSelect || len(got[2].Choices) != 0 || got[2].Choices == nil {
		t.Fatalf("다중 선택·자유 입력(choices=[]) 형태가 캡처와 다름: %+v", got)
	}
}

// 캡처에서 서버가 200으로 받아 준 요청 본문을 우리 구조체로 다시 만들면 바이트 단위로 같아야 한다
// (키 이름·개수가 하나라도 다르면 Hermes가 400 invalid_params로 거절하므로).
func TestResponseBodiesMatchAccepted(t *testing.T) {
	cases := map[string]func() any{
		"testdata/run-approval-once.approval-request.json": func() any { return &ApprovalResponse{} },
		"testdata/run-approval-deny.approval-request.json": func() any { return &ApprovalResponse{} },
		"testdata/run-clarify-tool.clarify-request.json":   func() any { return &ClarifyResponse{} },
	}
	more, _ := filepath.Glob("testdata/run-clarify-5q.answer-*.request.json")
	for _, p := range more {
		cases[p] = func() any { return &ClarifyResponse{} }
	}
	for path, mk := range cases {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			raw = bytes.TrimSpace(raw)
			v := mk()
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(v); err != nil {
				t.Fatal(err)
			}
			out, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out, raw) {
				t.Fatalf("본문이 다름\n 캡처: %s\n 생성: %s", raw, out)
			}
		})
	}
}

func TestClarifySkipIsEmptyString(t *testing.T) {
	out, err := json.Marshal(ClarifyResponse{RequestID: "p", ExecutionGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"answer":""`) {
		t.Fatalf("건너뛰기는 answer:\"\" 여야 함 (null·생략은 400): %s", out)
	}
}

func TestReadSSE(t *testing.T) {
	in := ": open\r\n\r\nid: 1\r\ndata: {\"a\":1}\r\n\r\n" +
		": keepalive\n\n" +
		"event: hermes.tool.progress\ndata: line1\ndata: line2\n\n" +
		"data:no-space\n\n" +
		"data: 끝에 빈 줄 없이 끊긴 이벤트는 버림"
	var got []Frame
	if err := ReadSSE(strings.NewReader(in), func(f Frame) error { got = append(got, f); return nil }); err != nil {
		t.Fatal(err)
	}
	want := []Frame{
		{ID: "1", Data: `{"a":1}`},
		{ID: "1", Event: "hermes.tool.progress", Data: "line1\nline2"},
		{ID: "1", Data: "no-space"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestReadSSEFrameTooLarge(t *testing.T) {
	line := "data: " + strings.Repeat("x", 1<<20) + "\n"
	err := ReadSSE(strings.NewReader(strings.Repeat(line, 5)+"\n"), func(Frame) error {
		t.Fatal("너무 큰 이벤트가 전달됨")
		return nil
	})
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("err = %v, want ErrFrameTooLarge", err)
	}
}
