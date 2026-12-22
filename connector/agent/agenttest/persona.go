package agenttest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"antee/connector/agent"
)

// PersonaSuite는 agent.Persona 계약 1~5 테스트다. 구현마다 임시 폴더를 쓰는 Persona를 만들어 Check를 부른다.
type PersonaSuite struct {
	// New는 path(성격 파일 자리)·backupDir를 쓰는 Persona를 만든다. 부를 때마다 새 임시 폴더를 준다.
	New     func(t testing.TB, path, backupDir string) agent.Persona
	Default string // 구현이 기본 문구로 판정해야 하는 글
}

func (s PersonaSuite) Check(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (agent.Persona, string, string) {
		dir := t.TempDir()
		path, backups := filepath.Join(dir, "SOUL.md"), filepath.Join(dir, "backup", "soul")
		return s.New(t, path, backups), path, backups
	}
	read := func(t *testing.T, p agent.Persona) agent.Soul {
		t.Helper()
		got, err := p.ReadSoul(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	write := func(t *testing.T, path, content string, perm os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), perm); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, perm); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("없음·기본·사용자 글", func(t *testing.T) {
		p, path, _ := setup(t)
		if got := read(t, p); got.Exists || !got.IsDefault || got.SHA256 != "" {
			t.Errorf("없는 파일 → %+v", got)
		}
		for content, def := range map[string]bool{s.Default: true, "\ufeff" + s.Default + "\r\n": true, "": true, "너는 모모야.": false} {
			write(t, path, content, 0o600)
			if got := read(t, p); !got.Exists || got.IsDefault != def || got.Content != content || len(got.SHA256) != 64 {
				t.Errorf("%.20q → %+v; want isDefault %v", content, got, def)
			}
		}
	})
	t.Run("심볼릭 링크는 읽지 않음", func(t *testing.T) {
		p, path, _ := setup(t)
		secret := filepath.Join(filepath.Dir(path), "secret.txt")
		write(t, secret, "비밀", 0o600)
		if err := os.Symlink(secret, path); err != nil {
			t.Fatal(err)
		}
		if got, err := p.ReadSoul(ctx); err == nil {
			t.Errorf("링크를 읽음: %+v", got)
		}
		if _, err := p.WriteSoul(ctx, "새 글", ""); err == nil {
			t.Error("링크 자리에 씀")
		}
		if b, _ := os.ReadFile(secret); string(b) != "비밀" {
			t.Errorf("링크 대상이 바뀜: %q", b)
		}
	})
	t.Run("새로 만들기는 0600", func(t *testing.T) {
		p, path, backups := setup(t)
		w, err := p.WriteSoul(ctx, "너는 모모야.", "")
		if err != nil || w.SHA256Before != "" || w.BackupAt != "" || len(w.SHA256After) != 64 {
			t.Fatalf("WriteSoul = %+v, %v", w, err)
		}
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("새 파일 %v, %v", st.Mode(), err)
		}
		if _, err := os.Stat(backups); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("없던 파일인데 백업 폴더가 생김: %v", err)
		}
		if got := read(t, p); got.Content != "너는 모모야." || got.SHA256 != w.SHA256After {
			t.Errorf("쓴 뒤 %+v", got)
		}
	})
	t.Run("백업 뒤 원자적 쓰기·권한 유지", func(t *testing.T) {
		p, path, backups := setup(t)
		write(t, path, "옛 글", 0o640)
		before := read(t, p)
		w, err := p.WriteSoul(ctx, "새 글", before.SHA256)
		if err != nil || w.SHA256Before != before.SHA256 || w.BackupAt == "" {
			t.Fatalf("WriteSoul = %+v, %v", w, err)
		}
		if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
			t.Errorf("권한 %v; want 기존 0640", st.Mode().Perm())
		}
		dir := filepath.Join(backups, w.BackupAt)
		b, err := os.ReadFile(filepath.Join(dir, "SOUL.md"))
		if err != nil || string(b) != "옛 글" {
			t.Errorf("백업 %q, %v", b, err)
		}
		for p, want := range map[string]os.FileMode{backups: 0o700, dir: 0o700, filepath.Join(dir, "SOUL.md"): 0o600} {
			if st, err := os.Stat(p); err != nil || st.Mode().Perm() != want {
				t.Errorf("%s 권한 %v, %v; want %v", p, st.Mode().Perm(), err, want)
			}
		}
		left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".SOUL.md.*"))
		if len(left) > 0 {
			t.Errorf("임시 파일이 남음: %v", left)
		}
	})
	t.Run("그 사이 바뀌면 soul_changed·원본 그대로", func(t *testing.T) {
		p, path, backups := setup(t)
		write(t, path, "처음", 0o600)
		base := read(t, p).SHA256
		write(t, path, "다른 클라이언트가 고침", 0o600)
		if _, err := p.WriteSoul(ctx, "새 글", base); !errors.Is(err, agent.ErrSoulChanged) {
			t.Errorf("err = %v; want ErrSoulChanged", err)
		}
		if b, _ := os.ReadFile(path); string(b) != "다른 클라이언트가 고침" {
			t.Errorf("원본이 바뀜: %q", b)
		}
		if _, err := os.Stat(backups); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("거절했는데 백업함: %v", err)
		}
		if _, err := p.WriteSoul(ctx, "새 글", ""); !errors.Is(err, agent.ErrSoulChanged) {
			t.Errorf("있는 파일에 base \"\" → %v", err)
		}
	})
	t.Run("백업 실패면 쓰지 않음", func(t *testing.T) {
		p, path, backups := setup(t)
		write(t, path, "옛 글", 0o600)
		if err := os.MkdirAll(filepath.Dir(backups), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, backups, "폴더 자리에 파일", 0o600) // 백업 폴더를 만들 수 없다
		if _, err := p.WriteSoul(ctx, "새 글", read(t, p).SHA256); !errors.Is(err, agent.ErrSoulBackup) {
			t.Errorf("err = %v; want ErrSoulBackup", err)
		}
		if b, _ := os.ReadFile(path); string(b) != "옛 글" {
			t.Errorf("백업 실패인데 씀: %q", b)
		}
	})
	t.Run("다 읽지 못하는 큰 파일은 거절", func(t *testing.T) { // 잘린 내용으로 백업하고 덮으면 뒷부분을 잃는다
		p, path, backups := setup(t)
		big := strings.Repeat("가", 2<<20) // 6MiB
		write(t, path, big, 0o600)
		if _, err := p.ReadSoul(ctx); err == nil {
			t.Error("큰 파일을 읽음")
		}
		if _, err := p.WriteSoul(ctx, "새 글", ""); err == nil {
			t.Error("큰 파일 자리에 씀")
		}
		if b, _ := os.ReadFile(path); string(b) != big {
			t.Error("큰 파일이 바뀜")
		}
		if _, err := os.Stat(backups); !os.IsNotExist(err) {
			t.Error("잘린 백업을 만듦")
		}
	})
	t.Run("쓰기 실패면 원본 그대로", func(t *testing.T) {
		p, path, backups := setup(t)
		write(t, path, "옛 글", 0o600)
		base := read(t, p).SHA256
		if err := os.MkdirAll(backups, 0o700); err != nil { // 백업은 되고 쓰기만 실패하게
			t.Fatal(err)
		}
		dir := filepath.Dir(path)
		if err := os.Chmod(dir, 0o500); err != nil { // 임시 파일을 만들 수 없다
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
		if _, err := p.WriteSoul(ctx, strings.Repeat("새 글", 10), base); !errors.Is(err, agent.ErrSoulWrite) {
			t.Errorf("err = %v; want ErrSoulWrite", err)
		}
		os.Chmod(dir, 0o700)
		if b, _ := os.ReadFile(path); string(b) != "옛 글" {
			t.Errorf("쓰기 실패인데 원본이 바뀜: %q", b)
		}
	})
}

// OneShotSuite는 agent.OneShot 계약 1·3·4 테스트다(2 "맥락을 지운다"는 구현 테스트가 본다: 방법이 에이전트마다 다르다).
type OneShotSuite struct {
	Answer  agent.OneShot // 도구 없이 끝나는 실행 → Want
	Want    string
	Refused agent.OneShot // 도구·승인·되묻기를 쓰는 실행 → ErrOneShotRefused
	Down    agent.OneShot // 에이전트에 닿지 못함 → 에러
}

func (s OneShotSuite) Check(t *testing.T) {
	ctx := context.Background()
	if got, err := s.Answer.Once(ctx, "지시", "입력"); err != nil || got != s.Want {
		t.Errorf("Once = %q, %v; want %q", got, err, s.Want)
	}
	var re *agent.RefusedError
	if _, err := s.Refused.Once(ctx, "지시", "입력"); !errors.Is(err, agent.ErrOneShotRefused) || !errors.As(err, &re) || re.Tool == "" || re.Session == "" {
		t.Errorf("도구를 쓰는 실행 → %v; want *RefusedError(도구 이름·세션)", err)
	}
	if _, err := s.Down.Once(ctx, "지시", "입력"); err == nil {
		t.Error("닿지 못하는 에이전트의 Once가 에러 없음")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Answer.Once(cctx, "지시", "입력"); err == nil {
		t.Error("취소된 ctx로 부른 Once가 에러 없음")
	}
}
