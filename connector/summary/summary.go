// Package summary는 도구 호출을 모바일에서 보일 짧은 한국어 문구("파일 읽는 중...")로 바꾼다.
// 명령 원문은 길고 경로·인자가 들어 있어 타임라인 기본 표시·잠금 화면·푸시·워치에 쓰지 않는다(PROTOCOL.md §4.8).
// 커넥터에는 LLM이 없으므로 기본 구현은 문구 표(tool-phrases.json)다. 나중에 로컬 모델 요약기로 바꿀 수 있게 계약 뒤에 둔다(DESIGN.md §14).
package summary

import (
	"bytes"
	_ "embed" // go:embed로 기본 문구 표를 바이너리에 넣는다
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FileName은 문구 표 파일 이름이다. 커넥터 설정 폴더에 같은 이름의 파일이 있으면 기본 표 대신 쓴다(Load).
// Hermes 도구·스킬이 바뀔 때 훅이 이 파일만 고치면 되게 Go 코드 밖에 둔다.
const FileName = "tool-phrases.json"

// Suffix는 모든 진행 문구의 끝이다.
const Suffix = " 중..."

// MaxRunes는 문구 하나의 최대 글자 수다(잠금 화면·워치 한 줄).
const MaxRunes = 24

// Phrase는 도구 하나의 두 가지 문구다. Progress는 진행 표시("파일 읽는 중..."),
// Approval은 승인 대기 상태 msg의 명사구("파일 읽기" → "파일 읽기 승인 필요 · <위험 규칙>").
type Phrase struct {
	Progress string `json:"progress"`
	Approval string `json:"approval"`
}

// Summarizer는 도구 호출 하나를 문구로 바꾸는 계약이다. 계약 테스트: summarytest.Check (모든 구현이 같은 스위트를 돌린다).
// tool은 에이전트의 도구 이름(Hermes "terminal"·"read_file" …), input은 명령 원문 같은 미리보기(없으면 "").
// 결과는 문구 표(Table.Vocabulary) 안의 항목이어야 하고, 같은 입력엔 같은 출력이다:
// 어휘가 고정이라 경로·인자 같은 원문 조각이 구조적으로 섞일 수 없다.
type Summarizer interface {
	Summarize(tool, input string) Phrase
}

// rule은 표의 한 줄이다. 도구 이름이 정확히 같을 때만 쓴다.
// 이름 조각(contains) 규칙은 두지 않는다: "code"가 "unicode_x"에 걸리듯 짐작이 틀린 문구를 낼 수 있어서,
// 표는 실제 도구 목록(GET /v1/toolsets 캡처)의 이름을 전부 적고 모르는 도구는 Fallback으로 둔다(Missing으로 빠진 이름을 찾음).
type rule struct {
	Tool string `json:"tool"`
	Phrase
}

// Table은 문구 표 기반 요약기다. 도구 이름이 정확히 같은 줄, 없으면 Fallback.
// 명령 원문(input)은 보지 않는다: terminal은 명령이 하나든 여럿이든 "명령어 실행 중..."이라 요약이 명령을 잘못 말할 일이 없다.
type Table struct {
	Fallback Phrase `json:"fallback"`
	Rules    []rule `json:"rules"`
}

//go:embed tool-phrases.json
var defaultJSON []byte

var def = func() *Table {
	t, err := Parse(defaultJSON)
	if err != nil {
		panic("summary: 기본 " + FileName + ": " + err.Error()) // 내장 파일이 틀리면 빌드 직후 테스트에서 바로 드러난다
	}
	return t
}()

// Default는 내장 문구 표다.
func Default() *Table { return def }

// Load는 설정 폴더 dir의 FileName이 있으면 그 표를, 없으면 내장 표를 돌려준다. 파일이 있는데 틀리면 에러(시작 실패).
func Load(dir string) (*Table, error) {
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	return t, nil
}

// Parse는 문구 표 JSON을 읽고 검증한다. 문구가 앱·잠금 화면에 그대로 나가므로 시작할 때 모두 검사한다.
func Parse(b []byte) (*Table, error) {
	var t Table
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields() // 오타 난 키가 조용히 무시되지 않게
	if err := d.Decode(&t); err != nil {
		return nil, err
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF { // 값 뒤에 무엇이든 더 있으면 거절(Decode는 첫 값만 읽는다)
		return nil, errors.New("JSON 값 뒤에 데이터가 더 있음")
	}
	if err := checkPhrase(t.Fallback); err != nil {
		return nil, fmt.Errorf("fallback: %w", err)
	}
	seen := map[string]bool{}
	for i, r := range t.Rules {
		if r.Tool == "" {
			return nil, fmt.Errorf("rules[%d]: tool 없음", i)
		}
		if seen[r.Tool] {
			return nil, fmt.Errorf("rules[%d]: tool %q 중복", i, r.Tool)
		}
		seen[r.Tool] = true
		if err := checkPhrase(r.Phrase); err != nil {
			return nil, fmt.Errorf("rules[%d] %s: %w", i, r.Tool, err)
		}
	}
	return &t, nil
}

// CheckProgress는 진행 문구 하나의 형식(한 줄·길이·" 중..." 끝)을 검사한다. 문구 표 밖의 요약기 결과를 볼 때도 쓴다(agenttest).
func CheckProgress(s string) error {
	if err := checkText(s); err != nil {
		return err
	}
	if !strings.HasSuffix(s, Suffix) {
		return fmt.Errorf("진행 문구 %q: %q로 끝나야 함", s, Suffix)
	}
	return nil
}

func checkPhrase(p Phrase) error {
	if err := CheckProgress(p.Progress); err != nil {
		return err
	}
	if err := checkText(p.Approval); err != nil {
		return err
	}
	if strings.HasSuffix(p.Approval, Suffix) { // 승인 문구는 "<명사구> 승인 필요"로 이어 붙는다
		return fmt.Errorf("승인 문구 %q: 명사구여야 함(%q로 끝나면 안 됨)", p.Approval, Suffix)
	}
	return nil
}

func checkText(s string) error {
	if s == "" || strings.TrimSpace(s) != s {
		return fmt.Errorf("문구 %q: 비었거나 앞뒤 공백", s)
	}
	if n := utf8.RuneCountInString(s); n > MaxRunes {
		return fmt.Errorf("문구 %q: %d글자 > %d", s, n, MaxRunes)
	}
	if strings.ContainsFunc(s, unicode.IsControl) { // 줄바꿈도 제어 문자라 한 줄이 보장된다
		return fmt.Errorf("문구 %q: 제어 문자", s)
	}
	return nil
}

func (t *Table) Summarize(tool, _ string) Phrase {
	for _, r := range t.Rules {
		if r.Tool == tool {
			return r.Phrase
		}
	}
	return t.Fallback
}

// Missing은 tools 중 표에 줄이 없는(Fallback으로 떨어지는) 이름을 돌려준다.
// 에이전트 도구 목록(Hermes GET /v1/toolsets)과 표를 맞춰 볼 때 쓴다. 이벤트 경로에서는 부르지 않는다.
func Missing(t *Table, tools []string) []string {
	var out []string
	for _, name := range tools {
		if !slices.ContainsFunc(t.Rules, func(r rule) bool { return r.Tool == name }) {
			out = append(out, name)
		}
	}
	return out
}

// Vocabulary는 이 표가 낼 수 있는 문구 전체(공개 어휘)다.
func (t *Table) Vocabulary() []Phrase {
	v := []Phrase{t.Fallback}
	for _, r := range t.Rules {
		v = append(v, r.Phrase)
	}
	return v
}
