package agenttest

import (
	"encoding/json"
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
