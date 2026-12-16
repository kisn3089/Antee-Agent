// Package agenttest는 agent.Adapter 계약 테스트다. 모든 어댑터 구현이 자기 캡처를 넣어 같은 스위트를 돌린다.
package agenttest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/status"
)

// Check는 inputs를 실행 하나로 흘리고(fail이 비어 있지 않으면 끝에 Fail) 계약(agent.Adapter 문서 1~6)과
// proto/schema를 검사한 뒤 봉투를 돌려준다. 골든 비교는 호출자 몫.
func Check[In any](t *testing.T, a agent.Adapter[In], m agent.Meta, inputs []In, fail string) []protocol.Envelope {
	t.Helper()
	rec := &recorder[In]{a: a}
	run := agent.NewRun[In](rec, m)
	var envs []protocol.Envelope
	for i, in := range inputs {
		out, err := run.Convert(in)
		if err != nil {
			t.Fatalf("입력 #%d: %v", i, err)
		}
		envs = append(envs, out...)
	}
	if fail != "" {
		envs = append(envs, run.Fail(fail)...)
	}
	checkEvents(t, rec.evs)
	// 계약 3: 끝난 뒤에는 아무것도 내지 않는다.
	if len(inputs) > 0 {
		if evs, err := a.Convert(inputs[0]); len(evs) > 0 || !errors.Is(err, agent.ErrRunClosed) {
			t.Errorf("끝난 실행에 Convert = %d개, %v; want 0, ErrRunClosed", len(evs), err)
		}
	}
	if evs := a.Fail("x"); evs != nil {
		t.Errorf("끝난 실행에 Fail = %d개", len(evs))
	}
	CheckSchema(t, envs)
	return envs
}

// recorder는 어댑터를 감싸 Run이 받은 AG-UI 이벤트를 모은다.
type recorder[In any] struct {
	a   agent.Adapter[In]
	evs []agent.Event
}

func (r *recorder[In]) Convert(in In) ([]agent.Event, error) {
	evs, err := r.a.Convert(in)
	r.evs = append(r.evs, evs...)
	return evs, err
}

func (r *recorder[In]) Fail(msg string) []agent.Event {
	evs := r.a.Fail(msg)
	r.evs = append(r.evs, evs...)
	return evs
}

// checkEvents는 AG-UI 순서 규칙(계약 1·2)과 원본 상한(5)을 본다.
func checkEvents(t *testing.T, evs []agent.Event) {
	t.Helper()
	open := map[string]bool{}
	closed := false
	for i, ev := range evs {
		if reflect.TypeOf(ev.AGUI).Kind() != reflect.Struct {
			t.Fatalf("#%d %T: 포인터가 아닌 값으로 넣어야 정규화된다", i, ev.AGUI)
		}
		b := ev.AGUI.EventBase()
		if b.Timestamp <= 0 {
			t.Errorf("#%d %T: timestamp 없음", i, ev.AGUI)
		}
		if len(b.RawEvent) > protocol.MaxRaw {
			t.Errorf("#%d rawEvent %d바이트 > MaxRaw", i, len(b.RawEvent))
		}
		if closed {
			t.Fatalf("#%d 실행 종료 뒤 %T", i, ev.AGUI)
		}
		switch e := ev.AGUI.(type) {
		case protocol.RunStarted, protocol.RunError:
		default:
			if i == 0 {
				t.Fatalf("첫 이벤트가 %T", e)
			}
		}
		switch e := ev.AGUI.(type) {
		case protocol.TextMessageStart:
			open["m:"+e.MessageID] = true
		case protocol.TextMessageContent:
			if !open["m:"+e.MessageID] {
				t.Errorf("#%d 열리지 않은 메시지 %s에 CONTENT", i, e.MessageID)
			}
		case protocol.TextMessageEnd:
			if !open["m:"+e.MessageID] {
				t.Errorf("#%d 열리지 않은 메시지 %s END", i, e.MessageID)
			}
			delete(open, "m:"+e.MessageID)
		case protocol.ToolCallStart:
			if e.ToolCallID == "" || open["t:"+e.ToolCallID] {
				t.Errorf("#%d 빈 또는 중복 toolCallId %q", i, e.ToolCallID)
			}
			open["t:"+e.ToolCallID] = true
		case protocol.ToolCallEnd:
			if !open["t:"+e.ToolCallID] {
				t.Errorf("#%d 열리지 않은 도구 호출 %s END", i, e.ToolCallID)
			}
			delete(open, "t:"+e.ToolCallID)
		case protocol.Custom:
			if len(e.Value) > protocol.MaxRaw {
				t.Errorf("#%d CUSTOM value %d바이트 > MaxRaw", i, len(e.Value))
			}
		case protocol.RunFinished:
			if len(open) > 0 {
				t.Fatalf("RUN_FINISHED 때 열린 항목 %v", open)
			}
			closed = true
		case protocol.RunError:
			closed = true
		}
	}
	if !closed {
		t.Fatal("실행이 닫히지 않음")
	}
}

// CheckSchema는 봉투마다 proto/schema(봉투·상태)와 AG-UI 1.0 스키마의 enum·const·required·허용 키를 대조한다.
// 스키마가 단일 원천이므로 값 목록을 여기 다시 적지 않는다.
func CheckSchema(t *testing.T, envs []protocol.Envelope) {
	t.Helper()
	errs, err := schemaErrors(envs)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range errs {
		t.Error(e)
	}
}

func schemaErrors(envs []protocol.Envelope) ([]string, error) {
	envSchema, err := load("schema/envelope.schema.json")
	if err != nil {
		return nil, err
	}
	stSchema, err := load("schema/status.schema.json")
	if err != nil {
		return nil, err
	}
	ag, err := load("vendor/ag-ui/1.0/schema.json")
	if err != nil {
		return nil, err
	}
	var errs []string
	for i, env := range envs {
		b, err := json.Marshal(env)
		if err != nil {
			return nil, err
		}
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, err
		}
		pre := fmt.Sprintf("#%d %s ", i, env.Ch)
		for _, p := range validate(envSchema, envSchema, v, "") {
			errs = append(errs, pre+p)
		}
		body, _ := v["body"].(map[string]any) // ", ok"를 버리면 타입이 다를 때 nil
		switch env.Ch {
		case protocol.ChStatus:
			for _, p := range validate(stSchema, stSchema, body, "body") {
				errs = append(errs, pre+p)
			}
			r, _ := body["record"].(map[string]any)
			if msg, _ := r["msg"].(string); len(msg) > status.MaxMsg {
				errs = append(errs, fmt.Sprintf("%smsg %d바이트 > %d", pre, len(msg), status.MaxMsg))
			}
		case protocol.ChAGUI:
			for _, p := range validateAGUI(ag, body) {
				errs = append(errs, pre+p)
			}
		}
	}
	return errs, nil
}

type node = map[string]any

func load(rel string) (node, error) {
	_, here, _, _ := runtime.Caller(0) // 이 소스 파일의 경로 → 저장소의 proto/ 위치를 찾는다
	b, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../../proto", rel))
	if err != nil {
		return nil, err
	}
	var n node
	if err := json.Unmarshal(b, &n); err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	return n, nil
}

func ref(root node, s node) node {
	r, ok := s["$ref"].(string)
	if !ok {
		return s
	}
	d, _ := root["$defs"].(node)
	n, _ := d[strings.TrimPrefix(r, "#/$defs/")].(node)
	return n
}

// validate는 Antee 스키마가 쓰는 JSON Schema 일부만 검사한다: $ref, type, const, enum, properties, required,
// additionalProperties:false, items, maxItems, maxLength. 쓰지 않는 키워드가 생기면 여기 추가한다.
func validate(root, s node, v any, path string) []string {
	s = ref(root, s)
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, path+": "+fmt.Sprintf(f, a...)) }
	if c, ok := s["const"]; ok && !reflect.DeepEqual(c, v) {
		bad("%v != const %v", v, c)
	}
	if e, ok := s["enum"].([]any); ok && !slices.ContainsFunc(e, func(x any) bool { return reflect.DeepEqual(x, v) }) {
		bad("%v가 enum %v에 없음", v, e)
	}
	if ty, ok := s["type"]; ok && !typeOK(ty, v) {
		bad("%v는 type %v 아님", v, ty)
	}
	if n, ok := s["maxLength"].(float64); ok {
		if str, _ := v.(string); len([]rune(str)) > int(n) {
			bad("길이 > %v", n)
		}
	}
	switch x := v.(type) {
	case map[string]any:
		props, _ := s["properties"].(node)
		for _, k := range anyStrings(s["required"]) {
			if _, ok := x[k]; !ok {
				bad("required %q 없음", k)
			}
		}
		for k, val := range x {
			ps, ok := props[k].(node)
			if !ok {
				if s["additionalProperties"] == false {
					bad("스키마에 없는 키 %q", k)
				}
				continue
			}
			errs = append(errs, validate(root, ps, val, path+"."+k)...)
		}
	case []any:
		if n, ok := s["maxItems"].(float64); ok && len(x) > int(n) {
			bad("항목 %d > %v", len(x), n)
		}
		if it, ok := s["items"].(node); ok {
			for i, val := range x {
				errs = append(errs, validate(root, it, val, fmt.Sprintf("%s[%d]", path, i))...)
			}
		}
	}
	return errs
}

// validateAGUI는 type이 EventType enum에 있는지, 해당 이벤트 정의($defs/Event의 oneOf 중 type const가 같은 것)의
// required가 있는지, 정의(allOf로 합친 BaseEvent·Attributable 포함)에 없는 키가 없는지 본다.
func validateAGUI(root node, body map[string]any) []string {
	ty, _ := body["type"].(string)
	defs, _ := root["$defs"].(node)
	et, _ := defs["EventType"].(node)
	if errs := validate(root, et, ty, "type"); errs != nil {
		return errs
	}
	ev, _ := defs["Event"].(node)
	for _, m := range anyList(ev["oneOf"]) {
		d := ref(root, asNode(m))
		if c, _ := asNode(asNode(d["properties"])["type"])["const"].(string); c != ty {
			continue
		}
		allowed := map[string]bool{}
		for _, part := range append([]any{d}, anyList(d["allOf"])...) {
			for k := range asNode(ref(root, asNode(part))["properties"]) {
				allowed[k] = true
			}
		}
		var errs []string
		for _, k := range anyStrings(d["required"]) {
			if _, ok := body[k]; !ok {
				errs = append(errs, fmt.Sprintf("%s: required %q 없음", ty, k))
			}
		}
		for k := range body {
			if !allowed[k] {
				errs = append(errs, fmt.Sprintf("%s: 스키마에 없는 키 %q", ty, k))
			}
		}
		return errs
	}
	return []string{"Event oneOf에 " + ty + " 정의 없음"}
}

func typeOK(ty any, v any) bool {
	for _, t := range append(anyStrings(ty), stringOf(ty)...) {
		switch x := v.(type) {
		case nil:
			if t == "null" {
				return true
			}
		case string:
			if t == "string" {
				return true
			}
		case float64:
			if t == "number" || (t == "integer" && x == float64(int64(x))) {
				return true
			}
		case bool:
			if t == "boolean" {
				return true
			}
		case []any:
			if t == "array" {
				return true
			}
		case map[string]any:
			if t == "object" {
				return true
			}
		}
	}
	return false
}

func asNode(v any) node { n, _ := v.(node); return n }

func anyList(v any) []any { l, _ := v.([]any); return l }

func anyStrings(v any) []string {
	var out []string
	for _, x := range anyList(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func stringOf(v any) []string {
	if s, ok := v.(string); ok {
		return []string{s}
	}
	return nil
}
