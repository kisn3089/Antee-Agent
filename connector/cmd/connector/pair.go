package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"
	"tailscale.com/ipn"

	"antee/connector/protocol"
)

// 페어링 소켓은 설정 폴더의 run/(0700) 안에 둔다. 소켓을 만든 직후 chmod 전 잠깐 umask 권한이어도 폴더가 다른 사용자를 막는다.
// 같은 macOS 계정(에이전트 포함)은 연결할 수 있다: 그래서 페어링 요청은 커넥터가 도는 맥 자신에서 오면 거절한다(auth.Peer.Local).
const sockDir, sockFile = "run", "connector.sock"

func sockPath(home string) string { return filepath.Join(home, sockDir, sockFile) }

// pairURL은 페어링 QR 내용이다. 커넥터 MagicDNS 이름과 1회용 토큰뿐이다(Hermes 키·장기 비밀은 넣지 않음, ADR-017).
func pairURL(host, token string) string {
	return "antee://pair?" + url.Values{"host": {host}, "token": {token}}.Encode()
}

// listenPairing은 페어링 소켓을 연다. 남은 소켓 파일은 지운다: 커넥터가 둘 뜨는 일은 inbox 잠금이 먼저 막는다.
func listenPairing(home string) (net.Listener, error) {
	dir := filepath.Join(home, sockDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil { // 이미 있던 폴더도
		return nil, err
	}
	path := sockPath(home)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// 로컬 소켓 요청은 명령 한 줄(state|pair), 응답은 protocol.LocalReply JSON 한 줄이다(proto/schema/local.schema.json).
// `connector pair`와 맥 앱 서버 화면(ADR-028)이 쓴다. 응답의 비밀은 pair일 때의 1회용 토큰뿐이다(Hermes 키·노드 키는 넣지 않음).

// localState는 소켓이 답할 커넥터 상태다. 소켓은 tailnet 로그인 전부터 열려 있어(앱이 로그인 주소를 받아야 함) 단계마다 채운다.
// 여러 고루틴(로그인 감시·소켓 처리)이 읽고 써서 mutex로 지킨다.
type localState struct {
	mu      sync.Mutex
	backend string // tsnet BackendState(NeedsLogin·NeedsMachineAuth·Running …)
	authURL string
	host    string
	issue   func() string // running 뒤에만 있다
	devices func() int
}

func (s *localState) setTailnet(backend, authURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.backend, s.authURL = backend, authURL
}

func (s *localState) setRunning(host string, issue func() string, devices func() int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.host, s.issue, s.devices = host, issue, devices
}

func (s *localState) reply(cmd string) protocol.LocalReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r protocol.LocalReply
	switch {
	case s.authURL != "": // 실행 중에 노드 키가 만료돼도 다시 로그인 주소를 보인다
		r = protocol.LocalReply{State: protocol.LocalStateNeedsLogin, AuthURL: s.authURL}
	case s.backend == ipn.NeedsMachineAuth.String():
		r = protocol.LocalReply{State: protocol.LocalStateNeedsMachineAuth}
	case s.issue != nil && s.backend == ipn.Running.String():
		r = protocol.LocalReply{State: protocol.LocalStateRunning, Host: s.host, Devices: int64(s.devices())}
	default:
		r = protocol.LocalReply{State: protocol.LocalStateStarting}
	}
	switch cmd {
	case "state":
	case "pair":
		if r.State == protocol.LocalStateRunning {
			r.Link = s.issue()
		} else {
			r.Error = "커넥터가 아직 tailnet에 연결되지 않음"
		}
	default: // 오류 응답에도 현재 단계는 넣는다(state는 스키마 enum 필수)
		r = protocol.LocalReply{State: r.State, Error: "모르는 요청"}
	}
	return r
}

// servePairing은 연결마다 요청 한 줄을 읽고 응답 한 줄을 주고 닫는다. ln을 닫으면 끝난다.
// 연결마다 고루틴으로 처리한다: 아무것도 보내지 않는 연결 하나가 다른 요청(앱의 2초 상태 조회)을 막지 않게.
func servePairing(ln net.Listener, st *localState) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go serveLocal(c, st)
	}
}

func serveLocal(c net.Conn, st *localState) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(time.Second)) // 요청은 짧은 한 줄이라 오래 기다리지 않는다
	line, _ := bufio.NewReader(io.LimitReader(c, 64)).ReadString('\n')
	c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	json.NewEncoder(c).Encode(st.reply(strings.TrimSpace(line)))
}

// askLocal은 실행 중인 커넥터 소켓에 요청 한 줄을 보내고 응답을 읽는다.
func askLocal(sock, cmd string) (protocol.LocalReply, error) {
	var r protocol.LocalReply
	c, err := net.DialTimeout("unix", sock, 3*time.Second)
	if err != nil {
		return r, fmt.Errorf("커넥터에 연결하지 못함(실행 중인가?): %w", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintln(c, cmd); err != nil {
		return r, err
	}
	if err := json.NewDecoder(io.LimitReader(c, 4<<10)).Decode(&r); err != nil {
		return r, fmt.Errorf("커넥터 응답을 읽지 못함: %w", err)
	}
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}

// pairCmd는 `connector pair`다: 실행 중인 커넥터에서 토큰을 받아 QR과 문자열로 보여 준다.
func pairCmd(sock string, w io.Writer) error {
	r, err := askLocal(sock, "pair")
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "Antee 앱에서 이 QR을 찍으세요(10분 안에, 한 번만 쓸 수 있음):")
	if err := printQR(w, r.Link); err != nil {
		return err
	}
	fmt.Fprintln(w, r.Link)
	return nil
}

// printQR은 QR을 터미널 글자로 그린다. 두 행을 한 줄에(▀▄█) 담고, 둘레에 빈칸 2칸을 둔다.
// 어두운 배경 터미널 기준으로 밝은 칸을 글자로 칠한다(밝은 배경이면 반전되어 보이지만 대부분의 스캐너가 읽는다).
func printQR(w io.Writer, text string) error {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return err
	}
	const quiet = 2
	var b strings.Builder
	for y := -quiet; y < c.Size+quiet; y += 2 {
		for x := -quiet; x < c.Size+quiet; x++ {
			top, bottom := !c.Black(x, y), !c.Black(x, y+1) // 범위 밖은 Black=false → 밝음(빈 둘레)
			switch {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\n")
	}
	_, err = io.WriteString(w, b.String())
	return err
}
