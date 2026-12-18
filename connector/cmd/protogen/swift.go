package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// swiftHeader는 Swift 학습 중인 개발자를 위한 짧은 안내다(생성 파일마다 붙는다).
const swiftHeader = `// 읽는 법 (TypeScript에 빗대어):
// - struct: Codable(JSON 인코딩·디코딩), Sendable(스레드·actor 사이로 넘겨도 안전, Swift 6 엄격 동시성), Equatable(==).
// - 연관값 enum (case foo(Foo)): TS의 판별 유니언 { type: "foo", ... } | ... 와 같다.
//   init(from:)을 직접 써서 판별 키를 먼저 읽고 갈래를 고른다. 모르는 값은 .unknown으로 받아 원본을 보존한다
//   (AG-UI 등 새 버전 이벤트가 와도 디코딩이 실패해 앱이 멈추지 않게).
// - 문자열 enum 값(state, role 등)은 String으로 둔다. 모르는 값이 와도 디코딩이 깨지지 않게 하기 위해서다.

`

type swiftGen struct {
	f     *file
	ns    string
	root  string // 루트 타입 이름 (rootKey)
	queue []string
	seen  map[string]bool
}

func genSwift(f *file, ns, rootName string) ([]byte, error) {
	g := &swiftGen{f: f, ns: ns, root: rootName, seen: map[string]bool{}}
	if named(f.root) {
		g.enqueue(rootKey)
	} else {
		t, err := f.resolve(f.root, rootName)
		if err != nil {
			return nil, err
		}
		g.typ(t) // 루트가 $ref면 그 정의부터
	}
	decls := map[string]string{}
	for len(g.queue) > 0 {
		def := g.queue[0]
		g.queue = g.queue[1:]
		s, err := f.node(def)
		if err != nil {
			return nil, err
		}
		var code string
		if s.m["oneOf"] != nil {
			code, err = g.union(def, s)
		} else {
			code, err = g.structDecl(def, s)
		}
		if err != nil {
			return nil, err
		}
		decls[g.name(def)] = code
	}
	var b strings.Builder
	b.WriteString(header(f.rel))
	b.WriteString(swiftHeader)
	indent := ""
	if ns != "" {
		fmt.Fprintf(&b, "public enum %s {}\n\nextension %s {\n", ns, ns)
		indent = "    "
	}
	for i, n := range slices.Sorted(maps.Keys(decls)) {
		if i > 0 {
			b.WriteString("\n")
		}
		for _, line := range strings.SplitAfter(decls[n], "\n") {
			if line != "\n" && line != "" {
				b.WriteString(indent)
			}
			b.WriteString(line)
		}
	}
	if ns != "" {
		b.WriteString("}\n")
	}
	return []byte(b.String()), nil
}

func (g *swiftGen) enqueue(def string) {
	if !g.seen[def] {
		g.seen[def] = true
		g.queue = append(g.queue, def)
	}
}

func (g *swiftGen) name(def string) string {
	if def == rootKey {
		return g.root
	}
	return def
}

func (g *swiftGen) qual(def string) string {
	if g.ns != "" {
		return g.ns + "." + g.name(def)
	}
	return g.name(def)
}

func (g *swiftGen) typ(t tref) string {
	var s string
	switch {
	case t.array != nil:
		s = "[" + g.typ(*t.array) + "]"
	case t.def != "":
		g.enqueue(t.def)
		s = g.qual(t.def)
	default:
		s = map[string]string{"string": "String", "int": "Int", "int64": "Int64", "double": "Double", "bool": "Bool",
			"json": "JSONValue", "map": "[String: JSONValue]"}[t.prim]
	}
	if t.nullable {
		s += "?"
	}
	return s
}

func (g *swiftGen) source(def string) string {
	if def == rootKey {
		return g.f.rel
	}
	return g.f.rel + "#/$defs/" + def
}

func (g *swiftGen) structDecl(def string, s *obj) (string, error) {
	name := g.name(def)
	fields, _, err := g.f.fields(name, s, nil)
	if err != nil {
		return "", err
	}
	var b, params, assigns, enc strings.Builder
	needEncode := false
	fmt.Fprintf(&b, "/// %s\npublic struct %s: Codable, Sendable, Equatable {\n", g.source(def), name)
	for i, fl := range fields {
		t := g.typ(fl.t)
		if !fl.required && !fl.t.nullable {
			t += "?"
		}
		id := swiftIdent(fl.name)
		fmt.Fprintf(&b, "    public var %s: %s\n", id, t)
		if i > 0 {
			params.WriteString(", ")
		}
		fmt.Fprintf(&params, "%s: %s", id, t)
		if c, ok := fl.schema.m["const"].(string); ok {
			fmt.Fprintf(&params, " = %q", c)
		} else if strings.HasSuffix(t, "?") {
			params.WriteString(" = nil")
		}
		fmt.Fprintf(&assigns, "        self.%s = %s\n", id, id)
		if fl.required && fl.t.nullable {
			needEncode = true
			fmt.Fprintf(&enc, "        try c.encode(%s, forKey: .%s) // required + null 허용: nil이면 키를 빼지 않고 null로 보낸다\n", id, id)
		} else if strings.HasSuffix(t, "?") {
			fmt.Fprintf(&enc, "        try c.encodeIfPresent(%s, forKey: .%s)\n", id, id)
		} else {
			fmt.Fprintf(&enc, "        try c.encode(%s, forKey: .%s)\n", id, id)
		}
	}
	// public struct의 자동 생성 init은 모듈 밖에서 안 보여서 직접 쓴다
	fmt.Fprintf(&b, "\n    public init(%s) {\n%s    }\n", params.String(), assigns.String())
	if needEncode {
		// 자동 생성 Encodable은 nil 옵셔널 키를 빼므로, null을 보내야 하는 필드가 있으면 encode(to:)를 직접 쓴다.
		// CodingKeys·init(from:)은 컴파일러가 계속 자동 생성한다.
		fmt.Fprintf(&b, "\n    public func encode(to encoder: any Encoder) throws {\n        var c = encoder.container(keyedBy: CodingKeys.self)\n%s    }\n", enc.String())
	}
	b.WriteString("}\n")
	return b.String(), nil
}

func (g *swiftGen) union(def string, s *obj) (string, error) {
	name := g.name(def)
	u, err := g.f.unionOf(name, s)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "/// %s\npublic enum %s: Codable, Sendable, Equatable {\n", g.source(def), name)
	cases := make([]string, len(u.cases))
	for i, c := range u.cases {
		cases[i] = swiftIdent(caseName(c.value))
		if cases[i] == "unknown" {
			return "", fmt.Errorf("%s %s: 판별 값 %q가 unknown 케이스와 겹침", g.f.rel, name, c.value)
		}
		fmt.Fprintf(&b, "    case %s(%s)\n", cases[i], g.typ(c.t))
	}
	if u.tag != "" {
		tag := swiftIdent(u.tag)
		fmt.Fprintf(&b, "    /// 이 버전이 모르는 %s 값. 원본 JSON을 보존해 그대로 다시 인코딩할 수 있다.\n    case unknown(%s: String, raw: JSONValue)\n\n", u.tag, tag)
		fmt.Fprintf(&b, "    private enum TagKey: String, CodingKey { case tag = %q }\n\n", u.tag)
		b.WriteString("    public init(from decoder: any Decoder) throws {\n")
		b.WriteString("        let tag = try decoder.container(keyedBy: TagKey.self).decode(String.self, forKey: .tag)\n")
		b.WriteString("        switch tag {\n")
		for i, c := range u.cases {
			fmt.Fprintf(&b, "        case %q: self = .%s(try %s(from: decoder))\n", c.value, cases[i], g.typ(c.t))
		}
		fmt.Fprintf(&b, "        default: self = .unknown(%s: tag, raw: try JSONValue(from: decoder))\n        }\n    }\n\n", tag)
		b.WriteString("    public func encode(to encoder: any Encoder) throws {\n        switch self {\n")
		for _, c := range cases {
			fmt.Fprintf(&b, "        case .%s(let v): try v.encode(to: encoder)\n", c)
		}
		b.WriteString("        case .unknown(_, let raw): try raw.encode(to: encoder)\n        }\n    }\n}\n")
		return b.String(), nil
	}
	// JSON 타입 유니언: 갈래를 차례로 시도하고, 마지막 갈래는 오류를 그대로 던진다
	b.WriteString("\n    public init(from decoder: any Decoder) throws {\n        let c = try decoder.singleValueContainer()\n")
	for i, c := range u.cases {
		t := g.typ(c.t)
		if i < len(u.cases)-1 {
			fmt.Fprintf(&b, "        if let v = try? c.decode(%s.self) { self = .%s(v); return }\n", t, cases[i])
		} else {
			fmt.Fprintf(&b, "        self = .%s(try c.decode(%s.self))\n", cases[i], t)
		}
	}
	b.WriteString("    }\n\n    public func encode(to encoder: any Encoder) throws {\n        var c = encoder.singleValueContainer()\n        switch self {\n")
	for _, c := range cases {
		fmt.Fprintf(&b, "        case .%s(let v): try c.encode(v)\n", c)
	}
	b.WriteString("        }\n    }\n}\n")
	return b.String(), nil
}

// caseName은 판별 값을 lowerCamel 케이스 이름으로 바꾼다: TEXT_MESSAGE_START → textMessageStart, tool-call → toolCall.
func caseName(v string) string {
	words := strings.FieldsFunc(v, func(r rune) bool { return r == '_' || r == '-' || r == '.' })
	for i, w := range words {
		if strings.ToUpper(w) == w {
			w = strings.ToLower(w)
		}
		if i == 0 {
			words[i] = strings.ToLower(w[:1]) + w[1:]
		} else {
			words[i] = upperFirst(w)
		}
	}
	return strings.Join(words, "")
}

var swiftKeywords = map[string]bool{
	"associatedtype": true, "class": true, "deinit": true, "enum": true, "extension": true, "fileprivate": true,
	"func": true, "import": true, "init": true, "inout": true, "internal": true, "let": true, "open": true,
	"operator": true, "private": true, "protocol": true, "public": true, "rethrows": true, "static": true,
	"struct": true, "subscript": true, "typealias": true, "var": true, "break": true, "case": true, "catch": true,
	"continue": true, "default": true, "defer": true, "do": true, "else": true, "fallthrough": true, "for": true,
	"guard": true, "if": true, "in": true, "repeat": true, "return": true, "throw": true, "switch": true,
	"where": true, "while": true, "as": true, "false": true, "is": true, "nil": true, "self": true, "Self": true,
	"super": true, "throws": true, "true": true, "try": true, "Any": true, "Type": true,
}

func swiftIdent(s string) string {
	if swiftKeywords[s] {
		return "`" + s + "`"
	}
	return s
}
