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
)

// configFile은 설정 폴더 안의 커넥터 설정 파일 이름이다(DESIGN.md §5.1).
const configFile = "connector.json"

// config는 connector.json이다. 지금 쓰는 키만 정의하고 모르는 키는 거절한다(오타가 조용히 무시되지 않게).
// 나머지 키(node·auth·files …)는 그 기능이 생길 때 추가한다.
type config struct {
	Agents []agentConfig `json:"agents"`
}

type agentConfig struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`         // 지금은 "hermes"만
	BaseURL    string `json:"base_url"`     // 루프백만(hermes.NewClient가 검사)
	APIKeyFile string `json:"api_key_file"` // 상대 경로면 설정 폴더 기준. 0600 파일만(ADR-017)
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
		}
		seen[a.ID] = true
	}
	return &c, nil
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
