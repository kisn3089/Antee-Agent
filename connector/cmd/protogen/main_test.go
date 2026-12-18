package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 디스크의 생성 파일(Go·Swift)이 지금 스키마에서 다시 만든 것과 바이트까지 같은지 본다.
// 실패하면 스키마만 고치고 생성을 안 한 것이다: proto/gen.sh를 실행하고 결과를 같이 커밋한다.
func TestUpToDate(t *testing.T) {
	const root = "../../.."
	out, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	again, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range out {
		if !bytes.Equal(want, again[p]) {
			t.Errorf("%s: 같은 입력인데 출력이 다름(비결정적)", p)
		}
		got, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			t.Errorf("%s: %v (proto/gen.sh 실행 필요)", p, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s가 스키마와 어긋남: proto/gen.sh를 실행할 것", p)
		}
	}
}

func TestRejectsUnsupported(t *testing.T) {
	for name, c := range map[string]struct{ schema, want string }{
		"키워드":         {`{"type":"object","properties":{"a":{"anyOf":[{"type":"string"}]}}}`, "지원하지 않는 키워드"},
		"not 모양":      {`{"not":{"type":"string"}}`, `{"type":"null"}만 지원`},
		"열린 객체 스키마":   {`{"type":"object","additionalProperties":{"type":"string"}}`, "불리언 값만 지원"},
		"다른 파일 참조":    {`{"type":"object","properties":{"a":{"$ref":"other.json#/x"}}}`, "같은 파일의 #/$defs/만"},
		"판별 불가 oneOf": {`{"oneOf":[{"type":"string"},{"type":"string","minLength":1}]}`, "판별할 수 없는 oneOf"},
		"인라인 객체":      {`{"type":"object","properties":{"a":{"type":"object","properties":{"b":{"type":"string"}}}}}`, "인라인 객체"},
	} {
		f, err := parseFile("t.json", []byte(c.schema))
		if err == nil {
			_, err = genSwift(f, "", "T")
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: 오류 %v, want %q", name, err, c.want)
		}
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{"agentId": "AgentID", "ts": "TS", "agui": "AGUI", "toolCallId": "ToolCallID", "v": "V", "rawEvent": "RawEvent"} {
		if got := goField(in); got != want {
			t.Errorf("goField(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"TEXT_MESSAGE_START": "textMessageStart", "tool-call": "toolCall", "hello": "hello"} {
		if got := caseName(in); got != want {
			t.Errorf("caseName(%q) = %q, want %q", in, got, want)
		}
	}
}
