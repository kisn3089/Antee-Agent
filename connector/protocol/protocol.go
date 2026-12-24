// Package protocol은 앱 ↔ 커넥터 프레임 타입이다: 봉투(PROTOCOL.md §2), 커넥터가 내보내는 AG-UI 1.0 이벤트(§3),
// 상태 레코드(§4, OSC 7501 의미 체계).
//
// 구조체는 proto/의 JSON Schema에서 생성한다(protocol_gen.go, ADR-006. 고치려면 스키마를 고치고 proto/gen.sh).
// 이 파일은 손으로 쓰는 상수·메서드·헬퍼만 둔다.
//   - Envelope.Body는 채널마다 모양이 달라 원본 JSON(json.RawMessage)이다. ch=agui면 AG-UI 이벤트를 수정 없이 싣는다.
//   - 이벤트 구조체에 이름 없이 넣은(embedded) Base의 필드는 바깥 JSON 객체에 펼쳐져 들어간다.
//     Base.Timestamp는 유닉스 epoch 밀리초, Base.RawEvent는 변환 전 에이전트 원본(CapRaw로 상한 적용).
//   - StatusRecord.ID가 nil이면 JSON null = 루트 레코드(에이전트 전체 상태). 포인터라서 "없음"과 빈 문자열을 구분한다.
//   - 선택 배열은 omitzero: nil만 빼고 빈 목록은 []로 보낸다(snapshot의 "레코드 없음").
package protocol

import (
	"crypto/rand"
	"encoding/json"
	"strconv"
	"time"
)

// Version은 봉투 v 값이다(§8).
const Version = 1

// 봉투 채널(§2).
const (
	ChAGUI   = "agui"
	ChStatus = "status"
	ChAntee  = "antee"
)

// AG-UI 1.0 이벤트 type 값 (proto/vendor/ag-ui/1.0/schema.json#/$defs/EventType). 커넥터가 지금 내보내는 것만.
const (
	TypeRunStarted         = "RUN_STARTED"
	TypeRunFinished        = "RUN_FINISHED"
	TypeRunError           = "RUN_ERROR"
	TypeTextMessageStart   = "TEXT_MESSAGE_START"
	TypeTextMessageContent = "TEXT_MESSAGE_CONTENT"
	TypeTextMessageEnd     = "TEXT_MESSAGE_END"
	TypeToolCallStart      = "TOOL_CALL_START"
	TypeToolCallEnd        = "TOOL_CALL_END"
	TypeCustom             = "CUSTOM"
	TypeActivitySnapshot   = "ACTIVITY_SNAPSHOT"
)

// AGUIVersion은 RUN_STARTED.protocolVersion에 싣는 커넥터 자신의 AG-UI 버전이다.
const AGUIVersion = "1.0"

// EventBase는 공통 필드를 돌려준다. Base를 넣은 구조체는 이 메서드도 물려받아(promoted) Event를 만족한다.
func (b Base) EventBase() Base { return b }

// Event는 아래 AG-UI 이벤트 구조체들의 공통 모양이다. 어댑터는 포인터가 아닌 값으로 넣는다
// (정규화기가 값 타입으로 분기한다, connector/status).
type Event interface{ EventBase() Base } // Go 인터페이스는 implements 선언 없이 메서드만 맞으면 만족한다

// MaxRaw는 rawEvent·CUSTOM value에 싣는 에이전트 원본 하나의 상한(바이트)이다(PROTOCOL.md §3.3).
// 앱·푸시 경로로 무제한 원본이 흘러가지 않게 한다.
// 예외: 사람 개입 요청(상태 힌트 blocked를 붙인 CUSTOM, 예: Hermes approval.request·clarify.request)의 value는
// MaxRaw 대신 MaxBlockingRaw까지 허용한다. 앱 승인 시트가 명령 전체를 보여야 하기 때문이다(잘린 명령을 승인하게 하지 않음).
const MaxRaw = 64 << 10 // 64 KiB (<<는 비트 시프트: 64×1024)

// MaxBlockingRaw는 사람 개입 요청 value의 상한이다. 넘으면 어댑터는 힌트를 떼고 CapRaw로 줄인다(볼 수 없는 명령을 승인하게 하지 않음).
// 1 MiB = macOS ARG_MAX(명령줄 전체 상한)라 실제 명령은 다 들어가고, Hermes ReadSSE 프레임 상한 4 MiB보다 작다.
const MaxBlockingRaw = 1 << 20

// CapRaw는 MaxRaw를 넘는 원본을 {"truncated":true,"bytes":N}으로 바꾼다. 중간을 자르면 JSON이 깨지므로 통째로 바꾼다.
func CapRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) <= MaxRaw {
		return raw
	}
	return json.RawMessage(`{"truncated":true,"bytes":` + strconv.Itoa(len(raw)) + `}`)
}

// OutcomeCancelled는 사용자 중단의 RUN_FINISHED.outcome.type이다. interrupt는 Hermes 매핑에서 쓰지 않는다.
const OutcomeCancelled = "cancelled"

// ActivityToolSummary는 도구 호출 진행 문구의 activityType이다(§3.3, proto/schema/tool-summary.schema.json).
// AG-UI 스키마가 TOOL_CALL_START에 필드 추가를 막아서(unevaluatedProperties: false) 표준 ACTIVITY_SNAPSHOT으로 보낸다.
// messageId는 "<toolCallId>.summary". 앱 타임라인은 content.toolCallId로 짝지어 기본 표시에 쓴다(앱에서 요약을 계산하지 않음).
const ActivityToolSummary = "antee.tool.summary"

// ActivityApproval은 대화에 남는 승인·되묻기 기록의 activityType이다(§6B, proto/schema/approval-activity.schema.json).
const ActivityApproval = "antee.approval"

// ActivitySoul은 "에이전트 성격 정하기" 대화에 남는 SOUL 온보딩 기록의 activityType이다(§6C, proto/schema/soul-activity.schema.json).
const ActivitySoul = "antee.soul"

// Op*·State*·Kind*·Source*·Msg*·Decision* 상수는 스키마 enum에서 생성한다(protocol_gen.go, cmd/protogen의 goConsts).

// StatusVersion은 welcome에 싣는 상태 의미 체계 버전이다(§8).
const StatusVersion = "osc7501-0.4"

// 커넥터가 앱에 보내는 error 코드(§6 "세션 경계").
const (
	CodeInvalidBody    = "invalid_body"
	CodeUnknownAgent   = "unknown_agent"
	CodeUnknownRun     = "unknown_run"
	CodeUnknownPrompt  = "unknown_prompt" // 이미 답했거나 시간 초과된 요청 포함
	CodeBadDecision    = "bad_decision"
	CodeAgentFailed    = "agent_failed"
	CodeApprovalHidden = "approval_hidden" // 앱에 보여 줄 수 없는 승인이라 커넥터가 거절함
	CodeClarifyHidden  = "clarify_hidden"  // 앱에 보여 줄 수 없는 질문이라 커넥터가 건너뜀
	CodeUnknownThread  = "unknown_thread"
	CodeStoreFailed    = "store_failed" // 대화 저장소에 쓰거나 읽지 못함(§6B "저장이 실패하면")
	CodeHalted         = "halted"       // 킬 스위치가 켜져 있어 실행을 받지 않음, 또는 킬 스위치가 방금 작동함

	// SOUL 온보딩(§6C).
	CodeSoulUnsupported   = "soul_unsupported"     // 어댑터에 SOUL 계약 없음
	CodeUnknownSoul       = "unknown_soul_session" // 없거나 끝난 진행
	CodeSoulConflict      = "soul_conflict"        // baseRevision이 지금 revision과 다름
	CodeSoulSecretLike    = "soul_secret_like"     // 답에 비밀 모양 → 저장하지 않음(confirmSecret으로 다시)
	CodeSoulChanged       = "soul_changed"         // 진행 시작 뒤 SOUL.md가 바뀜 → 다시 분석
	CodeSoulInvalid       = "soul_invalid"         // 지금 단계에서 받을 수 없는 요청, UTF-8·제어 문자·빈 글
	CodeSoulTooLarge      = "soul_too_large"       // 20,000자 초과
	CodeSoulLimit         = "soul_limit"           // 다시 쓰기 횟수 초과
	CodeSoulDraftFailed   = "soul_draft_failed"    // 초안을 만들지 못함
	CodeSoulBackupFailed  = "soul_backup_failed"   // 백업 실패 → 쓰지 않음
	CodeSoulWriteFailed   = "soul_write_failed"    // 쓰기 실패 → 원본 그대로
	CodeSoulToolRefused   = "soul_tool_refused"    // 분석·초안 실행이 도구를 쓰려 해 멈춤(§6C)
	CodeSoulRefreshFailed = "soul_refresh_failed"  // 저장은 됐지만 이어지는 대화에 반영 요청을 못 함(새 대화부터 반영)
	CodeSoulBusy          = "soul_busy"            // 기본 채팅에 실행이 진행 중이라 새 진행을 시작하지 않음(기록이 섞이지 않게)
)

// NewEnvelope는 커넥터가 직접 만드는 봉투다(id는 무작위, ts는 지금). 앱은 이 봉투를 순번(seq)으로 이어 받으므로
// id는 겹치지만 않으면 된다. body를 JSON으로 만들 수 없으면 panic: 우리 구조체만 넣는다.
func NewEnvelope(ch string, body any) Envelope {
	b, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return Envelope{V: Version, ID: rand.Text(), Ch: ch, TS: time.Now().UTC().Format(time.RFC3339Nano), Body: b}
}
