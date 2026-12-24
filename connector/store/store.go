// Package store는 대화 기록 저장소 계약이다(DESIGN.md ADR-030). 커넥터가 화면에 보여 줄 기록의 진실의 원천이고,
// 모델 맥락(에이전트 세션)은 여기 없다.
//
// SQL·파일 경로·드라이버 타입은 이 계약 밖으로 나가지 않는다: 저장소를 바꾸려면 Store 구현 하나와 여는 코드 한 줄,
// storage 설정만 바꾼다. 구현: store/sqlite(sqlite.Open). 계약 테스트: storetest.Check(모든 구현이 같은 스위트를 돌린다).
//
// 계약:
//  1. 쓰기는 영구 저장소에 내려간 뒤에만 nil을 돌려준다(앱에 주는 2xx의 근거).
//  2. 만들기·추가는 id로 멱등이다. 같은 id가 다시 오면 처음 것이 남고 에러가 아니다.
//  3. 없는 대화·실행은 ErrNotFound, 구현이 준 적 없는 커서는 ErrBadCursor.
//  4. 시각은 UTC 밀리초로 돌려준다.
//  5. 여러 고루틴에서 함께 불러도 된다.
//  6. 기본 채팅(Thread.Main)은 에이전트마다 많아야 하나다. 이미 있으면 다른 id로 만들어도 처음 것이 남고 에러가 아니다.
//     만든 뒤에는 기본 채팅이 바뀌지 않고, 보관할 수 없다(ErrMainThread).
//  7. Messages 한 쪽의 Body 합은 MaxPageBytes를 넘지 않는다. 한 줄이 그보다 커도 최소 한 줄은 준다(쪽을 넘길 수 있게).
//  8. 실행의 Input(시작한 앱 입력의 키)은 비어 있지 않으면 실행마다 유일하다. 같은 Input의 다른 실행은 저장하지 않고 에러도 아니다.
//  9. SOUL 온보딩 상태(SoulState)는 에이전트마다 하나다. SaveSoulState는 통째로 바꾼다(없으면 만든다). 저장한 적 없으면 ErrNotFound.
//  10. SOUL 온보딩 진행(SoulProgress)은 에이전트마다 많아야 하나다. SaveSoulProgress는 저장된 진행의 Revision이 p.Revision-1일 때만
//     (진행이 없으면 p.Revision이 1일 때만) 통째로 바꾸고, 아니면 아무것도 바꾸지 않고 ErrConflict다. 비교와 쓰기는 원자적이다
//     (두 기기의 답이 같은 revision을 두 번 쓰지 않는다). EndSoulProgress는 진행을 지우고 SoulState를 함께(원자적으로) 저장한다.
//     진행이 없어도 에러가 아니다. 진행이 없으면 SoulProgress는 ErrNotFound.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"antee/connector/protocol"
)

// MaxPageBytes는 기록 한 쪽의 상한이다(계약 7). 응답 하나가 너무 커지지 않게 한다.
const MaxPageBytes = 4 << 20

var (
	ErrNotFound   = errors.New("store: 없음")
	ErrBadCursor  = errors.New("store: 잘못된 커서")
	ErrMainThread = errors.New("store: 기본 채팅은 보관할 수 없음")
	ErrConflict   = errors.New("store: 그 사이 바뀜") // 계약 10: 기대한 revision이 아님
)

// Cursor는 다음 쪽의 시작 위치다. 구현만 뜻을 안다. 빈 값이면 처음(또는 마지막 쪽)이다.
type Cursor string

// Thread는 대화 하나다.
type Thread struct {
	ID, AgentID    string
	AgentSessionID string // 에이전트 쪽 맥락 id. 지금은 늘 ID와 같다
	Main           bool   // 에이전트의 기본 채팅
	Title          string
	TitleSource    string // protocol.Title*
	CreatedAt      time.Time
	UpdatedAt      time.Time // 마지막 메시지 시각(없으면 CreatedAt). 뒤로 가지 않는다
	Archived       bool
	LastRunID      string
	Preview        string
}

// TitleRank는 제목 출처의 우선순위다(user > agent > auto). 모르는 출처는 0이다. 모든 구현이 같은 규칙을 쓴다.
func TitleRank(source string) int {
	return map[string]int{protocol.TitleAuto: 1, protocol.TitleAgent: 2, protocol.TitleUser: 3}[source]
}

// ThreadPatch는 바꿀 값만 채운다(nil = 그대로).
// 제목은 출처의 우선순위(user > agent > auto)가 지금보다 낮으면 바꾸지 않는다: 사용자가 바꾼 제목을 에이전트 제목이 덮지 않는다.
type ThreadPatch struct {
	Title       *string
	TitleSource string // Title을 줄 때 필수
	Archived    *bool
	LastRunID   *string
}

type ThreadQuery struct {
	AgentID  string // 비면 모든 에이전트
	Archived bool   // true면 보관한 것만, false면 보관하지 않은 것만
	Before   Cursor
	Limit    int // 1 이상
}

type ThreadPage struct {
	Threads []Thread // 기본 채팅이 맨 앞, 그다음 최근 활동 순
	Next    Cursor   // 비면 마지막 쪽
}

// Message는 대화 기록 한 줄이다. 유일 키는 (ThreadID, ID)다.
type Message struct {
	ThreadID, ID string
	RunID        string          // 실행에서 나온 메시지일 때
	Device       string          // 사용자 메시지를 보낸 기기. 표시용 속성이고 키가 아니다
	Body         json.RawMessage // AG-UI Message 원형
	Preview      string          // 대화 목록 미리보기. 비면 대화의 미리보기를 바꾸지 않는다
	CreatedAt    time.Time
	Approval     *Approval // Messages가 돌려준 줄이 승인·되묻기 기록이면 그 내용(Body는 빔). AppendMessage에는 넣지 않는다
}

type MessagePage struct {
	Messages []Message // 오래된 것 → 최신
	Next     Cursor    // 더 오래된 쪽. 비면 대화의 처음
}

// Approval은 승인·되묻기 기록이다. 표시용이고 승인 판단에는 쓰지 않는다. 유일 키는 (ThreadID, ID)다.
type Approval struct {
	ThreadID, ID, RunID string
	Kind                string // protocol.KindPermission·KindQuestion
	Msg                 string // 상태 레코드 msg. 명령 원문을 넣지 않는다
	RequestedAt         time.Time
	Outcome             string // protocol.Approval*
	Decision, Answer    string
	Device              string // 답한 기기
	AnsweredAt          time.Time
}

// Run은 실행 하나의 결과다.
type Run struct {
	ID, ThreadID string
	Input        string // 이 실행을 시작한 앱 입력의 키. 같은 입력을 다시 처리할 때 실행을 또 시작하지 않으려고 둔다(계약 8)
	StartedAt    time.Time
	EndedAt      time.Time       // 0이면 끝을 모름(진행 중이거나 커넥터가 도중에 꺼짐)
	Outcome      string          // done·error·cancelled
	Error        string          // 오류 문장
	Usage        json.RawMessage // AG-UI TokenUsage 배열. 없으면 nil
}

// SoulState는 에이전트 하나의 SOUL 온보딩 상태다(DESIGN.md ADR-032). SOUL.md 원문은 넣지 않는다(원천은 에이전트 파일).
// 저장한 적 없는 에이전트는 needed로 본다(기능 전에 페어링한 설치도 다음 연결 때 한 번 묻는다).
type SoulState struct {
	AgentID     string
	Status      string // protocol.SoulNeeded·SoulDone·SoulSkipped
	DisplayName string
	ThreadID    string // 옛 버전이 만든 "에이전트 성격 정하기" 대화. 지금은 채우지 않는다(온보딩 기록은 기본 채팅에, ADR-032)
	SHA256      string // 마지막으로 저장(또는 이대로 쓰기)한 SOUL.md의 SHA-256
	DoneAt      time.Time
	DoneBy      string // 끝낸 기기
}

// SoulProgress는 진행 중인 SOUL 온보딩 하나다(계약 10). 커넥터가 재시작하거나 오래 지나도 이것으로 그 단계부터 이어 간다.
// 진행이 끝나면(done·cancelled) EndSoulProgress로 지운다(초안·답이 진행 저장소에서 사라지고, 온보딩 대화 기록은 남는다).
type SoulProgress struct {
	AgentID   string
	SessionID string
	Revision  int64 // 1부터, 저장할 때마다 +1
	// Data는 진행 내용이다. 모양은 쓰는 쪽(session)이 정하고 저장소는 해석하지 않는다(JSON). 초안 전문·답이 들어 있을 수 있어
	// 구현은 로그·에러 문장에 넣지 않는다. SOUL.md 원문은 쓰는 쪽이 넣지 않는다.
	// 사용자가 확인한 비밀 모양 답이 들어갈 수 있다: 원격 저장소 구현은 저장 시 암호화가 필요하다. 지운 진행이 남지 않게 한다.
	Data      json.RawMessage
	UpdatedAt time.Time
}

type Store interface {
	CreateThread(ctx context.Context, t Thread) (created bool, err error)
	UpdateThread(ctx context.Context, id string, p ThreadPatch) (Thread, error)
	Thread(ctx context.Context, id string) (Thread, error)
	Threads(ctx context.Context, q ThreadQuery) (ThreadPage, error)

	// AppendMessage는 대화 끝에 붙이고 대화의 UpdatedAt·Preview를 함께(원자적으로) 바꾼다.
	AppendMessage(ctx context.Context, m Message) (added bool, err error)
	// Messages는 최신 쪽부터 거꾸로 준다. 쪽을 넘기는 사이 새 메시지가 와도 빠짐·중복이 없다.
	Messages(ctx context.Context, threadID string, before Cursor, limit int) (MessagePage, error)

	// SaveApproval은 처음 저장할 때 대화 안 자리를 정하고, 다시 저장하면 내용만 바꾼다. pending이 아닌 기록은 더 바꾸지 않는다.
	SaveApproval(ctx context.Context, a Approval) error
	// ExpireApprovals는 pending으로 남은 기록을 모두 expired로 닫는다. 커넥터가 시작할 때 부른다.
	ExpireApprovals(ctx context.Context) error

	// SaveRun은 실행 시작과 끝에 부른다. 끝난 기록은 더 바꾸지 않는다.
	SaveRun(ctx context.Context, r Run) error
	Run(ctx context.Context, id string) (Run, error)
	// RunByInput은 Input으로 실행을 찾는다. 없으면 ErrNotFound.
	RunByInput(ctx context.Context, input string) (Run, error)

	SoulState(ctx context.Context, agentID string) (SoulState, error)
	SaveSoulState(ctx context.Context, st SoulState) error

	SoulProgress(ctx context.Context, agentID string) (SoulProgress, error)
	SaveSoulProgress(ctx context.Context, p SoulProgress) error
	EndSoulProgress(ctx context.Context, st SoulState) error
	Close() error
}
