package soul

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// Access는 접근 로그 한 줄이다(SENSORS.md §11 모양, source "soul"). SOUL.md 내용은 넣지 않는다(ADR-032 "접근 로그").
type Access struct {
	At           string `json:"at"`
	Source       string `json:"source"` // 늘 "soul"
	Action       string `json:"action"` // read(분석·초안을 위해 모델에 보냄)·backup·write·refused(한 번짜리 실행이 도구를 써 멈춤)
	AgentID      string `json:"agentId"`
	Device       string `json:"device"` // 요청한 기기(전송 계층 신원)
	SHA256Before string `json:"sha256Before,omitempty"`
	SHA256After  string `json:"sha256After,omitempty"`
	Chars        int    `json:"chars"`
	BackupAt     string `json:"backupAt,omitempty"`
	Tool         string `json:"tool,omitempty"`         // refused: 멈춘 이유가 된 도구 이름(인자 제외)
	AgentSession string `json:"agentSession,omitempty"` // refused: 지우지 않고 남긴 에이전트 쪽 세션 id
}

// 접근 로그 action.
const (
	ActionRead    = "read"
	ActionBackup  = "backup"
	ActionWrite   = "write"
	ActionRefused = "refused"
)

// AccessLog는 설정 폴더의 JSON Lines 파일(0600)에 덧붙인다.
// shortcut: 앱으로 보내는 access.log 메시지·보존 기간(SENSORS.md §11)은 아직 없다, 접근 기록 화면을 만들 때 이 파일을 읽어 보낸다.
type AccessLog struct {
	Path string
	mu   sync.Mutex
}

// Append는 한 줄을 쓴다. At이 비면 지금.
func (l *AccessLog) Append(a Access) error {
	a.Source = "soul"
	if a.At == "" {
		a.At = time.Now().UTC().Format(time.RFC3339)
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.Path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
