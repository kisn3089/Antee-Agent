package protocol

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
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
	json.Unmarshal(raw, &d)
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
	} {
		checkFields(t, c.def, c.v, def(t, ag, c.def), false)
	}
	// type 상수가 스키마 EventType enum에 있는지.
	var et struct {
		Enum []string `json:"enum"`
	}
	json.Unmarshal(ag.Defs["EventType"], &et)
	for _, ty := range []string{TypeRunStarted, TypeRunFinished, TypeRunError, TypeTextMessageStart, TypeTextMessageContent, TypeTextMessageEnd, TypeToolCallStart, TypeToolCallEnd, TypeCustom} {
		if !slices.Contains(et.Enum, ty) {
			t.Errorf("EventType에 %s 없음", ty)
		}
	}
}

func TestFieldsMatchAnteeSchema(t *testing.T) {
	checkFields(t, "envelope", Envelope{}, loadSchema(t, "../../proto/schema/envelope.schema.json"), true)
	st := loadSchema(t, "../../proto/schema/status.schema.json")
	checkFields(t, "status body", StatusBody{}, st, true)
	checkFields(t, "StatusRecord", StatusRecord{}, def(t, st, "StatusRecord"), true)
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
		env.Body, _ = json.Marshal(c.body)
		out, _ := json.Marshal(env)
		var want, got any
		json.Unmarshal([]byte(c.frame), &want)
		json.Unmarshal(out, &got)
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s 왕복 불일치\n want %s\n got  %s", name, c.frame, out)
		}
	}
}
