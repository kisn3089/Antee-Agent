package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/agent/agenttest"
	"antee/connector/protocol"
	"antee/connector/soul"
)

const beat = 20 * time.Millisecond

func config(t *testing.T) Config {
	t.Helper()
	in, err := OpenInbox(filepath.Join(t.TempDir(), "inbox.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close() })
	return Config{
		Identify: func(r *http.Request) (string, error) {
			if d := r.Header.Get("X-Test-Device"); d != "stranger" {
				return "dev-" + d, nil
			}
			return "", fmt.Errorf("허용 목록 밖: %w", ErrForbidden)
		},
		Hub: NewHub(1 << 20), Inbox: in, Log: slog.New(slog.DiscardHandler),
		Welcome: protocol.Welcome{ConnectorVersion: "test", AGUI: protocol.AGUIVersion, Status: protocol.StatusVersion,
			Agents: []protocol.Agent{{ID: "hermes", Kind: "hermes"}}},
	}
}

func start(t *testing.T, c Config) *httptest.Server {
	t.Helper()
	h, err := newServer(c, beat)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func status(state string) protocol.Envelope {
	return protocol.Envelope{V: 1, ID: "s-" + state, Ch: protocol.ChStatus, TS: "2026-12-17T00:00:00Z", AgentID: "hermes",
		Body: marshal(protocol.StatusBody{Op: protocol.OpUpsert, Record: &protocol.StatusRecord{AgentID: "hermes", State: state}})}
}

func publish(t *testing.T, h *Hub, envs ...protocol.Envelope) {
	t.Helper()
	if err := h.Publish(envs...); err != nil {
		t.Fatal(err)
	}
}

// connect는 스트림을 열고 받은 SSE 프레임을 채널로 넘긴다. stop은 기기가 끊는 것과 같다.
func connect(t *testing.T, url, lastID string) (next func() (hermes.Frame, protocol.Envelope), stop func()) {
	t.Helper()
	// 멈춤 방지용 상한이다. 연결 전체 수명에 걸리므로 느린 CI에서 -race로 수백 개 이벤트를 스키마 검사하는 테스트(TestStreamConcurrent)도 넘지 않게 넉넉히 둔다.
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", url+"/v1/stream", nil)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || ct != "text/event-stream" {
		t.Fatalf("%d %s", resp.StatusCode, ct)
	}
	ch := make(chan hermes.Frame)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		hermes.ReadSSE(resp.Body, func(f hermes.Frame) error {
			select {
			case ch <- f:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	return func() (hermes.Frame, protocol.Envelope) {
		t.Helper()
		f, ok := <-ch
		if !ok {
			t.Fatal("이벤트를 기다리다 스트림이 끝남")
		}
		var env protocol.Envelope
		if err := json.Unmarshal([]byte(f.Data), &env); err != nil {
			t.Fatal(err)
		}
		agenttest.CheckSchema(t, []protocol.Envelope{env})
		return f, env
	}, cancel
}

// wantSnapshot은 welcome → 상태 스냅숏 순서를 확인하고 스냅숏의 순번과 레코드를 돌려준다.
func wantSnapshot(t *testing.T, next func() (hermes.Frame, protocol.Envelope)) (string, []protocol.StatusRecord) {
	t.Helper()
	f, env := next()
	if !strings.Contains(string(env.Body), `"type":"welcome"`) || f.ID != "" {
		t.Fatalf("첫 이벤트가 id 없는 welcome이 아님: id=%q %s", f.ID, env.Body)
	}
	f, env = next()
	var b protocol.StatusBody
	if err := json.Unmarshal(env.Body, &b); err != nil || b.Op != protocol.OpSnapshot || b.Records == nil || f.ID == "" {
		t.Fatalf("둘째 이벤트가 순번 있는 스냅숏이 아님: id=%q %s", f.ID, env.Body)
	}
	return f.ID, b.Records
}

// P0 완료 기준: 끊었다가 Last-Event-ID로 붙으면 빠진 이벤트가 온다.
func TestStreamResume(t *testing.T) {
	c := config(t)
	srv := start(t, c)
	next, stop := connect(t, srv.URL, "")
	if _, recs := wantSnapshot(t, next); len(recs) != 0 {
		t.Fatalf("빈 스냅숏이 아님: %v", recs)
	}
	publish(t, c.Hub, status("working"))
	f, env := next()
	if env.ID != "s-working" {
		t.Fatalf("실시간 이벤트 = %s", env.ID)
	}
	stop()
	publish(t, c.Hub, status("blocked"), status("done")) // 끊긴 동안

	next, _ = connect(t, srv.URL, f.ID)
	prev, _ := strconv.ParseInt(f.ID, 10, 64)
	for _, want := range []string{"s-blocked", "s-done"} {
		f, env := next()
		seq, _ := strconv.ParseInt(f.ID, 10, 64)
		if env.ID != want || seq != prev+1 {
			t.Fatalf("이어받기 = %s(%d), want %s(%d)", env.ID, seq, want, prev+1)
		}
		prev = seq
	}
}

// 이어받을 수 없는 순번(버퍼 밖, 재시작 전 순번, 미래, 엉뚱한 값)은 스냅숏부터 시작하고 그 뒤로 이어진다.
func TestStreamSnapshotWhenOutOfRange(t *testing.T) {
	c := config(t)
	old := c.Hub.seq
	c.Hub.max = 1 // 마지막 이벤트 하나만 남는다
	srv := start(t, c)
	publish(t, c.Hub, status("working"), status("blocked"))
	for name, id := range map[string]string{"버퍼 밖": fmt.Sprint(old), "재시작 전": "5", "미래": fmt.Sprint(old + 1000), "숫자 아님": "abc"} {
		t.Run(name, func(t *testing.T) {
			next, stop := connect(t, srv.URL, id)
			defer stop()
			seq, recs := wantSnapshot(t, next)
			if len(recs) != 1 || recs[0].State != protocol.StateBlocked || seq != fmt.Sprint(old+2) {
				t.Fatalf("스냅숏 = %s %+v", seq, recs)
			}
		})
	}
	if next := NewHub(1); next.seq <= c.Hub.seq {
		t.Errorf("재시작한 허브의 순번 %d이 이전 %d보다 크지 않음", next.seq, c.Hub.seq)
	}
}

func TestHubClearRemovesRecord(t *testing.T) {
	h := NewHub(1 << 20)
	publish(t, h, status("done"))
	clr := status("idle")
	clr.Body = marshal(protocol.StatusBody{Op: protocol.OpClear, Record: &protocol.StatusRecord{AgentID: "hermes", State: "idle"}})
	publish(t, h, clr)
	if recs, _ := h.snapshot(); len(recs) != 0 {
		t.Errorf("clear 뒤에도 남음: %+v", recs)
	}
}

func TestStreamHeartbeat(t *testing.T) {
	srv := start(t, config(t))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
		if sc.Text() == ":" {
			return
		}
	}
	t.Fatal("연결 유지 주석이 안 옴")
}

// 여러 기기가 동시에 받는 동안 발행해도 모두 빠짐없이 순서대로 받는다(-race로 돌린다).
func TestStreamConcurrent(t *testing.T) {
	c := config(t)
	srv := start(t, c)
	var nexts []func() (hermes.Frame, protocol.Envelope)
	for range 3 {
		next, _ := connect(t, srv.URL, "")
		wantSnapshot(t, next)
		nexts = append(nexts, next)
	}
	const n = 100
	go func() {
		for i := range n {
			env := status("working")
			env.ID = fmt.Sprint(i)
			c.Hub.Publish(env)
		}
	}()
	for _, next := range nexts {
		for i := range n {
			if _, env := next(); env.ID != fmt.Sprint(i) {
				t.Fatalf("받은 순서 %s, want %d", env.ID, i)
			}
		}
	}
}

func frame(id, body string) string {
	return fmt.Sprintf(`{"v":1,"id":%q,"ch":"antee","ts":"2026-12-17T09:00:00+09:00","body":%s}`, id, body)
}

// post는 프레임을 보내고 상태 코드와 응답 봉투의 body를 돌려준다. 응답 봉투는 스키마로 검사한다.
func post(t *testing.T, url, device, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", url+"/v1/frames", strings.NewReader(body))
	req.Header.Set("X-Test-Device", device)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if len(b) == 0 {
		return resp.StatusCode, ""
	}
	var env protocol.Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	agenttest.CheckSchema(t, []protocol.Envelope{env})
	return resp.StatusCode, string(env.Body)
}

func TestFrames(t *testing.T) {
	c := config(t)
	c.Handlers = map[string]Handler{"test.ok": func(string, protocol.Envelope, time.Time) error { return nil }}
	srv := start(t, c)
	for name, tc := range map[string]struct {
		device, body string
		code         int
		want         string
	}{
		"hello":        {"a", frame("1", `{"type":"hello","appVersion":"0.1","deviceId":"d"}`), 200, `"type":"welcome"`},
		"hello 필드 없음":  {"a", frame("1", `{"type":"hello"}`), 400, "appVersion"},
		"저장":           {"a", frame("2", `{"type":"test.ok"}`), 204, ""},
		"모르는 type":     {"a", frame("3", `{"type":"nope"}`), 422, `"requestId":"3"`},
		"type 없음":      {"a", frame("4", `{}`), 400, `"requestId":"4"`},
		"body null":    {"a", frame("5", `null`), 400, "body.type"},
		"다른 채널":        {"a", strings.Replace(frame("6", `{"type":"test.ok"}`), "antee", "agui", 1), 422, "ch=agui"},
		"봉투 버전":        {"a", strings.Replace(frame("7", `{}`), `"v":1`, `"v":2`, 1), 400, "버전 2"},
		"id 없음":        {"a", frame("", `{"type":"test.ok"}`), 400, "id 없음"},
		"ts 형식":        {"a", strings.Replace(frame("8", `{}`), "2026-12-17T09:00:00+09:00", "어제", 1), 400, "RFC 3339"},
		"봉투의 모르는 키":    {"a", strings.Replace(frame("9", `{}`), `"v":1`, `"v":1,"x":1`, 1), 400, "unknown field"},
		"뒤에 데이터":       {"a", frame("10", `{"type":"test.ok"}`) + "{}", 400, "더 있음"},
		"JSON 아님":      {"a", "hi", 400, "invalid_frame"},
		"너무 큼":         {"a", frame("11", `{"type":"`+strings.Repeat("x", maxFrameBytes)+`"}`), 413, "too_large"},
		"허용 목록 밖은 거절됨": {"stranger", frame("12", `{"type":"test.ok"}`), 403, "forbidden"},
	} {
		t.Run(name, func(t *testing.T) {
			if code, body := post(t, srv.URL, tc.device, tc.body); code != tc.code || !strings.Contains(body, tc.want) {
				t.Errorf("%d %s, want %d %q", code, body, tc.code, tc.want)
			}
		})
	}
	for _, p := range []string{"/v1/stream", "/v1/files/a.txt"} {
		req, _ := http.NewRequest("GET", srv.URL+p, nil)
		req.Header.Set("X-Test-Device", "stranger")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Errorf("%s: 허용 목록 밖 기기가 %d", p, resp.StatusCode)
		}
	}
}

// 같은 기기·같은 id는 동시에 여러 번 와도 한 번만 처리한다. 다른 기기의 같은 id는 별개다.
func TestFramesIdempotent(t *testing.T) {
	c := config(t)
	var mu sync.Mutex
	got := map[string]int{}
	c.Handlers = map[string]Handler{"test.ok": func(device string, f protocol.Envelope, _ time.Time) error {
		mu.Lock()
		defer mu.Unlock()
		got[device+"/"+f.ID]++
		return nil
	}}
	srv := start(t, c)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if code, body := post(t, srv.URL, "a", frame("x", `{"type":"test.ok"}`)); code != 204 {
				t.Errorf("%d %s", code, body)
			}
		})
	}
	wg.Wait()
	post(t, srv.URL, "b", frame("x", `{"type":"test.ok"}`))
	if len(got) != 2 || got["dev-a/x"] != 1 || got["dev-b/x"] != 1 {
		t.Errorf("처리 횟수 = %v", got)
	}
}

type brokenInbox struct{ Inbox }

func (brokenInbox) Put(string, protocol.Envelope) (bool, time.Time, error) {
	return false, time.Time{}, errors.New("디스크 가득")
}

// 저장하지 못했으면 처리하지도, 2xx를 주지도 않는다(앱이 큐에서 지우면 유실된다).
func TestFramesStoreFailure(t *testing.T) {
	c := config(t)
	c.Inbox = brokenInbox{c.Inbox}
	c.Handlers = map[string]Handler{"test.ok": func(string, protocol.Envelope, time.Time) error {
		t.Error("저장 실패한 프레임을 처리함")
		return nil
	}}
	if code, body := post(t, start(t, c).URL, "a", frame("x", `{"type":"test.ok"}`)); code != 500 || !strings.Contains(body, "store_failed") {
		t.Errorf("%d %s", code, body)
	}
}

// 다른 웹페이지(Origin이 다름)가 사용자의 브라우저로 보낸 POST는 기기 신원이 맞아도 거절한다.
func TestFramesCrossOrigin(t *testing.T) {
	c := config(t)
	c.Handlers = map[string]Handler{"test.ok": func(string, protocol.Envelope, time.Time) error {
		t.Error("교차 출처 요청을 처리함")
		return nil
	}}
	req, _ := http.NewRequest("POST", start(t, c).URL+"/v1/frames", strings.NewReader(frame("x", `{"type":"test.ok"}`)))
	req.Header.Set("Origin", "http://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("%d", resp.StatusCode)
	}
}

// 저장 뒤 처리 전에 죽으면 다음 시작 때 처리하고, 끝낸 것은 다시 처리하지 않는다. 쓰다 만 마지막 줄은 버린다.
func TestInboxRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inbox.jsonl")
	open := func() *FileInbox {
		t.Helper()
		in, err := OpenInbox(path)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	env := func(id string) protocol.Envelope {
		e, err := parseFrame([]byte(frame(id, `{"type":"test.ok"}`)))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	in := open()
	for _, id := range []string{"done", "lost"} {
		if first, _, err := in.Put("dev-a", env(id)); !first || err != nil {
			t.Fatal(first, err)
		}
	}
	if err := in.Done("dev-a", "done"); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenInbox(path); err == nil {
		t.Fatal("커넥터 두 개가 같은 파일을 엶")
	}
	in.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"device":"a","frame":{"v":1,"id":"half`)
	f.Close()

	c := config(t)
	in = open()
	c.Inbox = in
	var got []string
	c.Handlers = map[string]Handler{"test.ok": func(_ string, f protocol.Envelope, _ time.Time) error { got = append(got, f.ID); return nil }}
	srv := start(t, c)
	for _, id := range []string{"done", "lost", "half"} { // 앞의 둘은 이미 받은 id, half는 2xx를 못 받아 앱이 다시 보낸 것
		if code, body := post(t, srv.URL, "a", frame(id, `{"type":"test.ok"}`)); code != 204 {
			t.Fatalf("%s: %d %s", id, code, body)
		}
	}
	if fmt.Sprint(got) != "[lost half]" {
		t.Errorf("처리 = %v, want [lost half]", got)
	}
	in.Close()
	in = open()
	defer in.Close()
	if p := in.Pending(); len(p) != 0 {
		t.Errorf("모두 처리했는데 남음: %v", p)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("권한 %v", st.Mode())
	}
}

func TestInboxCorruptLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inbox.jsonl")
	os.WriteFile(path, []byte("깨진 줄\n"), 0o600)
	if _, err := OpenInbox(path); err == nil {
		t.Fatal("중간이 깨진 파일을 조용히 넘김")
	}
}

func TestFiles(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(outside, []byte("비밀"), 0o600)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "보고서"), 0o755)
	os.WriteFile(filepath.Join(dir, "보고서/a.html"), []byte("0123456789"), 0o644)
	os.WriteFile(filepath.Join(dir, "big"), make([]byte, 101), 0o644)
	os.Symlink(outside, filepath.Join(dir, "link"))
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	c := config(t)
	c.Files, c.MaxFile = root, 100
	srv := start(t, c)
	get := func(path, rng string) (*http.Response, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/files/"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	resp, body := get("보고서/a.html", "")
	if resp.StatusCode != 200 || body != "0123456789" || resp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("전체: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	if resp, body := get("보고서/a.html", "bytes=2-4"); resp.StatusCode != 206 || body != "234" {
		t.Errorf("Range: %d %q", resp.StatusCode, body)
	}
	for path, code := range map[string]int{
		"없음": 404, "보고서": 404, "": 404, "fifo": 404, "big": 413, "link": 404,
		"..%2f" + filepath.Base(filepath.Dir(outside)) + "%2fsecret.txt": 404,
		"%2e%2e%2f%2e%2e%2fetc%2fpasswd":                                 404,
		"%2fetc%2fpasswd":                                                404,
	} {
		if resp, body := get(path, ""); resp.StatusCode != code || strings.Contains(body, "비밀") {
			t.Errorf("%s: %d %q, want %d", path, resp.StatusCode, body, code)
		}
	}
}

// 저장하지 못한 프레임에 2xx나 4xx를 주면 앱이 다시 보내지 않아 유실된다.
func TestFramesRetryableFailures(t *testing.T) {
	t.Run("본문이 잘림", func(t *testing.T) {
		conn, err := net.Dial("tcp", start(t, config(t)).Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprint(conn, "POST /v1/frames HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\n{\"v\":1")
		conn.(*net.TCPConn).CloseWrite()
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 500 {
			t.Errorf("%d", resp.StatusCode)
		}
	})
	t.Run("신원 확인 장애", func(t *testing.T) {
		c := config(t)
		c.Identify = func(*http.Request) (string, error) { return "", errors.New("whois: timeout") }
		if code, body := post(t, start(t, c).URL, "a", frame("x", `{"type":"test.ok"}`)); code != 503 {
			t.Errorf("%d %s", code, body)
		}
	})
}

// 처리기가 panic해도 커넥터는 시작하고, 프레임은 남아 다음 시작 때 다시 처리된다.
func TestHandlerPanicKeepsFrame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inbox.jsonl")
	runs := 0
	for range 2 {
		in, err := OpenInbox(path)
		if err != nil {
			t.Fatal(err)
		}
		c := config(t)
		c.Inbox = in
		c.Handlers = map[string]Handler{"test.ok": func(string, protocol.Envelope, time.Time) error { runs++; panic("처리기 버그") }}
		srv := start(t, c)
		if code, body := post(t, srv.URL, "a", frame("x", `{"type":"test.ok"}`)); code != 204 {
			t.Fatalf("%d %s", code, body)
		}
		in.Close()
	}
	if runs != 2 {
		t.Errorf("처리 시도 %d번, want 2(첫 POST, 재시작)", runs)
	}
}

// 실행별 레코드가 바뀔 때마다 루트가 요약으로 바뀌고, 그 이벤트가 바로 뒤에 순번을 받는다(§4.4).
func TestHubSummarizesRoot(t *testing.T) {
	h := NewHub(1 << 20)
	run := func(op, id, state, at string) protocol.Envelope {
		id = "run/" + id
		return protocol.Envelope{V: 1, ID: id + state, Ch: protocol.ChStatus, TS: at, AgentID: "hermes",
			Body: marshal(protocol.StatusBody{Op: op, Record: &protocol.StatusRecord{ID: &id, State: state, UpdatedAt: at}})}
	}
	root := func() string {
		recs, _ := h.snapshot()
		for _, r := range recs {
			if r.ID == nil {
				return r.State
			}
		}
		return ""
	}
	steps := []struct {
		env       protocol.Envelope
		root      string
		published int // 이 단계에서 늘어난 이벤트 수(루트가 그대로면 1)
	}{
		{run(protocol.OpUpsert, "a", "blocked", "2026-12-18T00:00:01.000Z"), "blocked", 2},
		{run(protocol.OpUpsert, "b", "done", "2026-12-18T00:00:02.000Z"), "blocked", 1}, // 뒤에 끝난 실행이 승인 대기를 가리지 않음
		{run(protocol.OpClear, "a", "idle", "2026-12-18T00:00:03.000Z"), "done", 2},
		{run(protocol.OpClear, "b", "idle", "2026-12-18T00:00:04.000Z"), "idle", 2},
	}
	for i, s := range steps {
		_, before := h.snapshot()
		publish(t, h, s.env)
		_, after := h.snapshot()
		if got := root(); got != s.root || after-before != int64(s.published) {
			t.Errorf("#%d 루트 %q·이벤트 +%d, %q·+%d이어야 함", i, got, after-before, s.root, s.published)
		}
	}
}

// Host가 커넥터 이름이 아니면(DNS 리바인딩) 어떤 경로든 421. /v1/pair는 Identify 없이 Pair 처리기로 간다.
func TestHostCheckAndPairRoute(t *testing.T) {
	c := config(t)
	c.Hosts = []string{"antee.tail1234.ts.net"}
	c.Pair = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	srv := start(t, c)
	for _, s := range []struct {
		method, path, host, device string
		want                       int
	}{
		{"POST", "/v1/pair", "evil.example", "stranger", 421},
		{"GET", "/v1/files/a", "evil.example", "a", 421},
		{"POST", "/v1/pair", "antee.tail1234.ts.net", "stranger", 204}, // 페어링 전 기기도 닿는다
		{"POST", "/v1/pair", "ANTEE.tail1234.ts.net.:443", "stranger", 204},
		{"GET", "/v1/files/a", "antee.tail1234.ts.net", "stranger", 403},
	} {
		req, _ := http.NewRequest(s.method, srv.URL+s.path, strings.NewReader(`{}`))
		req.Host = s.host
		req.Header.Set("X-Test-Device", s.device)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != s.want {
			t.Errorf("%s %s Host=%s → %d, %d여야 함", s.method, s.path, s.host, resp.StatusCode, s.want)
		}
	}
}

// 처리기가 저장에 실패하면 5xx이고, 같은 id로 다시 보내면 다시 처리한다. 재시작 뒤에도 남아 있다.
// 겹쳐 온 같은 id가 먼저 온 쪽의 실패를 모른 채 2xx를 받지 않는다.
func TestHandlerFailureIsRetried(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inbox.jsonl")
	in, err := OpenInbox(path)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	fail, calls := true, 0
	entered, release := make(chan struct{}, 8), make(chan struct{})
	c := config(t)
	c.Inbox = in
	c.Handlers = map[string]Handler{"test.ok": func(string, protocol.Envelope, time.Time) error {
		entered <- struct{}{}
		<-release
		mu.Lock()
		defer mu.Unlock()
		calls++
		if fail {
			return errors.New("디스크 가득")
		}
		return nil
	}}
	srv := start(t, c)
	f := frame("x", `{"type":"test.ok"}`)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if code, body := post(t, srv.URL, "a", f); code != 500 || !strings.Contains(body, protocol.CodeStoreFailed) {
				t.Errorf("저장 실패 → %d %s", code, body)
			}
		})
	}
	<-entered
	close(release)
	wg.Wait()
	in.Close()
	if in, err = OpenInbox(path); err != nil || len(in.Pending()) != 1 {
		t.Fatalf("실패한 프레임이 수신함에 남지 않음: %v", err)
	}
	c.Inbox = in
	srv = start(t, c) // 다시 시작할 때도 실패
	mu.Lock()
	fail, calls = false, 0
	mu.Unlock()
	for range 2 { // 첫 번째에 처리하고, 두 번째는 이미 처리됨
		if code, body := post(t, srv.URL, "a", f); code != 204 {
			t.Errorf("다시 보냄 → %d %s", code, body)
		}
	}
	if calls != 1 {
		t.Errorf("처리 %d번, want 1", calls)
	}
	in.Close()
	if in, err = OpenInbox(path); err != nil || len(in.Pending()) != 0 {
		t.Errorf("처리한 프레임이 남음: %v", err)
	}
	in.Close()
}

// Volatile 프레임은 본문 없이 수신함에 남는다. 처리 전에 꺼졌으면 시작할 때 처리하지 않고, 앱이 같은 id로 다시 보낸 본문으로 처리한다.
func TestVolatileRetriedAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inbox.jsonl")
	in, err := OpenInbox(path)
	if err != nil {
		t.Fatal(err)
	}
	f := frame("v", `{"type":"test.secret","text":"sk-비밀"}`)
	var env protocol.Envelope
	if err := json.Unmarshal([]byte(f), &env); err != nil {
		t.Fatal(err)
	}
	stripped := env
	stripped.Body = json.RawMessage(`{"type":"test.secret"}`)
	if _, _, err := in.Put("dev-a", stripped); err != nil { // 저장 뒤 처리 전에 꺼진 흉내
		t.Fatal(err)
	}
	in.Close()
	if in, err = OpenInbox(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close() })
	var got []string
	c := config(t)
	c.Inbox, c.Volatile = in, map[string]bool{"test.secret": true}
	c.Handlers = map[string]Handler{"test.secret": func(_ string, e protocol.Envelope, _ time.Time) error {
		got = append(got, string(e.Body))
		return nil
	}}
	srv := start(t, c)
	if len(got) != 0 {
		t.Fatalf("본문 없는 프레임을 시작할 때 처리함: %v", got)
	}
	for range 2 { // 다시 보낸 것은 처리하고, 그다음은 이미 처리됨
		if code, body := post(t, srv.URL, "a", f); code != 204 {
			t.Fatalf("다시 보냄 → %d %s", code, body)
		}
	}
	if len(got) != 1 || !strings.Contains(got[0], "sk-비밀") {
		t.Errorf("처리 %v", got)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "sk-비밀") {
		t.Error("Volatile 본문이 수신함 파일에 남음")
	}
}

func TestQueries(t *testing.T) {
	c := config(t)
	c.Queries = map[string]Query{
		"test.ok": func(_ context.Context, device string, _ protocol.Envelope) (any, error) {
			if device != "dev-a" {
				return nil, errors.New("기기 " + device)
			}
			return c.Welcome, nil
		},
		"test.reject": func(context.Context, string, protocol.Envelope) (any, error) {
			return nil, &Reject{404, "no", "없음"}
		},
		"test.broken": func(context.Context, string, protocol.Envelope) (any, error) {
			return nil, errors.New("비밀 경로 /x")
		},
	}
	c.Welcome.Type = protocol.MsgWelcome
	srv := start(t, c)
	for ty, want := range map[string]struct {
		code int
		body string
	}{"test.ok": {200, `"type":"welcome"`}, "test.reject": {404, `"requestId":"q"`}, "test.broken": {500, protocol.CodeStoreFailed}} {
		code, body := post(t, srv.URL, "a", frame("q", `{"type":"`+ty+`"}`))
		if code != want.code || !strings.Contains(body, want.body) || strings.Contains(body, "비밀") {
			t.Errorf("%s → %d %s", ty, code, body)
		}
	}
	if code, _ := post(t, srv.URL, "stranger", frame("q", `{"type":"test.ok"}`)); code != 403 {
		t.Errorf("허용하지 않은 기기의 읽기 → %d", code)
	}
	if n := len(c.Inbox.(*FileInbox).seen); n != 0 {
		t.Errorf("읽기 요청 %d개를 수신함에 저장함", n)
	}
}

// 스냅숏 이벤트는 상태 레코드 뒤에 차례로 가고 마지막 것에만 순번이 붙는다. welcome의 agents는 연결할 때마다 다시 만든다.
func TestStreamSnapshotExtra(t *testing.T) {
	c := config(t)
	c.Snapshot = func(context.Context) []any {
		sess := protocol.SoulSession{SessionID: "s", AgentID: "mini", Purpose: "onboarding", Phase: protocol.SoulPhaseAsking,
			Covered: []string{}, Steps: []protocol.SoulStep{}, Texts: soul.Default().For("ko").Texts}
		return []any{protocol.SoulSessionUpdate{Type: protocol.MsgSoulSession, Session: sess}, protocol.ThreadListResult{Type: protocol.MsgThreadListResult, Threads: []protocol.Thread{}}}
	}
	n := 0
	c.Agents = func(context.Context) []protocol.Agent {
		n++
		return []protocol.Agent{{ID: "mini", Kind: "hermes", Soul: protocol.SoulNeeded}}
	}
	srv := start(t, c)
	next, _ := connect(t, srv.URL, "")
	for _, want := range []string{`"soul":"needed"`, "snapshot", "soul.session", "thread.list.result"} {
		f, env := next()
		if !strings.Contains(string(env.Body), want) || (f.ID != "") != (want == "thread.list.result") {
			t.Errorf("id=%q %s, want %s", f.ID, env.Body, want)
		}
	}
	publish(t, c.Hub, status("working"))
	if _, env := next(); env.ID != "s-working" {
		t.Errorf("스냅숏 뒤 이벤트 %s", env.ID)
	}
	if code, body := post(t, srv.URL, "a", frame("h", `{"type":"hello","appVersion":"1","deviceId":"d"}`)); code != 200 || !strings.Contains(body, `"soul":"needed"`) || n != 2 {
		t.Errorf("hello → %d %s (agents %d번)", code, body, n)
	}
}

// 수신함은 처음 받은 시각을 남기고, 다시 온 같은 프레임과 다음 시작의 재처리에도 그 시각을 준다(킬 스위치가 정지 전 프레임을 가린다).
func TestInboxReceivedAt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inbox.jsonl")
	in, err := OpenInbox(path)
	if err != nil {
		t.Fatal(err)
	}
	env, _ := parseFrame([]byte(frame("x", `{"type":"test.ok"}`)))
	_, at, err := in.Put("dev", env)
	if err != nil || at.IsZero() {
		t.Fatal(at, err)
	}
	if first, again, _ := in.Put("dev", env); first || !again.Equal(at) {
		t.Errorf("다시 온 프레임의 시각 %v, want %v", again, at)
	}
	in.Close()
	in, err = OpenInbox(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if p := in.Pending(); len(p) != 1 || !p[0].At.Equal(at) {
		t.Errorf("재처리 시각 %+v, want %v", p, at)
	}
}
