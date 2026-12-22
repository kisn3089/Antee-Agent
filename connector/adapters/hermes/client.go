package hermes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Client는 Hermes Runs API(같은 머신의 127.0.0.1:8642) 클라이언트다.
// 필드 이름·응답 형식은 testdata/ 캡처와 PROTOCOL.md §3.3을 따른다.
type Client struct {
	base string
	key  string
	http *http.Client
}

// NewClient는 루프백 주소만 받는다. API 키를 평문 HTTP로 보내므로 다른 호스트로 새지 않게 막는다
// (원격 접근은 Hermes가 아니라 커넥터 tsnet으로, AGENTS.md "빠른 참조").
// hc가 nil이면 http.DefaultClient. 이벤트 스트림이 길게 열리므로 Timeout 대신 ctx로 끊는다.
func NewClient(baseURL, key string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("hermes: base URL: %w", err)
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "http" || (u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback())) {
		return nil, fmt.Errorf("hermes: base URL은 http://루프백 주소만 허용: %q", baseURL)
	}
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{base: strings.TrimSuffix(u.String(), "/"), key: key, http: hc}, nil
}

// APIError는 2xx가 아닌 응답이다. Hermes 본문 {"error": {"code", "message"}}에서 채운다.
type APIError struct {
	Status  int
	Code    string // invalid_params, gateway_auth_failed, stale_generation …
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("hermes: HTTP %d %s: %s", e.Status, e.Code, e.Message)
}

// RunRequest는 POST /v1/runs 본문이다. SessionID가 같으면 이전 대화를 이어간다.
// Model은 요청마다 지정한다(테스트는 HERMES_TEST_MODEL, 하드코딩 금지).
// Instructions는 그 실행에만 쓰는 시스템 지시다. Hermes는 저장한 시스템 프롬프트(SOUL.md 신원 포함) 뒤에 "\n\n"으로 붙이고
// 저장하지 않는다(testdata/soul-instructions.*, 소스 agent/turn_context.py). 실행마다 SOUL.md를 빼는 옵션은 API에 없다.
type RunRequest struct {
	Input        string `json:"input"`
	SessionID    string `json:"session_id,omitempty"`
	Model        string `json:"model,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}

// StartRun은 실행을 접수하고 run_id를 돌려준다.
func (c *Client) StartRun(ctx context.Context, req RunRequest) (string, error) {
	var res struct {
		RunID string `json:"run_id"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/runs", req, &res); err != nil {
		return "", err
	}
	if res.RunID == "" {
		return "", errors.New("hermes: 실행 접수 응답에 run_id 없음")
	}
	return res.RunID, nil
}

// Events는 GET /v1/runs/{id}/events를 읽어 이벤트마다 fn을 부른다. 서버가 스트림을 닫으면 nil.
// ctx를 취소하면 요청 본문이 닫혀 읽기가 끝난다(Go에서 블로킹 읽기를 멈추는 표준 방법).
func (c *Client) Events(ctx context.Context, runID string, fn func(RunEvent) error) error {
	resp, err := c.send(ctx, http.MethodGet, "/v1/runs/"+url.PathEscape(runID)+"/events", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return ReadSSE(resp.Body, func(f Frame) error {
		e, err := ParseRunEvent([]byte(f.Data))
		if err != nil {
			return err
		}
		return fn(e)
	})
}

// RunStatus는 GET /v1/runs/{id} 응답 중 커넥터가 쓰는 필드다. Status: queued·running·waiting_for_approval·completed·failed·cancelled.
type RunStatus struct {
	Status string `json:"status"`
	Output string `json:"output"` // failed면 공급자 오류 문장
}

// Run은 실행 상태를 조회한다. 이벤트 스트림이 종료 이벤트 없이 끝났을 때 실패인지 확인하는 데 쓴다(§3.3 차이 5).
func (c *Client) Run(ctx context.Context, runID string) (RunStatus, error) {
	var st RunStatus
	err := c.do(ctx, http.MethodGet, "/v1/runs/"+url.PathEscape(runID), nil, &st)
	return st, err
}

// ErrNotResolved는 200이지만 status가 [캡처]된 "resolved"가 아닌 응답이다. Hermes 소스상 다른 쪽이 먼저 답하면
// 409가 아니라 200 already_resolved가 올 수 있다(캡처 없음). 내 응답이 반영됐다고 볼 수 없으므로 실패로 본다.
var ErrNotResolved = errors.New("hermes: 응답이 반영되지 않음")

// Approve는 approval.request에 답한다(choice: once·deny·session·always).
func (c *Client) Approve(ctx context.Context, runID string, r ApprovalResponse) error {
	return c.answer(ctx, "/v1/runs/"+url.PathEscape(runID)+"/approval", r)
}

// Clarify는 clarify.request에 답한다. 건너뛰기는 Answer "".
func (c *Client) Clarify(ctx context.Context, runID string, r ClarifyResponse) error {
	return c.answer(ctx, "/v1/runs/"+url.PathEscape(runID)+"/clarify", r)
}

func (c *Client) answer(ctx context.Context, path string, in any) error {
	var res struct {
		Status string `json:"status"`
	}
	if err := c.do(ctx, http.MethodPost, path, in, &res); err != nil {
		return err
	}
	if res.Status != "resolved" {
		return fmt.Errorf("%w: status %q", ErrNotResolved, res.Status)
	}
	return nil
}

// Stop은 실행을 중단한다. 결과는 이벤트 스트림의 run.cancelled로 온다.
func (c *Client) Stop(ctx context.Context, runID string) error {
	return c.do(ctx, http.MethodPost, "/v1/runs/"+url.PathEscape(runID)+"/stop", nil, nil)
}

// SessionTitle은 GET /api/sessions/{id}의 session.title이다(testdata/title.session.json). Hermes가 실행 중에 직접 만든다
// (auxiliary.title_generation). 제목이 null이면 "". 없는 세션(404 session_not_found, testdata/title.unknown.json)도 "", nil이다:
// 첫 실행 전 대화는 Hermes에 세션이 없다.
func (c *Client) SessionTitle(ctx context.Context, sessionID string) (string, error) {
	var res struct {
		Session struct {
			Title string `json:"title"`
		} `json:"session"`
	}
	err := c.do(ctx, http.MethodGet, "/api/sessions/"+url.PathEscape(sessionID), nil, &res)
	if ae := (*APIError)(nil); errors.As(err, &ae) && ae.Status == http.StatusNotFound && ae.Code == "session_not_found" {
		return "", nil // 다른 404(경로 없음 등)는 Hermes 버전 문제일 수 있어 에러로 둔다
	}
	if err != nil {
		return "", err
	}
	return res.Session.Title, nil
}

// DeleteSession은 세션을 지운다(DELETE /api/sessions/{id}, testdata/soul-*.delete.json). 없는 세션(404 session_not_found,
// testdata/soul-delete-unknown.json)은 이미 지워진 것이라 nil이다.
func (c *Client) DeleteSession(ctx context.Context, sessionID string) error {
	err := c.do(ctx, http.MethodDelete, "/api/sessions/"+url.PathEscape(sessionID), nil, nil)
	if ae := (*APIError)(nil); errors.As(err, &ae) && ae.Status == http.StatusNotFound && ae.Code == "session_not_found" {
		return nil
	}
	return err
}

// Tools는 GET /v1/toolsets의 모든 도구 이름을 돌려준다(꺼진 도구 포함). 문구 표 점검용이며 이벤트 경로에서는 부르지 않는다.
func (c *Client) Tools(ctx context.Context) ([]string, error) {
	var res struct {
		Data []struct {
			Tools []string `json:"tools"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/toolsets", nil, &res); err != nil {
		return nil, err
	}
	var names []string
	for _, ts := range res.Data {
		names = append(names, ts.Tools...)
	}
	if len(names) == 0 { // 응답 형식이 바뀌었을 때 "빠진 도구 없음"으로 잘못 통과하지 않게
		return nil, errors.New("hermes: 도구 목록이 비었음")
	}
	return names, nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	resp, err := c.send(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxFrame)).Decode(out); err != nil {
		return fmt.Errorf("hermes: %s %s 응답 JSON: %w", method, path, err)
	}
	return nil
}

// send는 요청을 보내고 2xx가 아니면 *APIError로 바꾼다.
func (c *Client) send(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer resp.Body.Close()
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
	return nil, &APIError{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
}
