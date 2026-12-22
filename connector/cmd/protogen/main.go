// protogen은 proto/의 JSON Schema에서 Go(connector/protocol)·Swift(AgentKit) 타입을 만든다(ADR-006).
//
// 표준 라이브러리만 쓴다. 사용은 proto/gen.sh. 같은 입력이면 같은 바이트가 나온다(맵은 정렬해서 돈다).
// 지원하지 않는 스키마 키워드·모양을 만나면 실패한다(조용히 넘기면 타입이 스키마보다 느슨해진다).
// main_test.go의 TestUpToDate가 디스크의 생성 파일이 지금 스키마에서 다시 만든 것과 같은지 본다.
package main

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

const (
	schemaEnvelope    = "proto/schema/envelope.schema.json"
	schemaStatus      = "proto/schema/status.schema.json"
	schemaAntee       = "proto/schema/antee.schema.json"
	schemaToolSummary = "proto/schema/tool-summary.schema.json"
	schemaApproval    = "proto/schema/approval-activity.schema.json"
	schemaSoul        = "proto/schema/soul-activity.schema.json"
	schemaPair        = "proto/schema/pair.schema.json"
	schemaLocal       = "proto/schema/local.schema.json"
	schemaAGUI        = "proto/vendor/ag-ui/1.0/schema.json"

	goOut    = "connector/protocol/protocol_gen.go"
	swiftDir = "apps/apple/Packages/AgentKit/Sources/AgentKit/Protocol/"
)

// goTypes는 Go로 만들 정의와 그 Go 이름이다. 커넥터 기존 이름을 유지하려고 이름을 직접 적는다.
// Go는 커넥터가 내보내는 타입만 만든다(AG-UI 전체가 아님). 순서 = 파일 안 선언 순서.
var goTypes = []struct{ file, def, name string }{
	{schemaEnvelope, rootKey, "Envelope"},
	{schemaAGUI, "BaseEvent", "Base"},
	{schemaAGUI, "RunStartedEvent", "RunStarted"},
	{schemaAGUI, "RunFinishedEvent", "RunFinished"},
	{schemaAGUI, "RunFinishedCancelledOutcome", "RunOutcome"},
	{schemaAGUI, "TokenUsage", "TokenUsage"},
	{schemaAGUI, "RunErrorEvent", "RunError"},
	{schemaAGUI, "TextMessageStartEvent", "TextMessageStart"},
	{schemaAGUI, "TextMessageContentEvent", "TextMessageContent"},
	{schemaAGUI, "TextMessageEndEvent", "TextMessageEnd"},
	{schemaAGUI, "ToolCallStartEvent", "ToolCallStart"},
	{schemaAGUI, "ToolCallEndEvent", "ToolCallEnd"},
	{schemaAGUI, "CustomEvent", "Custom"},
	{schemaAGUI, "ActivitySnapshotEvent", "ActivitySnapshot"},
	{schemaAGUI, "UserMessage", "UserMessage"},
	{schemaAGUI, "AssistantMessage", "AssistantMessage"},
	{schemaAGUI, "ToolCall", "ToolCall"},
	{schemaAGUI, "FunctionCall", "FunctionCall"},
	{schemaAGUI, "ActivityMessage", "ActivityMessage"},
	{schemaToolSummary, rootKey, "ToolSummary"},
	{schemaApproval, rootKey, "ApprovalActivity"},
	{schemaSoul, rootKey, "SoulActivity"},
	{schemaStatus, rootKey, "StatusBody"},
	{schemaStatus, "StatusRecord", "StatusRecord"},
	{schemaAntee, "Hello", "Hello"},
	{schemaAntee, "Welcome", "Welcome"},
	{schemaAntee, "Agent", "Agent"},
	{schemaAntee, "Error", "Error"},
	{schemaAntee, "RunStart", "RunStart"},
	{schemaAntee, "RunCancel", "RunCancel"},
	{schemaAntee, "ApprovalRespond", "ApprovalRespond"},
	{schemaAntee, "ClarifyRespond", "ClarifyRespond"},
	{schemaAntee, "AgentHalt", "AgentHalt"},
	{schemaAntee, "AgentResume", "AgentResume"},
	{schemaAntee, "Thread", "Thread"},
	{schemaAntee, "ThreadList", "ThreadList"},
	{schemaAntee, "ThreadListResult", "ThreadListResult"},
	{schemaAntee, "ThreadMessages", "ThreadMessages"},
	{schemaAntee, "ThreadMessagesResult", "ThreadMessagesResult"},
	{schemaAntee, "ThreadUpdate", "ThreadUpdate"},
	{schemaAntee, "ThreadUpserted", "ThreadUpserted"},
	{schemaAntee, "SoulBegin", "SoulBegin"},
	{schemaAntee, "SoulSessionUpdate", "SoulSessionUpdate"},
	{schemaAntee, "SoulAnswer", "SoulAnswer"},
	{schemaAntee, "SoulRevise", "SoulRevise"},
	{schemaAntee, "SoulApply", "SoulApply"},
	{schemaAntee, "SoulKeep", "SoulKeep"},
	{schemaAntee, "SoulReask", "SoulReask"},
	{schemaAntee, "SoulCancel", "SoulCancel"},
	{schemaAntee, "SoulSession", "SoulSession"},
	{schemaAntee, "SoulExisting", "SoulExisting"},
	{schemaAntee, "SoulStep", "SoulStep"},
	{schemaAntee, "SoulDraft", "SoulDraft"},
	{schemaAntee, "SoulTexts", "SoulTexts"},
	{schemaAntee, "SoulError", "SoulError"},
	{schemaPair, rootKey, "PairRequest"},
	{schemaLocal, rootKey, "LocalReply"},
}

// goEmbed: allOf로 합쳐지는 AG-UI 정의 중 펼치지 않고 구조체에 이름 없이 넣을(embed) 것. 필드는 맨 뒤에 온다.
var goEmbed = map[string]string{"BaseEvent": "Base"}

// goOverride는 "Go타입.json키" → Go 타입이다("-"면 필드를 뺀다). 안 쓰인 항목이 있으면 실패한다(설정이 낡지 않게).
var goOverride = map[string]string{
	"Base.type":               "-",               // 각 이벤트 구조체가 자기 Type(const)을 가진다
	"Base.timestamp":          "int64",           // 선택 정수는 기본이 포인터지만 어댑터 계약이 항상 채운다(agent.go 계약 1)
	"RunStarted.input":        "json.RawMessage", // RunAgentInput 전체(메시지 유니언 등)는 커넥터가 만들지 않는다
	"RunFinished.outcome":     "*RunOutcome",     // Go에는 유니언이 없다. 커넥터는 cancelled만 보낸다
	"UserMessage.content":     "string",          // 첨부가 없어 글자만 보낸다(ADR-030 범위 밖)
	"ThreadUpdate.title":      "*string",         // "제목 없음"과 빈 제목(거절)을 구분
	"ApprovalActivity.answer": "*string",         // 빈 답 = 건너뛰기라 "없음"과 구분
}

// goConsts는 스키마의 enum·판별 값을 Go 상수로 낸다(손으로 쓴 상수가 스키마와 어긋나지 않게).
// 이름 = prefix + 값의 CamelCase, Go 약어 규칙 적용(run.start → MsgRunStart, agui → SourceAGUI). prop이 비면 def(oneOf)의 판별 값들이다.
var goConsts = []constSpec{
	{"Op", schemaStatus, rootKey, "op", "상태 프레임 op(§4.7)"},
	{"State", schemaStatus, "StatusRecord", "state", "상태 값(§4.2)"},
	{"Kind", schemaStatus, "StatusRecord", "kind", "state=blocked의 kind"},
	{"Source", schemaStatus, "StatusRecord", "source", "상태 레코드 source 값(§4.3)"},
	{"Msg", schemaAntee, rootKey, "", "Antee 확장 메시지(ch=antee) body의 type 값(§6)"},
	{"LocalState", schemaLocal, rootKey, "state", "로컬 소켓 응답 state 값(PROTOCOL.md §2 \"로컬 소켓\")"},
	{"Title", schemaAntee, "Thread", "titleSource", "대화 제목 출처(§6B)"},
	{"Approval", schemaApproval, rootKey, "outcome", "승인·되묻기 기록의 outcome(§6B)"},
	{"Soul", schemaAntee, "Agent", "soul", "에이전트의 SOUL 온보딩 상태(§6C)"},
	{"SoulPhase", schemaAntee, "SoulSession", "phase", "SOUL 온보딩 진행 단계(§6C)"},
	{"SoulPurpose", schemaAntee, "SoulBegin", "purpose", "soul.begin의 purpose(§6C)"},
	{"SoulWarning", schemaAntee, "SoulDraft", "warnings", "SOUL 초안 경고(§6C)"},
	{"SoulItem", schemaAntee, "SoulStep", "id", "SOUL 온보딩이 묻는 항목(§6C)"},
	{"SoulKind", schemaSoul, rootKey, "kind", "SOUL 온보딩 기록 종류(§6C)"},
	{"SoulOutcome", schemaSoul, rootKey, "outcome", "SOUL 온보딩 기록 result의 outcome(§6C)"},
	{"Decision", schemaAntee, "ApprovalRespond", "decision", "approval.respond의 decision 값. always(영구 허용)는 없다: Hermes는 경로가 아니라 규칙 패턴 전체를 영구 허용한다(§6)"},
}

// swiftFiles는 Swift로 만들 스키마 파일이다. Swift는 루트에서 닿는 정의를 전부 만든다(앱은 받는 쪽이라 AG-UI 전체가 필요).
// ns가 있으면 그 이름의 빈 enum 안에 넣는다(AGUI.Message, Antee.Error처럼 이름 충돌을 막는다. Antee.Error는 Swift.Error와 겹침).
var swiftFiles = []struct{ file, out, ns, root string }{
	{schemaEnvelope, "Envelope.gen.swift", "", "Envelope"},
	{schemaStatus, "Status.gen.swift", "", "StatusBody"},
	{schemaToolSummary, "ToolSummary.gen.swift", "", "ToolSummary"},
	{schemaApproval, "ApprovalActivity.gen.swift", "", "ApprovalActivity"},
	{schemaSoul, "SoulActivity.gen.swift", "", "SoulActivity"},
	{schemaPair, "Pair.gen.swift", "", "PairRequest"},
	{schemaLocal, "Local.gen.swift", "", "LocalReply"},
	{schemaAntee, "Antee.gen.swift", "Antee", "Message"},
	{schemaAGUI, "AGUI.gen.swift", "AGUI", ""},
}

func main() {
	root := flag.String("root", "..", "저장소 루트")
	flag.Parse()
	out, err := generate(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "protogen:", err)
		os.Exit(1)
	}
	for _, p := range slices.Sorted(maps.Keys(out)) {
		path := filepath.Join(*root, p)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "protogen:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, out[p], 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "protogen:", err)
			os.Exit(1)
		}
		fmt.Println(p)
	}
}

// generate는 저장소 루트 기준 경로 → 파일 내용을 돌려준다.
func generate(root string) (map[string][]byte, error) {
	files := map[string]*file{}
	for _, rel := range []string{schemaEnvelope, schemaStatus, schemaAntee, schemaToolSummary, schemaApproval, schemaSoul, schemaPair, schemaLocal, schemaAGUI} {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return nil, err
		}
		if files[rel], err = parseFile(rel, b); err != nil {
			return nil, err
		}
	}
	for _, k := range slices.Sorted(maps.Keys(refSiblingOK)) {
		if !refSiblingUsed[k] {
			return nil, fmt.Errorf("refSiblingOK[%q]가 어떤 스키마에도 쓰이지 않음", k)
		}
	}
	taken, err := handWrittenNames(filepath.Join(root, filepath.Dir(goOut)), filepath.Base(goOut))
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	g, err := genGo(files, taken)
	if err != nil {
		return nil, err
	}
	out[goOut] = g
	for _, sf := range swiftFiles {
		s, err := genSwift(files[sf.file], sf.ns, sf.root)
		if err != nil {
			return nil, err
		}
		out[swiftDir+sf.out] = s
	}
	return out, nil
}

func header(src string) string {
	return "// Code generated by protogen from " + src + "; DO NOT EDIT.\n" +
		"// 생성된 파일이다. 손으로 고치지 말고 proto/의 스키마를 고친 뒤 proto/gen.sh를 실행한다.\n\n"
}
