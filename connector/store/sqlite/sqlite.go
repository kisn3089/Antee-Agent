// Package sqlite는 store.Store의 SQLite 구현이다. 드라이버(modernc.org/sqlite)를 import하는 곳은 이 패키지뿐이다:
// 저장소 계약만 쓰는 패키지(session 등)는 드라이버를 끌어오지 않는다.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"antee/connector/protocol"
	"antee/connector/store"

	_ "modernc.org/sqlite" // 이름 없이 import: database/sql에 "sqlite" 드라이버를 등록하는 부수 효과만 쓴다
)

// migrations[i]는 스키마 버전 i를 i+1로 올린다. 배포한 항목은 고치지 않고 뒤에 더하기만 한다.
// 이 컴퓨터에만 있는 값(절대 경로·호스트 이름·계정)은 열로 만들지 않는다: 파일을 다른 컴퓨터로 옮길 수 있어야 한다(ADR-030).
var migrations = []string{`
CREATE TABLE threads (
	id TEXT PRIMARY KEY,
	agent_id TEXT NOT NULL,
	agent_session_id TEXT NOT NULL,
	main INTEGER NOT NULL,
	title TEXT NOT NULL,
	title_source TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	archived INTEGER NOT NULL,
	last_run_id TEXT NOT NULL,
	preview TEXT NOT NULL,
	CHECK (NOT (main AND archived))
) STRICT;
CREATE INDEX threads_recent ON threads (archived, main, updated_at, id);
CREATE UNIQUE INDEX threads_main ON threads (agent_id) WHERE main; -- 에이전트마다 기본 채팅 하나(계약 6)
-- pos는 대화 안 정렬용 순번이다. 승인·되묻기도 여기 한 줄(is_approval=1, id=approvals.id)을 두어 자리를 정한다.
CREATE TABLE messages (
	thread_id TEXT NOT NULL REFERENCES threads (id),
	id TEXT NOT NULL,
	is_approval INTEGER NOT NULL,
	pos INTEGER NOT NULL,
	run_id TEXT NOT NULL,
	device TEXT NOT NULL,
	body TEXT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (thread_id, id, is_approval),
	UNIQUE (thread_id, pos)
) STRICT;
CREATE TABLE approvals (
	thread_id TEXT NOT NULL REFERENCES threads (id),
	id TEXT NOT NULL,
	run_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	msg TEXT NOT NULL,
	requested_at TEXT NOT NULL,
	outcome TEXT NOT NULL,
	decision TEXT NOT NULL,
	answer TEXT NOT NULL,
	device TEXT NOT NULL,
	answered_at TEXT NOT NULL,
	PRIMARY KEY (thread_id, id)
) STRICT;
CREATE TABLE runs (
	id TEXT PRIMARY KEY,
	thread_id TEXT NOT NULL REFERENCES threads (id),
	input TEXT NOT NULL,
	started_at TEXT NOT NULL,
	ended_at TEXT NOT NULL,
	outcome TEXT NOT NULL,
	error TEXT NOT NULL,
	usage TEXT NOT NULL
) STRICT;
CREATE UNIQUE INDEX runs_input ON runs (input) WHERE input != ''; -- 계약 8
`, `
CREATE TABLE soul_state (
	agent_id TEXT PRIMARY KEY,
	status TEXT NOT NULL,
	display_name TEXT NOT NULL,
	thread_id TEXT NOT NULL,
	session TEXT NOT NULL,
	sha256 TEXT NOT NULL,
	done_at TEXT NOT NULL,
	done_by TEXT NOT NULL
) STRICT;
`, `
-- 진행 중인 SOUL 온보딩(계약 10). 진행 id는 이 표가 원천이라 soul_state.session(메모리 진행 시절의 표시)을 지운다.
CREATE TABLE soul_progress (
	agent_id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	revision INTEGER NOT NULL CHECK (revision >= 1),
	data TEXT NOT NULL,
	updated_at TEXT NOT NULL
) STRICT;
ALTER TABLE soul_state DROP COLUMN session;
`}

// SQLite는 파일 하나에 두는 Store다.
type SQLite struct{ db *sql.DB }

var _ store.Store = (*SQLite)(nil) // 컴파일러가 계약을 만족하는지 확인하게 한다

// OpenSQLite는 path의 DB를 열고(없으면 만들고) 스키마를 지금 버전으로 올린다. 이 프로그램보다 새 버전이면 열지 않는다.
// 파일은 0600, 폴더는 0700이어야 한다(없으면 그렇게 만들고, 이미 있는 폴더가 더 열려 있으면 거절).
// 커넥터가 둘 뜨는 것은 막지 않는다: 수신함 잠금(server.OpenInbox) 뒤에 연다.
func Open(path string) (*SQLite, error) {
	s, err := openSQLite(path)
	if err != nil {
		return nil, fmt.Errorf("대화 저장소 %s: %w", path, err)
	}
	return s, nil
}

func openSQLite(path string) (*SQLite, error) {
	if err := secure(path); err != nil {
		return nil, err
	}
	q := url.Values{"_txlock": {"immediate"}, "_pragma": {
		"busy_timeout(5000)", // 사용자가 sqlite3로 들여다보는 동안 잠깐 잠겨도 기다린다
		"foreign_keys(1)",
		"journal_mode(WAL)",
		"synchronous(FULL)", // 커밋마다 디스크까지(계약 1)
		"fullfsync(1)",      // macOS의 fsync는 디스크 캐시를 비우지 않아 F_FULLFSYNC를 쓰게 한다(수신함과 같은 수준)
		"secure_delete(1)",  // 지운 행(끝난 SOUL 진행의 초안·답 등)의 자리를 0으로 덮는다. WAL에는 체크포인트 전까지 남을 수 있다
	}}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()} // 경로의 ?·#·%·공백을 URL 규칙으로 감싼다
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // sql.DB는 연결 풀이다. 하나로 묶으면 쓰기가 차례로 돌아 잠금 충돌이 없다
	s := &SQLite{db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// secure는 SQLite가 열기 전에 권한을 맞춘다. -wal·-shm은 SQLite가 DB 파일과 같은 권한으로 만든다.
func secure(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("폴더 %s는 0700이어야 함(지금 %v)", dir, st.Mode().Perm())
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} { // 다른 컴퓨터에서 복사해 온 파일은 권한이 넓을 수 있다
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s *SQLite) migrate(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		// 버전은 SQLite 전용 PRAGMA user_version이 아니라 표에 둔다: 다른 DB로 옮겨도 같은 모양이다(ADR-030).
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) STRICT`); err != nil {
			return err
		}
		version := 0
		var v string
		switch err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v); {
		case errors.Is(err, sql.ErrNoRows): // 새 파일
		case err != nil:
			return err
		default:
			if version, err = strconv.Atoi(v); err != nil || version < 1 {
				return fmt.Errorf("schema_version을 읽을 수 없음: %q", v)
			}
		}
		if version > len(migrations) {
			return fmt.Errorf("스키마 버전 %d는 이 커넥터가 아는 %d보다 새것. 커넥터를 업데이트할 것", version, len(migrations))
		}
		for _, m := range migrations[version:] {
			if _, err := tx.ExecContext(ctx, m); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('schema_version', ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
			strconv.Itoa(len(migrations)))
		return err
	})
}

func (s *SQLite) Close() error { return s.db.Close() }

// tx는 f를 트랜잭션 하나로 돌린다. f가 에러를 내면 모두 되돌린다.
func (s *SQLite) tx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // Commit 뒤에는 아무 일도 하지 않는다
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// timeFormat은 자릿수가 고정이라 문자열 순서가 곧 시각 순서다.
const timeFormat = "2006-01-02T15:04:05.000Z"

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(timeFormat)
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(timeFormat, s)
}

func cursor(s string) store.Cursor {
	return store.Cursor(base64.RawURLEncoding.EncodeToString([]byte(s)))
}

func decode(c store.Cursor) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(string(c))
	if err != nil {
		return "", store.ErrBadCursor
	}
	return string(b), nil
}

func (s *SQLite) CreateThread(ctx context.Context, t store.Thread) (bool, error) {
	at := formatTime(t.CreatedAt)
	res, err := s.db.ExecContext(ctx, `INSERT INTO threads (id, agent_id, agent_session_id, main, title, title_source, created_at, updated_at, archived, last_run_id, preview)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, // 대상을 적지 않아 id와 threads_main 둘 다 걸린다
		t.ID, t.AgentID, t.AgentSessionID, t.Main, t.Title, t.TitleSource, at, max(at, formatTime(t.UpdatedAt)), t.Archived, t.LastRunID, t.Preview)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *SQLite) UpdateThread(ctx context.Context, id string, p store.ThreadPatch) (t store.Thread, err error) {
	if p.Title != nil && store.TitleRank(p.TitleSource) == 0 {
		return t, fmt.Errorf("store: 모르는 제목 출처 %q", p.TitleSource)
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if t, err = scanThread(tx.QueryRowContext(ctx, selectThread+` WHERE id = ?`, id)); err != nil {
			return err
		}
		if p.Title != nil && store.TitleRank(p.TitleSource) >= store.TitleRank(t.TitleSource) {
			t.Title, t.TitleSource = *p.Title, p.TitleSource
		}
		if p.Archived != nil {
			if t.Main && *p.Archived {
				return store.ErrMainThread
			}
			t.Archived = *p.Archived
		}
		if p.LastRunID != nil {
			t.LastRunID = *p.LastRunID
		}
		_, err := tx.ExecContext(ctx, `UPDATE threads SET title = ?, title_source = ?, archived = ?, last_run_id = ? WHERE id = ?`,
			t.Title, t.TitleSource, t.Archived, t.LastRunID, id)
		return err
	})
	if err != nil {
		return store.Thread{}, err
	}
	return t, nil
}

const selectThread = `SELECT id, agent_id, agent_session_id, main, title, title_source, created_at, updated_at, archived, last_run_id, preview FROM threads`

// scanThread는 *sql.Row와 *sql.Rows를 모두 받는다(둘 다 Scan 메서드가 있다).
func scanThread(row interface{ Scan(...any) error }) (t store.Thread, err error) {
	var created, updated string
	err = row.Scan(&t.ID, &t.AgentID, &t.AgentSessionID, &t.Main, &t.Title, &t.TitleSource, &created, &updated, &t.Archived, &t.LastRunID, &t.Preview)
	if errors.Is(err, sql.ErrNoRows) {
		return t, store.ErrNotFound
	}
	if err != nil {
		return t, err
	}
	if t.CreatedAt, err = parseTime(created); err != nil {
		return t, err
	}
	t.UpdatedAt, err = parseTime(updated)
	return t, err
}

func (s *SQLite) Thread(ctx context.Context, id string) (store.Thread, error) {
	return scanThread(s.db.QueryRowContext(ctx, selectThread+` WHERE id = ?`, id))
}

func (s *SQLite) Threads(ctx context.Context, q store.ThreadQuery) (page store.ThreadPage, err error) {
	where, args := ` WHERE archived = ?`, []any{q.Archived}
	if q.AgentID != "" {
		where, args = where+` AND agent_id = ?`, append(args, q.AgentID)
	}
	if q.Before != "" {
		c, err := decode(q.Before)
		if err != nil {
			return page, err
		}
		main, rest, _ := strings.Cut(c, "|")
		at, id, ok := strings.Cut(rest, "|")
		if _, err := parseTime(at); !ok || err != nil || at == "" || main != "0" && main != "1" {
			return page, store.ErrBadCursor
		}
		where, args = where+` AND (main, updated_at, id) < (?, ?, ?)`, append(args, main == "1", at, id)
	}
	rows, err := s.db.QueryContext(ctx, selectThread+where+` ORDER BY main DESC, updated_at DESC, id DESC LIMIT ?`, append(args, q.Limit+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return store.ThreadPage{}, err
		}
		page.Threads = append(page.Threads, t)
	}
	if err := rows.Err(); err != nil {
		return store.ThreadPage{}, err
	}
	if len(page.Threads) > q.Limit { // 하나 더 읽어 다음 쪽이 있는지 안다
		page.Threads = page.Threads[:q.Limit]
		last := page.Threads[q.Limit-1]
		main := "0"
		if last.Main {
			main = "1"
		}
		page.Next = cursor(main + "|" + formatTime(last.UpdatedAt) + "|" + last.ID)
	}
	return page, nil
}

// insertRow는 대화 끝에 한 줄을 붙이고 대화의 갱신 시각·미리보기를 바꾼다. 이미 있으면 아무것도 바꾸지 않는다.
func insertRow(ctx context.Context, tx *sql.Tx, m store.Message, approval bool) (bool, error) {
	at := formatTime(m.CreatedAt)
	res, err := tx.ExecContext(ctx, `INSERT INTO messages (thread_id, id, is_approval, pos, run_id, device, body, created_at)
		SELECT id, ?, ?, (SELECT COALESCE(MAX(pos), 0) + 1 FROM messages WHERE thread_id = threads.id), ?, ?, ?, ? FROM threads WHERE id = ?
		ON CONFLICT (thread_id, id, is_approval) DO NOTHING`,
		m.ID, approval, m.RunID, m.Device, string(m.Body), at, m.ThreadID)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, err
	} else if n == 0 { // 이미 있거나 대화가 없음
		_, err := scanThread(tx.QueryRowContext(ctx, selectThread+` WHERE id = ?`, m.ThreadID))
		return false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE threads SET updated_at = MAX(updated_at, ?), preview = CASE WHEN ? = '' THEN preview ELSE ? END WHERE id = ?`,
		at, m.Preview, m.Preview, m.ThreadID)
	return err == nil, err
}

func (s *SQLite) AppendMessage(ctx context.Context, m store.Message) (added bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		added, err = insertRow(ctx, tx, m, false)
		return err
	})
	return added && err == nil, err
}

func (s *SQLite) Messages(ctx context.Context, threadID string, before store.Cursor, limit int) (page store.MessagePage, err error) {
	if _, err := s.Thread(ctx, threadID); err != nil {
		return page, err
	}
	pos := int64(1<<63 - 1)
	if before != "" {
		c, err := decode(before)
		if err != nil {
			return page, err
		}
		if pos, err = strconv.ParseInt(c, 10, 64); err != nil {
			return page, store.ErrBadCursor
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT m.pos, m.id, m.run_id, m.device, m.body, m.created_at, m.is_approval,
			COALESCE(a.kind, ''), COALESCE(a.msg, ''), COALESCE(a.requested_at, ''), COALESCE(a.outcome, ''),
			COALESCE(a.decision, ''), COALESCE(a.answer, ''), COALESCE(a.device, ''), COALESCE(a.answered_at, '')
		FROM messages m LEFT JOIN approvals a ON m.is_approval AND a.thread_id = m.thread_id AND a.id = m.id
		WHERE m.thread_id = ? AND m.pos < ? ORDER BY m.pos DESC LIMIT ?`, threadID, pos, limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		if len(page.Messages) == limit {
			page.Next = cursor(strconv.FormatInt(pos, 10)) // 하나 더 있다. pos는 앞에서 읽은 줄의 순번
			break
		}
		m, a := store.Message{ThreadID: threadID}, store.Approval{ThreadID: threadID}
		var body, created, requested, answered string
		var approval bool
		last := pos
		if err := rows.Scan(&pos, &m.ID, &m.RunID, &m.Device, &body, &created, &approval,
			&a.Kind, &a.Msg, &requested, &a.Outcome, &a.Decision, &a.Answer, &a.Device, &answered); err != nil {
			return store.MessagePage{}, err
		}
		if size += len(body); len(page.Messages) > 0 && size > store.MaxPageBytes { // 계약 7
			page.Next = cursor(strconv.FormatInt(last, 10))
			break
		}
		var errs [3]error
		m.CreatedAt, errs[0] = parseTime(created)
		a.RequestedAt, errs[1] = parseTime(requested)
		a.AnsweredAt, errs[2] = parseTime(answered)
		if err := errors.Join(errs[:]...); err != nil {
			return store.MessagePage{}, err
		}
		if approval {
			a.ID, a.RunID = m.ID, m.RunID
			m.Approval = &a
		} else {
			m.Body = []byte(body)
		}
		page.Messages = append(page.Messages, m)
	}
	if err := rows.Err(); err != nil {
		return store.MessagePage{}, err
	}
	slices.Reverse(page.Messages)
	return page, nil
}

func (s *SQLite) SaveApproval(ctx context.Context, a store.Approval) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := insertRow(ctx, tx, store.Message{ThreadID: a.ThreadID, ID: a.ID, RunID: a.RunID, CreatedAt: a.RequestedAt}, true); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO approvals (thread_id, id, run_id, kind, msg, requested_at, outcome, decision, answer, device, answered_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (thread_id, id) DO UPDATE SET outcome = excluded.outcome, decision = excluded.decision, answer = excluded.answer,
				device = excluded.device, answered_at = excluded.answered_at WHERE approvals.outcome = ?`,
			a.ThreadID, a.ID, a.RunID, a.Kind, a.Msg, formatTime(a.RequestedAt), a.Outcome, a.Decision, a.Answer, a.Device, formatTime(a.AnsweredAt),
			protocol.ApprovalPending)
		return err
	})
}

func (s *SQLite) ExpireApprovals(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE approvals SET outcome = ? WHERE outcome = ?`, protocol.ApprovalExpired, protocol.ApprovalPending)
	return err
}

func (s *SQLite) SaveRun(ctx context.Context, r store.Run) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := scanThread(tx.QueryRowContext(ctx, selectThread+` WHERE id = ?`, r.ThreadID)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO runs (id, thread_id, input, started_at, ended_at, outcome, error, usage) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET ended_at = excluded.ended_at, outcome = excluded.outcome, error = excluded.error, usage = excluded.usage
			WHERE runs.ended_at = ''
			ON CONFLICT DO NOTHING`, // 둘째 절: 같은 input의 다른 실행(runs_input)
			r.ID, r.ThreadID, r.Input, formatTime(r.StartedAt), formatTime(r.EndedAt), r.Outcome, r.Error, string(r.Usage))
		return err
	})
}

func (s *SQLite) Run(ctx context.Context, id string) (store.Run, error) {
	return s.run(ctx, `id`, id)
}

func (s *SQLite) RunByInput(ctx context.Context, input string) (store.Run, error) {
	if input == "" {
		return store.Run{}, store.ErrNotFound
	}
	return s.run(ctx, `input`, input)
}

// run은 열 col(상수만)이 v인 실행을 읽는다.
func (s *SQLite) run(ctx context.Context, col, v string) (r store.Run, err error) {
	var started, ended, usage string
	err = s.db.QueryRowContext(ctx, `SELECT id, thread_id, input, started_at, ended_at, outcome, error, usage FROM runs WHERE `+col+` = ?`, v).
		Scan(&r.ID, &r.ThreadID, &r.Input, &started, &ended, &r.Outcome, &r.Error, &usage)
	if errors.Is(err, sql.ErrNoRows) {
		return r, store.ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if usage != "" {
		r.Usage = []byte(usage)
	}
	if r.StartedAt, err = parseTime(started); err != nil {
		return r, err
	}
	r.EndedAt, err = parseTime(ended)
	return r, err
}

func (s *SQLite) SoulState(ctx context.Context, agentID string) (st store.SoulState, err error) {
	var done string
	err = s.db.QueryRowContext(ctx, `SELECT agent_id, status, display_name, thread_id, sha256, done_at, done_by FROM soul_state WHERE agent_id = ?`, agentID).
		Scan(&st.AgentID, &st.Status, &st.DisplayName, &st.ThreadID, &st.SHA256, &done, &st.DoneBy)
	if errors.Is(err, sql.ErrNoRows) {
		return st, store.ErrNotFound
	}
	if err != nil {
		return st, err
	}
	st.DoneAt, err = parseTime(done)
	return st, err
}

// execer는 *sql.DB와 *sql.Tx가 함께 가진 메서드다(같은 문장을 트랜잭션 안팎에서 쓴다).
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func saveSoulState(ctx context.Context, db execer, st store.SoulState) error {
	_, err := db.ExecContext(ctx, `INSERT INTO soul_state (agent_id, status, display_name, thread_id, sha256, done_at, done_by) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (agent_id) DO UPDATE SET status = excluded.status, display_name = excluded.display_name, thread_id = excluded.thread_id,
			sha256 = excluded.sha256, done_at = excluded.done_at, done_by = excluded.done_by`,
		st.AgentID, st.Status, st.DisplayName, st.ThreadID, st.SHA256, formatTime(st.DoneAt), st.DoneBy)
	return err
}

func (s *SQLite) SaveSoulState(ctx context.Context, st store.SoulState) error {
	return saveSoulState(ctx, s.db, st)
}

func (s *SQLite) SoulProgress(ctx context.Context, agentID string) (p store.SoulProgress, err error) {
	var data, updated string
	err = s.db.QueryRowContext(ctx, `SELECT agent_id, session_id, revision, data, updated_at FROM soul_progress WHERE agent_id = ?`, agentID).
		Scan(&p.AgentID, &p.SessionID, &p.Revision, &data, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return p, store.ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.Data = []byte(data)
	p.UpdatedAt, err = parseTime(updated)
	return p, err
}

// SaveSoulProgress는 계약 10의 조건부 쓰기를 문장 하나로 한다(만들기는 충돌하면 아무것도 안 함, 바꾸기는 revision 조건): 비교와 쓰기 사이가 없다.
func (s *SQLite) SaveSoulProgress(ctx context.Context, p store.SoulProgress) error {
	args := []any{p.AgentID, p.SessionID, p.Revision, string(p.Data), formatTime(p.UpdatedAt)}
	var res sql.Result
	var err error
	if p.Revision == 1 {
		res, err = s.db.ExecContext(ctx, `INSERT INTO soul_progress (agent_id, session_id, revision, data, updated_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (agent_id) DO NOTHING`, args...)
	} else {
		res, err = s.db.ExecContext(ctx, `UPDATE soul_progress SET session_id = ?2, revision = ?3, data = ?4, updated_at = ?5
			WHERE agent_id = ?1 AND revision = ?3 - 1`, args...)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(store.ErrConflict, err)
	}
	return nil
}

func (s *SQLite) EndSoulProgress(ctx context.Context, st store.SoulState) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM soul_progress WHERE agent_id = ?`, st.AgentID); err != nil {
			return err
		}
		return saveSoulState(ctx, tx, st)
	})
}
