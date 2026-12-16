package hermes_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/protocol"
)

// go test ./adapters/hermes -run Golden -update 로 testdata/golden/*.jsonl을 다시 만든다. 바뀐 부분은 눈으로 확인하고 커밋한다.
var update = flag.Bool("update", false, "testdata/golden 다시 쓰기")

// runScenarios는 이벤트 스트림 캡처가 있는 실행 시나리오다.
var runScenarios = []string{"run-basic", "run-approval-once", "run-approval-deny", "run-clarify-tool", "run-clarify-5q", "run-clarify-skip", "run-stop"}

func sessionID(t *testing.T, scenario string) string {
	t.Helper()
	var r struct {
		SessionID string `json:"session_id"`
	}
	b, err := os.ReadFile("testdata/" + scenario + ".request.json")
	if err != nil || json.Unmarshal(b, &r) != nil || r.SessionID == "" {
		t.Fatalf("%s.request.json에 session_id 없음: %v", scenario, err)
	}
	return r.SessionID
}

func encode(envs []protocol.Envelope) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // 골든 파일을 사람이 읽기 쉽게 <, >, &를 그대로 둔다
	for _, e := range envs {
		enc.Encode(e)
	}
	return buf.Bytes()
}

func golden(t *testing.T, scenario string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "golden", scenario+".jsonl")
	if *update {
		os.MkdirAll(filepath.Dir(path), 0o755)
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

func TestConverterGolden(t *testing.T) {
	for _, sc := range runScenarios {
		t.Run(sc, func(t *testing.T) {
			f, err := os.Open("testdata/" + sc + ".events.sse")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			conv := hermes.NewConverter("hermes", sessionID(t, sc))
			var all []protocol.Envelope
			err = hermes.ReadSSE(f, func(fr hermes.Frame) error {
				e, err := hermes.ParseRunEvent([]byte(fr.Data))
				if err != nil {
					return err
				}
				envs, err := conv.Convert(e)
				all = append(all, envs...)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			checkWellFormed(t, all)
			golden(t, sc, encode(all))
		})
	}
}

// model-bogus: 이벤트 없이 실행 상태만 failed로 남는다 → 상태 조회 결과로 Fail.
func TestConverterFailedGolden(t *testing.T) {
	var st struct {
		RunID     string  `json:"run_id"`
		Status    string  `json:"status"`
		SessionID string  `json:"session_id"`
		Output    string  `json:"output"`
		CreatedAt float64 `json:"created_at"`
	}
	b, _ := os.ReadFile("testdata/model-bogus.status.json")
	if err := json.Unmarshal(b, &st); err != nil || st.Status != "failed" {
		t.Fatalf("model-bogus.status.json: %v %q", err, st.Status)
	}
	conv := hermes.NewConverter("hermes", st.SessionID)
	at := time.UnixMilli(int64(math.Round(st.CreatedAt * 1000)))
	envs := conv.Fail(st.RunID, st.Output, at)
	if again := conv.Fail(st.RunID, "x", at); again != nil {
		t.Fatalf("닫힌 실행에 또 보냄: %v", again)
	}
	checkWellFormed(t, envs)
	golden(t, "model-bogus", encode(envs))
}

// checkWellFormed는 골든과 별개로 AG-UI 스펙의 순서 규칙을 확인한다:
// 첫 이벤트는 RUN_STARTED/RUN_ERROR, 연 메시지·도구 호출은 RUN_FINISHED 전에 닫힘, 종료 뒤엔 아무것도 없음.
func checkWellFormed(t *testing.T, envs []protocol.Envelope) {
	t.Helper()
	open := map[string]bool{}
	first, closed := true, false
	for i, env := range envs {
		if env.V != 1 || env.ID == "" || env.TS == "" || env.RunID == "" {
			t.Fatalf("#%d 봉투 필드 누락: %+v", i, env)
		}
		if env.Ch != protocol.ChAGUI {
			continue
		}
		var ev struct{ Type, MessageID, ToolCallID string }
		json.Unmarshal(env.Body, &ev)
		if closed {
			t.Fatalf("#%d 실행 종료 뒤 %s", i, ev.Type)
		}
		if first && ev.Type != protocol.TypeRunStarted && ev.Type != protocol.TypeRunError {
			t.Fatalf("첫 이벤트가 %s", ev.Type)
		}
		first = false
		switch ev.Type {
		case protocol.TypeTextMessageStart:
			open[ev.MessageID] = true
		case protocol.TypeTextMessageEnd:
			delete(open, ev.MessageID)
		case protocol.TypeToolCallStart:
			open[ev.ToolCallID] = true
		case protocol.TypeToolCallEnd:
			delete(open, ev.ToolCallID)
		case protocol.TypeRunFinished:
			if len(open) > 0 {
				t.Fatalf("RUN_FINISHED 때 열린 항목 %v", open)
			}
			closed = true
		case protocol.TypeRunError:
			closed = true
		}
	}
	if !closed {
		t.Fatal("실행이 닫히지 않음")
	}
}

// 목 서버 + Client + 변환기: 상태 레코드의 approvalId로 승인하면 골든과 같은 봉투가 끝까지 나온다.
func TestConverterApprovalEndToEnd(t *testing.T) {
	const sc = "run-approval-once"
	srv, c := newClient(t, sc)
	conv := hermes.NewConverter("hermes", sessionID(t, sc))
	var all []protocol.Envelope
	err := c.Events(ctx(t), srv.RunID, func(e hermes.RunEvent) error {
		envs, err := conv.Convert(e)
		if err != nil {
			return err
		}
		all = append(all, envs...)
		for _, env := range envs {
			var st protocol.StatusBody
			if env.Ch != protocol.ChStatus || json.Unmarshal(env.Body, &st) != nil || st.Record == nil || st.Record.Kind != protocol.KindPermission {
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
			if err := c.Approve(ctx(t), srv.RunID, hermes.ApprovalResponse{RequestID: st.Record.ApprovalID, ExecutionGeneration: req.ExecutionGeneration, Choice: "once"}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile("testdata/golden/" + sc + ".jsonl")
	if got := encode(all); !bytes.Equal(got, want) {
		t.Errorf("목 서버 경유 결과가 골든과 다름\n%s", got)
	}
}
