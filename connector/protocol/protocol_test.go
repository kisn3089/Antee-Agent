package protocol

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// 구조체 필드는 proto/ 스키마에서 생성하므로(protocol_gen.go) 필드 대조는 cmd/protogen의 TestUpToDate가 맡는다.
// 여기서는 손으로 쓴 Type* 상수가 스키마 EventType enum에 있는지만 본다. 상수 목록은 소스에서 읽는다(여기 다시 적지 않음).
func TestTypeConstsInAGUISchema(t *testing.T) {
	b, err := os.ReadFile("../../proto/vendor/ag-ui/1.0/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Defs struct {
			EventType struct {
				Enum []string `json:"enum"`
			} `json:"EventType"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	types := constsWithPrefix(t, "Type")
	if len(types) == 0 {
		t.Fatal("Type* 상수를 못 찾음")
	}
	for name, ty := range types {
		if !slices.Contains(s.Defs.EventType.Enum, ty) {
			t.Errorf("%s = %q가 EventType에 없음", name, ty)
		}
	}
}

// constsWithPrefix는 protocol.go를 구문 분석해 이름이 prefix로 시작하는 문자열 상수(이름 → 값)를 모은다.
func constsWithPrefix(t *testing.T, prefix string) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "protocol.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool { // 구문 트리의 모든 노드를 돈다
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, id := range vs.Names[:min(len(vs.Names), len(vs.Values))] { // 값 없는 선언(var x int)은 건너뜀
			if lit, ok := vs.Values[i].(*ast.BasicLit); ok && strings.HasPrefix(id.Name, prefix) && lit.Kind == token.STRING {
				out[id.Name], _ = strconv.Unquote(lit.Value)
			}
		}
		return true
	})
	return out
}

// PROTOCOL.md §2·§4.7 예시가 Go 타입을 거쳐도 같은 JSON으로 돌아오는지.
func TestRoundTripDocExamples(t *testing.T) {
	for name, c := range map[string]struct {
		frame string
		body  any
	}{
		"§2 agui": {`{"v":1,"id":"b6f1-uuid","ch":"agui","ts":"2026-12-11T14:41:00+09:00","agentId":"hermes","threadId":"t_123","runId":"r_456",
			"body":{"type":"TEXT_MESSAGE_CONTENT","messageId":"m_1","delta":"안녕"}}`, &TextMessageContent{}},
		"§4.7 status": {`{"v":1,"id":"x","ch":"status","ts":"2026-12-11T14:41:03+09:00","agentId":"hermes",
			"body":{"op":"upsert","record":{"id":null,"state":"working","progress":65,"app":"hermes","msg":"PR 리뷰 코멘트 정리 중"}}}`, &StatusBody{}},
		"§4.3 record": {`{"v":1,"id":"y","ch":"status","ts":"2026-12-11T14:41:03+09:00",
			"body":{"op":"upsert","record":{"agentId":"hermes","id":"deploy/us-east","state":"blocked","kind":"permission","progress":40,"app":"hermes",
			"title":"us-east 배포","msg":"프로덕션 DB 마이그레이션을 실행해도 될까요?","source":"agui","updatedAt":"2026-12-11T14:41:03+09:00","approvalId":"ap_789"}}}`, &StatusBody{}},
	} {
		var env Envelope
		if err := json.Unmarshal([]byte(c.frame), &env); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := json.Unmarshal(env.Body, c.body); err != nil {
			t.Fatalf("%s body: %v", name, err)
		}
		var err error
		if env.Body, err = json.Marshal(c.body); err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		var want, got any
		if err := json.Unmarshal([]byte(c.frame), &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s 왕복 불일치\n want %s\n got  %s", name, c.frame, out)
		}
	}
}
