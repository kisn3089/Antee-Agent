// Package hermestest는 testdata/의 실제 캡처를 재생하는 Hermes Runs API 목 서버다.
// 커넥터의 다른 패키지(AG-UI 변환, 앱 전송) 테스트도 맥미니 없이 같은 응답으로 돌린다.
package hermestest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"antee/connector/adapters/hermes"
)

// Key는 목 서버가 받는 API 키다.
const Key = "test-key"

// Server는 시나리오 하나(예: "run-approval-once")를 재생한다.
// 이벤트 스트림은 approval.request·clarify.request를 보낸 뒤 해당 POST가 올 때까지,
// run.cancelled는 stop POST가 올 때까지 멈춘다. 실제 Hermes가 사람 응답을 기다리는 모양 그대로다.
type Server struct {
	*httptest.Server
	RunID string

	dir, scenario string
	answered      chan string // POST approval/clarify로 받은 request_id
	stopped       chan struct{}
	// Requests는 approval·clarify로 받은 본문 원본이다(테스트가 보낸 값 확인용).
	Requests chan []byte
	// Runs는 POST /v1/runs 본문, Deleted는 DELETE /api/sessions/{id}의 id다(넘치면 버린다).
	Runs    chan []byte
	Deleted chan string

	// Duplicate는 이미 답한 request_id에 다시 답할 때의 응답이다. ""면 [소스] 409 approval_not_pending,
	// "stale_generation"이면 409 stale_generation, "already_resolved"면 200 {"status":"already_resolved"}.
	Duplicate string

	mu   sync.Mutex
	done map[string]bool // 이미 답한 request_id
}

// Bypass는 커넥터를 거치지 않고 요청 id에 답한 것처럼 한다(같은 uid의 에이전트가 키를 읽어 스스로 승인하는 경우).
// release면 스트림이 settled로 넘어가고, 아니면 멈춘 채 이후 응답만 409가 된다.
func (s *Server) Bypass(id string, release bool) {
	s.mu.Lock()
	s.done[id] = true
	s.mu.Unlock()
	if release {
		s.answered <- id
	}
}

// NewServer는 dir(보통 "../testdata")의 scenario 캡처로 서버를 띄운다. 테스트가 끝나면 닫힌다.
func NewServer(t testing.TB, dir, scenario string) *Server {
	t.Helper()
	var created struct {
		RunID string `json:"run_id"`
	}
	body, _, _ := bytes.Cut(read(t, dir, scenario+".create.json"), []byte("\n")) // 상태 코드가 다음 줄에 붙은 캡처도 있다
	if err := json.Unmarshal(body, &created); err != nil || created.RunID == "" {
		t.Fatalf("hermestest: %s.create.json에 run_id 없음: %v", scenario, err)
	}
	s := &Server{
		RunID: created.RunID, dir: dir, scenario: scenario,
		answered: make(chan string, 16), stopped: make(chan struct{}, 1), Requests: make(chan []byte, 16),
		Runs: make(chan []byte, 16), Deleted: make(chan string, 16),
		done: map[string]bool{},
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func read(t testing.TB, dir, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("hermestest: %v", err)
	}
	return b
}

// file은 캡처 파일을 읽는다. 일부 응답 캡처는 본문 뒤 줄에 상태 코드가 붙어 있어 첫 줄만 쓴다.
func (s *Server) file(w http.ResponseWriter, name string, code int) {
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	b, _, _ = bytes.Cut(b, []byte("\n"))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	w.Write(b)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+Key {
		s.file(w, "models-noauth.json", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/v1/toolsets" {
		s.file(w, "toolsets.json", http.StatusOK)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/runs" {
		raw, _ := io.ReadAll(r.Body)
		select {
		case s.Runs <- raw:
		default:
		}
		s.file(w, s.scenario+".create.json", http.StatusAccepted)
		return
	}
	if id, ok := strings.CutPrefix(r.URL.Path, "/api/sessions/"); ok && r.Method == http.MethodDelete {
		select {
		case s.Deleted <- id:
		default:
		}
		if _, err := os.Stat(filepath.Join(s.dir, s.scenario+".delete.json")); err != nil {
			s.file(w, "soul-delete-unknown.json", http.StatusNotFound)
			return
		}
		s.file(w, s.scenario+".delete.json", http.StatusOK)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/runs/"+s.RunID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	switch {
	case r.Method == http.MethodGet && rest == "":
		s.file(w, s.scenario+".status.json", http.StatusOK)
	case r.Method == http.MethodGet && rest == "/events":
		s.events(w, r)
	case r.Method == http.MethodPost && rest == "/approval":
		s.respond(w, r, "choice", "approval-invalid.json")
	case r.Method == http.MethodPost && rest == "/clarify":
		s.respond(w, r, "answer", "clarify-invalid.json")
	case r.Method == http.MethodPost && rest == "/stop":
		s.stopped <- struct{}{}
		s.file(w, s.scenario+".stop-response.json", http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}

// respond는 [캡처]된 검증 규칙을 따른다: 키가 정확히 request_id·execution_generation·<field>가 아니거나
// <field>가 문자열이 아니면 400 invalid_params.
func (s *Server) respond(w http.ResponseWriter, r *http.Request, field, invalid string) {
	var body map[string]json.RawMessage
	raw, _ := io.ReadAll(r.Body)
	var reqID string
	var gen int
	var val string
	if json.Unmarshal(raw, &body) != nil || len(body) != 3 ||
		json.Unmarshal(body["request_id"], &reqID) != nil ||
		json.Unmarshal(body["execution_generation"], &gen) != nil ||
		!bytes.HasPrefix(bytes.TrimSpace(body[field]), []byte(`"`)) || json.Unmarshal(body[field], &val) != nil {
		s.file(w, invalid, http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	again := s.done[reqID]
	s.done[reqID] = true
	s.mu.Unlock()
	if again {
		w.Header().Set("Content-Type", "application/json")
		switch s.Duplicate {
		case "already_resolved":
			fmt.Fprintf(w, `{"run_id": %q, "status": "already_resolved", "prompt_id": %q}`, s.RunID, reqID)
		case "":
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"error": {"code": "approval_not_pending", "message": "not pending"}}`)
		default:
			w.WriteHeader(http.StatusConflict)
			fmt.Fprintf(w, `{"error": {"code": %q, "message": "x"}}`, s.Duplicate)
		}
		return
	}
	s.Requests <- raw
	s.answered <- reqID
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"run_id": %q, "status": "resolved", "prompt_id": %q}`, s.RunID, reqID)
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	src, err := os.Open(filepath.Join(s.dir, s.scenario+".events.sse"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer src.Close()
	w.Header().Set("Content-Type", "text/event-stream")
	fl := w.(http.Flusher)
	fmt.Fprint(w, ": open\n\n")
	fl.Flush()

	ctx := r.Context()
	hermes.ReadSSE(src, func(f hermes.Frame) error {
		var e struct {
			Event    string `json:"event"`
			PromptID string `json:"prompt_id"`
		}
		json.Unmarshal([]byte(f.Data), &e)
		if e.Event == hermes.EventRunCancelled {
			select {
			case <-s.stopped:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		fmt.Fprintf(w, "id: %s\ndata: %s\n\n", f.ID, f.Data)
		fl.Flush()
		if e.Event == hermes.EventApprovalRequest || e.Event == hermes.EventClarifyRequest {
			for {
				select {
				case id := <-s.answered:
					if id == e.PromptID {
						return nil
					}
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		return nil
	})
	fmt.Fprint(w, ": stream closed\n\n")
}
