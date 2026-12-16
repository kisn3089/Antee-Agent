package summary_test

import (
	"testing"

	"antee/connector/summary"
	"antee/connector/summary/summarytest"
)

func TestRulesContract(t *testing.T) { summarytest.Check(t, summary.Rules{}) }

func TestDefaultContract(t *testing.T) { summarytest.Check(t, summary.Default()) }

func TestRules(t *testing.T) {
	for _, c := range []struct{ tool, input, want string }{
		{"terminal", "rm -rf /Users/Shared/antee-workspace/scratch/x", "폴더 제거 중..."},
		{"terminal", "rm -fr x", "폴더 제거 중..."},
		{"terminal", "rm --recursive x", "폴더 제거 중..."},
		{"terminal", "rm -f a.txt", "파일 제거 중..."},
		{"terminal", "/bin/rm a.txt", "파일 제거 중..."},
		{"terminal", "sudo -u agent rm -R x", "폴더 제거 중..."},
		{"terminal", "cd /tmp && mkdir out", "폴더 생성 중..."},
		{"terminal", "LANG=C FOO=1 git status", "Git 작업 중..."},
		{"terminal", "export X=1; curl -O https://a.b/c", "다운로드 중..."},
		{"terminal", "python3 x.py | tee log", "스크립트 실행 중..."},
		{"terminal", "ls -la ~/Desktop", "폴더 확인 중..."},
		{"terminal", "date '+%Y-%m-%d (%A)'", "날짜 확인 중..."},
		{"terminal", "for i in {1..8} + 3 commands", "명령 실행 중..."},
		{"terminal", "cd /tmp", "명령 실행 중..."},
		{"terminal", "", "명령 실행 중..."},
		{"read_file", "/a/b", "파일 읽기 중..."},
		{"image_generate", "cat", "이미지 생성 중..."},
		{"skill_view", "x", "스킬 호출 중..."},
		{"web_search", "x", "검색 중..."},
		{"mystery", "x", "도구 실행 중..."},
	} {
		if got := (summary.Rules{}).Summarize(c.tool, c.input); got != c.want {
			t.Errorf("Summarize(%q, %q) = %q, want %q", c.tool, c.input, got, c.want)
		}
	}
	if got := summary.Stem("폴더 제거 중..."); got != "폴더 제거" {
		t.Errorf("Stem = %q", got)
	}
}
