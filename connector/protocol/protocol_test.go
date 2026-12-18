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

// jsonFields는 구조체의 JSON 키 → omitempty 여부다. 이름 없이 넣은(embedded) Base의 필드도 펼쳐 센다.
func jsonFields(t reflect.Type) map[string]bool {
	out := map[string]bool{}
	for f := range t.Fields() {
		if f.Anonymous {
			for k, v := range jsonFields(f.Type) {
				out[k] = v
			}
			continue
		}
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		out[name] = strings.Contains(opts, "omitempty")
	}
	return out
}

type schemaDef struct {
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
	AllOf      []struct {
		Ref string `json:"$ref"`
	} `json:"allOf"`
	Defs map[string]json.RawMessage `json:"$defs"`
}

func loadSchema(t *testing.T, path string) schemaDef {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s schemaDef
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// def는 root의 $defs/name을 읽고, allOf로 합쳐지는 정의(BaseEvent·Attributable)의 properties도 모은다.
func def(t *testing.T, root schemaDef, name string) schemaDef {
	t.Helper()
	raw, ok := root.Defs[name]
	if !ok {
		t.Fatalf("$defs/%s 없음", name)
	}
	var d schemaDef
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("$defs/%s: %v", name, err)
	}
	for _, a := range d.AllOf {
		for k, v := range def(t, root, strings.TrimPrefix(a.Ref, "#/$defs/")).Properties {
			d.Properties[k] = v
		}
	}
	return d
}

// Go 구조체의 JSON 키가 스키마와 맞는지 대조한다:
// Go 키는 모두 스키마 properties에 있어야 하고, 스키마 required는 Go에서 omitempty 없이 항상 나가야 한다.
// exact면 스키마 properties도 전부 Go에 있어야 한다(Antee 스키마는 전체를 손으로 옮겼으므로).
func checkFields(t *testing.T, name string, v any, d schemaDef, exact bool) {
	t.Helper()
	got := jsonFields(reflect.TypeOf(v))
	for k := range got {
		if _, ok := d.Properties[k]; !ok {
			t.Errorf("%s: Go 필드 %q가 스키마에 없음", name, k)
		}
	}
	for _, k := range d.Required {
		if omit, ok := got[k]; !ok || omit {
			t.Errorf("%s: 스키마 required %q가 Go에 없거나 omitempty", name, k)
		}
	}
	if exact {
		for k := range d.Properties {
			if _, ok := got[k]; !ok {
				t.Errorf("%s: 스키마 필드 %q가 Go에 없음", name, k)
			}
		}
	}
}

func TestFieldsMatchAGUISchema(t *testing.T) {
	ag := loadSchema(t, "../../proto/vendor/ag-ui/1.0/schema.json")
	for _, c := range []struct {
		def string
		v   any
	}{
		{"RunStartedEvent", RunStarted{}},
		{"RunFinishedEvent", RunFinished{}},
		{"RunFinishedCancelledOutcome", RunOutcome{}},
		{"TokenUsage", TokenUsage{}},
		{"RunErrorEvent", RunError{}},
		{"TextMessageStartEvent", TextMessageStart{}},
		{"TextMessageContentEvent", TextMessageContent{}},
		{"TextMessageEndEvent", TextMessageEnd{}},
		{"ToolCallStartEvent", ToolCallStart{}},
		{"ToolCallEndEvent", ToolCallEnd{}},
		{"CustomEvent", Custom{}},
		{"ActivitySnapshotEvent", ActivitySnapshot{}},
	} {
		checkFields(t, c.def, c.v, def(t, ag, c.def), false)
	}
	// protocol.go의 Type* 상수가 전부 스키마 EventType enum에 있는지. 상수 목록은 소스에서 읽는다(여기 다시 적지 않음).
	var et struct {
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(ag.Defs["EventType"], &et); err != nil {
		t.Fatal(err)
	}
	types := constsWithPrefix(t, "Type")
	if len(types) == 0 {
		t.Fatal("Type* 상수를 못 찾음")
	}
	for name, ty := range types {
		if !slices.Contains(et.Enum, ty) {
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

func TestFieldsMatchAnteeSchema(t *testing.T) {
	checkFields(t, "envelope", Envelope{}, loadSchema(t, "../../proto/schema/envelope.schema.json"), true)
	st := loadSchema(t, "../../proto/schema/status.schema.json")
	checkFields(t, "status body", StatusBody{}, st, true)
	checkFields(t, "StatusRecord", StatusRecord{}, def(t, st, "StatusRecord"), true)
	an := loadSchema(t, "../../proto/schema/antee.schema.json")
	for name, v := range map[string]any{"Hello": Hello{}, "Welcome": Welcome{}, "Agent": Agent{}, "Error": Error{},
		"RunStart": RunStart{}, "RunCancel": RunCancel{}, "ApprovalRespond": ApprovalRespond{}, "ClarifyRespond": ClarifyRespond{}} {
		checkFields(t, name, v, def(t, an, name), true)
	}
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
