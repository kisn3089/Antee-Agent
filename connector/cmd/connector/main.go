// connector는 맥미니 에이전트 계정에 상주하는 Antee 커넥터 데몬이다.
// 지금(P0)은 설정·문구 표를 읽고 검증한 뒤 에이전트 도구 목록을 점검하고 종료 신호를 기다린다.
// 전송 계층(connector/server)은 아직 포트에 연결하지 않았다. 상대를 확인할 tsnet WhoIs가 생길 때 함께 연다.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/summary"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log); err != nil {
		log.Error("시작 실패", "err", err)
		os.Exit(1)
	}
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
	// 키·주소 검사는 모두 끝낸 뒤 점검을 띄운다. 하나라도 틀리면 아무것도 시작하지 않고 실패한다.
	clients := map[string]toolLister{}
	for _, a := range cfg.Agents {
		key, err := readKey(home, a.APIKeyFile)
		if err != nil {
			return err
		}
		c, err := hermes.NewClient(a.BaseURL, key, nil)
		if err != nil {
			return err
		}
		clients[a.ID] = c
	}
	// 도구 점검은 이벤트 처리 경로 밖, 백그라운드에서 한다. 종료할 때는 ctx 취소로 요청을 끊고 끝나길 기다린다.
	var wg sync.WaitGroup
	for id, c := range clients {
		wg.Go(func() { checkPhrases(ctx, log.With("agent", id), c, table) })
	}
	log.Info("커넥터 시작", "home", home, "agents", len(clients))
	<-ctx.Done()
	wg.Wait()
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
