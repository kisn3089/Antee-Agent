package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/types/logger"

	"antee/connector/auth"
)

// joinTailnet은 커넥터를 tailnet 노드로 띄운다(별도 tailscaled 없이, 상태는 설정 폴더의 tsnet/).
// 처음이면 로그인 URL을 링크와 QR로 w에 보여 주고, 로그인될 때까지(또는 ctx 취소까지) 기다린다.
// 실행 중에 로그인이 풀려도(노드 키 만료) 다시 보여 주도록 URL 감시는 ctx가 끝날 때까지 계속한다.
func joinTailnet(ctx context.Context, home, hostname string, w io.Writer) (*tsnet.Server, *local.Client, *ipnstate.Status, error) {
	dir := filepath.Join(home, "tsnet")
	if err := os.MkdirAll(dir, 0o700); err != nil { // 노드 키가 들어 있다
		return nil, nil, nil, err
	}
	ts := &tsnet.Server{Hostname: hostname, Dir: dir, Logf: logger.Discard, UserLogf: logger.Discard}
	lc, err := ts.LocalClient() // 노드 시작
	if err != nil {
		return nil, nil, nil, err
	}
	go showAuthURL(ctx, lc, w)
	st, err := ts.Up(ctx)
	if err != nil {
		ts.Close()
		return nil, nil, nil, err
	}
	if len(st.CertDomains) == 0 {
		ts.Close()
		return nil, nil, nil, errors.New("tailnet HTTPS 인증서를 쓸 수 없음: Tailscale 관리 콘솔 DNS 설정에서 MagicDNS와 HTTPS Certificates를 켤 것")
	}
	return ts, lc, st, nil
}

// showAuthURL은 로그인이 필요한 동안 인증 URL이 바뀔 때마다 링크와 QR을 보여 준다(폰으로 찍어 로그인).
func showAuthURL(ctx context.Context, lc *local.Client, w io.Writer) {
	var last string
	for {
		if st, err := lc.Status(ctx); err == nil && st.AuthURL != "" && st.AuthURL != last {
			last = st.AuthURL
			fmt.Fprintf(w, "\ntailnet 로그인이 필요합니다. 이 링크를 열거나 QR을 폰으로 찍으세요:\n%s\n", last)
			printQR(w, last)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

// owner는 커넥터 노드를 로그인한 사용자의 로그인 이름이다. 태그 노드(인증 키로 태그를 붙여 띄움)면 없다.
func owner(st *ipnstate.Status) []string {
	if st.Self == nil || st.Self.Tags != nil && st.Self.Tags.Len() > 0 {
		return nil
	}
	if u, ok := st.User[st.Self.UserID]; ok && u.LoginName != "" {
		return []string{u.LoginName}
	}
	return nil
}

// resolver는 tsnet WhoIs를 auth.Resolver로 감싼다. own은 커넥터 tsnet 노드의 주소다.
func resolver(lc *local.Client, own []netip.Addr) auth.Resolver {
	return func(ctx context.Context, addr string) (auth.Peer, error) {
		w, err := lc.WhoIs(ctx, addr)
		if err != nil {
			return auth.Peer{}, err
		}
		p := peerFrom(w)
		p.Local = isLocal(addr, own)
		return p, nil
	}
}

// isLocal은 요청이 커넥터가 도는 맥 자신(커넥터 tsnet 주소, 또는 이 맥 인터페이스 주소: 호스트 Tailscale 포함)에서 왔는가다.
// 에이전트는 같은 맥·같은 계정에서 돌아 페어링 소켓과 devices.json에 닿으므로, 이 맥에서 온 요청은 기기로 받지 않는다.
// 판단할 수 없으면 true(거절 쪽).
func isLocal(remote string, own []netip.Addr) bool {
	ap, err := netip.ParseAddrPort(remote)
	if err != nil {
		return true
	}
	ip := ap.Addr().Unmap()
	if slices.Contains(own, ip) {
		return true
	}
	addrs, err := net.InterfaceAddrs() // 주소가 바뀔 수 있어(DHCP) 매번 본다
	if err != nil {
		return true
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Unmap() == ip {
			return true
		}
	}
	return false
}

func peerFrom(w *apitype.WhoIsResponse) auth.Peer {
	var p auth.Peer
	if w.Node != nil {
		p.NodeID, p.Name, p.Tagged = string(w.Node.StableID), w.Node.ComputedName, w.Node.IsTagged()
	}
	if w.UserProfile != nil {
		p.User = w.UserProfile.LoginName
	}
	return p
}
