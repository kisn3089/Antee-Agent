package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/views"

	"antee/connector/auth"
	"antee/connector/protocol"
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
	st := &localState{}
	go servePairing(ln, st)

	// 아무것도 보내지 않는 연결이 있어도 다른 요청은 바로 답한다(연결마다 고루틴).
	idle, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	start := time.Now()
	if r, err := askLocal(sock, "state"); err != nil || r.State != protocol.LocalStateStarting {
		t.Fatalf("상태 %+v, %v", r, err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("놀고 있는 연결 때문에 %v 기다림", d)
	}
	if r, err := askLocal(sock, "devices.json"); err == nil || r.State != protocol.LocalStateStarting {
		t.Errorf("모르는 요청 %+v, %v: 오류와 함께 현재 단계를 줘야 함", r, err)
	}

	// 로그인 전: 상태는 로그인 주소를 주고, 페어링 토큰은 내지 않는다.
	var out bytes.Buffer
	if err := pairCmd(sock, &out); err == nil || !strings.Contains(err.Error(), "tailnet") {
		t.Fatalf("로그인 전에 토큰을 냄: %v", err)
	}
	st.setTailnet("NeedsLogin", "https://login.tailscale.com/a/x")
	if r, err := askLocal(sock, "state"); err != nil || r.State != "needs-login" || r.AuthURL != "https://login.tailscale.com/a/x" || r.Link != "" {
		t.Fatalf("로그인 전 상태 %+v, %v", r, err)
	}
	st.setTailnet("Running", "")
	st.setRunning("antee.tail1234.ts.net", func() string { return pairURL("antee.tail1234.ts.net", "tok") }, func() int { return 2 })
	if r, err := askLocal(sock, "state"); err != nil || r != (protocol.LocalReply{State: "running", Host: "antee.tail1234.ts.net", Devices: 2}) {
		t.Fatalf("실행 중 상태 %+v, %v(state에는 토큰이 없어야 함)", r, err)
	}
	if _, err := askLocal(sock, "devices.json"); err == nil {
		t.Fatal("모르는 요청이 통과함")
	}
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

func TestLocalStateExpiredKey(t *testing.T) {
	st := &localState{}
	st.setTailnet("Running", "")
	st.setRunning("h", func() string { return "link" }, func() int { return 0 })
	st.setTailnet("NeedsLogin", "https://login.tailscale.com/a/y") // 실행 중 노드 키 만료
	if r := st.reply("pair"); r.State != "needs-login" || r.Link != "" || r.Error == "" {
		t.Errorf("만료 뒤 %+v", r)
	}
	st.setTailnet("NeedsMachineAuth", "")
	if r := st.reply("state"); r.State != "needs-machine-auth" {
		t.Errorf("기기 승인 대기 %+v", r)
	}
}

func TestOpenLog(t *testing.T) {
	home := filepath.Join(t.TempDir(), "antee")
	f, err := openLog(home)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	path := filepath.Join(home, logFile)
	os.Chmod(path, 0o644)
	os.WriteFile(path, bytes.Repeat([]byte("x"), maxLog+1), 0o644)
	if f, err = openLog(home); err != nil {
		t.Fatal(err)
	}
	f.WriteString("새 실행\n")
	f.Close()
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 || st.Size() != int64(len("새 실행\n")) {
		t.Errorf("로그 %v %d바이트: 0600으로 고치고 1MB 넘으면 비워야 함", st.Mode(), st.Size())
	}
	if st, _ := os.Stat(home); st.Mode().Perm() != 0o700 {
		t.Errorf("설정 폴더 %v", st.Mode())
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
