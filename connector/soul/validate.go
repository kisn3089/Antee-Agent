package soul

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalid  = errors.New("soul: UTF-8이 아니거나 제어 문자·빈 글")
	ErrTooLarge = errors.New("soul: 글자 수 상한 초과")
)

// CheckText는 사용자가 친 글(답·다시 쓰기 요청·SOUL.md 전문)을 검사한다: UTF-8, NUL·제어 문자 없음(탭·줄바꿈만 허용),
// 공백뿐이 아님, max자 이하. 고치지 않고 그대로 저장하므로 고칠 게 있으면 거절한다.
func CheckText(s string, max int) error {
	if !utf8.ValidString(s) || strings.TrimSpace(s) == "" ||
		strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' || invisible(r) }) {
		return ErrInvalid
	}
	if utf8.RuneCountInString(s) > max {
		return ErrTooLarge
	}
	return nil
}

// ValidName은 표시 이름으로 받을 수 있는가다: 1~40자, 제어·보이지 않는 서식 문자 없음(커넥터가 다시 검증, ADR-032).
func ValidName(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= MaxNameRunes &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || invisible(r) })
}

// invisible은 보이지 않는 서식 문자(Cf: 방향 바꾸기·제로폭 공백 등)다. 이모지 합자에 쓰는 ZWJ만 둔다.
// 보이지 않는 글자로 사람이 미리보기에서 못 보는 지시를 숨기거나 비밀 검사를 피하지 못하게 한다.
func invisible(r rune) bool { return unicode.Is(unicode.Cf, r) && r != '\u200d' }

// secretPatterns는 비밀처럼 보이는 글의 모양이다. 찾으면 저장 전에 사용자에게 한 번 더 묻는다(막지는 않음, ADR-032).
// shortcut: 커넥터 가림 정책(edge redaction 원본, SENSORS.md §9.1)이 아직 없어 여기 표를 둔다, 가림 정책을 만들 때 그 표로 합친다.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}`),                          // OpenAI·Anthropic 키
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})`),   // GitHub 토큰
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),                                   // AWS 키 id
	regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`),                                 // Slack 토큰
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),                                       // Google API 키
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`), // JWT
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)(?:password|passwd|pwd|api[_ -]?key|secret|token|비밀번호|비번|암호)\s*[:=]\s*\S{6,}`),
	regexp.MustCompile(`\b[0-9a-fA-F]{40,}\b`), // 긴 hex(키·해시)
}

// blob은 긴 base64 모양 덩어리 후보다. 대·소문자·숫자가 섞이고 /가 적을 때만 비밀로 본다(경로·낱말 오탐을 줄인다).
var blob = regexp.MustCompile(`[A-Za-z0-9+/_=-]{32,}`)

func randomLooking(s string) bool {
	return strings.Count(s, "/") < 3 && strings.ContainsAny(s, "0123456789") &&
		strings.ContainsFunc(s, unicode.IsUpper) && strings.ContainsFunc(s, unicode.IsLower)
}

// cardNumber는 13~19자리 숫자(공백·- 허용)다. Luhn 검사를 통과할 때만 카드 번호로 본다(전화번호·날짜 오탐을 줄인다).
var cardNumber = regexp.MustCompile(`\b\d(?:[ -]?\d){12,18}\b`)

// SecretLike는 글에 키·토큰·카드 번호 모양이 있는가다.
func SecretLike(s string) bool {
	s = strings.Map(func(r rune) rune { // 제로폭 문자를 끼워 패턴을 끊는 우회를 막는다
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	for _, p := range secretPatterns {
		if p.MatchString(s) {
			return true
		}
	}
	for _, m := range blob.FindAllString(s, -1) {
		if randomLooking(m) {
			return true
		}
	}
	for _, m := range cardNumber.FindAllString(s, -1) {
		if luhn(strings.NewReplacer(" ", "", "-", "").Replace(m)) {
			return true
		}
	}
	return false
}

func luhn(digits string) bool {
	sum := 0
	for i := range len(digits) {
		d, _ := strconv.Atoi(digits[len(digits)-1-i : len(digits)-i])
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}
