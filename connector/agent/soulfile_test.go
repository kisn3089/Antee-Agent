package agent

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 백업하는 동안 다른 프로세스가 고치면 rename 직전 비교가 잡아 덮지 않는다.
func TestWriteRechecksBeforeRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SOUL.md")
	os.WriteFile(path, []byte("옛 글"), 0o600)
	f := SoulFile{Path: path, BackupDir: filepath.Join(dir, "backup")}
	cur, err := f.Read()
	if err != nil {
		t.Fatal(err)
	}
	f.Now = func() time.Time { // backup이 부른다: 백업 중에 끼어든 편집
		os.WriteFile(path, []byte("다른 편집"), 0o600)
		return time.Now()
	}
	if _, err := f.Write("새 글", cur.SHA256); !errors.Is(err, ErrSoulChanged) {
		t.Fatalf("err = %v; want ErrSoulChanged", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "다른 편집" {
		t.Errorf("다른 편집을 덮음: %q", b)
	}
}

// rename이 끝난 뒤 폴더 fsync만 실패하면 쓰기는 성공이다(경고 로그).
func TestDirSyncFailureAfterRename(t *testing.T) {
	old := syncDir
	t.Cleanup(func() { syncDir = old })
	syncDir = func(string) error { return errors.New("fsync 실패") }
	path := filepath.Join(t.TempDir(), "SOUL.md")
	f := SoulFile{Path: path, Log: slog.New(slog.DiscardHandler)}
	if _, err := f.Write("새 글", ""); err != nil {
		t.Fatalf("rename 뒤 fsync 실패를 쓰기 실패로 돌려줌: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "새 글" {
		t.Errorf("SOUL.md %q", b)
	}
}
