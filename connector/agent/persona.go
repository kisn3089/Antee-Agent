package agent

import (
	"context"
	"errors"
)

// Persona는 에이전트의 성격 파일(Hermes SOUL.md)을 읽고 쓰는 선택 계약이다(DESIGN.md ADR-032). Driver가 이 계약도 만족하면
// SOUL 온보딩을 켜고, 아니면 welcome에 soul: unsupported로 알린다. 구현: hermes.Driver. 계약 테스트: agenttest.PersonaSuite.
//
// 계약:
//  1. ReadSoul은 파일이 없으면 Exists=false, IsDefault=true, SHA256=""이고 에러가 아니다. 일반 파일이 아니면(심볼릭 링크·폴더 등) 에러다:
//     링크가 다른 파일을 가리키면 그 내용이 분석 실행으로 모델에 간다. 끝까지 읽지 못하는 큰 파일도 에러다(WriteSoul도 거절):
//     잘린 내용으로 백업하고 덮으면 뒷부분을 잃는다.
//  2. WriteSoul은 지금 파일의 SHA-256이 baseSHA256과 다르면 아무것도 바꾸지 않고 ErrSoulChanged다(없던 파일의 base는 "").
//  3. 기존 파일은 쓰기 전에 백업한다. 백업에 실패하면 쓰지 않고 ErrSoulBackup을 감싼 에러다.
//  4. 쓰기는 원자적이다(같은 폴더 임시 파일 → fsync → rename). 실패하면 원본은 그대로이고 ErrSoulWrite를 감싼 에러다.
//     기존 파일 권한을 지키고 새 파일은 0600이다.
//  5. 내용 검증(길이·제어 문자)은 호출자 몫이다. 구현은 받은 글을 그대로 쓴다.
//  6. RefreshSoul은 이어지는 대화가 다음 턴부터 새 성격을 쓰게 한다. 실패해도 이미 쓴 파일은 되돌리지 않는다.
type Persona interface {
	ReadSoul(ctx context.Context) (Soul, error)
	WriteSoul(ctx context.Context, content, baseSHA256 string) (SoulWrite, error)
	RefreshSoul(ctx context.Context) error
}

// Soul은 읽은 성격 파일이다.
type Soul struct {
	Content   string
	Exists    bool
	IsDefault bool   // 사용자가 고친 적 없는 에이전트 기본 문구(또는 없음·빈 파일)
	SHA256    string // 파일 바이트의 SHA-256(소문자 hex). 없으면 ""
}

// SoulWrite는 저장 결과다.
type SoulWrite struct {
	SHA256Before, SHA256After string
	BackupAt                  string // 백업 폴더 이름(UTC 시각). 없던 파일이라 백업하지 않았으면 ""
}

var (
	ErrSoulChanged = errors.New("agent: 성격 파일이 그 사이 바뀜")
	ErrSoulBackup  = errors.New("agent: 성격 파일 백업 실패")
	ErrSoulWrite   = errors.New("agent: 성격 파일 쓰기 실패")
)

// OneShot은 대화와 따로 도는 한 번짜리 실행이다(분석·초안, ADR-032 "Hermes 실행 규칙"). Driver가 만족하면 SOUL 온보딩이
// 이것으로 Hermes에 분석·초안을 맡긴다. 구현: hermes.Driver. 계약 테스트: agenttest.OneShotSuite.
//
// 계약:
//  1. instructions는 그 실행에만 쓰는 시스템 지시, input은 사용자 메시지(데이터)다. 결과는 에이전트의 마지막 답 글이다.
//  2. 대화 기록(store)·앱 스트림에 아무것도 남기지 않고, 에이전트 쪽 일회용 맥락은 끝나면 지운다(실패해도 시도).
//     예외: 3으로 멈춘 실행의 맥락은 지우지 않는다(이미 돈 도구의 흔적을 사람이 볼 수 있게).
//  3. 에이전트가 도구·승인·되묻기를 쓰려 하면 실행을 멈추고 *RefusedError(errors.Is(err, ErrOneShotRefused))다.
//     Tool은 멈춘 이유가 된 도구 이름(인자 제외), Session은 남겨 둔 에이전트 쪽 맥락 id다.
//  4. ctx가 취소되면 에러로 돌아온다.
type OneShot interface {
	Once(ctx context.Context, instructions, input string) (string, error)
}

// ErrOneShotRefused는 한 번짜리 실행에서 에이전트가 도구·승인·되묻기를 쓰려 해 멈췄다는 뜻이다.
var ErrOneShotRefused = errors.New("agent: 한 번짜리 실행에서 도구·승인·되묻기를 쓰려 함")

// RefusedError는 OneShot 계약 3의 에러다. 도구 인자는 싣지 않는다(SOUL.md·답이 들어 있을 수 있다).
type RefusedError struct{ Tool, Session string }

func (e *RefusedError) Error() string   { return ErrOneShotRefused.Error() + ": " + e.Tool }
func (e *RefusedError) Is(t error) bool { return t == ErrOneShotRefused }
