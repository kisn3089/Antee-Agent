// connector는 맥미니 에이전트 계정에 상주하는 Antee 커넥터 데몬이다.
// 설정·문구 표·키를 검증하고, tsnet으로 tailnet에 노드로 참가해 HTTPS :443에서 앱 전송(connector/server)을 연다.
// 상대는 매 요청 WhoIs + 페어링한 기기 목록으로 확인한다(connector/auth).
//
//	connector        데몬 실행
//	connector daemon 데몬 실행, 로그는 설정 폴더 connector.log로(맥 앱 LaunchAgent용, ADR-028)
//	connector pair   실행 중인 커넥터에서 페어링 QR 받기(10분·1회용)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/agent"
	"antee/connector/auth"
	"antee/connector/protocol"
	"antee/connector/server"
	"antee/connector/session"
	"antee/connector/soul"
	"antee/connector/store/sqlite"
	"antee/connector/summary"
)

// version은 welcome의 connectorVersion이다. 배포 빌드에서 -ldflags "-X main.version=..."으로 바꾼다.
var version = "dev"

const (
	hubBytes        = 8 << 20                         // 재연결 때 이어 보낼 최근 이벤트 보관량
	maxFile         = 1 << 30                         // 파일 하나의 상한
	sharedFolder    = "/Users/Shared/antee-workspace" // 기본 허용 폴더(AGENTS.md)
	shutdownTimeout = 5 * time.Second                 // + session의 실행 시작 상한 10초 = 종료 예산 15초 < launchd 기본 ExitTimeOut 20초
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "daemon" {
		if err := logToFile(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	} else if len(os.Args) > 1 {
		if err := command(os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log); err != nil {
		log.Error("시작 실패", "err", err)
		os.Exit(1)
	}
}

func command(args []string) error {
	if len(args) != 1 || args[0] != "pair" {
		return errors.New("사용법: connector [daemon|pair]")
	}
	home, err := anteeHome()
	if err != nil {
		return err
	}
	return pairCmd(sockPath(home), os.Stdout)
}

// logFile은 daemon 모드 로그다. launchd plist는 ~를 펼치지 않아 StandardErrorPath로 설정 폴더를 가리킬 수 없어 커넥터가 직접 연다.
const logFile, maxLog = "connector.log", 1 << 20

// logToFile은 표준 에러(fd 2)를 설정 폴더의 connector.log(0600)로 돌린다. fd째 바꾸므로 slog·로그인 주소 출력·panic이 모두 들어간다.
// 1MB를 넘으면 시작할 때 비운다(launchd가 실패한 커넥터를 다시 띄울 때마다 쌓이지 않게).
func logToFile() error {
	home, err := anteeHome()
	if err != nil {
		return err
	}
	f, err := openLog(home)
	if err != nil {
		return err
	}
	return syscall.Dup2(int(f.Fd()), 2)
}

// shortcut: 수신함 잠금 전에 열어서, 이미 도는 커넥터가 있을 때 두 번째 실행이 1MB 넘은 로그를 비울 수 있다.
// 설정 오류도 로그에 남기려고 잠금 전에 연다. 로그를 잃는 일이 문제가 되면 잠금 뒤에 비우도록 옮긴다.
func openLog(home string) (*os.File, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(home, logFile)
	flag := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if st, err := os.Stat(path); err == nil && st.Size() > maxLog {
		flag |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flag, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil { // 이미 있던 파일도(로그인 주소가 들어간다)
		f.Close()
		return nil, err
	}
	return f, nil
}

func run(ctx context.Context, log *slog.Logger) error {
	home, err := anteeHome()
	if err != nil {
		return err
	}
	cfg, err := loadConfig(home)
	if err != nil {
		return err
	}
	table, err := summary.Load(home) // 설정 폴더의 tool-phrases.json, 없으면 내장 표. 틀리면 시작 실패
	if err != nil {
		return err
	}
	// 키·주소 검사는 모두 끝낸 뒤 무엇이든 띄운다. 하나라도 틀리면 아무것도 시작하지 않고 실패한다.
	clients := map[string]*hermes.Client{}
	bins := map[string]string{}
	for _, a := range cfg.Agents {
		key, err := readKey(home, a.APIKeyFile)
		if err != nil {
			return err
		}
		if bins[a.ID], err = hermesBin(a.HermesBin); err != nil {
			return err
		}
		c, err := hermes.NewClient(a.BaseURL, key, nil)
		if err != nil {
			return err
		}
		clients[a.ID] = c
	}
	if ctx.Err() != nil {
		return nil // 준비 중에 종료 신호
	}
	// runCtx는 이 실행의 수명이다. 어느 길로 돌아가든 Wait들 전에 취소되도록 cancelRun을 Wait보다 늦게 defer한다(defer는 거꾸로 돈다).
	runCtx, cancelRun := context.WithCancel(ctx)
	// 도구 점검은 이벤트 처리 경로 밖, 백그라운드에서 한다. 종료할 때는 ctx 취소로 요청을 끊고 끝나길 기다린다.
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancelRun()
	for id, c := range clients {
		wg.Go(func() { checkPhrases(runCtx, log.With("agent", id), c, table) })
	}

	inbox, err := server.OpenInbox(filepath.Join(home, "inbox.jsonl")) // 잠금: 커넥터가 둘 뜨지 않게 가장 먼저
	if err != nil {
		return err
	}
	defer inbox.Close()
	if err := os.Chmod(home, 0o700); err != nil { // 예전에 넓게 만든 설정 폴더도: 대화 기록·노드 키가 있다
		return err
	}
	// 대화 저장소를 다른 구현으로 바꾸는 지점은 이 한 줄과 storage 설정이다(ADR-030). 수신함 잠금 뒤라 커넥터 하나만 연다.
	db, err := sqlite.Open(cfg.Storage.SQLitePath)
	if err != nil {
		return err
	}
	defer db.Close()
	// 로컬 소켓은 tailnet 로그인 전에 연다: 맥 앱이 여기서 로그인 주소를 받는다(ADR-028). inbox 잠금 뒤라 남은 소켓 파일을 지워도 안전하다.
	local := &localState{}
	sock, err := listenPairing(home)
	if err != nil {
		return err
	}
	defer sock.Close()
	go servePairing(sock, local)
	ts, lc, st, err := joinTailnet(runCtx, home, cfg.Node.Hostname, os.Stderr, local)
	if err != nil {
		if ctx.Err() != nil {
			return nil // 로그인을 기다리다 종료
		}
		return err
	}
	defer ts.Close()
	host := st.CertDomains[0]
	users := append(owner(st), cfg.Auth.AllowUsers...)
	if len(users) == 0 {
		log.Warn("허용 사용자가 없어 아무 기기도 페어링할 수 없음: 태그 노드면 auth.allow_users를 적을 것")
	}
	gate, err := auth.Open(filepath.Join(home, "devices.json"), users, resolver(lc, st.TailscaleIPs), time.Now)
	if err != nil {
		return err
	}

	hHome, err := hermesHome()
	if err != nil {
		return err
	}
	steps, err := soul.Load(home) // 설정 폴더의 soul-steps.json이 있으면 그것(질문 문구 바꾸기), 없으면 내장
	if err != nil {
		return err
	}
	hub := server.NewHub(hubBytes)
	drivers := map[string]agent.Driver{}
	var hds []*hermes.Driver
	agents := []protocol.Agent{}
	for _, a := range cfg.Agents {
		hd := hermes.NewDriver(a.ID, clients[a.ID], table, time.Now)
		hd.Bin = bins[a.ID]
		hd.Profile, hd.SoulModel = a.HermesProfile, a.SoulModel
		path, err := hermes.SoulPath(hHome, a.HermesProfile)
		if err != nil {
			return err
		}
		hd.Soul = agent.SoulFile{Path: path, BackupDir: filepath.Join(home, "backup", "soul"), IsDefault: hermes.IsDefaultSoul, Now: time.Now}
		drivers[a.ID], hds = hd, append(hds, hd)
		agents = append(agents, protocol.Agent{ID: a.ID, Kind: a.Kind})
	}
	mgr := session.New(runCtx, hub, db, drivers, log, filepath.Join(home, "halted.json"))
	for _, hd := range hds {
		hd.Breach = mgr.Halt // Pump가 돌기 전(서버를 열기 전)에 단다
	}
	defer mgr.Wait()
	defer cancelRun()
	souls := session.NewSoul(mgr, agents, steps, &soul.AccessLog{Path: filepath.Join(home, "access.jsonl")})
	handlers, queries := mgr.Handlers(), mgr.Queries()
	maps.Copy(handlers, souls.Handlers())
	maps.Copy(queries, souls.Queries())
	files, err := os.OpenRoot(sharedFolder)
	if err != nil {
		log.Warn("공유 작업 폴더를 열지 못해 파일 전송을 끔", "dir", sharedFolder, "err", err)
		files = nil
	} else {
		defer files.Close()
	}
	h, err := server.New(server.Config{
		Identify: gate.Identify, Hub: hub, Inbox: inbox, Handlers: handlers, Queries: queries, Files: files, MaxFile: maxFile, Log: log,
		Snapshot: func(ctx context.Context) []any { return append(souls.Snapshot(), mgr.Snapshot(ctx)) },
		Agents:   souls.Agents, Volatile: souls.Volatile(),
		Welcome: protocol.Welcome{ConnectorVersion: version, AGUI: protocol.AGUIVersion, Status: protocol.StatusVersion},
		Pair:    gate, Hosts: []string{host},
	})
	if err != nil {
		return err
	}
	// 인증서는 tsnet이 MagicDNS 이름으로 받는다. ListenTLS는 안에서 Up(Background)을 다시 부르지만 이미 올라와 있어 바로 돌아온다.
	ln, err := ts.ListenTLS("tcp", ":443")
	if err != nil {
		return err
	}
	local.setRunning(host, func() string { return pairURL(host, gate.Issue()) }, gate.Count)

	hs := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		// 요청 ctx가 커넥터 수명을 따르게 한다: 종료 신호에 열린 SSE가 끝나 Shutdown이 막히지 않는다.
		BaseContext: func(net.Listener) context.Context { return runCtx },
	}
	served := make(chan error, 1)
	go func() { served <- hs.Serve(ln) }()
	log.Info("커넥터 시작", "url", "https://"+host, "agents", len(agents))

	select {
	case <-runCtx.Done():
	case err := <-served:
		return err // 리스너가 죽음. defer들이 ctx 취소 → 정리
	}
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	// 순서: HTTP를 먼저 멈춰 새 프레임을 받지 않게 한 뒤 defer로 mgr.Wait → 소켓·노드·inbox 닫기.
	// Shutdown은 처리 중인 요청이 끝나길 기다리지만, 시간을 넘겨 Close로 끊으면 처리기는 계속 돈다. 그래도 mgr.Wait가
	// 진행 중인 run.start(실행 시작 요청, 상한 10초)를 기다리고 그 뒤 온 것은 거절해 새 Pump가 생기지 않는다.
	// 연결이 끊겨 2xx를 못 받은 프레임은 앱이 오프라인 큐에서 같은 id로 다시 보낸다(유실 없음, 멱등).
	if err := hs.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Warn("HTTP 종료가 늦어 연결을 끊음", "err", err)
		hs.Close()
	}
	return nil
}

// toolLister는 도구 목록을 줄 수 있는 어댑터 클라이언트다. 목록이 없는 에이전트도 있을 수 있어 agent.Adapter 계약에 넣지 않는다.
type toolLister interface {
	Tools(ctx context.Context) ([]string, error)
}

// toolsTimeout은 시작 시 도구 목록 요청을 기다리는 최대 시간이다.
const toolsTimeout = 30 * time.Second

// checkPhrases는 에이전트의 실제 도구 목록에서 문구 표에 없는 이름을 찾아 경고한다.
// Hermes가 아직 안 떠 있을 수 있어 실패해도 시작은 막지 않는다.
func checkPhrases(ctx context.Context, log *slog.Logger, c toolLister, t *summary.Table) {
	ctx, cancel := context.WithTimeout(ctx, toolsTimeout)
	defer cancel()
	tools, err := c.Tools(ctx)
	if err != nil {
		log.Warn("도구 목록을 못 받아 문구 표를 점검하지 못함", "err", err)
		return
	}
	if miss := summary.Missing(t, tools); len(miss) > 0 {
		log.Warn("문구 표에 없는 도구(기본 문구로 표시됨)", "tools", miss)
		return
	}
	log.Info("문구 표 점검 통과", "tools", len(tools))
}
