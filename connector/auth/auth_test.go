package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"antee/connector/server"
)

// 원격 주소 → 신원. 테스트는 RemoteAddr에 별칭을 넣는다.
var peers = map[string]Peer{
	"phone":   {NodeID: "n-phone", User: "me@github", Name: "iphone"},
	"laptop":  {NodeID: "n-laptop", User: "me@github", Name: "mac"},
	"friend":  {NodeID: "n-friend", User: "friend@github", Name: "other"},
	"tagged":  {NodeID: "n-tag", User: "tagged-devices", Name: "server", Tagged: true},
	"shared":  {NodeID: "n-phone", User: "friend@github", Name: "iphone"},           // 같은 노드가 다른 사용자 것이 됨
	"mini":    {NodeID: "n-mini", User: "me@github", Name: "mac-mini", Local: true}, // 커넥터가 도는 맥(에이전트가 닿음)
	"spoofed": {NodeID: "n-phone", User: "me@github", Name: "iphone", Local: true},  // devices.json에 있는 id라도
	"unknown": {},
}

func resolve(_ context.Context, addr string) (Peer, error) {
	if addr == "down" {
		return Peer{}, errors.New("tsnet 응답 없음")
	}
	if addr == "gone" { // tailnet에서 지운 노드: resolver가 ErrForbidden으로 감싸 준다
		return Peer{}, fmt.Errorf("%w: tailnet에 없는 노드", server.ErrForbidden)
	}
	return peers[addr], nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func open(t *testing.T, path string, c *clock) *Gate {
	t.Helper()
	g, err := Open(path, []string{"me@github"}, resolve, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func pair(g *Gate, from, body string) int {
	r := httptest.NewRequest(http.MethodPost, "/v1/pair", strings.NewReader(body))
	r.RemoteAddr = from
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	return w.Code
}

func identify(g *Gate, from string) (string, error) {
	r := httptest.NewRequest(http.MethodGet, "/v1/stream", nil)
	r.RemoteAddr = from
	return g.Identify(r)
}

func TestPairAndIdentify(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	c := &clock{time.Unix(1_800_000_000, 0)}
	g := open(t, path, c)

	if _, err := identify(g, "phone"); !errors.Is(err, server.ErrForbidden) {
		t.Fatalf("페어링 전 = %v", err)
	}
	tok := g.Issue()
	for _, s := range []struct {
		from, body string
		want       int
	}{
		{"phone", `{"token":"wrong"}`, 403},
		{"phone", `{"token":"x","name":"evil"}`, 400}, // 기기 이름은 본문에서 받지 않음
		{"friend", `{"token":"` + tok + `"}`, 403},    // 허용 사용자 아님 → 토큰은 그대로
		{"tagged", `{"token":"` + tok + `"}`, 403},
		{"mini", `{"token":"` + tok + `"}`, 403}, // 같은 맥의 에이전트가 소켓에서 받은 토큰
		{"down", `{"token":"` + tok + `"}`, 503},
		{"phone", `{"token":"` + tok + `"}`, 204},
		{"laptop", `{"token":"` + tok + `"}`, 403}, // 1회용
	} {
		if got := pair(g, s.from, s.body); got != s.want {
			t.Errorf("%s %s → %d, %d여야 함", s.from, s.body, got, s.want)
		}
	}
	if g.Count() != 1 {
		t.Errorf("기기 수 %d, 1이어야 함", g.Count())
	}
	if id, err := identify(g, "phone"); err != nil || id != "n-phone" {
		t.Errorf("페어링 뒤 = %q, %v", id, err)
	}
	for from, want := range map[string]error{"laptop": server.ErrForbidden, "shared": server.ErrForbidden, "tagged": server.ErrForbidden, "unknown": server.ErrForbidden,
		"spoofed": server.ErrForbidden} {
		if _, err := identify(g, from); !errors.Is(err, want) {
			t.Errorf("%s = %v", from, err)
		}
	}
	if _, err := identify(g, "down"); err == nil || errors.Is(err, server.ErrForbidden) {
		t.Errorf("신원 확인 장애는 403이 아니라 재시도할 에러여야 함: %v", err)
	}

	// 다시 열어도 남아 있고, 파일은 0600.
	if id, err := identify(open(t, path, c), "phone"); err != nil || id != "n-phone" {
		t.Errorf("재시작 뒤 = %q, %v", id, err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("devices.json 권한 %v, %v", st.Mode(), err)
	}
}

func TestTokenExpires(t *testing.T) {
	c := &clock{time.Unix(1_800_000_000, 0)}
	g := open(t, filepath.Join(t.TempDir(), "devices.json"), c)
	tok := g.Issue()
	c.t = c.t.Add(TokenTTL + time.Second)
	if got := pair(g, "phone", `{"token":"`+tok+`"}`); got != 403 {
		t.Errorf("만료된 토큰 → %d", got)
	}
}

func TestOpenRejectsBadFile(t *testing.T) {
	for _, body := range []string{`{"devices":[{"nodeId":"n"}]}`, `{"devices":[],"x":1}`, `not json`} {
		path := filepath.Join(t.TempDir(), "devices.json")
		os.WriteFile(path, []byte(body), 0o600)
		if _, err := Open(path, nil, resolve, time.Now); err == nil {
			t.Errorf("%s: 시작 실패여야 함", body)
		}
	}
}

// 저장에 실패하면 메모리 목록도 되돌린다(저장 안 된 기기를 허용하지 않음).
func TestPairStoreFailure(t *testing.T) {
	c := &clock{time.Unix(1_800_000_000, 0)}
	g := open(t, filepath.Join(t.TempDir(), "missing-dir", "devices.json"), c)
	if got := pair(g, "phone", `{"token":"`+g.Issue()+`"}`); got != 500 {
		t.Fatalf("저장 실패 → %d", got)
	}
	if _, err := identify(g, "phone"); !errors.Is(err, server.ErrForbidden) {
		t.Errorf("저장 실패한 기기가 허용됨: %v", err)
	}
}

// tailnet에 없는 노드는 재시도할 일시 장애(503)가 아니라 거절(403)이어야 한다. 응답 없음은 503 그대로.
func TestResolverForbiddenVsUnavailable(t *testing.T) {
	g := open(t, filepath.Join(t.TempDir(), "devices.json"), &clock{time.Now()})
	if _, err := identify(g, "gone"); !errors.Is(err, server.ErrForbidden) {
		t.Errorf("Identify(gone) = %v, ErrForbidden이어야 함", err)
	}
	if _, err := identify(g, "down"); err == nil || errors.Is(err, server.ErrForbidden) {
		t.Errorf("Identify(down) = %v, 일시 장애여야 함", err)
	}
	tok := g.Issue()
	if code := pair(g, "gone", `{"token":"`+tok+`"}`); code != http.StatusForbidden {
		t.Errorf("pair(gone) = %d, 403이어야 함", code)
	}
	if code := pair(g, "down", `{"token":"`+g.Issue()+`"}`); code != http.StatusServiceUnavailable {
		t.Errorf("pair(down) = %d, 503이어야 함", code)
	}
}

func TestIssueCapsTokens(t *testing.T) {
	c := &clock{time.Unix(1_800_000_000, 0)}
	g := open(t, filepath.Join(t.TempDir(), "devices.json"), c)
	first := g.Issue()
	for range maxTokens {
		c.t = c.t.Add(time.Second) // 만료 시각이 달라야 "가장 오래된 것"이 정해진다
		g.Issue()
	}
	if len(g.tokens) != maxTokens {
		t.Errorf("토큰 %d개, %d개여야 함", len(g.tokens), maxTokens)
	}
	if got := pair(g, "phone", `{"token":"`+first+`"}`); got != 403 {
		t.Errorf("가장 오래된 토큰이 남음: %d", got)
	}
}
