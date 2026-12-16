package agenttest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"antee/connector/protocol"
)

// 검사기가 스키마 위반을 실제로 잡는지(통과만 보는 검사기는 쓸모없다).
func TestSchemaErrorsCatchViolations(t *testing.T) {
	env := func(ch, body string) protocol.Envelope {
		return protocol.Envelope{V: 1, ID: "x", Ch: ch, TS: "2026-12-16T00:00:00Z", Body: json.RawMessage(body)}
	}
	long := strings.Repeat("a", 4097)
	for _, c := range []struct {
		env  protocol.Envelope
		want string
	}{
		{env("status", `{"op":"upsert","record":{"id":null,"state":"busy"}}`), "enum"},
		{env("status", `{"op":"upsert","record":{"id":null,"state":"blocked","kind":"later"}}`), "enum"},
		{env("status", `{"op":"upsert","record":{"id":null,"state":"idle","source":"x"}}`), "enum"},
		{env("status", `{"op":"replace","record":{"id":null,"state":"idle"}}`), "enum"},
		{env("status", `{"op":"upsert","record":{"state":"idle"}}`), `required "id"`},
		{env("status", `{"op":"upsert","record":{"id":null,"state":"idle","msg":"`+long+`"}}`), "msg"},
		{env("status", `{"op":"upsert","record":{"id":null,"state":"idle","extra":1}}`), "없는 키"},
		{env("chat", `{}`), "enum"},
		{protocol.Envelope{V: 2, ID: "x", Ch: "agui", TS: "t", Body: json.RawMessage(`{"type":"RUN_STARTED","threadId":"a","runId":"b"}`)}, "const"},
		{env("agui", `{"type":"RUN_BEGUN"}`), "enum"},
		{env("agui", `{"type":"TOOL_CALL_START","toolCallId":"a"}`), `required "toolCallName"`},
		{env("agui", `{"type":"CUSTOM","name":"a","value":1,"bogus":2}`), "없는 키"},
		{env("agui", `{"type":"RUN_FINISHED","threadId":"a","runId":"b","outcome":{"type":"bogus"}}`), "oneOf"},
		{env("agui", `{"type":"TEXT_MESSAGE_CONTENT","messageId":1,"delta":"x"}`), "type string"},
		{env("agui", `{"type":"TEXT_MESSAGE_START","messageId":"m","role":"robot"}`), "enum"},
		{env("agui", `{"type":"RUN_FINISHED","threadId":"a","runId":"b","usage":[{"inputTokens":"1"}]}`), "usage[0]"},
		{env("agui", `{"type":"RUN_STARTED","threadId":"a","runId":"b","timestamp":1.5}`), "integer"},
		{env("status", `{"op":"upsert","record":{"id":null,"state":"working","progress":500}}`), "maximum"},
		{protocol.Envelope{V: 1, ID: "", Ch: "agui", TS: "t", Body: json.RawMessage(`{"type":"RUN_STARTED","threadId":"a","runId":"b"}`)}, "minLength"},
	} {
		errs, err := schemaErrors([]protocol.Envelope{c.env})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(errs, "\n"), c.want) {
			t.Errorf("%s: %q 위반을 못 잡음: %v", c.env.Body, c.want, errs)
		}
	}
	ok, err := schemaErrors([]protocol.Envelope{env("agui", `{"type":"RUN_STARTED","threadId":"a","runId":"b","timestamp":1}`),
		env("status", `{"op":"upsert","record":{"id":null,"state":"blocked","kind":"permission","source":"hermes","msg":"m"}}`)})
	if err != nil || len(ok) > 0 {
		t.Errorf("올바른 봉투에 위반: %v %v", ok, err)
	}
}

// 구현하지 않은 키워드는 위반으로 나온다(조용히 넘기면 검사 구멍이 숨는다).
func TestValidatorRejectsUnknownKeyword(t *testing.T) {
	v := validator{node{}}
	if errs := v.validate(node{"multipleOf": 2.0}, 3.0, "x"); !strings.Contains(strings.Join(errs, ""), "multipleOf") {
		t.Errorf("모르는 키워드를 넘김: %v", errs)
	}
}

// proto 스키마 어디에도 검사기가 모르는 키워드가 없다(검사 중 지나가지 않는 정의까지 전부 훑는다).
func TestValidatorCoversSchemaKeywords(t *testing.T) {
	var walk func(path string, s any)
	walk = func(path string, s any) {
		n, ok := s.(node)
		if !ok {
			return
		}
		for k, val := range n {
			switch {
			case !annotations[k] && !implemented[k]:
				t.Errorf("%s: 구현하지 않은 키워드 %q", path, k)
			case k == "properties" || k == "$defs":
				for name, sub := range asNode(val) {
					walk(path+"/"+k+"/"+name, sub)
				}
			case k == "allOf" || k == "oneOf" || k == "anyOf":
				for i, sub := range anyList(val) {
					walk(fmt.Sprintf("%s/%s/%d", path, k, i), sub)
				}
			case k == "items" || k == "not" || k == "additionalProperties":
				walk(path+"/"+k, val)
			}
		}
	}
	for _, rel := range []string{"schema/envelope.schema.json", "schema/status.schema.json", "vendor/ag-ui/1.0/schema.json"} {
		root, err := load(rel)
		if err != nil {
			t.Fatal(err)
		}
		walk(rel, root)
	}
}
