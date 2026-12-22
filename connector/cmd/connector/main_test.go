package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"antee/connector/adapters/hermes"
	"antee/connector/adapters/hermes/hermestest"
	"antee/connector/summary"
)

func write(t *testing.T, path, body string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil { // umask 영향 없이 정확한 권한으로
		t.Fatal(err)
	}
}

func agentJSON(baseURL string) string { return agentBinJSON(baseURL, "/usr/bin/true") }

func agentBinJSON(baseURL, bin string) string {
	return fmt.Sprintf(`{"agents":[{"id":"hermes","kind":"hermes","base_url":%q,"api_key_file":"secrets/hermes.key","hermes_bin":%q}]}`, baseURL, bin)
}

func TestLoadConfig(t *testing.T) {
	ok := agentJSON("http://127.0.0.1:8642")
	for name, tc := range map[string]struct {
		body, err string
	}{
		"정상":        {ok, ""},
		"모르는 키":     {`{"agents":[],"nod":{}}`, "unknown field"},
		"뒤에 데이터":    {ok + `{}`, "뒤에 데이터"},
		"agents 없음": {`{}`, "agents가 비었음"},
		"모르는 kind":  {`{"agents":[{"id":"a","kind":"openai","base_url":"x","api_key_file":"k"}]}`, "모르는 kind"},
		"id 중복": {`{"agents":[{"id":"a","kind":"hermes","base_url":"x","api_key_file":"k"},` +
			`{"id":"a","kind":"hermes","base_url":"x","api_key_file":"k"}]}`, "중복"},
		"키 파일 없음":       {`{"agents":[{"id":"a","kind":"hermes","base_url":"x"}]}`, "api_key_file"},
		"노드·허용 사용자":     {`{"node":{"hostname":"mini-1"},"auth":{"allow_users":["me@github"]},` + ok[1:], ""},
		"틀린 hostname":   {`{"node":{"hostname":"Mini.local"},` + ok[1:], "node.hostname"},
		"빈 허용 사용자":      {`{"auth":{"allow_users":[" "]},` + ok[1:], "allow_users"},
		"저장소 경로":        {`{"storage":{"sqlite_path":"data/connector.db"},` + ok[1:], ""},
		"저장소 ~ 경로":      {`{"storage":{"sqlite_path":"~/connector.db"},` + ok[1:], "sqlite_path"},
		"상대 hermes_bin": {agentBinJSON("x", "bin/hermes"), "hermes_bin"},
		"SOUL 프로필·모델":   {`{"agents":[{"id":"a","kind":"hermes","base_url":"x","api_key_file":"k","hermes_profile":"work","soul_model":"gpt-6-luna"}]}`, ""},
		"프로필 경로 탈출":     {`{"agents":[{"id":"a","kind":"hermes","base_url":"x","api_key_file":"k","hermes_profile":"../x"}]}`, "hermes_profile"},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			write(t, filepath.Join(home, configFile), tc.body, 0o600)
			_, err := loadConfig(home)
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Fatalf("err = %v, want %q", err, tc.err)
			}
		})
	}
}

func TestStoragePath(t *testing.T) {
	home := t.TempDir()
	for in, want := range map[string]string{"": home + "/connector.db", "data/c.db": home + "/data/c.db", "/abs/c.db": "/abs/c.db"} {
		write(t, filepath.Join(home, configFile), fmt.Sprintf(`{"storage":{"sqlite_path":%q},`, in)+agentJSON("x")[1:], 0o600)
		c, err := loadConfig(home)
		if err != nil || c.Storage.SQLitePath != want {
			t.Errorf("%q → %+v, %v", in, c, err)
		}
	}
}

func TestReadKey(t *testing.T) {
	const secret = "fake-hermes-key-for-test" // 64자리 hex 비밀값 검사에 걸리지 않게 hex가 아닌 값
	home := t.TempDir()
	write(t, filepath.Join(home, "secrets/hermes.key"), secret+"\n", 0o600)
	if k, err := readKey(home, "secrets/hermes.key"); err != nil || k != secret {
		t.Fatalf("상대 경로 0600: %q, %v", k, err)
	}
	abs := filepath.Join(home, "open.key")
	write(t, abs, secret, 0o644)
	_, err := readKey(home, abs)
	if err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("0644가 통과함: %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("에러 메시지에 키가 들어감")
	}
	write(t, filepath.Join(home, "empty.key"), " \n", 0o600)
	if _, err := readKey(home, "empty.key"); err == nil {
		t.Fatal("빈 키가 통과함")
	}
	if _, err := readKey(home, "secrets"); err == nil {
		t.Fatal("폴더가 키 파일로 통과함")
	}
	if _, err := readKey(home, "~/.antee/secrets/hermes.key"); err == nil || !strings.Contains(err.Error(), "~") {
		t.Fatalf("~ 경로가 상대 경로로 처리됨: %v", err)
	}
}

func TestCheckPhrases(t *testing.T) {
	srv := hermestest.NewServer(t, "../../adapters/hermes/testdata", "run-basic")
	c, err := hermes.NewClient(srv.URL, hermestest.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	small, err := summary.Parse([]byte(`{"fallback":{"progress":"도구 실행 중...","approval":"도구 실행"},` +
		`"rules":[{"tool":"terminal","progress":"명령어 실행 중...","approval":"명령어 실행"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		table      *summary.Table
		want, deny string
	}{
		"내장 표는 통과": {summary.Default(), "점검 통과", "level=WARN"},
		"빠진 도구 경고": {small, "web_search", "점검 통과"},
		"빈 목록은 실패": {nil, "점검하지 못함", "점검 통과"},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			var lister toolLister = c
			if tc.table == nil {
				lister, tc.table = emptyLister{}, summary.Default()
			}
			checkPhrases(t.Context(), slog.New(slog.NewTextHandler(&buf, nil)), lister, tc.table)
			if !strings.Contains(buf.String(), tc.want) || strings.Contains(buf.String(), tc.deny) {
				t.Fatalf("로그 = %s", buf.String())
			}
		})
	}
}

// 시작 경로 전체: 설정·문구 표·키를 읽고, 종료 신호(ctx 취소)에 백그라운드 점검까지 정리하고 돌아온다.
func TestRun(t *testing.T) {
	srv := hermestest.NewServer(t, "../../adapters/hermes/testdata", "run-basic")
	home := t.TempDir()
	t.Setenv("ANTEE_HOME", home)
	write(t, filepath.Join(home, configFile), agentJSON(srv.URL), 0o600)
	log := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	write(t, filepath.Join(home, "secrets/hermes.key"), hermestest.Key, 0o644)
	if err := run(ctx, log); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("0644 키로 시작함: %v", err)
	}
	write(t, filepath.Join(home, summary.FileName), `{"fallback":{}}`, 0o600)
	if err := run(ctx, log); err == nil || !strings.Contains(err.Error(), summary.FileName) {
		t.Fatalf("틀린 문구 표로 시작함: %v", err)
	}
	if err := os.Remove(filepath.Join(home, summary.FileName)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, "secrets/hermes.key"), hermestest.Key, 0o600)
	write(t, filepath.Join(home, configFile), agentBinJSON(srv.URL, filepath.Join(home, "no-hermes")), 0o600)
	if err := run(ctx, log); err == nil || !strings.Contains(err.Error(), "hermes_bin") {
		t.Fatalf("hermes CLI 없이 시작함(킬 스위치가 망가짐): %v", err)
	}
	write(t, filepath.Join(home, configFile), agentJSON(srv.URL), 0o600)
	if err := run(ctx, log); err != nil {
		t.Fatal(err)
	}
}

// emptyLister는 형식이 바뀐 응답처럼 빈 목록을 받은 경우다(hermes.Client.Tools는 이때 에러를 낸다).
type emptyLister struct{}

func (emptyLister) Tools(context.Context) ([]string, error) {
	return nil, errors.New("hermes: 도구 목록이 비었음")
}
