package agenttest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/status"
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
		{env("agui", `{"type":"ACTIVITY_SNAPSHOT","messageId":"a.summary","activityType":"antee.tool.summary","content":{"toolCallId":"a"}}`), `required "summary"`},
		{env("agui", `{"type":"ACTIVITY_SNAPSHOT","messageId":"a.summary","activityType":"antee.tool.summary","content":{"toolCallId":"a","summary":"x","command":"rm -rf /"}}`), "없는 키"},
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
	for _, rel := range []string{"schema/envelope.schema.json", "schema/status.schema.json", "schema/antee.schema.json", "vendor/ag-ui/1.0/schema.json"} {
		root, err := load(rel)
		if err != nil {
			t.Fatal(err)
		}
		walk(rel, root)
	}
}

// 계약 7 검사가 요약 누락·id 불일치·힌트 누락을 실제로 잡는지.
func TestCheckSummaryCatchesViolations(t *testing.T) {
	summary := func(id string, h *status.Hint) agent.Event {
		v, _ := json.Marshal(protocol.ToolSummary{ToolCallID: id, Summary: "명령어 실행 중..."})
		return agent.Event{AGUI: protocol.ActivitySnapshot{MessageID: id + ".summary", ActivityType: protocol.ActivityToolSummary, Content: v}, Hint: h}
	}
	good := &status.Hint{Kind: status.KindWorking, Msg: "명령어 실행 중..."}
	for name, rest := range map[string][]agent.Event{
		"요약 없음":       nil,
		"CUSTOM으로 보냄": {{AGUI: protocol.Custom{Name: protocol.ActivityToolSummary}, Hint: good}},
		"다른 이벤트":      {{AGUI: protocol.ToolCallEnd{ToolCallID: "a"}}},
		"id 불일치":      {summary("b", good)},
		"힌트 없음":       {summary("a", nil)},
		"msg 불일치":     {summary("a", &status.Hint{Kind: status.KindWorking, Msg: "rm -rf /"})},
		"형식 위반": {func() agent.Event {
			v, _ := json.Marshal(protocol.ToolSummary{ToolCallID: "a", Summary: "rm -rf /"})
			return agent.Event{AGUI: protocol.ActivitySnapshot{MessageID: "a.summary", ActivityType: protocol.ActivityToolSummary, Content: v},
				Hint: &status.Hint{Kind: status.KindWorking, Msg: "rm -rf /"}}
		}()},
	} {
		rec := &recTB{TB: t}
		checkSummary(rec, 0, "a", rest)
		if rec.n == 0 {
			t.Errorf("%s: 못 잡음", name)
		}
	}
	rec := &recTB{TB: t}
	if checkSummary(rec, 0, "a", []agent.Event{summary("a", good)}); rec.n > 0 {
		t.Error("올바른 요약에 위반")
	}
}

// recTB는 Errorf 횟수만 센다.
type recTB struct {
	testing.TB
	n int
}

func (r *recTB) Errorf(string, ...any) { r.n++ }
func (r *recTB) Helper()               {}

// ACTIVITY_SNAPSHOT에 blocked 힌트를 붙이면 잡는다(정규화가 무시하므로 어댑터가 낸 승인 요청이 사라진다).
func TestCheckEventsCatchesBlockingActivityHint(t *testing.T) {
	ts := protocol.Base{Timestamp: 1}
	evs := func(kind string) []agent.Event {
		return []agent.Event{
			{AGUI: protocol.RunStarted{Base: ts}},
			{AGUI: protocol.ActivitySnapshot{MessageID: "x", ActivityType: "other", Base: ts}, Hint: &status.Hint{Kind: kind}},
			{AGUI: protocol.RunFinished{Base: ts}},
		}
	}
	rec := &recTB{TB: t}
	if checkEvents(rec, evs(protocol.KindPermission)); rec.n == 0 {
		t.Error("ACTIVITY_SNAPSHOT의 permission 힌트를 못 잡음")
	}
	rec = &recTB{TB: t}
	if checkEvents(rec, evs(status.KindWorking)); rec.n > 0 {
		t.Error("working 힌트에 위반")
	}
}
