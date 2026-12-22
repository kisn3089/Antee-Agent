// Package server는 앱 ↔ 커넥터 HTTP 전송이다(PROTOCOL.md §2, DESIGN.md ADR-016):
// GET /v1/stream(SSE), POST /v1/frames, GET /v1/files/{경로}.
// 포트를 열지는 않는다. 누가 접속했는지는 Config.Identify가 판단한다(tsnet WhoIs 자리).
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"antee/connector/protocol"
)

const (
	maxFrameBytes = 1 << 20 // 앱 프레임 하나의 상한
	heartbeat     = 15 * time.Second
	writeTimeout  = 30 * time.Second // 사라진 기기에 쓰다 멈춘 스트림을 끊는다
)

// Handler는 저장한 앱 프레임 하나를 처리한다. 빨리 돌아와야 한다(앱이 응답을 기다린다). 다시 보내도 같은 실패(잘못된 값,
// 모르는 id 등)는 돌려주지 않고 requestId를 단 error 봉투로 스트림에 알린다(구현: connector/session).
// 에러를 돌려주는 것은 "지금은 저장하지 못했으니 다시 보내라"는 뜻이다: 500으로 답하고 완료로 기록하지 않아,
// 앱이 같은 id로 다시 보내거나 커넥터가 다시 시작하면 다시 불린다.
// 처리 도중 커넥터가 죽어도 다음 시작 때 같은 프레임으로 다시 불리므로, 두 번 불려도 되게 만든다.
// received는 커넥터가 그 프레임을 처음 받은 시각이다(Inbox.Put, 모르면 0).
type Handler func(device string, frame protocol.Envelope, received time.Time) error

// Query는 응답 본문이 필요한 요청(thread.list, soul.begin 등)에 바로 답한다. reply는 200 응답 봉투(ch=antee)의 body다.
// *Reject가 아닌 에러는 저장소 장애로 보고 500으로 답한다. 수신함에 저장하지 않으므로 다시 보내면 다시 답한다:
// 상태를 바꾸는 Query(soul.begin)는 다시 불려도 결과가 같아야 한다. device는 Handler와 같은 전송 계층 신원이다.
type Query func(ctx context.Context, device string, frame protocol.Envelope) (reply any, err error)

// Reject는 다시 보내도 같은 결과인 거절이다(4xx + error 봉투).
type Reject struct {
	Status        int
	Code, Message string
}

func (r *Reject) Error() string { return r.Code + ": " + r.Message }

// ErrForbidden은 신원은 확인했지만 허용 목록에 없다는 뜻이다.
var ErrForbidden = errors.New("server: 허용하지 않은 기기")

type Config struct {
	// Identify는 요청을 보낸 기기의 id를 돌려준다. 허용하지 않는 상대면 ErrForbidden(→ 403, 앱은 재시도하지 않음).
	// 그 밖의 에러는 신원 확인의 일시 장애로 본다(→ 503, 앱이 큐에 두고 다시 보냄).
	// 앱이 본문에 적은 값이 아니라 전송 계층 신원으로 판단해야 한다.
	Identify func(*http.Request) (device string, err error)
	Hub      *Hub
	Inbox    Inbox
	Handlers map[string]Handler // ch=antee body.type → 처리기. 없는 type은 저장하지 않고 422
	Queries  map[string]Query   // ch=antee body.type → 바로 답하는 읽기 요청
	// Volatile은 본문을 수신함에 남기지 않는 Handlers의 type이다(id만 남겨 중복은 막는다). 처리기가 거절할 글(비밀 모양)이
	// 들어올 수 있어 거절 전에 디스크에 쓰면 안 되는 메시지에 쓴다. 지금은 soul.answer·soul.revise·soul.apply뿐이고, 이것으로
	// 디스크에 안 남는 것은 거절한 비밀 모양 글과 SOUL.md 전문(soul.apply)이다. 확인을 거친 답·다시 쓰기 요청은 처리기가
	// 온보딩 대화(store)에 영구 저장한다(ADR-032). 처리를 끝내기 전에 꺼졌으면 본문이 없어 시작할 때 처리하지 않고,
	// 앱이 같은 id로 다시 보낼 때(2xx를 못 받았으니 오프라인 큐가 다시 보낸다) 그 본문으로 처리한다.
	Volatile map[string]bool
	// Snapshot은 재연결 스냅숏에서 상태 레코드 뒤에 보낼 이벤트들(ch=antee body: 진행 중인 soul.session, 마지막에 대화 목록 첫 쪽)을
	// 만든다. 원소가 protocol.Envelope면 그대로(agentId 등을 채운 봉투), 아니면 ch=antee 본문으로 싼다. nil이면 상태 레코드까지만 보낸다.
	Snapshot func(context.Context) []any
	Welcome  protocol.Welcome
	// Agents는 welcome의 agents를 보낼 때마다 다시 만든다(SOUL 온보딩 상태·표시 이름이 바뀐다). nil이면 Welcome.Agents 그대로.
	Agents  func(context.Context) []protocol.Agent
	Files   *os.Root // 공유 작업 폴더. nil이면 파일은 모두 404
	MaxFile int64    // 파일 하나의 상한(바이트)
	Log     *slog.Logger
	// Pair는 POST /v1/pair 처리기다(auth.Gate). 아직 페어링하지 않은 기기가 부르므로 Identify를 거치지 않는다. nil이면 404.
	Pair http.Handler
	// Hosts는 받을 Host 이름(커넥터의 MagicDNS 이름)이다. 비어 있으면 검사하지 않는다(테스트).
	// DNS 리바인딩(공격자 이름이 커넥터 IP를 가리킴)은 Origin 검사로 못 막아 Host로 막는다.
	Hosts []string
}

type server struct {
	Config
	heartbeat time.Duration

	mu      sync.Mutex
	running map[frameKey]*attempt // 지금 처리 중인 프레임
	failed  map[frameKey]bool     // 수신함에는 있지만 처리기가 에러를 돌려준 프레임. 다시 오면 다시 처리한다
}

// attempt는 처리 중인 프레임 하나다. 같은 id가 겹쳐 오면 done이 닫히길 기다렸다가 같은 결과를 돌려준다:
// 먼저 온 쪽이 저장에 실패했는데 나중에 온 쪽이 2xx를 받는 일이 없게.
type attempt struct {
	done chan struct{}
	err  error
}

// New는 HTTP 처리기를 만든다. 지난 실행에서 저장만 하고 처리하지 못한 프레임을 먼저 처리한다.
func New(c Config) (http.Handler, error) { return newServer(c, heartbeat) }

func newServer(c Config, beat time.Duration) (http.Handler, error) {
	if c.Identify == nil || c.Hub == nil || c.Inbox == nil || c.Log == nil {
		return nil, errors.New("server: Identify·Hub·Inbox·Log 필요")
	}
	c.Welcome.Type = protocol.MsgWelcome
	c.Hosts = slices.Clone(c.Hosts)
	for i, h := range c.Hosts {
		c.Hosts[i] = strings.TrimSuffix(strings.ToLower(h), ".") // 요청 Host와 같은 모양으로
	}
	if c.Welcome.Instance == "" {
		c.Welcome.Instance = rand.Text() // 프로세스마다 하나: 앱이 커넥터 재시작을 안다
	}
	if c.Welcome.Agents == nil {
		c.Welcome.Agents = []protocol.Agent{} // nil은 JSON null이 되어 스키마를 어긴다
	}
	s := &server{Config: c, heartbeat: beat, running: map[frameKey]*attempt{}, failed: map[frameKey]bool{}}
	for _, p := range c.Inbox.Pending() {
		ty, _ := messageType(p.Frame)
		h := c.Handlers[ty]
		if c.Volatile[ty] { // 본문 없이 저장했다: 실패한 것으로 두어 앱이 다시 보낸 본문으로 처리한다
			s.failed[frameKey{p.Device, p.Frame.ID}] = true
			continue
		}
		if h == nil {
			c.Log.Warn("저장된 프레임을 처리할 수 없음", "type", ty, "id", p.Frame.ID)
			continue
		}
		s.handle(h, p.Device, p.Frame, p.At)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/stream", s.auth(s.stream))
	mux.HandleFunc("POST /v1/frames", s.auth(s.frames))
	mux.HandleFunc("GET /v1/files/{path...}", s.auth(s.files))
	if c.Pair != nil {
		mux.Handle("POST /v1/pair", http.MaxBytesHandler(c.Pair, 4<<10))
	}
	// tailnet 신원은 기기 단위라, 허용된 기기의 브라우저가 연 다른 웹페이지도 같은 신원으로 POST할 수 있다.
	// Origin이 다른 브라우저 요청을 막아 웹페이지가 승인 등을 대신 보내지 못하게 한다. 앱(URLSession)·curl은 Origin이 없어 통과한다.
	// DNS 리바인딩(Origin과 Host가 함께 공격자 이름)은 이것으로 못 막아 Host 검사(s.host)를 함께 한다.
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, http.StatusForbidden, "forbidden", "다른 출처의 요청", "")
	}))
	return s.host(cop.Handler(mux)), nil
}

func (s *server) host(next http.Handler) http.Handler {
	if len(s.Hosts) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			h = r.Host // 포트 없는 Host
		}
		if !slices.Contains(s.Hosts, strings.TrimSuffix(strings.ToLower(h), ".")) {
			s.fail(w, http.StatusMisdirectedRequest, "wrong_host", "커넥터 이름이 아닌 Host", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) auth(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		device, err := s.Identify(r)
		if errors.Is(err, ErrForbidden) {
			s.Log.Warn("허용하지 않은 접속", "remote", r.RemoteAddr, "err", err)
			s.fail(w, http.StatusForbidden, "forbidden", "허용하지 않은 기기", "")
			return
		}
		if err != nil || device == "" {
			s.Log.Error("신원 확인 실패", "remote", r.RemoteAddr, "err", err)
			s.fail(w, http.StatusServiceUnavailable, "identify_failed", "신원을 확인하지 못함", "")
			return
		}
		next(w, r, device)
	}
}

// stream은 Last-Event-ID 뒤의 이벤트부터 보낸다. 이어받을 수 없으면 welcome + 상태 스냅숏부터 시작한다.
// 느린 기기가 보관 범위 밖으로 밀려나도 같은 길로 스냅숏을 다시 받는다.
func (s *server) stream(w http.ResponseWriter, r *http.Request, _ string) {
	last, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	if err != nil {
		last = -1 // 처음 연결이거나 우리가 준 값이 아님 → 보관 범위 밖
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w) // Flush·쓰기 시간 제한을 쓰기 위한 표준 래퍼
	write := func(format string, a ...any) error {
		rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		_, err := fmt.Fprintf(w, format, a...)
		return err
	}
	tick := time.NewTicker(s.heartbeat)
	defer tick.Stop()
	// 쓰기가 실패하면 기기가 끊은 것이므로 그냥 끝낸다. 앱이 Last-Event-ID로 다시 붙는다.
	for {
		evs, ok, changed := s.Hub.since(last)
		if !ok {
			recs, seq := s.Hub.snapshot()
			snap := protocol.NewEnvelope(protocol.ChStatus, protocol.StatusBody{Op: protocol.OpSnapshot, Records: recs})
			envs := []protocol.Envelope{protocol.NewEnvelope(protocol.ChAntee, s.welcome(r.Context())), snap}
			if s.Snapshot != nil { // seq를 정한 뒤에 읽는다: 저장이 Publish보다 먼저라 seq까지의 변경은 목록에 모두 들어 있다
				for _, b := range s.Snapshot(r.Context()) {
					if env, ok := b.(protocol.Envelope); ok { // 봉투 필드(agentId 등)를 채워 준 것
						envs = append(envs, env)
					} else {
						envs = append(envs, protocol.NewEnvelope(protocol.ChAntee, b))
					}
				}
			}
			// id는 마지막 이벤트에만 붙인다. 중간에 끊기면 앱의 Last-Event-ID가 그대로라 스냅숏을 처음부터 다시 받는다.
			for i, env := range envs {
				id := ""
				if i == len(envs)-1 {
					id = fmt.Sprintf("id: %d\n", seq)
				}
				if write("%sdata: %s\n\n", id, marshal(env)) != nil {
					return
				}
			}
			last = seq
			continue // 그 사이 온 이벤트를 이어 보낸다
		}
		for _, ev := range evs {
			if write("id: %d\ndata: %s\n\n", ev.seq, ev.data) != nil {
				return
			}
			last = ev.seq
		}
		if rc.Flush() != nil {
			return
		}
		select {
		case <-changed:
		case <-tick.C:
			if write(":\n\n") != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}

// frames는 봉투 하나를 받는다. 2xx는 처리했거나(hello) 디스크에 저장했다는 뜻이다.
// 4xx는 다시 보내도 같은 결과, 5xx는 저장하지 못했으니 앱이 큐에 두고 다시 보낸다.
func (s *server) frames(w http.ResponseWriter, r *http.Request, device string) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFrameBytes))
	if tooBig := (*http.MaxBytesError)(nil); errors.As(err, &tooBig) {
		s.fail(w, http.StatusRequestEntityTooLarge, "too_large", "프레임이 너무 큼", "")
		return
	} else if err != nil {
		// 아무것도 쓰지 않고 돌아가면 net/http가 200을 보내 앱이 큐에서 지운다. 다시 보내도록 5xx로 답한다.
		s.fail(w, http.StatusInternalServerError, "read_failed", "본문을 끝까지 받지 못함", "")
		return
	}
	env, err := parseFrame(raw)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "invalid_frame", err.Error(), env.ID)
		return
	}
	ty, err := messageType(env)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "invalid_frame", err.Error(), env.ID)
		return
	}
	if ty == protocol.MsgHello {
		var h protocol.Hello
		if err := json.Unmarshal(env.Body, &h); err != nil || h.AppVersion == "" || h.DeviceID == "" {
			s.fail(w, http.StatusBadRequest, "invalid_frame", "hello에는 appVersion·deviceId가 필요", env.ID)
			return
		}
		s.reply(w, http.StatusOK, s.welcome(r.Context())) // 상태를 바꾸지 않아 저장하지 않는다. 다시 보내면 다시 답한다
		return
	}
	if q := s.Queries[ty]; q != nil {
		reply, err := q(r.Context(), device, env)
		if rej := (*Reject)(nil); errors.As(err, &rej) { // errors.As: err(또는 감싼 에러)가 *Reject면 rej에 담는다
			s.fail(w, rej.Status, rej.Code, rej.Message, env.ID)
			return
		} else if err != nil {
			s.Log.Error("기록 읽기 실패", "type", ty, "id", env.ID, "err", err)
			s.fail(w, http.StatusInternalServerError, protocol.CodeStoreFailed, "커넥터가 기록을 읽지 못함", env.ID)
			return
		}
		s.reply(w, http.StatusOK, reply)
		return
	}
	h := s.Handlers[ty]
	if h == nil {
		s.fail(w, http.StatusUnprocessableEntity, "unsupported", fmt.Sprintf("지원하지 않는 메시지: ch=%s type=%q", env.Ch, ty), env.ID)
		return
	}
	if err := s.accept(h, device, env, ty); err != nil {
		s.fail(w, http.StatusInternalServerError, protocol.CodeStoreFailed, "커넥터가 저장하지 못함", env.ID)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// welcome은 지금 에이전트 목록을 담은 welcome이다.
func (s *server) welcome(ctx context.Context) protocol.Welcome {
	w := s.Welcome
	if s.Agents != nil {
		if w.Agents = s.Agents(ctx); w.Agents == nil {
			w.Agents = []protocol.Agent{} // nil은 JSON null이 되어 스키마를 어긴다
		}
	}
	return w
}

// accept는 프레임을 수신함에 저장하고 처리한다. 이미 처리한 프레임이면 아무것도 하지 않고 nil.
func (s *server) accept(h Handler, device string, env protocol.Envelope, ty string) error {
	k := frameKey{device, env.ID}
	s.mu.Lock()
	if a := s.running[k]; a != nil {
		s.mu.Unlock()
		<-a.done
		return a.err
	}
	a := &attempt{done: make(chan struct{})}
	s.running[k] = a
	again := s.failed[k]
	s.mu.Unlock()

	stored := env
	if s.Volatile[ty] {
		stored.Body, _ = json.Marshal(map[string]string{"type": ty})
	}
	first, at, err := s.Inbox.Put(device, stored)
	if err != nil {
		s.Log.Error("프레임 저장 실패", "id", env.ID, "err", err)
	} else if first || again {
		err = s.handle(h, device, env, at)
	}
	a.err = err
	s.mu.Lock()
	delete(s.running, k)
	s.mu.Unlock()
	close(a.done)
	return err
}

// handle은 처리기를 부르고 완료를 기록한다. panic은 여기서 잡는다: 시작할 때 다시 처리하는 프레임 하나 때문에
// 커넥터가 재시작을 되풀이하지 않게. 완료로 기록하지 않으므로 다음 시작 때 한 번 더 시도한다.
func (s *server) handle(h Handler, device string, env protocol.Envelope, received time.Time) (err error) {
	defer func() {
		if p := recover(); p != nil {
			s.Log.Error("프레임 처리 중 panic", "id", env.ID, "panic", p, "stack", string(debug.Stack()))
		}
	}()
	err = h(device, env, received)
	k := frameKey{device, env.ID}
	s.mu.Lock()
	if err != nil {
		s.failed[k] = true
	} else {
		delete(s.failed, k)
	}
	s.mu.Unlock()
	if err != nil {
		s.Log.Error("프레임을 처리하지 못함(다시 오거나 다시 시작하면 다시 처리)", "id", env.ID, "err", err)
		return err
	}
	if err := s.Inbox.Done(device, env.ID); err != nil {
		s.Log.Error("처리 완료 기록 실패(다음 시작 때 다시 처리됨)", "id", env.ID, "err", err)
	}
	return nil
}

// files는 공유 작업 폴더의 파일을 읽기 전용으로 보낸다. Range는 http.ServeContent가 처리한다.
// os.Root가 ..·절대 경로·폴더 밖을 가리키는 심볼릭 링크를 막는다.
func (s *server) files(w http.ResponseWriter, r *http.Request, _ string) {
	notFound := func() { s.fail(w, http.StatusNotFound, "not_found", "파일이 없음", "") }
	if s.Files == nil {
		notFound()
		return
	}
	// O_NONBLOCK: 폴더에 FIFO가 있어도 여는 데서 멈추지 않는다. 일반 파일에는 영향이 없다.
	f, err := s.Files.OpenFile(r.PathValue("path"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		notFound() // 없음·권한 없음·폴더 밖을 구분해 알려 주지 않는다
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		notFound()
		return
	}
	if st.Size() > s.MaxFile {
		s.fail(w, http.StatusRequestEntityTooLarge, "too_large", "파일이 크기 제한을 넘음", "")
		return
	}
	// 에이전트가 만든 HTML을 브라우저로 열어도 커넥터와 같은 출처로 스크립트가 돌지 않게 한다.
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

// parseFrame은 봉투를 읽고 스키마의 필수 값(proto/schema/envelope.schema.json)을 검사한다.
// 에러여도 읽은 데까지의 봉투를 돌려준다(에러 응답의 requestId용).
func parseFrame(raw []byte) (protocol.Envelope, error) {
	var env protocol.Envelope
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&env); err != nil {
		return env, err
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		return env, errors.New("JSON 값 뒤에 데이터가 더 있음")
	}
	if env.V != protocol.Version {
		return env, fmt.Errorf("지원하지 않는 봉투 버전 %d", env.V)
	}
	if env.ID == "" {
		return env, errors.New("id 없음")
	}
	if _, err := time.Parse(time.RFC3339, env.TS); err != nil {
		return env, errors.New("ts가 RFC 3339 시각이 아님")
	}
	return env, nil
}

// messageType은 ch=antee body의 type이다. 다른 채널이면 ""(앱이 보내는 다른 채널은 아직 없다).
func messageType(env protocol.Envelope) (string, error) {
	if env.Ch != protocol.ChAntee {
		return "", nil
	}
	var b struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(env.Body, &b); err != nil || b.Type == "" {
		return "", errors.New("body.type 없음")
	}
	return b.Type, nil
}

func (s *server) fail(w http.ResponseWriter, status int, code, msg, requestID string) {
	s.reply(w, status, protocol.Error{Type: protocol.MsgError, Code: code, Message: msg, RequestID: requestID})
}

func (s *server) reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(marshal(protocol.NewEnvelope(protocol.ChAntee, body)))
}

func marshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // 우리 구조체만 넣으므로 실패할 수 없다
	}
	return b
}
