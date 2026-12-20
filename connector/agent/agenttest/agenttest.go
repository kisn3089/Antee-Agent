// Package agenttest는 agent.Adapter 계약 테스트다. 모든 어댑터 구현이 자기 캡처를 넣어 같은 스위트를 돌린다.
package agenttest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"antee/connector/agent"
	"antee/connector/protocol"
	"antee/connector/status"
	"antee/connector/summary"
)

// Suite는 어댑터 구현 하나를 계약 스위트에 넣는 값이다. 구현마다 한 번 만들어 Check를 부른다.
type Suite[In any] struct {
	New  func() agent.Adapter[In] // 실행 하나용 새 어댑터
	Meta agent.Meta
	// Unknown은 이 어댑터가 모르는 runID 실행의 원본 하나를 만든다(계약 4 "모르는 원본 → CUSTOM", 5 "다른 실행 → 에러" 검사용).
	Unknown func(runID string) In
}

// Check는 inputs를 새 어댑터의 실행 하나로 흘리고(fail이 비어 있지 않으면 끝에 Fail) 계약(agent.Adapter 문서 1~6)과
// proto/schema를 검사한 뒤 봉투를 돌려준다. 모르는 원본·다른 실행 원본은 별도의 새 어댑터로 검사한다. 골든 비교는 호출자 몫.
func (s Suite[In]) Check(t testing.TB, inputs []In, fail string) []protocol.Envelope {
	t.Helper()
	a := s.New()
	envs := s.run(t, a, inputs, fail)
	// 계약 3: 끝난 뒤에는 아무것도 내지 않는다.
	if len(inputs) > 0 {
		if evs, err := a.Convert(inputs[0]); len(evs) > 0 || !errors.Is(err, agent.ErrRunClosed) {
			t.Errorf("끝난 실행에 Convert = %d개, %v; want 0, ErrRunClosed", len(evs), err)
		}
	}
	if evs := a.Fail("x"); evs != nil {
		t.Errorf("끝난 실행에 Fail = %d개", len(evs))
	}
	// 계약 5: 다른 실행의 원본은 에러, 이벤트 없음.
	if evs, err := s.New().Convert(s.Unknown(s.Meta.RunID + ".other")); err == nil || len(evs) > 0 {
		t.Errorf("다른 실행 원본 = %d개, %v; want 0, 에러", len(evs), err)
	}
	// 계약 4: 모르는 원본은 에러 없이 CUSTOM(앞에 RUN_STARTED만 올 수 있음), 힌트 없음.
	evs, err := s.New().Convert(s.Unknown(s.Meta.RunID))
	if err != nil || len(evs) == 0 {
		t.Fatalf("모르는 원본 = %d개, %v; want CUSTOM", len(evs), err)
	}
	for i, ev := range evs {
		_, started := ev.AGUI.(protocol.RunStarted)
		_, custom := ev.AGUI.(protocol.Custom)
		if !(custom && i == len(evs)-1 || started && i < len(evs)-1) || ev.Hint != nil {
			t.Errorf("모르는 원본 → #%d %T(힌트 %v); want [RUN_STARTED] CUSTOM", i, ev.AGUI, ev.Hint)
		}
	}
	return envs
}

func (s Suite[In]) run(t testing.TB, a agent.Adapter[In], inputs []In, fail string) []protocol.Envelope {
	t.Helper()
	rec := &recorder[In]{a: a}
	run := agent.NewRun[In](rec, s.Meta)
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

// checkEvents는 AG-UI 순서 규칙(계약 1·2), 원본 상한(5), 힌트 위치(6)를 본다.
func checkEvents(t testing.TB, evs []agent.Event) {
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
		_, custom := ev.AGUI.(protocol.Custom)
		_, activity := ev.AGUI.(protocol.ActivitySnapshot)
		if ev.Hint != nil && !custom && !activity {
			t.Errorf("#%d %T에 힌트: 힌트는 CUSTOM·ACTIVITY_SNAPSHOT에만", i, ev.AGUI)
		}
		if activity && ev.Hint != nil && ev.Hint.Kind != status.KindWorking {
			t.Errorf("#%d ACTIVITY_SNAPSHOT 힌트 %q: working만(사람 개입 대기는 CUSTOM으로)", i, ev.Hint.Kind)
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
			checkSummary(t, i, e.ToolCallID, evs[i+1:])
		case protocol.ToolCallEnd:
			if !open["t:"+e.ToolCallID] {
				t.Errorf("#%d 열리지 않은 도구 호출 %s END", i, e.ToolCallID)
			}
			delete(open, "t:"+e.ToolCallID)
		case protocol.Custom:
			// 사람 개입 요청(blocked 힌트)의 value는 MaxBlockingRaw까지 예외(protocol.MaxRaw 주석).
			if blocking := ev.Hint != nil && ev.Hint.Kind != status.KindWorking; blocking && len(e.Value) > protocol.MaxBlockingRaw {
				t.Errorf("#%d 사람 개입 CUSTOM value %d바이트 > MaxBlockingRaw", i, len(e.Value))
			} else if !blocking && len(e.Value) > protocol.MaxRaw {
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

// checkSummary는 계약 7: TOOL_CALL_START 바로 뒤에 같은 toolCallId의 ACTIVITY_SNAPSHOT(antee.tool.summary)과
// working 힌트(Msg=요약)가 오는지, 요약이 진행 문구 형식(summary.CheckProgress)인지 본다.
// 어느 문구 표의 항목인지는 요약기 계약(summarytest.Check) 몫이다: 어댑터는 다른 요약기를 주입받을 수 있다.
func checkSummary(t testing.TB, i int, id string, rest []agent.Event) {
	t.Helper()
	if len(rest) == 0 {
		t.Errorf("#%d TOOL_CALL_START 뒤에 %s 없음", i, protocol.ActivityToolSummary)
		return
	}
	a, ok := rest[0].AGUI.(protocol.ActivitySnapshot)
	var v protocol.ToolSummary
	if !ok || a.ActivityType != protocol.ActivityToolSummary || a.MessageID != id+".summary" || json.Unmarshal(a.Content, &v) != nil || v.ToolCallID != id {
		t.Errorf("#%d TOOL_CALL_START(%s) 바로 뒤가 %s 활동이 아님: %T", i, id, protocol.ActivityToolSummary, rest[0].AGUI)
		return
	}
	if err := summary.CheckProgress(v.Summary); err != nil {
		t.Errorf("#%d 요약: %v", i+1, err)
	}
	if h := rest[0].Hint; h == nil || h.Kind != status.KindWorking || h.Msg != v.Summary {
		t.Errorf("#%d %s 힌트 %+v; want working, Msg=%q", i+1, protocol.ActivityToolSummary, h, v.Summary)
	}
}

// CheckSchema는 봉투마다 proto/schema(봉투·상태)와 AG-UI 1.0 스키마 전체(중첩 필드의 type·enum·범위까지)를 대조한다.
// 스키마가 단일 원천이므로 값 목록을 여기 다시 적지 않는다.
func CheckSchema(t testing.TB, envs []protocol.Envelope) {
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
	var vs [6]validator
	for i, rel := range []string{"schema/envelope.schema.json", "schema/status.schema.json", "vendor/ag-ui/1.0/schema.json",
		"schema/tool-summary.schema.json", "schema/antee.schema.json", "schema/approval-activity.schema.json"} {
		root, err := load(rel)
		if err != nil {
			return nil, err
		}
		vs[i] = validator{root}
	}
	envV, stV, agV, sumV, anV, apV := vs[0], vs[1], vs[2], vs[3], vs[4], vs[5]
	// activity는 Antee가 모양을 정한 활동(이벤트·메시지 공통)의 content를 검사한다.
	activity := func(a map[string]any, path string) []string {
		switch a["activityType"] {
		case protocol.ActivityToolSummary:
			return sumV.validate(sumV.root, a["content"], path+".content")
		case protocol.ActivityApproval:
			return apV.validate(apV.root, a["content"], path+".content")
		}
		return nil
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
		for _, p := range envV.validate(envV.root, v, "") {
			errs = append(errs, pre+p)
		}
		body, _ := v["body"].(map[string]any) // ", ok"를 버리면 타입이 다를 때 nil
		switch env.Ch {
		case protocol.ChStatus:
			for _, p := range stV.validate(stV.root, body, "body") {
				errs = append(errs, pre+p)
			}
			r, _ := body["record"].(map[string]any)
			if msg, _ := r["msg"].(string); len(msg) > status.MaxMsg {
				errs = append(errs, fmt.Sprintf("%smsg %d바이트 > %d", pre, len(msg), status.MaxMsg))
			}
		case protocol.ChAntee:
			for _, p := range anV.validate(anV.root, body, "body") {
				errs = append(errs, pre+p)
			}
			if body["type"] == protocol.MsgThreadMessagesResult { // 담긴 메시지는 AG-UI Message 원형이어야 한다
				for j, m := range anyList(body["messages"]) {
					path := fmt.Sprintf("body.messages[%d]", j)
					for _, p := range append(agV.validate(asNode(asNode(agV.root["$defs"])["Message"]), m, path), activity(asNode(m), path)...) {
						errs = append(errs, pre+p)
					}
				}
			}
		case protocol.ChAGUI:
			for _, p := range agV.validateAGUI(body) {
				errs = append(errs, pre+p)
			}
			if body["type"] == protocol.TypeActivitySnapshot {
				for _, p := range activity(body, "body") {
					errs = append(errs, pre+p)
				}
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

// validator는 JSON Schema 2020-12 중 proto 스키마들이 실제로 쓰는 키워드만 구현한다(표준 라이브러리만).
// 구현하지 않은 키워드를 만나면 조용히 넘기지 않고 위반으로 보고한다: 스키마에 새 키워드가 생기면 여기서 드러난다.
type validator struct{ root node }

// annotations는 검사에 영향이 없는 설명용 키워드다. format·contentEncoding도 2020-12 기본값대로 주석으로만 본다.
var annotations = map[string]bool{"$schema": true, "$id": true, "$anchor": true, "$defs": true, "title": true,
	"description": true, "default": true, "format": true, "contentEncoding": true}

var implemented = map[string]bool{"$ref": true, "allOf": true, "oneOf": true, "anyOf": true, "not": true, "type": true,
	"const": true, "enum": true, "minLength": true, "maxLength": true, "pattern": true, "minimum": true, "maximum": true,
	"required": true, "properties": true, "additionalProperties": true, "unevaluatedProperties": true,
	"items": true, "minItems": true, "maxItems": true}

func (v validator) validate(s node, x any, path string) []string {
	errs, _ := v.check(s, x, path)
	return errs
}

// check는 x를 스키마 s로 검사한다. seen은 s($ref·allOf·일치한 oneOf/anyOf 포함)가 검사한 객체 키로,
// unevaluatedProperties:false가 "어느 하위 스키마도 다루지 않은 키"를 찾는 데 쓴다.
func (v validator) check(s node, x any, path string) (errs []string, seen map[string]bool) {
	seen = map[string]bool{}
	bad := func(f string, a ...any) { errs = append(errs, path+": "+fmt.Sprintf(f, a...)) }
	sub := func(sch any, x any, path string) []string { // 하위 스키마 검사 + seen 합치기
		e, sn := v.check(asNode(sch), x, path)
		if len(e) == 0 {
			for k := range sn {
				seen[k] = true
			}
		}
		return e
	}
	for k := range s {
		if !annotations[k] && !implemented[k] {
			bad("검사기가 구현하지 않은 키워드 %q (agenttest에 추가할 것)", k)
		}
	}
	if r, ok := s["$ref"].(string); ok {
		d, ok := asNode(v.root["$defs"])[strings.TrimPrefix(r, "#/$defs/")].(node)
		if !ok || !strings.HasPrefix(r, "#/$defs/") {
			bad("$ref %q를 풀 수 없음", r)
		} else {
			errs = append(errs, sub(d, x, path)...)
		}
	}
	for _, part := range anyList(s["allOf"]) {
		errs = append(errs, sub(part, x, path)...)
	}
	for _, kw := range []string{"oneOf", "anyOf"} {
		alts, ok := s[kw].([]any)
		if !ok {
			continue
		}
		n := 0
		for _, alt := range alts {
			if len(sub(alt, x, path)) == 0 {
				n++
			}
		}
		if (kw == "oneOf" && n != 1) || n == 0 {
			bad("%s 중 %d개 일치", kw, n)
		}
	}
	if not, ok := s["not"]; ok {
		if e, _ := v.check(asNode(not), x, path); len(e) == 0 {
			bad("not 조건에 걸림: %v", x)
		}
	}
	if c, ok := s["const"]; ok && !reflect.DeepEqual(c, x) {
		bad("%v != const %v", x, c)
	}
	if e, ok := s["enum"].([]any); ok && !slices.ContainsFunc(e, func(y any) bool { return reflect.DeepEqual(y, x) }) {
		bad("%v가 enum %v에 없음", x, e)
	}
	if ty, ok := s["type"]; ok && !typeOK(ty, x) {
		bad("%v는 type %v 아님", x, ty)
	}
	switch x := x.(type) {
	case string:
		n := float64(utf8.RuneCountInString(x)) // JSON Schema 길이는 바이트가 아니라 글자 수
		if m, ok := s["minLength"].(float64); ok && n < m {
			bad("길이 %v < minLength %v", n, m)
		}
		if m, ok := s["maxLength"].(float64); ok && n > m {
			bad("길이 %v > maxLength %v", n, m)
		}
		if p, ok := s["pattern"].(string); ok {
			re, err := regexp.Compile(p)
			if err != nil {
				bad("pattern %q: %v", p, err)
			} else if !re.MatchString(x) {
				bad("%q가 pattern %q와 안 맞음", x, p)
			}
		}
	case float64:
		if m, ok := s["minimum"].(float64); ok && x < m {
			bad("%v < minimum %v", x, m)
		}
		if m, ok := s["maximum"].(float64); ok && x > m {
			bad("%v > maximum %v", x, m)
		}
	case map[string]any:
		for _, k := range anyStrings(s["required"]) {
			if _, ok := x[k]; !ok {
				bad("required %q 없음", k)
			}
		}
		props := asNode(s["properties"])
		ap, hasAP := s["additionalProperties"]
		for k, val := range x {
			switch ps, ok := props[k]; {
			case ok:
				seen[k] = true
				errs = append(errs, v.validate(asNode(ps), val, path+"."+k)...)
			case !hasAP:
			case ap == false:
				bad("스키마에 없는 키 %q", k)
			case ap == true:
				seen[k] = true
			default:
				seen[k] = true
				errs = append(errs, v.validate(asNode(ap), val, path+"."+k)...)
			}
		}
		if up, ok := s["unevaluatedProperties"]; ok {
			if up != false {
				bad("unevaluatedProperties는 false만 구현함: %v", up)
			}
			for k := range x {
				if !seen[k] {
					bad("스키마에 없는 키 %q", k)
				}
			}
		}
	case []any:
		if m, ok := s["minItems"].(float64); ok && float64(len(x)) < m {
			bad("항목 %d < minItems %v", len(x), m)
		}
		if m, ok := s["maxItems"].(float64); ok && float64(len(x)) > m {
			bad("항목 %d > maxItems %v", len(x), m)
		}
		if it, ok := s["items"]; ok {
			for i, val := range x {
				errs = append(errs, v.validate(asNode(it), val, fmt.Sprintf("%s[%d]", path, i))...)
			}
		}
	}
	return errs, seen
}

// validateAGUI는 type이 EventType enum에 있는지 먼저 보고(읽기 쉬운 에러), $defs/Event의 oneOf 중 type const가 같은
// 정의 하나로 이벤트 전체를 재귀 검사한다(allOf로 합친 BaseEvent·중첩 outcome·usage 등의 type·enum·범위·허용 키까지).
func (v validator) validateAGUI(body map[string]any) []string {
	ty, _ := body["type"].(string)
	defs := asNode(v.root["$defs"])
	if errs := v.validate(asNode(defs["EventType"]), ty, "type"); errs != nil {
		return errs
	}
	for _, m := range anyList(asNode(defs["Event"])["oneOf"]) {
		r, _ := asNode(m)["$ref"].(string)
		d := asNode(defs[strings.TrimPrefix(r, "#/$defs/")])
		if c, _ := asNode(asNode(d["properties"])["type"])["const"].(string); c == ty {
			return v.validate(d, body, ty)
		}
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
