package agenttest

import (
	"context"
	"testing"

	"antee/connector/agent"
)

// TitleSuite는 agent.Driver.Title 계약 테스트다. 구현마다 자기 캡처로 채워 Check를 부른다.
type TitleSuite struct {
	Driver   agent.Driver // 아래 대화들을 아는 에이전트
	Titled   string       // 제목이 있는 대화 → Want
	Want     string
	Untitled string       // 에이전트에 있지만 아직 제목이 없는 대화 → ""
	Unknown  string       // 에이전트가 모르는 대화 → ""
	Down     agent.Driver // 에이전트에 닿지 못하는 Driver → 에러
}

func (s TitleSuite) Check(t testing.TB) {
	t.Helper()
	ctx := context.Background()
	for _, c := range []struct{ id, want string }{{s.Titled, s.Want}, {s.Untitled, ""}, {s.Unknown, ""}} {
		if got, err := s.Driver.Title(ctx, c.id); got != c.want || err != nil {
			t.Errorf("Title(%q) = %q, %v; want %q, nil", c.id, got, err, c.want)
		}
	}
	if _, err := s.Down.Title(ctx, s.Titled); err == nil {
		t.Error("닿지 못하는 에이전트의 Title이 에러 없음")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Driver.Title(cctx, s.Titled); err == nil {
		t.Error("취소된 ctx로 부른 Title이 에러 없음")
	}
}
