package main

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// genGo는 goTypes를 connector/protocol의 Go 구조체로 만든다.
//
// 필드 규칙: required는 태그에 omitempty 없음. 선택 필드는 omitempty, 단 배열은 omitzero(nil만 빼고 빈 목록은 []로 보냄).
// 선택 정수·실수·불리언과 선택 객체는 포인터(0·false를 "없음"과 구분), 선택 문자열은 값(빈 문자열 = 없음).
// type에 null이 들어가면 포인터(nil = JSON null). 아무 JSON 값·열린 객체는 json.RawMessage.
// taken은 이미 쓰인 Go 이름(손으로 쓴 protocol/*.go 선언) → 출처다. 생성 상수가 겹치면 실패한다.
func genGo(files map[string]*file, taken map[string]string) ([]byte, error) {
	type key struct{ file, def string }
	names := map[key]string{}
	for _, t := range goTypes {
		names[key{t.file, t.def}] = t.name
	}
	used := map[string]bool{}
	var b strings.Builder
	b.WriteString(header("proto/ (cmd/protogen의 goTypes)"))
	b.WriteString("package protocol\n\nimport \"encoding/json\"\n\n")

	for _, gt := range goTypes {
		f := files[gt.file]
		s, err := f.node(gt.def)
		if err != nil {
			return nil, err
		}
		embedOK := func(def string) bool { _, ok := goEmbed[def]; return ok && gt.file == schemaAGUI }
		fields, embeds, err := f.fields(gt.name, s, embedOK)
		if err != nil {
			return nil, err
		}
		src := gt.file
		if gt.def != rootKey {
			src += "#/$defs/" + gt.def
		}
		fmt.Fprintf(&b, "// %s는 %s에서 생성했다.\ntype %s struct {\n", gt.name, src, gt.name)
		for _, fl := range fields {
			ok := gt.name + "." + fl.name
			typ, over := goOverride[ok]
			used[ok] = over
			if typ == "-" {
				continue
			}
			if !over {
				if typ, err = goType(fl.t, fl.required, func(def string) (string, error) {
					n, ok := names[key{gt.file, def}]
					if !ok {
						return "", fmt.Errorf("%s: %s.%s가 Go 이름 없는 정의 %s를 참조함 (goTypes 또는 goOverride에 추가)", gt.file, gt.name, fl.name, def)
					}
					if ds, _ := f.node(def); ds.m["oneOf"] != nil {
						return "", fmt.Errorf("%s.%s: Go는 oneOf 유니언을 만들지 않음 (goOverride로 타입 지정)", gt.name, fl.name)
					}
					return n, nil
				}); err != nil {
					return nil, err
				}
			}
			tag := fl.name
			switch {
			case fl.required:
			case fl.t.array != nil:
				tag += ",omitzero"
			default:
				tag += ",omitempty"
			}
			fmt.Fprintf(&b, "\t%s %s `json:%q`\n", goField(fl.name), typ, tag)
		}
		for _, e := range embeds {
			b.WriteString("\t" + goEmbed[e] + "\n")
		}
		b.WriteString("}\n\n")
	}
	taken = maps.Clone(taken)
	for _, gt := range goTypes {
		taken[gt.name] = "goTypes"
	}
	consts, err := constDecls(goConsts, files, taken)
	if err != nil {
		return nil, err
	}
	b.WriteString(consts)
	for _, k := range slices.Sorted(maps.Keys(goOverride)) {
		if !used[k] {
			return nil, fmt.Errorf("goOverride[%q]가 어떤 필드에도 쓰이지 않음", k)
		}
	}
	return format.Source([]byte(b.String()))
}

func goType(t tref, required bool, nameOf func(def string) (string, error)) (string, error) {
	if t.array != nil {
		el, err := goType(*t.array, true, nameOf)
		return "[]" + el, err
	}
	ptr := ""
	if t.nullable || !required {
		ptr = "*"
	}
	if t.def != "" {
		n, err := nameOf(t.def)
		return ptr + n, err
	}
	switch t.prim {
	case "string":
		if t.nullable {
			return "*string", nil
		}
		return "string", nil
	case "int", "int64", "bool":
		return ptr + t.prim, nil
	case "double":
		return ptr + "float64", nil
	case "json", "map":
		return "json.RawMessage", nil
	}
	return "", fmt.Errorf("Go 타입 없음: %+v", t)
}

// goInitialisms는 Go 관례대로 통째로 대문자로 쓰는 낱말이다(agentId → AgentID).
var goInitialisms = map[string]bool{"id": true, "ts": true, "agui": true, "url": true, "ui": true, "api": true, "json": true, "http": true}

// goField는 camelCase JSON 키를 Go 필드 이름으로 바꾼다: toolCallId → ToolCallID.
func goField(name string) string {
	var b strings.Builder
	start := 0
	for i := 1; i <= len(name); i++ {
		if i == len(name) || (name[i] >= 'A' && name[i] <= 'Z') {
			w := name[start:i]
			if goInitialisms[strings.ToLower(w)] {
				b.WriteString(strings.ToUpper(w))
			} else {
				b.WriteString(upperFirst(w))
			}
			start = i
		}
	}
	return b.String()
}

// enumValues는 def의 속성 prop의 문자열 enum 값을, prop이 비면 def(oneOf 판별 유니언)의 판별 값을 스키마 순서대로 돌려준다.
func enumValues(f *file, def, prop string) ([]string, error) {
	s, err := f.node(def)
	if err != nil {
		return nil, err
	}
	var vals []string
	if prop == "" {
		u, err := f.unionOf(def, s)
		if err != nil {
			return nil, err
		}
		if u.tag == "" {
			return nil, fmt.Errorf("%s %s: 판별 유니언이 아님", f.rel, def)
		}
		for _, c := range u.cases {
			vals = append(vals, c.value)
		}
		return vals, nil
	}
	var ps *obj
	if props := s.sub("properties"); props != nil {
		ps = props.sub(prop)
	}
	if ps == nil {
		return nil, fmt.Errorf("%s %s: 속성 %s 없음", f.rel, def, prop)
	}
	if it := ps.sub("items"); ps.m["enum"] == nil && it != nil { // 배열이면 원소의 enum
		ps = it
	}
	e, ok := ps.m["enum"].([]any)
	if !ok {
		return nil, fmt.Errorf("%s %s.%s: enum 아님", f.rel, def, prop)
	}
	for _, v := range e {
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s %s.%s: 문자열 외 enum", f.rel, def, prop)
		}
		vals = append(vals, str)
	}
	return vals, nil
}

type constSpec struct{ prefix, file, def, prop, doc string }

// constDecls는 specs를 Go const 블록으로 만든다. 이름이 비거나(값 "" → 접두사만) 서로·taken과 겹치면 실패한다
// (예: run.start와 run_start는 둘 다 RunStart가 된다).
func constDecls(specs []constSpec, files map[string]*file, taken map[string]string) (string, error) {
	var b strings.Builder
	for _, gc := range specs {
		vals, err := enumValues(files[gc.file], gc.def, gc.prop)
		if err != nil {
			return "", fmt.Errorf("goConsts %s: %w", gc.prefix, err)
		}
		fmt.Fprintf(&b, "// %s (%s).\nconst (\n", gc.doc, gc.file)
		for _, v := range vals {
			where := fmt.Sprintf("%s %s.%s 값 %q", gc.file, gc.def, gc.prop, v)
			if v == "" {
				return "", fmt.Errorf("%s: 빈 값은 상수 이름을 만들 수 없음", where)
			}
			name := gc.prefix + goField(caseName(v))
			if prev, dup := taken[name]; dup {
				return "", fmt.Errorf("상수 이름 %s가 겹침: %s / %s", name, prev, where)
			}
			taken[name] = where
			fmt.Fprintf(&b, "\t%s = %q\n", name, v)
		}
		b.WriteString(")\n\n")
	}
	return b.String(), nil
}

// handWrittenNames는 dir의 손으로 쓴 Go 파일(생성 파일·테스트 제외)의 최상위 선언 이름 → 파일이다.
func handWrittenNames(dir, genFile string) (map[string]string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, p := range paths {
		if filepath.Base(p) == genFile || strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil { // 메서드는 타입 안의 이름이라 겹치지 않는다
					out[d.Name.Name] = p
				}
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					switch sp := sp.(type) {
					case *ast.ValueSpec:
						for _, n := range sp.Names {
							out[n.Name] = p
						}
					case *ast.TypeSpec:
						out[sp.Name.Name] = p
					}
				}
			}
		}
	}
	return out, nil
}
