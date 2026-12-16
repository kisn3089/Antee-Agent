package summary

import (
	"testing"
	"unicode"
	"unicode/utf8"
)

// 공개 어휘 자체가 모바일 한 줄 조건을 지키고, 규칙 표의 모든 값이 어휘 안에 있는지(SSOT 대조).
func TestPhrases(t *testing.T) {
	for _, p := range Phrases {
		if n := utf8.RuneCountInString(p + Suffix); n > 24 || p == "" {
			t.Errorf("%q: %d글자", p, n)
		}
		for _, r := range p {
			if unicode.IsControl(r) {
				t.Errorf("%q: 제어 문자", p)
			}
		}
	}
	var all []string
	for _, v := range tools {
		all = append(all, v)
	}
	for _, v := range commands {
		all = append(all, v)
	}
	for _, p := range toolParts {
		all = append(all, p.stem)
	}
	for _, v := range all {
		if !IsPhrase(v) {
			t.Errorf("표의 %q가 Phrases에 없음", v)
		}
	}
}

func TestRules(t *testing.T) {
	for _, c := range []struct {
		tool, input, want string
		sure              bool
	}{
		{"terminal", "rm -rf /Users/Shared/antee-workspace/scratch/x", "폴더 제거 중...", true},
		{"terminal", "rm -fr x", "폴더 제거 중...", true},
		{"terminal", "rm --recursive x", "폴더 제거 중...", true},
		{"terminal", "rm -f a.txt", "파일 제거 중...", true},
		{"terminal", "/bin/rm a.txt", "파일 제거 중...", true},
		{"terminal", "sudo -u agent rm -R x", "폴더 제거 중...", true},
		{"terminal", "sudo -iu agent rm x", "파일 제거 중...", true},
		{"terminal", "nice -n 10 rm x", "파일 제거 중...", true},
		{"terminal", "LANG=C FOO=1 git status", "Git 작업 중...", true},
		{"terminal", "ls -la ~/Desktop", "폴더 확인 중...", true},
		{"terminal", "find . -name '*.md'", "폴더 확인 중...", true},
		// 확신 없음 → Generic (승인 시트가 명령을 펼침)
		{"terminal", "ls && rm -rf /", "명령 실행 중...", false},
		{"terminal", "echo hi > x; rm -rf y", "명령 실행 중...", false},
		{"terminal", "find . -delete", "명령 실행 중...", false},
		{"terminal", "find . -exec rm {} +", "명령 실행 중...", false},
		{"terminal", "xargs rm", "명령 실행 중...", false},
		{"terminal", "(rm x)", "명령 실행 중...", false},
		{"terminal", "rm $(cat list)", "명령 실행 중...", false},
		{"terminal", "rm `cat list`", "명령 실행 중...", false},
		{"terminal", "cat < x", "명령 실행 중...", false},
		{"terminal", "rm a || rm b", "명령 실행 중...", false},
		{"terminal", "rm a\nrm b", "명령 실행 중...", false},
		{"terminal", "cd /tmp && mkdir out", "명령 실행 중...", false},
		{"terminal", "date '+%Y-%m-%d (%A)'", "명령 실행 중...", false},
		{"terminal", "for i in {1..8} + 3 commands", "명령 실행 중...", false},
		{"terminal", "sudo", "명령 실행 중...", false},
		{"terminal", "", "명령 실행 중...", false},
		{"read_file", "/a/b", "파일 읽기 중...", true},
		{"image_generate", "cat", "이미지 생성 중...", true},
		{"skill_view", "x", "스킬 호출 중...", true},
		{"web_search", "x", "검색 중...", true},
		{"mystery", "x", "도구 실행 중...", true},
	} {
		if got, sure := (Rules{}).Summarize(c.tool, c.input); got != c.want || sure != c.sure {
			t.Errorf("Summarize(%q, %q) = %q,%v; want %q,%v", c.tool, c.input, got, sure, c.want, c.sure)
		}
	}
	if got := Stem("폴더 제거 중..."); got != "폴더 제거" {
		t.Errorf("Stem = %q", got)
	}
}
