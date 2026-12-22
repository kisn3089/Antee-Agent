package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"antee/connector/adapters/hermes"
)

// configFile은 설정 폴더 안의 커넥터 설정 파일 이름이다(DESIGN.md §5.1).
const configFile = "connector.json"

// config는 connector.json이다. 지금 쓰는 키만 정의하고 모르는 키는 거절한다(오타가 조용히 무시되지 않게).
// 나머지 키(files …)는 그 기능이 생길 때 추가한다.
type config struct {
	Node    nodeConfig    `json:"node"`
	Auth    authConfig    `json:"auth"`
	Agents  []agentConfig `json:"agents"`
	Storage storageConfig `json:"storage"`
}

// storageConfig.SQLitePath는 대화 기록 파일이다(ADR-030). 없으면 설정 폴더의 connector.db, 상대 경로면 설정 폴더 기준.
type storageConfig struct {
	SQLitePath string `json:"sqlite_path"`
}

// defaultHostname은 커넥터의 tailnet 노드 이름 기본값이다(MagicDNS: antee.<tailnet>.ts.net).
const defaultHostname = "antee"

type nodeConfig struct {
	Hostname string `json:"hostname"` // 없으면 defaultHostname
}

// authConfig.AllowUsers는 페어링할 수 있는 tailnet 사용자(로그인 이름)다. 커넥터 노드를 로그인한 사용자는 적지 않아도 늘 허용.
type authConfig struct {
	AllowUsers []string `json:"allow_users"`
}

type agentConfig struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`         // 지금은 "hermes"만
	BaseURL    string `json:"base_url"`     // 루프백만(hermes.NewClient가 검사)
	APIKeyFile string `json:"api_key_file"` // 상대 경로면 설정 폴더 기준. 0600 파일만(ADR-017)
	HermesBin  string `json:"hermes_bin"`   // 킬 스위치가 부를 hermes CLI 절대 경로. 없으면 ~/.local/bin/hermes(설치 스크립트 위치)
	// SOUL 온보딩(ADR-032): HermesProfile은 이 에이전트의 Hermes 프로필(""=기본, SOUL.md 위치와 refresh-prompts -p),
	// SoulModel은 분석·초안 실행의 model(""면 Hermes 기본 모델).
	HermesProfile string `json:"hermes_profile"`
	SoulModel     string `json:"soul_model"`
}

// anteeHome은 설정 폴더다. ANTEE_HOME이 있으면 그것, 없으면 ~/.antee.
func anteeHome() (string, error) {
	if h := os.Getenv("ANTEE_HOME"); h != "" {
		return h, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".antee"), nil
}

func loadConfig(home string) (*config, error) {
	b, err := os.ReadFile(filepath.Join(home, configFile))
	if err != nil {
		return nil, err
	}
	var c config
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields() // 철자가 다른 키만 잡는다. encoding/json은 대소문자를 무시하고 중복 키는 뒤 값을 쓴다
	if err := d.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", configFile, err)
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, fmt.Errorf("%s: JSON 값 뒤에 데이터가 더 있음", configFile)
	}
	if c.Node.Hostname == "" {
		c.Node.Hostname = defaultHostname
	}
	if !validHostname(c.Node.Hostname) {
		return nil, fmt.Errorf("%s: node.hostname은 영문 소문자·숫자·-로 63자 이하: %q", configFile, c.Node.Hostname)
	}
	for i, u := range c.Auth.AllowUsers {
		if strings.TrimSpace(u) != u || u == "" {
			return nil, fmt.Errorf("%s: auth.allow_users[%d]가 비었거나 앞뒤 공백: %q", configFile, i, u)
		}
	}
	switch p := &c.Storage.SQLitePath; {
	case *p == "":
		*p = filepath.Join(home, "connector.db")
	case strings.HasPrefix(*p, "~"):
		return nil, fmt.Errorf("%s: storage.sqlite_path: ~는 펼치지 않음: %q", configFile, *p)
	case !filepath.IsAbs(*p):
		*p = filepath.Join(home, *p)
	}
	if len(c.Agents) == 0 {
		return nil, fmt.Errorf("%s: agents가 비었음", configFile)
	}
	seen := map[string]bool{}
	for i, a := range c.Agents {
		switch {
		case a.ID == "" || seen[a.ID]:
			return nil, fmt.Errorf("%s: agents[%d]: id가 없거나 중복: %q", configFile, i, a.ID)
		case a.Kind != "hermes":
			return nil, fmt.Errorf("%s: agents[%d]: 모르는 kind %q", configFile, i, a.Kind)
		case a.BaseURL == "" || a.APIKeyFile == "":
			return nil, fmt.Errorf("%s: agents[%d]: base_url·api_key_file 필요", configFile, i)
		case a.HermesBin != "" && !filepath.IsAbs(a.HermesBin):
			return nil, fmt.Errorf("%s: agents[%d]: hermes_bin은 절대 경로: %q", configFile, i, a.HermesBin)
		case len(a.SoulModel) > 200 || strings.ContainsFunc(a.SoulModel, unicode.IsControl):
			return nil, fmt.Errorf("%s: agents[%d]: soul_model이 너무 길거나 제어 문자가 있음", configFile, i)
		}
		if _, err := hermes.SoulPath("/", a.HermesProfile); err != nil { // 경로 조각이 되므로 시작할 때 막는다
			return nil, fmt.Errorf("%s: agents[%d]: hermes_profile: %w", configFile, i, err)
		}
		seen[a.ID] = true
	}
	return &c, nil
}

// hermesBin은 킬 스위치가 부를 hermes CLI 경로를 정하고 실행 파일인지 본다. 없으면 킬 스위치가 조용히
// 망가지므로 시작을 막는다(launchd는 PATH가 짧아 이름만으로 찾지 않는다).
func hermesBin(path string) (string, error) {
	if path == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(h, ".local", "bin", "hermes")
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("hermes_bin(킬 스위치용): %w", err)
	}
	if !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return "", fmt.Errorf("hermes_bin(킬 스위치용) %s: 실행 파일이 아님", path)
	}
	return path, nil
}

// validHostname은 DNS 레이블 하나인지 본다(MagicDNS 이름의 첫 칸).
func validHostname(h string) bool {
	if len(h) > 63 || h[0] == '-' || h[len(h)-1] == '-' {
		return false
	}
	for _, r := range h {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// readKey는 API 키 파일을 읽는다. 그룹·다른 사용자가 읽을 수 있는 파일은 거절한다.
// 에러 메시지에는 경로만 넣고 내용은 절대 넣지 않는다.
func readKey(home, path string) (string, error) {
	if strings.HasPrefix(path, "~") {
		return "", fmt.Errorf("키 파일 %s: ~는 펼치지 않음. 설정 폴더 기준 상대 경로나 절대 경로를 쓸 것", path)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(home, path)
	}
	// FIFO 등은 열 때 멈출 수 있어 열기 전에 거른다. 그 사이 바뀌는 경우는 아래 f.Stat이 다시 잡는다.
	if st, err := os.Stat(path); err != nil {
		return "", err
	} else if !st.Mode().IsRegular() {
		return "", fmt.Errorf("키 파일 %s: 일반 파일이 아님", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat() // 연 파일 자체를 검사(경로를 다시 보면 그 사이 바뀔 수 있다)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("키 파일 %s: 0600 일반 파일이어야 함(지금 %v)", path, st.Mode())
	}
	b, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(string(b))
	if key == "" {
		return "", errors.New("키 파일 " + path + ": 비었음")
	}
	return key, nil
}

// hermesHome은 Hermes 설정 폴더다. HERMES_HOME이 있으면 그것(Hermes와 같은 규칙), 없으면 ~/.hermes.
func hermesHome() (string, error) {
	if h := os.Getenv("HERMES_HOME"); h != "" {
		if !filepath.IsAbs(h) {
			return "", fmt.Errorf("HERMES_HOME은 절대 경로: %q", h)
		}
		return h, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".hermes"), nil
}
