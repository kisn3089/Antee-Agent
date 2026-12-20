package sqlite

import "testing"

// Pragma는 연결의 설정 값을 읽는다. _test.go라 테스트에서만 보인다.
func Pragma(t *testing.T, s *SQLite, name string) (v string) {
	t.Helper()
	if err := s.db.QueryRow(`PRAGMA ` + name).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
