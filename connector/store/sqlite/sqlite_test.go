package sqlite_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"antee/connector/protocol"
	"antee/connector/store"
	"antee/connector/store/sqlite"
	"antee/connector/store/storetest"
)

// dbPath는 URL에서 특별한 글자가 든 폴더를 쓴다: 경로를 감싸지 않으면 다른 파일이 열린다.
func dbPath(place string) string { return filepath.Join(place, "a b?c#d%20", "connector.db") }

func open(t *testing.T, path string) *sqlite.SQLite {
	t.Helper()
	s, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestContract(t *testing.T) {
	storetest.Check(t, func(t *testing.T, place string) store.Store { return open(t, dbPath(place)) })
}

func seed(t *testing.T, s store.Store) {
	t.Helper()
	th := store.Thread{ID: "t", AgentID: "a", AgentSessionID: "t", Title: "x", TitleSource: protocol.TitleAuto, CreatedAt: time.Now()}
	if _, err := s.CreateThread(t.Context(), th); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendMessage(t.Context(), store.Message{ThreadID: "t", ID: "m", Body: []byte(`{}`), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func perm(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestPermissions(t *testing.T) {
	path := dbPath(t.TempDir())
	seed(t, open(t, path))
	if p := perm(t, filepath.Dir(path)); p != 0o700 {
		t.Errorf("폴더 %v", p)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if p := perm(t, path+suffix); p != 0o600 {
			t.Errorf("connector.db%s %v", suffix, p)
		}
	}
	wide := t.TempDir()
	if err := os.Chmod(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.Open(filepath.Join(wide, "connector.db")); err == nil || !strings.Contains(err.Error(), "0700") {
		t.Errorf("다른 계정이 볼 수 있는 폴더에서 엶: %v", err)
	}
}

// 서버 옮기기(ADR-030): 멈춘 커넥터의 파일을 다른 설정 폴더로 복사하면 같은 기록이 보인다.
// "wal 남음"은 커넥터가 죽어 최근 기록이 -wal에만 있는 경우다(닫지 않고 셋을 함께 복사).
func TestCopyToAnotherHome(t *testing.T) {
	for _, crashed := range []bool{false, true} {
		src, dst := filepath.Join(t.TempDir(), "connector.db"), filepath.Join(t.TempDir(), "new-home", "connector.db")
		if err := os.Chmod(filepath.Dir(src), 0o700); err != nil {
			t.Fatal(err)
		}
		s := open(t, src)
		seed(t, s)
		files := []string{"", "-wal", "-shm"}
		if !crashed {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			files = files[:1]
			if _, err := os.Stat(src + "-wal"); !os.IsNotExist(err) {
				t.Errorf("정상 종료 뒤 -wal이 남음: %v", err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			b, err := os.ReadFile(src + f)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dst+f, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		p, err := open(t, dst).Messages(t.Context(), "t", "", 10)
		if err != nil || len(p.Messages) != 1 {
			t.Errorf("wal 남음=%v: 기록 %d개, %v", crashed, len(p.Messages), err)
		}
		if p := perm(t, dst); p != 0o600 {
			t.Errorf("복사한 파일 권한 %v", p)
		}
	}
}

// 커넥터보다 새 스키마는 열지 않고, 파일을 바꾸지도 않는다.
func TestNewerSchemaRefused(t *testing.T) {
	path := dbPath(t.TempDir())
	s := open(t, path)
	seed(t, s)
	s.Close()
	set := func(v string) { t.Helper(); exec(t, path, `UPDATE meta SET value = ?`, v) }
	for _, v := range []string{"99", "엉뚱한 값"} {
		set(v)
		if _, err := sqlite.Open(path); err == nil {
			t.Errorf("schema_version %q를 엶", v)
		}
	}
	set("3")
	if p, err := open(t, path).Messages(t.Context(), "t", "", 10); err != nil || len(p.Messages) != 1 {
		t.Errorf("거절한 뒤 기록 %d개, %v", len(p.Messages), err)
	}
}

// exec는 커넥터를 거치지 않고 DB 파일에 SQL을 직접 돌린다(다른 버전의 파일 흉내).
func exec(t *testing.T, path, q string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

// 스키마 1(SOUL 상태 전)의 파일은 열 때 올라가고 기록은 그대로다.
func TestMigrateFromV1(t *testing.T) {
	path := dbPath(t.TempDir())
	s := open(t, path)
	seed(t, s)
	s.Close()
	exec(t, path, `DROP TABLE soul_state`)
	exec(t, path, `DROP TABLE soul_progress`)
	exec(t, path, `UPDATE meta SET value = '1'`)
	s = open(t, path)
	if p, err := s.Messages(t.Context(), "t", "", 10); err != nil || len(p.Messages) != 1 {
		t.Errorf("올린 뒤 기록 %d개, %v", len(p.Messages), err)
	}
	if err := s.SaveSoulState(t.Context(), store.SoulState{AgentID: "a", Status: protocol.SoulDone}); err != nil {
		t.Errorf("올린 뒤 SOUL 상태 저장: %v", err)
	}
}

// 스키마 2(진행이 메모리에만 있던 때)의 파일은 열 때 soul_progress가 생기고 soul_state.session이 빠진다. 상태는 그대로다.
func TestMigrateFromV2(t *testing.T) {
	path := dbPath(t.TempDir())
	open(t, path).Close()
	exec(t, path, `DROP TABLE soul_progress`)
	exec(t, path, `ALTER TABLE soul_state ADD COLUMN session TEXT NOT NULL DEFAULT ''`)
	exec(t, path, `INSERT INTO soul_state (agent_id, status, display_name, thread_id, session, sha256, done_at, done_by) VALUES ('a', 'done', '모모', 't', 's_old', 'ab', '', 'phone')`)
	exec(t, path, `UPDATE meta SET value = '2'`)
	s := open(t, path)
	if st, err := s.SoulState(t.Context(), "a"); err != nil || st.DisplayName != "모모" || st.ThreadID != "t" || st.DoneBy != "phone" {
		t.Errorf("올린 뒤 상태 %+v, %v", st, err)
	}
	if err := s.SaveSoulProgress(t.Context(), store.SoulProgress{AgentID: "a", SessionID: "s", Revision: 1, Data: []byte(`{}`)}); err != nil {
		t.Errorf("올린 뒤 진행 저장: %v", err)
	}
}

func TestNotADatabase(t *testing.T) {
	path := dbPath(t.TempDir())
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("DB가 아님", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.Open(path); err == nil {
		t.Error("DB가 아닌 파일을 엶")
	}
}

// 커밋이 디스크까지 내려가는 설정인지(계약 1). 값은 연결에 걸리므로 드라이버가 DSN을 무시하면 여기서 드러난다.
func TestDurabilityPragmas(t *testing.T) {
	for pragma, want := range map[string]string{"journal_mode": "wal", "synchronous": "2", "fullfsync": "1", "foreign_keys": "1", "secure_delete": "1"} {
		if got := sqlite.Pragma(t, open(t, dbPath(t.TempDir())), pragma); got != want {
			t.Errorf("%s = %s, want %s", pragma, got, want)
		}
	}
}
