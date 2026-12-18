package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// obj는 키 순서를 지키는 JSON 객체다. encoding/json의 map은 순서를 잃어서, 필드 순서(= Go 직렬화 순서)를
// 스키마대로 두려면 토큰을 직접 읽어야 한다.
type obj struct {
	keys []string
	m    map[string]any // 값: *obj, []any, string, json.Number, bool, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	d, ok := t.(json.Delim)
	if !ok {
		return t, nil
	}
	switch d {
	case '{':
		o := &obj{m: map[string]any{}}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k := kt.(string) // 객체 안의 키 자리는 항상 문자열 토큰이다
			if _, dup := o.m[k]; dup {
				return nil, fmt.Errorf("중복 키 %q", k)
			}
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			o.keys = append(o.keys, k)
			o.m[k] = v
		}
		_, err = dec.Token() // '}'
		return o, err
	case '[':
		a := []any{}
		for dec.More() {
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err = dec.Token() // ']'
		return a, err
	}
	return nil, fmt.Errorf("예상 밖 토큰 %v", d)
}

func (o *obj) sub(k string) *obj { s, _ := o.m[k].(*obj); return s }

// file은 스키마 파일 하나다. 참조는 같은 파일 안의 "#/$defs/X"만 지원한다.
type file struct {
	rel    string // 저장소 루트 기준 경로
	root   *obj
	inline map[string]*obj // 이름을 붙인 인라인 oneOf (이름 → 스키마)
}

const rootKey = "#" // 파일 루트 스키마를 이름 붙은 타입으로 쓸 때의 키

func parseFile(rel string, b []byte) (*file, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: 최상위 값 뒤에 데이터가 있음", rel)
	}
	root, ok := v.(*obj)
	if !ok {
		return nil, fmt.Errorf("%s: 최상위가 객체가 아님", rel)
	}
	if err := checkKeywords(root, rel+"#"); err != nil { // 경로에 파일 이름이 들어간다
		return nil, err
	}
	return &file{rel: rel, root: root, inline: map[string]*obj{}}, nil
}

// annotations는 값 검사도 타입 모양도 바꾸지 않는 순수 주석 키워드다. $ref 옆에 와도 된다.
var annotations = map[string]bool{
	"$schema": true, "$id": true, "$anchor": true, "title": true, "description": true, "default": true,
}

// valueChecks는 타입 모양에 영향이 없어 생성기가 읽지 않는 값 검사 키워드다(검사는 커넥터의 agenttest 검사기 몫).
// $ref 옆에 오면 실패한다: 생성기는 $ref만 따라가므로 옆에 붙은 제약이 조용히 사라진다.
var valueChecks = map[string]bool{
	"format": true, "contentEncoding": true, "minLength": true, "maxLength": true, "minimum": true,
	"maximum": true, "minItems": true, "maxItems": true, "pattern": true,
}

// refSiblingOK는 $ref 옆에 있어도 되는 키워드 예외(파일#경로/키워드)다. 이유는 항목 주석에 적는다.
// 쓰이지 않는 항목이 있으면 generate가 실패한다(설정이 낡지 않게).
var refSiblingOK = map[string]bool{
	// AG-UI: State 자체가 null 아닌 아무 JSON 값이라 not null이 타입을 더 좁히지 않는다.
	schemaAGUI + "#/$defs/RunAgentInput/properties/state/not": true,
}

// refSiblingUsed는 checkKeywords가 실제로 만난 refSiblingOK 항목이다.
var refSiblingUsed = map[string]bool{}

// checkKeywords는 모르는 키워드를 만나면 실패한다. 조용히 넘기면 타입이 스키마보다 느슨해지기 때문이다.
func checkKeywords(s *obj, path string) error {
	if _, ok := s.m["$ref"]; ok {
		// 생성기는 $ref만 따라가서 옆 키워드를 읽지 않는다. 조용히 버리지 않게 순수 annotation·$defs 외에는 실패한다.
		for _, k := range s.keys {
			switch p := path + "/" + k; {
			case k == "$ref" || k == "$defs" || annotations[k]:
			case refSiblingOK[p]:
				refSiblingUsed[p] = true
			default:
				return fmt.Errorf("%s: $ref 옆 키워드는 지원하지 않음", p)
			}
		}
	}
	for _, k := range s.keys {
		v, p := s.m[k], path+"/"+k
		switch k {
		case "$ref", "type", "const", "enum", "required": // 값은 해석할 때 본다
		case "additionalProperties", "unevaluatedProperties":
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("%s: 불리언 값만 지원", p)
			}
		case "properties", "$defs":
			o, ok := v.(*obj)
			if !ok {
				return fmt.Errorf("%s: 객체가 아님", p)
			}
			for _, name := range o.keys {
				sub, ok := o.m[name].(*obj)
				if !ok {
					return fmt.Errorf("%s/%s: 스키마가 객체가 아님", p, name)
				}
				if err := checkKeywords(sub, p+"/"+name); err != nil {
					return err
				}
			}
		case "items":
			sub, ok := v.(*obj)
			if !ok {
				return fmt.Errorf("%s: 객체 스키마만 지원", p)
			}
			if err := checkKeywords(sub, p); err != nil {
				return err
			}
		case "not":
			if n, ok := v.(*obj); !ok || len(n.keys) != 1 || n.m["type"] != "null" {
				return fmt.Errorf(`%s: {"type":"null"}만 지원`, p)
			}
		case "allOf", "oneOf":
			arr, ok := v.([]any)
			if !ok {
				return fmt.Errorf("%s: 배열이 아님", p)
			}
			for i, e := range arr {
				sub, ok := e.(*obj)
				if !ok {
					return fmt.Errorf("%s/%d: 스키마가 객체가 아님", p, i)
				}
				if err := checkKeywords(sub, fmt.Sprintf("%s/%d", p, i)); err != nil {
					return err
				}
			}
		default:
			if !annotations[k] && !valueChecks[k] {
				return fmt.Errorf("%s: 지원하지 않는 키워드", p)
			}
		}
	}
	return nil
}

// node는 이름 붙은 타입의 스키마다(rootKey = 파일 루트, 그 밖은 $defs 이름 또는 인라인 oneOf 이름).
func (f *file) node(name string) (*obj, error) {
	if name == rootKey {
		return f.root, nil
	}
	if s := f.inline[name]; s != nil {
		return s, nil
	}
	if d := f.root.sub("$defs"); d != nil {
		if s := d.sub(name); s != nil {
			return s, nil
		}
	}
	return nil, fmt.Errorf("%s: $defs/%s 없음", f.rel, name)
}

func (f *file) deref(v any) (string, *obj, error) {
	ref, _ := v.(string)
	const prefix = "#/$defs/"
	if len(ref) <= len(prefix) || ref[:len(prefix)] != prefix {
		return "", nil, fmt.Errorf("%s: $ref %q: 같은 파일의 #/$defs/만 지원", f.rel, ref)
	}
	s, err := f.node(ref[len(prefix):])
	return ref[len(prefix):], s, err
}

// named는 스키마가 언어 타입 하나로 나가는지다: 속성이 있는 객체(struct) 또는 oneOf(union).
// 나머지 $defs(문자열 enum, 열린 객체, 배열)는 참조하는 자리에 풀어서 쓴다.
func named(s *obj) bool { return s.m["properties"] != nil || s.m["oneOf"] != nil }

// tref는 언어 중립 필드 타입이다.
type tref struct {
	prim     string // string, int, int64, double, bool, json(아무 JSON 값), map(열린 객체)
	def      string // 이름 붙은 타입 (f.node로 찾는다)
	array    *tref
	nullable bool
}

// resolve는 스키마를 tref로 바꾼다. ctx는 인라인 oneOf에 붙일 이름이다(부모 타입 + 속성 이름).
func (f *file) resolve(s *obj, ctx string) (tref, error) {
	if ref, ok := s.m["$ref"]; ok {
		name, t, err := f.deref(ref)
		if err != nil {
			return tref{}, err
		}
		if named(t) {
			return tref{def: name}, nil
		}
		return f.resolve(t, name)
	}
	if s.m["oneOf"] != nil {
		if old, ok := f.inline[ctx]; ok && old != s {
			return tref{}, fmt.Errorf("%s: 인라인 oneOf 이름 %s가 겹침", f.rel, ctx)
		}
		if d := f.root.sub("$defs"); d != nil && d.m[ctx] != nil {
			return tref{}, fmt.Errorf("%s: 인라인 oneOf 이름 %s가 $defs와 겹침", f.rel, ctx)
		}
		f.inline[ctx] = s
		return tref{def: ctx}, nil
	}
	if c, ok := s.m["const"]; ok {
		switch c.(type) {
		case string:
			return tref{prim: "string"}, nil
		case json.Number:
			return tref{prim: "int"}, nil
		}
		return tref{}, fmt.Errorf("%s %s: 문자열·숫자 외 const는 미지원", f.rel, ctx)
	}
	if e, ok := s.m["enum"]; ok {
		for _, v := range e.([]any) {
			if _, ok := v.(string); !ok {
				return tref{}, fmt.Errorf("%s %s: 문자열 외 enum은 미지원", f.rel, ctx)
			}
		}
		return tref{prim: "string"}, nil // 모르는 값이 와도 디코딩이 깨지지 않게 문자열로 둔다
	}
	switch t := s.m["type"].(type) {
	case nil: // {} 또는 {"not":{"type":"null"}}: 아무 JSON 값
		return tref{prim: "json"}, nil
	case string:
		switch t {
		case "string":
			return tref{prim: "string"}, nil
		case "integer":
			// 위·아래 모두 32비트 범위면 int, 아니면 int64 (watchOS arm64_32의 Swift Int는 32비트라 epoch 밀리초가 넘친다)
			bound := func(k string) (int64, bool) {
				m, ok := s.m[k].(json.Number)
				if !ok {
					return 0, false
				}
				n, err := strconv.ParseInt(m.String(), 10, 64)
				return n, err == nil
			}
			hi, okHi := bound("maximum")
			lo, okLo := bound("minimum")
			if okHi && okLo && hi <= 1<<31-1 && lo >= -1<<31 {
				return tref{prim: "int"}, nil
			}
			return tref{prim: "int64"}, nil
		case "number":
			return tref{prim: "double"}, nil
		case "boolean":
			return tref{prim: "bool"}, nil
		case "array":
			items := s.sub("items")
			if items == nil {
				return tref{}, fmt.Errorf("%s %s: items 없는 배열은 미지원", f.rel, ctx)
			}
			el, err := f.resolve(items, ctx+"Item")
			return tref{array: &el}, err
		case "object":
			if s.m["properties"] != nil || s.m["allOf"] != nil {
				return tref{}, fmt.Errorf("%s %s: 인라인 객체는 미지원($defs로 옮길 것)", f.rel, ctx)
			}
			return tref{prim: "map"}, nil
		}
	case []any:
		if len(t) == 2 && t[1] == "null" {
			cp := &obj{keys: s.keys, m: maps.Clone(s.m)}
			cp.m["type"] = t[0]
			r, err := f.resolve(cp, ctx)
			r.nullable = true
			return r, err
		}
	}
	return tref{}, fmt.Errorf("%s %s: type %v 미지원", f.rel, ctx, s.m["type"])
}

type field struct {
	name     string
	schema   *obj
	t        tref
	required bool
}

// fields는 객체 정의의 필드를 모은다: 자기 properties 다음 allOf로 합쳐지는 정의(재귀) 순서, 이름이 같으면 앞이 이긴다.
// embed(def)가 참이면 그 정의는 펼치지 않고 embeds로 돌려준다(Go의 Base 끼워 넣기).
func (f *file) fields(typeName string, s *obj, embed func(def string) bool) (out []field, embeds []string, err error) {
	seen, required := map[string]bool{}, map[string]bool{}
	var walk func(s *obj) error
	walk = func(s *obj) error {
		if props := s.sub("properties"); props != nil {
			for _, name := range props.keys {
				if seen[name] {
					continue
				}
				seen[name] = true
				ps := props.sub(name)
				t, err := f.resolve(ps, typeName+upperFirst(name))
				if err != nil {
					return err
				}
				out = append(out, field{name: name, schema: ps, t: t})
			}
		}
		if r, ok := s.m["required"].([]any); ok {
			for _, n := range r {
				required[n.(string)] = true
			}
		}
		all, _ := s.m["allOf"].([]any)
		for _, a := range all {
			ref, ok := a.(*obj).m["$ref"]
			if !ok || len(a.(*obj).keys) != 1 {
				return fmt.Errorf("%s %s: allOf에는 $ref만 지원", f.rel, typeName)
			}
			name, t, err := f.deref(ref)
			if err != nil {
				return err
			}
			if embed != nil && embed(name) {
				embeds = append(embeds, name)
				continue
			}
			if err := walk(t); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(s); err != nil {
		return nil, nil, err
	}
	for i := range out {
		out[i].required = required[out[i].name]
		delete(required, out[i].name)
	}
	if len(required) > 0 {
		return nil, nil, fmt.Errorf("%s %s: properties에 없는 required %v", f.rel, typeName, slices.Sorted(maps.Keys(required)))
	}
	return out, embeds, nil
}

type ucase struct {
	value string // 판별 값(tag 있을 때) 또는 JSON 타입 이름
	t     tref
}

// union은 oneOf다. tag가 있으면 모든 갈래가 그 속성에 서로 다른 const를 가진 객체(판별 유니언),
// 없으면 갈래마다 JSON 타입이 다른 유니언(예: string | ContentPart 배열).
type union struct {
	tag   string
	cases []ucase
}

func (f *file) unionOf(name string, s *obj) (union, error) {
	branches := s.m["oneOf"].([]any)
	var u union
	// 판별 유니언: 갈래가 전부 $ref → 객체 정의
	type br struct {
		def    string
		fields []field
	}
	var brs []br
	for _, b := range branches {
		ref, ok := b.(*obj).m["$ref"]
		if !ok {
			brs = nil
			break
		}
		def, t, err := f.deref(ref)
		if err != nil {
			return u, err
		}
		if t.m["properties"] == nil {
			return u, fmt.Errorf("%s %s: oneOf 갈래 %s가 객체가 아님", f.rel, name, def)
		}
		fs, _, err := f.fields(def, t, nil)
		if err != nil {
			return u, err
		}
		brs = append(brs, br{def, fs})
	}
	constOf := func(fs []field, tag string) (string, bool) {
		for _, fl := range fs {
			if c, ok := fl.schema.m["const"].(string); ok && fl.name == tag && fl.required {
				return c, true
			}
		}
		return "", false
	}
	if len(brs) > 0 {
		cands := []string{"type"}
		for _, fl := range brs[0].fields {
			cands = append(cands, fl.name)
		}
	next:
		for _, tag := range cands {
			vals := map[string]bool{}
			var cases []ucase
			for _, b := range brs {
				v, ok := constOf(b.fields, tag)
				if !ok || vals[v] {
					continue next
				}
				vals[v] = true
				cases = append(cases, ucase{value: v, t: tref{def: b.def}})
			}
			return union{tag: tag, cases: cases}, nil
		}
		return u, fmt.Errorf("%s %s: oneOf 갈래를 가를 const 속성이 없음", f.rel, name)
	}
	// JSON 타입 유니언
	seen := map[string]bool{}
	for _, b := range branches {
		bs := b.(*obj)
		ty, ok := bs.m["type"].(string)
		if !ok || seen[ty] || bs.m["$ref"] != nil {
			return u, fmt.Errorf("%s %s: 판별할 수 없는 oneOf (갈래마다 type이 다르거나 $ref 객체여야 함)", f.rel, name)
		}
		seen[ty] = true
		t, err := f.resolve(bs, name+upperFirst(ty))
		if err != nil {
			return u, err
		}
		u.cases = append(u.cases, ucase{value: ty, t: t})
	}
	// 디코딩은 갈래를 차례로 시도한다. 1은 number로도 읽히고 정수 → 실수 순이어야 정밀도가 안 깎이므로 boolean·integer를 앞에 둔다.
	rank := map[string]int{"boolean": 0, "integer": 1}
	slices.SortStableFunc(u.cases, func(a, b ucase) int {
		ra, ok := rank[a.value]
		if !ok {
			ra = 2
		}
		rb, ok := rank[b.value]
		if !ok {
			rb = 2
		}
		return ra - rb
	})
	return u, nil
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
