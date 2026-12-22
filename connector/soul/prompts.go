package soul

import (
	"crypto/rand"
	_ "embed" // go:embed로 지시문을 넣는다
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 분석·초안 지시문(Hermes 실행의 instructions). 캡처(adapters/hermes/testdata/soul-*.request.json)에 쓴 것과 같은 글이다.
// 입력(기존 SOUL.md·답)은 지시문이 아니라 사용자 메시지 안의 구분자 블록에 데이터로 넣는다(ADR-032 "프롬프트 주입").
var (
	//go:embed prompts/analyze.txt
	analyzeText string
	//go:embed prompts/draft.txt
	draftText string
)

// nonce는 구분자에 붙일 무작위 값이다. 데이터 안에 같은 글이 있으면 다시 뽑는다: 기존 SOUL.md가 블록을 닫고 지시문처럼 보이게 못 한다.
func nonce(data ...string) string {
	for {
		b := make([]byte, 6)
		rand.Read(b)
		n := hex.EncodeToString(b)
		if !strings.Contains(strings.Join(data, "\x00"), n) {
			return n
		}
	}
}

func block(name, n, s string) string {
	return "<<<" + name + "_" + n + "\n" + s + "\n" + name + "_" + n + ">>>"
}

// AnalyzeRun은 기존 SOUL.md를 분석하는 실행의 지시문과 입력이다. 결과는 ParseAnalysis로 읽는다.
func AnalyzeRun(existing string) (instructions, input string) {
	n := nonce(existing)
	return strings.ReplaceAll(analyzeText, "{{NONCE}}", n), block("SOUL_MD", n, existing)
}

// DraftInput은 초안 실행의 데이터다. Existing이 ""면 기존 글을 넘기지 않는다(고치지 않은 기본 문구는 버리고 답만으로 새로 쓴다).
// Answers의 nil 값은 "그대로 두기"(기존 글 유지). Draft·Request는 다시 쓰기 요청일 때만.
type DraftInput struct {
	Existing string
	Answers  map[string]*string
	Draft    string
	Request  string
}

// DraftRun은 초안(또는 다시 쓰기) 실행의 지시문과 입력이다. 답은 JSON으로 넣어 줄바꿈·구분자 흉내를 막는다.
func DraftRun(l *Locale, in DraftInput) (instructions, input string) {
	answers := map[string]*string{}
	for _, id := range Items {
		answers[id] = in.Answers[id]
	}
	a, _ := json.Marshal(answers) // 문자열 포인터 맵이라 실패하지 않는다
	n := nonce(in.Existing, string(a), in.Draft, in.Request)
	var parts []string
	if in.Existing != "" {
		parts = append(parts, block("EXISTING", n, in.Existing))
	}
	parts = append(parts, block("ANSWERS", n, string(a)))
	if in.Request != "" {
		parts = append(parts, block("DRAFT", n, in.Draft), block("REQUEST", n, in.Request))
	}
	heads := make([]string, len(l.Draft.Headings))
	for i, h := range l.Draft.Headings {
		heads[i] = `"` + h + `"`
	}
	instructions = strings.NewReplacer("{{NONCE}}", n, "{{LANGUAGE}}", l.Draft.Language, "{{HEADINGS}}", strings.Join(heads, ", ")).Replace(draftText)
	return instructions, strings.Join(parts, "\n")
}

// Analysis는 분석 결과다(ADR-032 "분석 출력은 JSON 하나").
type Analysis struct {
	Name, Persona, User, Rules bool
	NameValue                  string // 이름 후보. 믿지 않는 글자라 Clean을 거친다
}

// Covered는 이미 있는 항목들이다(Items 순서).
func (a Analysis) Covered() []string {
	var out []string
	for i, ok := range []bool{a.Name, a.Persona, a.User, a.Rules} {
		if ok {
			out = append(out, Items[i])
		}
	}
	return out
}

// ParseAnalysis는 분석 실행의 답을 읽는다. 형식이 틀리면 ok=false이고 호출자는 4항목을 모두 묻는다(묻는 쪽이 안전).
// 모델이 코드 블록으로 감싸도 읽는다. 네 항목의 present가 모두 불린이어야 한다.
func ParseAnalysis(out string) (a Analysis, ok bool) {
	var r struct {
		Name struct {
			Present *bool  `json:"present"`
			Value   string `json:"value"`
		} `json:"name"`
		Persona, User, Rules struct {
			Present *bool `json:"present"`
		}
	}
	if json.Unmarshal([]byte(stripFence(out)), &r) != nil {
		return Analysis{}, false
	}
	for _, p := range []*bool{r.Name.Present, r.Persona.Present, r.User.Present, r.Rules.Present} {
		if p == nil {
			return Analysis{}, false
		}
	}
	a = Analysis{Name: *r.Name.Present, Persona: *r.Persona.Present, User: *r.User.Present, Rules: *r.Rules.Present}
	if a.Name {
		a.NameValue = CleanName(r.Name.Value)
	}
	return a, true
}

// CleanDraft는 초안 실행의 답을 SOUL.md 글로 다듬는다: 앞뒤 공백과, 모델이 감싼 코드 블록을 벗긴다.
func CleanDraft(out string) string { return stripFence(out) }

func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") || !strings.HasSuffix(s, "```") || len(s) < 6 {
		return s
	}
	body := strings.TrimSuffix(s, "```")
	_, body, ok := strings.Cut(body, "\n") // 첫 줄(```markdown 등)을 뺀다
	if !ok {
		return s
	}
	return strings.TrimSpace(body)
}

// CleanName은 모델·사용자가 준 이름 후보를 표시 이름으로 다듬는다: 제어·서식 문자를 지우고, 공백을 하나로, 40자에서 자른다.
func CleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d' {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > MaxNameRunes {
		s = string([]rune(s)[:MaxNameRunes])
	}
	return strings.TrimSpace(s)
}
