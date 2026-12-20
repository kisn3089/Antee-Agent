// Package auth는 tailnet 전송 계층 신원(tsnet WhoIs)으로 앱 기기를 인가하고, QR 페어링으로 기기를 등록한다
// (DESIGN.md §5·ADR-017 "앱 페어링", PROTOCOL.md §2). tailscale 타입에 의존하지 않는다: WhoIs 결과는 Resolver가 Peer로 바꿔 준다.
//
// 규칙:
//   - 허용 사용자: 커넥터 노드를 로그인한 tailnet 사용자(owner) + 설정 auth.allow_users. 태그 노드는 사람이 아니라 거절.
//   - 커넥터가 도는 맥 자신에서 온 요청(Peer.Local)은 늘 거절: 같은 계정의 에이전트가 스스로 페어링하지 못하게.
//   - 요청은 허용 사용자 **그리고** 페어링한 노드일 때만 받는다. 노드 주인이 바뀌면(다른 사용자) 거절.
//   - 페어링: 10분·1회용 토큰 + 허용 사용자. 앱 본문 값(기기 이름 등)은 믿지 않고 WhoIs 값만 기록한다.
package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"antee/connector/protocol"
	"antee/connector/server"
)

// TokenTTL은 페어링 토큰의 유효 시간이다.
const TokenTTL = 10 * time.Minute

// Peer는 요청을 보낸 tailnet 노드다(WhoIs 결과에서 필요한 것만).
type Peer struct {
	NodeID string // StableNodeID: 노드 이름이 바뀌어도 그대로
	User   string // 로그인 이름(예: alice@github). 태그 노드면 의미 없음
	Name   string // 노드 이름(표시용)
	Tagged bool
	// Local은 커넥터가 도는 맥 자신에서 온 요청이다. 에이전트가 같은 맥·같은 계정이라 페어링 소켓·devices.json에
	// 닿으므로, 이 맥의 노드는 페어링도 접속도 받지 않는다(스스로 기기가 되어 승인하는 길을 막음).
	Local bool
}

// Resolver는 원격 주소의 tailnet 신원을 찾는다. server.ErrForbidden을 감싼 에러는 거절(→ 403, 예: tailnet에 없는 노드), 그 밖의 실패는 일시 장애(→ 503).
type Resolver func(ctx context.Context, remoteAddr string) (Peer, error)

// Device는 페어링한 기기 하나다. devices.json에 저장한다.
type Device struct {
	NodeID   string `json:"nodeId"`
	User     string `json:"user"`
	Name     string `json:"name"`
	PairedAt string `json:"pairedAt"`
}

type file struct {
	Devices []Device `json:"devices"`
}

type Gate struct {
	resolve Resolver
	users   map[string]bool
	path    string
	now     func() time.Time

	mu      sync.Mutex
	devices map[string]Device    // NodeID → 기기
	tokens  map[string]time.Time // 토큰 → 만료 시각
}

// Open은 path(devices.json, 없으면 빈 목록)를 읽는다. users는 허용 사용자(owner + auth.allow_users).
func Open(path string, users []string, resolve Resolver, now func() time.Time) (*Gate, error) {
	g := &Gate{resolve: resolve, users: map[string]bool{}, path: path, now: now,
		devices: map[string]Device{}, tokens: map[string]time.Time{}}
	for _, u := range users {
		g.users[u] = true
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("auth: %s: %w", path, err)
	}
	for _, d := range f.Devices {
		if d.NodeID == "" || d.User == "" {
			return nil, fmt.Errorf("auth: %s: nodeId·user 없는 기기", path)
		}
		g.devices[d.NodeID] = d
	}
	return g, nil
}

func (g *Gate) allowed(p Peer) bool {
	return !p.Local && !p.Tagged && p.NodeID != "" && g.users[p.User]
}

// Identify는 server.Config.Identify다. 기기 id는 StableNodeID.
func (g *Gate) Identify(r *http.Request) (string, error) {
	p, err := g.resolve(r.Context(), r.RemoteAddr)
	if err != nil {
		return "", err
	}
	if !g.allowed(p) {
		return "", fmt.Errorf("%w: 허용 사용자 아님 (%s)", server.ErrForbidden, p.User)
	}
	g.mu.Lock()
	d, ok := g.devices[p.NodeID]
	g.mu.Unlock()
	if !ok || d.User != p.User {
		return "", fmt.Errorf("%w: 페어링하지 않은 기기 (%s)", server.ErrForbidden, p.Name)
	}
	return p.NodeID, nil
}

// maxTokens는 동시에 살아 있는 페어링 토큰 상한이다.
const maxTokens = 16

// Issue는 새 페어링 토큰을 만든다(10분, 1회용). 만료된 토큰은 이때 지운다.
func (g *Gate) Issue() string {
	t := rand.Text() // 128비트 이상 무작위
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for k, exp := range g.tokens {
		if now.After(exp) {
			delete(g.tokens, k)
		}
	}
	if len(g.tokens) >= maxTokens { // 쓰지 않은 토큰이 무한히 쌓이지 않게 가장 오래된 것을 버린다
		var oldest string
		for k, exp := range g.tokens {
			if oldest == "" || exp.Before(g.tokens[oldest]) {
				oldest = k
			}
		}
		delete(g.tokens, oldest)
	}
	g.tokens[t] = now.Add(TokenTTL)
	return t
}

// Count는 페어링한 기기 수다(맥 앱 서버 화면 표시용, 로컬 소켓으로만 나간다).
func (g *Gate) Count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.devices)
}

// ServeHTTP는 POST /v1/pair다(server.Config.Pair). 본문 {token}. 성공 204.
// 허용 사용자가 아니면 토큰을 건드리지 않고 403: 다른 사용자가 토큰을 태워 없애지 못하게.
func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req protocol.PairRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Token == "" {
		fail(w, http.StatusBadRequest, "invalid_body", "본문은 {token}")
		return
	}
	p, err := g.resolve(r.Context(), r.RemoteAddr)
	if errors.Is(err, server.ErrForbidden) {
		fail(w, http.StatusForbidden, "forbidden", "tailnet에서 확인되지 않는 기기")
		return
	}
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "identify_failed", "신원을 확인하지 못함")
		return
	}
	if !g.allowed(p) {
		fail(w, http.StatusForbidden, "forbidden", "허용하지 않은 사용자")
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	exp, ok := g.tokens[req.Token]
	delete(g.tokens, req.Token) // 맞든 틀리든 이 토큰은 한 번만
	if !ok || g.now().After(exp) {
		fail(w, http.StatusForbidden, "forbidden", "토큰이 틀렸거나 만료됨")
		return
	}
	old, had := g.devices[p.NodeID]
	g.devices[p.NodeID] = Device{NodeID: p.NodeID, User: p.User, Name: p.Name, PairedAt: g.now().UTC().Format(time.RFC3339)}
	if err := g.save(); err != nil {
		if had {
			g.devices[p.NodeID] = old
		} else {
			delete(g.devices, p.NodeID)
		}
		fail(w, http.StatusInternalServerError, "store_failed", "기기 목록을 저장하지 못함")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// save는 기기 목록을 원자적으로 바꾼다: 임시 파일 쓰기 → Sync → rename → 폴더 Sync(전원이 나가도 옛 목록이나 새 목록 중 하나).
// g.mu를 잡은 채 부른다.
func (g *Gate) save() error {
	f := file{Devices: []Device{}}
	for _, d := range g.devices {
		f.Devices = append(f.Devices, d)
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(g.path)
	tmp, err := os.CreateTemp(dir, ".devices-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // rename 뒤에는 없는 파일이라 무시된다
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), g.path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	b, _ := json.Marshal(protocol.NewEnvelope(protocol.ChAntee, protocol.Error{Type: protocol.MsgError, Code: code, Message: msg}))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b)
}
