package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// maxSoulRead는 성격 파일을 읽는 상한이다. 저장 상한(20,000자)보다 훨씬 크게 잡아 "너무 김"을 판정할 수 있게만 한다.
// 넘으면 읽기를 에러로 끝낸다: 잘린 내용으로 백업하고 원본을 덮으면 뒷부분을 잃는다.
const maxSoulRead = 4 << 20

// SoulFile은 파일 하나로 된 성격 파일의 Persona 읽기·쓰기 공용 구현이다(Persona 계약 1~5). 어댑터는 경로·기본 문구 판정을 정하고
// 새로 고침(RefreshSoul)만 따로 만든다. 백업은 BackupDir/<UTC 시각>/<파일 이름>(폴더 0700, 파일 0600)이다.
type SoulFile struct {
	Path      string
	BackupDir string
	IsDefault func(content string) bool // nil이면 빈 글만 기본
	Now       func() time.Time
	Log       *slog.Logger // rename 뒤 폴더 fsync 실패 경고. nil이면 slog.Default()
}

func (f SoulFile) Read() (Soul, error) {
	b, err := readRegular(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return Soul{IsDefault: true}, nil
	}
	if err != nil {
		return Soul{}, err
	}
	s := Soul{Content: string(b), Exists: true, SHA256: sum(b)}
	s.IsDefault = f.IsDefault != nil && f.IsDefault(s.Content) || len(b) == 0
	return s, nil
}

// readRegular는 일반 파일만 읽는다. O_NOFOLLOW: 마지막 경로 조각이 심볼릭 링크면 열지 않는다(ELOOP).
func readRegular(path string) ([]byte, error) {
	fd, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, fmt.Errorf("%s: 심볼릭 링크는 읽지 않음", path)
		}
		return nil, err
	}
	defer fd.Close()
	st, err := fd.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: 일반 파일이 아님(%v)", path, st.Mode().Type())
	}
	b, err := io.ReadAll(io.LimitReader(fd, maxSoulRead+1))
	if err == nil && len(b) > maxSoulRead {
		return nil, fmt.Errorf("%s: %dMiB를 넘음", path, maxSoulRead>>20)
	}
	return b, err
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Write는 Persona 계약 2~4를 따른다.
// 백업 뒤 rename 직전에 한 번 더 읽어 SHA를 비교한다(백업에 걸린 시간 동안 바뀐 것도 잡는다).
// shortcut: 마지막 비교와 rename 사이(마이크로초)에 다른 프로세스가 쓰면 그 변경을 덮는다, 파일 잠금을 Hermes와 맞출 수 있으면 막는다.
func (f SoulFile) Write(content, baseSHA string) (SoulWrite, error) {
	cur, err := f.Read()
	if err != nil {
		return SoulWrite{}, fmt.Errorf("%w: %v", ErrSoulWrite, err)
	}
	if cur.SHA256 != baseSHA {
		return SoulWrite{}, ErrSoulChanged
	}
	w := SoulWrite{SHA256Before: cur.SHA256, SHA256After: sum([]byte(content))}
	perm := fs.FileMode(0o600)
	if cur.Exists {
		st, err := os.Lstat(f.Path)
		if err != nil {
			return SoulWrite{}, fmt.Errorf("%w: %v", ErrSoulWrite, err)
		}
		perm = st.Mode().Perm()
		if w.BackupAt, err = f.backup(cur.Content); err != nil {
			return SoulWrite{}, fmt.Errorf("%w: %v", ErrSoulBackup, err)
		}
	}
	recheck := func() error {
		if now, err := f.Read(); err != nil || now.SHA256 != baseSHA {
			return ErrSoulChanged
		}
		return nil
	}
	if err := atomicWrite(f.Path, []byte(content), perm, recheck); errors.Is(err, ErrSoulChanged) {
		return SoulWrite{}, err
	} else if err != nil {
		return SoulWrite{}, fmt.Errorf("%w: %v", ErrSoulWrite, err)
	}
	// rename은 끝났다: 폴더 fsync 실패는 새 이름이 디스크에 늦게 내려갈 수 있다는 뜻일 뿐 쓰기 실패가 아니다.
	if err := syncDir(filepath.Dir(f.Path)); err != nil {
		log := f.Log
		if log == nil {
			log = slog.Default()
		}
		log.Warn("SOUL.md 폴더 fsync 실패(쓰기는 끝남)", "err", err)
	}
	return w, nil
}

// backup은 지금 내용을 BackupDir/<UTC 시각>/<이름>으로 쓴다. 같은 밀리초에 두 번이면 실패한다(O_EXCL, 덮어쓰지 않음).
func (f SoulFile) backup(content string) (string, error) {
	if f.BackupDir == "" {
		return "", errors.New("백업 폴더가 정해지지 않음")
	}
	now := time.Now
	if f.Now != nil {
		now = f.Now
	}
	at := now().UTC().Format("20060102T150405.000Z")
	dir := filepath.Join(f.BackupDir, at)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(f.BackupDir, 0o700); err != nil { // 이미 있던 폴더가 넓을 수 있다
		return "", err
	}
	out, err := os.OpenFile(filepath.Join(dir, filepath.Base(f.Path)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := io.WriteString(out, content); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return at, syncDir(dir)
}

// atomicWrite는 같은 폴더의 임시 파일에 쓰고 fsync한 뒤 check가 통과하면 rename한다. 중간에 실패하면 임시 파일을 지우고
// 원본은 그대로다. 폴더 fsync는 호출자 몫이다.
func atomicWrite(path string, b []byte, perm fs.FileMode, check func() error) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".antee-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // rename 뒤에는 없는 파일이라 무해
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil { // Go의 Sync는 macOS에서 F_FULLFSYNC를 쓴다
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// syncDir은 폴더의 항목 변경(새 이름)을 디스크에 내린다. 테스트가 실패를 흉내 내려고 바꾼다.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
