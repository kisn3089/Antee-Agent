// Package soul은 SOUL 온보딩(DESIGN.md ADR-032, PROTOCOL.md §6C)의 어댑터와 무관한 순수 부품이다: 질문 단계 리소스(로캘별),
// 분석·초안 지시문, 분석 결과 파서, 글 검증, 비밀 모양 검사, 접근 로그. 진행·저장 흐름은 connector/session(soul.go)이 쓴다.
package soul

import (
	"bytes"
	_ "embed" // go:embed로 기본 단계 리소스를 넣는다
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"antee/connector/protocol"
)

// FileName은 단계 리소스 파일 이름이다. 커넥터 설정 폴더에 같은 이름의 파일이 있으면 내장 리소스 대신 쓴다(Load,
// PERMISSIONS.md §3.5·summary.Load와 같은 방식). 질문 문구를 앱 배포 없이 고칠 수 있다.
const FileName = "soul-steps.json"

// DefaultLocale은 모르는 로캘일 때 쓰는 문구다.
const DefaultLocale = "ko"

// Items는 묻는 항목과 그 순서다.
var Items = []string{protocol.SoulItemName, protocol.SoulItemPersona, protocol.SoulItemUser, protocol.SoulItemRules}

// 글자 상한(ADR-032 "크기 제한"). 이름은 표시 이름 상한과 같다.
const (
	MaxNameRunes     = 40
	MaxAnswerRunes   = 2000
	MaxRevisionRunes = 500
	MaxContentRunes  = 20000 // Hermes SOUL.md 최소 상한(context_file_max_chars)과 같아 어떤 모델에서도 잘리지 않는다
	MaxRevisions     = 10
)

// Locale은 한 언어의 문구 묶음이다.
type Locale struct {
	ThreadTitle string              `json:"threadTitle,omitempty"` // 쓰지 않음: 온보딩은 기본 채팅에 남는다(ADR-032). 옛 soul-steps.json이 시작을 막지 않게 받기만 한다
	Steps       []protocol.SoulStep `json:"steps"`
	Texts       protocol.SoulTexts  `json:"texts"`
	Status      struct {
		Analyzing string `json:"analyzing"`
		Drafting  string `json:"drafting"`
	} `json:"status"`
	Draft struct {
		Language string   `json:"language"`
		Headings []string `json:"headings"`
	} `json:"draft"`
}

// Steps는 로캘 → 문구다.
type Steps map[string]*Locale

//go:embed steps.json
var defaultJSON []byte

var def = func() Steps {
	s, err := Parse(defaultJSON)
	if err != nil {
		panic("soul: 기본 " + FileName + ": " + err.Error())
	}
	return s
}()

// Default는 내장 리소스다.
func Default() Steps { return def }

// Load는 설정 폴더 dir의 FileName이 있으면 그것을, 없으면 내장 리소스를 돌려준다. 파일이 있는데 틀리면 에러(시작 실패).
func Load(dir string) (Steps, error) {
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return nil, err
	}
	s, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	return s, nil
}

// Parse는 리소스를 읽고 검증한다: 기본 로캘이 있고, 로캘마다 네 항목을 Items 순서대로, 글자 상한 안에서, 문구가 비지 않게.
func Parse(b []byte) (Steps, error) {
	var s Steps
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return nil, err
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("JSON 값 뒤에 데이터가 더 있음")
	}
	if s[DefaultLocale] == nil {
		return nil, fmt.Errorf("기본 로캘 %q가 없음", DefaultLocale)
	}
	for name, l := range s {
		if l == nil {
			return nil, fmt.Errorf("로캘 %q가 null", name)
		}
		if err := l.validate(); err != nil {
			return nil, fmt.Errorf("로캘 %q: %w", name, err)
		}
	}
	return s, nil
}

func (l *Locale) validate() error {
	if len(l.Steps) != len(Items) {
		return fmt.Errorf("단계는 %d개여야 함", len(Items))
	}
	for i, st := range l.Steps {
		limit := MaxAnswerRunes
		if st.ID == protocol.SoulItemName {
			limit = MaxNameRunes
		}
		switch {
		case st.ID != Items[i]:
			return fmt.Errorf("단계 %d는 %q여야 함(지금 %q)", i, Items[i], st.ID)
		case strings.TrimSpace(st.Prompt) == "":
			return fmt.Errorf("%s: prompt가 빔", st.ID)
		case st.MaxChars < 1 || st.MaxChars > limit:
			return fmt.Errorf("%s: maxChars는 1~%d", st.ID, limit)
		case st.Answer != "" || st.Kept != nil || st.Keepable:
			return fmt.Errorf("%s: answer·kept·keepable은 커넥터가 채운다", st.ID)
		case slices.Contains(st.Suggestions, ""):
			return fmt.Errorf("%s: 빈 보기", st.ID)
		case st.DefaultAnswer != "" && (CheckText(st.DefaultAnswer, st.MaxChars) != nil || st.ID == protocol.SoulItemName && !ValidName(st.DefaultAnswer)):
			return fmt.Errorf("%s: defaultAnswer가 답으로 쓸 수 없는 글", st.ID)
		}
	}
	t := l.Texts
	for _, v := range []string{t.ConfirmExisting, t.Keep, t.Reask, t.Later, t.Consent, t.SecretWarning, t.TooLarge, l.Status.Analyzing, l.Status.Drafting, l.Draft.Language} {
		if strings.TrimSpace(v) == "" {
			return errors.New("빈 문구가 있음(texts·status·draft.language)")
		}
	}
	if len(l.Draft.Headings) != len(Items) || slices.Contains(l.Draft.Headings, "") {
		return fmt.Errorf("draft.headings는 빈 것 없이 %d개", len(Items))
	}
	return nil
}

// For는 로캘에 맞는 문구다: 같은 이름, 없으면 언어 부분(en-US → en), 그래도 없으면 DefaultLocale.
func (s Steps) For(locale string) *Locale {
	locale = strings.ToLower(locale)
	if l := s[locale]; l != nil {
		return l
	}
	lang, _, _ := strings.Cut(locale, "-")
	if l := s[lang]; l != nil {
		return l
	}
	return s[DefaultLocale]
}

// Step은 항목 id의 단계를 복사해 돌려준다(보기 목록도 복사: 진행마다 고쳐 써도 리소스가 바뀌지 않게).
func (l *Locale) Step(id string) protocol.SoulStep {
	for _, st := range l.Steps {
		if st.ID == id {
			st.Suggestions = append([]string{}, st.Suggestions...)
			return st
		}
	}
	panic("soul: 모르는 항목 " + id) // Items 밖의 id는 커넥터 코드 오류다
}
