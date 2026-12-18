package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tailscale.com/client/local"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/views"

	"antee/connector/auth"
	"antee/connector/server"
)

func TestPeerFrom(t *testing.T) {
	cases := []struct {
		in   *apitype.WhoIsResponse
		want auth.Peer
	}{
		{&apitype.WhoIsResponse{Node: &tailcfg.Node{StableID: "n1", ComputedName: "iphone"}, UserProfile: &tailcfg.UserProfile{LoginName: "me@github"}},
			auth.Peer{NodeID: "n1", Name: "iphone", User: "me@github"}},
		{&apitype.WhoIsResponse{Node: &tailcfg.Node{StableID: "n2", Tags: []string{"tag:server"}}, UserProfile: &tailcfg.UserProfile{LoginName: "tagged-devices"}},
			auth.Peer{NodeID: "n2", User: "tagged-devices", Tagged: true}},
		{&apitype.WhoIsResponse{}, auth.Peer{}}, // 빈 응답 → 허용되지 않는 빈 신원
	}
	for _, c := range cases {
		if got := peerFrom(c.in); got != c.want {
			t.Errorf("%+v, %+v여야 함", got, c.want)
		}
	}
}

func TestIsLocal(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("100.64.0.9")}
	for addr, want := range map[string]bool{
		"100.64.0.9:443":        true,  // 커넥터 tsnet 주소
		"127.0.0.1:5000":        true,  // 이 맥 인터페이스(lo0)
		"[::ffff:127.0.0.1]:80": true,  // IPv4-mapped
		"100.64.0.7:5000":       false, // 다른 tailnet 기기
		"garbage":               true,  // 모르면 거절 쪽
	} {
		if got := isLocal(addr, own); got != want {
			t.Errorf("isLocal(%s) = %v", addr, got)
		}
	}
}

func TestOwner(t *testing.T) {
	users := map[tailcfg.UserID]tailcfg.UserProfile{7: {LoginName: "me@github"}}
	tags := views.SliceOf([]string{"tag:antee"})
	for name, c := range map[string]struct {
		self *ipnstate.PeerStatus
		want string
	}{
		"사용자 노드":  {&ipnstate.PeerStatus{UserID: 7}, "me@github"},
		"태그 노드":   {&ipnstate.PeerStatus{UserID: 7, Tags: &tags}, ""},
		"Self 없음": {nil, ""},
		"모르는 사용자": {&ipnstate.PeerStatus{UserID: 8}, ""},
	} {
		got := strings.Join(owner(&ipnstate.Status{Self: c.self, User: users}), ",")
		if got != c.want {
			t.Errorf("%s: %q, %q여야 함", name, got, c.want)
		}
	}
}

// 실행 중인 커넥터(소켓)에서 토큰을 받아 QR과 링크를 출력한다.
func TestPairCommand(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "antee") // macOS 소켓 경로 104바이트 제한: t.TempDir()은 길다
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := sockPath(dir)
	os.MkdirAll(filepath.Dir(sock), 0o755)
	os.WriteFile(sock, nil, 0o600) // 지난 실행이 남긴 파일
	ln, err := listenPairing(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	if st, _ := os.Stat(sock); st.Mode().Perm() != 0o600 {
		t.Errorf("소켓 권한 %v", st.Mode())
	}
	if st, _ := os.Stat(filepath.Dir(sock)); st.Mode().Perm() != 0o700 {
		t.Errorf("소켓 폴더 권한 %v(이미 있던 0755도 0700으로)", st.Mode())
	}
	go servePairing(ln, func() string { return pairURL("antee.tail1234.ts.net", "tok") })

	var out bytes.Buffer
	if err := pairCmd(sock, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	link := lines[len(lines)-1]
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "antee" || u.Query().Get("host") != "antee.tail1234.ts.net" || u.Query().Get("token") != "tok" {
		t.Errorf("링크 %q", link)
	}
	qr := lines[1 : len(lines)-1]
	width := len([]rune(qr[0]))
	for _, l := range qr {
		if len([]rune(l)) != width || strings.Trim(l, "█▀▄ ") != "" {
			t.Fatalf("QR 줄 모양 이상: %q", l)
		}
	}
	if len(qr) != (width+1)/2 { // 정사각형: 한 줄에 두 행
		t.Errorf("QR %d줄, 너비 %d", len(qr), width)
	}
	if err := pairCmd(filepath.Join(dir, "none.sock"), &out); err == nil {
		t.Error("커넥터 없이 성공함")
	}
}

func TestWhoIsErr(t *testing.T) {
	if err := whoIsErr(fmt.Errorf("whois: %w", local.ErrPeerNotFound)); !errors.Is(err, server.ErrForbidden) {
		t.Errorf("모르는 노드 = %v, ErrForbidden(403)이어야 함", err)
	}
	if err := whoIsErr(errors.New("connection refused")); errors.Is(err, server.ErrForbidden) {
		t.Errorf("tsnet 장애 = %v, 일시 장애(503)여야 함", err)
	}
}

func TestCheckTSEnvRejectsKeys(t *testing.T) {
	for _, k := range tsEnv {
		t.Setenv(k, "") // 테스트가 끝나면 원래 값으로 복원되게 등록한 뒤 지운다
		os.Unsetenv(k)
	}
	if err := checkTSEnv(); err != nil {
		t.Fatalf("변수 없음: %v", err)
	}
	for _, k := range tsEnv {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, "x")
			if err := checkTSEnv(); err == nil || !strings.Contains(err.Error(), k) {
				t.Errorf("%s 설정 시 거부해야 함: %v", k, err)
			}
			if strings.Contains(fmt.Sprint(checkTSEnv()), "=x") {
				t.Error("에러에 값이 들어가면 안 됨")
			}
		})
	}
}
