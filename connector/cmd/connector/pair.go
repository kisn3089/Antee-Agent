package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rsc.io/qr"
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

// servePairing은 연결마다 새 페어링 URL 한 줄을 주고 닫는다. ln을 닫으면 끝난다.
func servePairing(ln net.Listener, issue func() string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprintln(c, issue())
		c.Close()
	}
}

// pairCmd는 `connector pair`다: 실행 중인 커넥터에서 토큰을 받아 QR과 문자열로 보여 준다.
func pairCmd(sock string, w io.Writer) error {
	c, err := net.DialTimeout("unix", sock, 3*time.Second)
	if err != nil {
		return fmt.Errorf("커넥터에 연결하지 못함(실행 중인가?): %w", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(c, 4<<10)).ReadString('\n')
	if err != nil {
		return fmt.Errorf("페어링 토큰을 받지 못함: %w", err)
	}
	link := strings.TrimSpace(line)
	fmt.Fprintln(w, "Antee 앱에서 이 QR을 찍으세요(10분 안에, 한 번만 쓸 수 있음):")
	if err := printQR(w, link); err != nil {
		return err
	}
	fmt.Fprintln(w, link)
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
