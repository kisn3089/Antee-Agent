package summary

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTable(t *testing.T) {
	for _, c := range []struct{ tool, input, progress, approval string }{
		// terminal은 명령이 하나든 여럿이든 같은 문구다(명령 원문은 승인 시트 "자세히 보기"에만).
		{"terminal", "rm -rf /Users/Shared/antee-workspace/scratch/x", "명령어 실행 중...", "명령어 실행"},
		{"terminal", "ls && rm -rf /", "명령어 실행 중...", "명령어 실행"},
		{"terminal", "", "명령어 실행 중...", "명령어 실행"},
		{"read_file", "/a/b", "파일 읽는 중...", "파일 읽기"},
		{"write_file", "/a/b", "파일 쓰는 중...", "파일 쓰기"},
		{"patch", "", "파일 고치는 중...", "파일 고치기"},
		{"clarify", "", "질문하는 중...", "질문하기"},
		{"image_generate", "cat", "이미지 만드는 중...", "이미지 만들기"},
		{"skill_view", "x", "스킬 호출 중...", "스킬 호출"},
		{"web_search", "x", "웹 검색하는 중...", "웹 검색"},
		{"mobile_reminder_create", "x", "미리 알림 만드는 중...", "미리 알림 만들기"},
		{"Read_File", "x", "도구 실행 중...", "도구 실행"}, // 이름은 정확히 같아야 한다(짐작하지 않음)
		{"mystery", "x", "도구 실행 중...", "도구 실행"},
	} {
		if got := Default().Summarize(c.tool, c.input); got != (Phrase{c.progress, c.approval}) {
			t.Errorf("Summarize(%q, %q) = %+v; want %q/%q", c.tool, c.input, got, c.progress, c.approval)
		}
	}
}

// 표가 틀리면 시작할 때 거절한다(문구는 잠금 화면·푸시에 그대로 나간다).
func TestParseRejects(t *testing.T) {
	const fb = `"fallback":{"progress":"도구 실행 중...","approval":"도구 실행"}`
	for _, c := range []struct{ json, want string }{
		{`{` + fb + `,"rules":[{"tool":"a","progress":"","approval":"x"}]}`, "비었거나"},
		{`{` + fb + `,"rules":[{"tool":"a","progress":"가 중...","approval":" x"}]}`, "공백"},
		{`{` + fb + `,"rules":[{"tool":"a","progress":"가\n나 중...","approval":"x"}]}`, "제어 문자"},
		{`{` + fb + `,"rules":[{"tool":"a","progress":"가\u001b[31m 중...","approval":"x"}]}`, "제어 문자"},
		{`{` + fb + `,"rules":[{"tool":"a","progress":"` + strings.Repeat("가", 22) + ` 중...","approval":"x"}]}`, "글자"},
		{`{` + fb + `,"rules":[{"tool":"a","progress":"읽기","approval":"x"}]}`, "끝나야"},
		{`{` + fb + `,"rules":[{"tool":"a","progress":"가 중...","approval":"x"},{"tool":"a","progress":"나 중...","approval":"y"}]}`, "중복"},
		{`{` + fb + `,"rules":[{"progress":"가 중...","approval":"x"}]}`, "tool 없음"},
		{`{` + fb + `,"rules":[{"contains":"a","progress":"가 중...","approval":"x"}]}`, "unknown field"},
		{`{` + fb + `,"rules":[{"tool":"a","progress":"가 중...","approval":"가 중..."}]}`, "명사구"},
		{`{` + fb + `,"rules":[]} {"fallback":{}}`, "뒤에 데이터"},
		{`{` + fb + `,"rules":[{"tool":"a","progres":"가 중...","approval":"x"}]}`, "unknown field"},
		{`{"rules":[]}`, "fallback"},
	} {
		if _, err := Parse([]byte(c.json)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err=%v; want %q", c.json, err, c.want)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if got, err := Load(dir); err != nil || got != Default() {
		t.Errorf("파일 없으면 내장 표: %v %v", got, err)
	}
	p := filepath.Join(dir, FileName)
	if err := os.WriteFile(p, []byte(`{"fallback":{"progress":"일하는 중...","approval":"작업"},"rules":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(dir); err != nil || got.Summarize("terminal", "") != (Phrase{"일하는 중...", "작업"}) {
		t.Errorf("설정 폴더 표가 안 쓰임: %+v %v", got, err)
	}
	if err := os.WriteFile(p, []byte(`{"rules":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Error("틀린 표를 받아들임")
	}
}

func TestMissing(t *testing.T) {
	if got := Missing(Default(), []string{"terminal", "new_tool", "read_file", "Terminal"}); !slices.Equal(got, []string{"new_tool", "Terminal"}) {
		t.Errorf("Missing = %v", got)
	}
}
