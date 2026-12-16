package hermes_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/adapters/hermes/hermestest"
)

func newClient(t *testing.T, scenario string) (*hermestest.Server, *hermes.Client) {
	t.Helper()
	srv := hermestest.NewServer(t, "testdata", scenario)
	c, err := hermes.NewClient(srv.URL, hermestest.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	return srv, c
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

// 실행 → 승인 요청에서 멈춤 → once 응답 → 끝까지.
func TestClientApprovalFlow(t *testing.T) {
	srv, c := newClient(t, "run-approval-once")
	id, err := c.StartRun(ctx(t), hermes.RunRequest{Input: "x", SessionID: "s", Model: "gpt-6-luna"})
	if err != nil || id != srv.RunID {
		t.Fatalf("StartRun = %q, %v", id, err)
	}
	var names []string
	err = c.Events(ctx(t), id, func(e hermes.RunEvent) error {
		names = append(names, e.Event)
		if e.Event != hermes.EventApprovalRequest {
			return nil
		}
		var req hermes.ApprovalRequest
		if err := e.Decode(&req); err != nil {
			return err
		}
		return c.Approve(ctx(t), id, hermes.ApprovalResponse{RequestID: req.PromptID, ExecutionGeneration: req.ExecutionGeneration, Choice: "once"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if names[len(names)-1] != hermes.EventRunCompleted || !slices.Contains(names, hermes.EventApprovalSettled) {
		t.Fatalf("이벤트 순서 이상: %v", names)
	}
	var sent map[string]any
	json.Unmarshal(<-srv.Requests, &sent)
	if sent["choice"] != "once" || len(sent) != 3 {
		t.Fatalf("보낸 본문 %v", sent)
	}
}

// 질문 5개가 차례로 오고, 캡처 때 보낸 답(다중 선택 JSON 문자열 포함)으로 끝까지 간다.
func TestClientClarifyFiveQuestions(t *testing.T) {
	srv, c := newClient(t, "run-clarify-5q")
	var asked int
	err := c.Events(ctx(t), srv.RunID, func(e hermes.RunEvent) error {
		if e.Event != hermes.EventClarifyRequest {
			return nil
		}
		asked++
		b, err := os.ReadFile("testdata/run-clarify-5q.answer-" + string(rune('0'+asked)) + ".request.json")
		if err != nil {
			return err
		}
		var ans hermes.ClarifyResponse
		json.Unmarshal(b, &ans)
		return c.Clarify(ctx(t), srv.RunID, ans)
	})
	if err != nil || asked != 5 {
		t.Fatalf("질문 %d개, err %v", asked, err)
	}
}

func TestClientStop(t *testing.T) {
	srv, c := newClient(t, "run-stop")
	if err := c.Stop(ctx(t), srv.RunID); err != nil {
		t.Fatal(err)
	}
	var last hermes.RunEvent
	if err := c.Events(ctx(t), srv.RunID, func(e hermes.RunEvent) error { last = e; return nil }); err != nil {
		t.Fatal(err)
	}
	if last.Event != hermes.EventRunCancelled {
		t.Fatalf("마지막 이벤트 %q", last.Event)
	}
}

// 승인을 기다리는 중 ctx를 끊으면 Events가 돌아온다(스트림이 영원히 붙잡히지 않음).
func TestClientEventsCancel(t *testing.T) {
	srv, c := newClient(t, "run-approval-deny")
	cx, cancel := context.WithCancel(context.Background())
	err := c.Events(cx, srv.RunID, func(e hermes.RunEvent) error {
		if e.Event == hermes.EventApprovalRequest {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestClientAuthError(t *testing.T) {
	srv := hermestest.NewServer(t, "testdata", "run-basic")
	c, _ := hermes.NewClient(srv.URL, "wrong", nil)
	_, err := c.StartRun(ctx(t), hermes.RunRequest{Input: "x"})
	var ae *hermes.APIError
	if !errors.As(err, &ae) || ae.Status != 401 || ae.Code != "gateway_auth_failed" {
		t.Fatalf("err = %v", err)
	}
}

func TestNewClientLoopbackOnly(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:8642", "http://localhost:8642/", "http://[::1]:8642"} {
		if _, err := hermes.NewClient(u, "k", nil); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"http://100.64.0.1:8642", "https://127.0.0.1:8642", "http://macmini:8642", "127.0.0.1:8642"} {
		if _, err := hermes.NewClient(u, "k", nil); err == nil {
			t.Errorf("%s: 허용되면 안 됨", u)
		}
	}
}
