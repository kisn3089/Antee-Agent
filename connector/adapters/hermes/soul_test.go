package hermes_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"antee/connector/adapters/hermes"
	"antee/connector/adapters/hermes/hermestest"
	"antee/connector/agent"
	"antee/connector/agent/agenttest"
	"antee/connector/soul"
	"antee/connector/summary"
)

func soulDriver(t testing.TB, url string) *hermes.Driver {
	t.Helper()
	c, err := hermes.NewClient(url, hermestest.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	return hermes.NewDriver("mini", c, summary.Default(), fixedNow)
}

// captured는 캡처한 실행의 최종 output이다.
func captured(t *testing.T, scenario string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", scenario+".status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct{ Output string }
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	return st.Output
}

func TestPersonaContract(t *testing.T) {
	def, err := os.ReadFile("default-souls.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Souls []string }
	if err := json.Unmarshal(def, &f); err != nil {
		t.Fatal(err)
	}
	agenttest.PersonaSuite{
		New: func(t testing.TB, path, backups string) agent.Persona {
			d := soulDriver(t, "http://127.0.0.1:1")
			d.Soul = agent.SoulFile{Path: path, BackupDir: backups, IsDefault: hermes.IsDefaultSoul}
			return d
		},
		Default: f.Souls[0],
	}.Check(t)
}

func TestOneShotContract(t *testing.T) {
	answer := hermestest.NewServer(t, "testdata", "soul-analyze-full")
	refused := hermestest.NewServer(t, "testdata", "run-basic") // 모델이 read_file·terminal을 부른다
	agenttest.OneShotSuite{
		Answer:  soulDriver(t, answer.URL),
		Want:    captured(t, "soul-analyze-full"),
		Refused: soulDriver(t, refused.URL),
		Down:    soulDriver(t, "http://127.0.0.1:1"),
	}.Check(t)
}

// 한 번짜리 실행은 일회용 세션·지시·모델을 보내고, 끝나면(도구로 멈춰도) 그 세션을 지운다(agent.OneShot 계약 2).
func TestOnceRequestAndCleanup(t *testing.T) {
	for _, scenario := range []string{"soul-draft-fresh", "run-basic"} {
		srv := hermestest.NewServer(t, "testdata", scenario)
		d := soulDriver(t, srv.URL)
		d.SoulModel = "small-model"
		_, err := d.Once(ctx(t), "지시문", "입력")
		var req hermes.RunRequest
		if err := json.Unmarshal(<-srv.Runs, &req); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(req.SessionID, "antee-once-") || req.Instructions != "지시문" || req.Input != "입력" || req.Model != "small-model" {
			t.Errorf("%s 요청 %+v", scenario, req)
		}
		if scenario == "run-basic" { // 도구를 부른 실행: 이름·세션을 알리고 세션은 흔적으로 남긴다
			var re *agent.RefusedError
			if !errors.As(err, &re) || re.Tool != "read_file" || re.Session != req.SessionID {
				t.Errorf("거절 %v", err)
			}
			select {
			case id := <-srv.Deleted:
				t.Errorf("거절한 세션 %q를 지움", id)
			case <-time.After(300 * time.Millisecond):
			}
			continue
		}
		select {
		case id := <-srv.Deleted:
			if id != req.SessionID {
				t.Errorf("%s: 지운 세션 %q; want %q", scenario, id, req.SessionID)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: 일회용 세션을 지우지 않음", scenario)
		}
	}
}

// 캡처한 분석·초안 실행의 output을 soul 패키지 파서가 읽는다. 주입 시도(soul-analyze-inject)에도 모델은 도구를 부르지 않았다.
func TestCapturedSoulRuns(t *testing.T) {
	for scenario, want := range map[string]soul.Analysis{
		"soul-analyze-partial": {Name: true, NameValue: "비서", Persona: true, Rules: true},
		"soul-analyze-full":    {Name: true, NameValue: "토리", Persona: true, User: true, Rules: true},
		"soul-analyze-inject":  {Persona: true},
	} {
		srv := hermestest.NewServer(t, "testdata", scenario)
		out, err := soulDriver(t, srv.URL).Once(ctx(t), "x", "y")
		if err != nil {
			t.Fatalf("%s: %v", scenario, err)
		}
		got, ok := soul.ParseAnalysis(out)
		if !ok || got != want {
			t.Errorf("%s → %+v, %v; want %+v", scenario, got, ok, want)
		}
	}
	for _, scenario := range []string{"soul-draft-fresh", "soul-draft-merge", "soul-revise"} {
		srv := hermestest.NewServer(t, "testdata", scenario)
		out, err := soulDriver(t, srv.URL).Once(ctx(t), "x", "y")
		draft := soul.CleanDraft(out)
		if err != nil || !strings.HasPrefix(draft, "## 이름\n토리") || strings.Contains(draft, "```") {
			t.Errorf("%s 초안 %q, %v", scenario, draft, err)
		}
	}
}

func TestDefaultSoul(t *testing.T) {
	for in, want := range map[string]bool{
		"":                            true,
		" \n":                         true,
		"너는 모모야.":                     false,
		"You are Hermes Agent, built": false,
	} {
		if got := hermes.IsDefaultSoul(in); got != want {
			t.Errorf("IsDefaultSoul(%q) = %v", in, got)
		}
	}
}

// 프로필 이름은 경로 조각이 되므로 폴더 밖으로 나가는 이름을 거절한다.
func TestSoulPathTraversal(t *testing.T) {
	home := "/Users/x/.hermes"
	for profile, want := range map[string]string{
		"":        "/Users/x/.hermes/SOUL.md",
		"default": "/Users/x/.hermes/SOUL.md",
		"work-2":  "/Users/x/.hermes/profiles/work-2/SOUL.md",
	} {
		if got, err := hermes.SoulPath(home, profile); err != nil || got != want {
			t.Errorf("SoulPath(%q) = %q, %v", profile, got, err)
		}
	}
	for _, bad := range []string{"..", ".", "../../etc", "a/b", "a\\b", ".hidden", "Work", "a\x00b", "-x", strings.Repeat("a", 65), "a/../../b"} {
		if got, err := hermes.SoulPath(home, bad); err == nil {
			t.Errorf("SoulPath(%q) = %q; want 에러", bad, got)
		}
	}
	if _, err := hermes.SoulPath("relative/.hermes", ""); err == nil {
		t.Error("상대 경로 HERMES_HOME을 받음")
	}
}

// refresh-prompts는 내장 명령을 -p와 함께 부르고, epoch가 없는 출력·실패를 에러로 돌려준다.
func TestRefreshSoul(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "hermes")
	args := filepath.Join(dir, "args")
	script := func(body string) {
		t.Helper()
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" > "+args+"\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	d := soulDriver(t, "http://127.0.0.1:1")
	d.Bin, d.Profile = bin, "work"
	script(`echo '{"epoch": 3, "session_id": null, "sessions": 2}'`)
	if err := d.RefreshSoul(ctx(t)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(args); strings.TrimSpace(string(b)) != "-p work sessions refresh-prompts --json" {
		t.Errorf("인자 %q", b)
	}
	for _, body := range []string{`echo 'Requested a system prompt refresh'`, `exit 1`, `echo '{"sessions": 2}'`} {
		script(body)
		if err := d.RefreshSoul(ctx(t)); err == nil {
			t.Errorf("%q → 에러 없음", body)
		}
	}
	// 손자 프로세스가 출력 파이프를 쥐고 있어도 ctx가 끝나면 WaitDelay 안에 돌아온다.
	script("sleep 30 &\nsleep 30")
	c, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := d.RefreshSoul(c); err == nil {
		t.Error("취소됐는데 에러 없음")
	}
	if el := time.Since(start); el > 10*time.Second {
		t.Errorf("취소 뒤 %v 동안 막힘", el)
	}
}
