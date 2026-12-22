package hermes

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed" // go:embed로 Hermes 기본 SOUL 문구를 넣는다
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"antee/connector/agent"
)

// SOUL 온보딩(DESIGN.md ADR-032)의 Hermes 쪽: SOUL.md 읽기·쓰기(agent.Persona), 반영(refresh-prompts), 분석·초안용 한 번짜리 실행(agent.OneShot).

var (
	_ agent.Persona = (*Driver)(nil)
	_ agent.OneShot = (*Driver)(nil)
)

//go:embed default-souls.json
var defaultSoulsJSON []byte

// defaultSouls는 사용자가 고친 적 없는 Hermes 기본 SOUL.md들(정규화한 값)이다. Hermes의 is_legacy_template_soul과 같은 규칙에
// 지금 기본 문구(DEFAULT_SOUL_MD)를 더했다: Hermes는 첫 실행 때 이 문구를 심으므로 "파일이 있다"가 사용자가 쓴 글이라는 뜻이 아니다.
var defaultSouls = func() map[string]bool {
	var f struct {
		Souls []string `json:"souls"`
	}
	if err := json.Unmarshal(defaultSoulsJSON, &f); err != nil || len(f.Souls) == 0 {
		panic("hermes: default-souls.json: " + fmt.Sprint(err))
	}
	m := map[string]bool{}
	for _, s := range f.Souls {
		m[normalizeSoul(s)] = true
	}
	return m
}()

// normalizeSoul은 Hermes _normalize_soul과 같다: 줄바꿈 통일, 앞 BOM 제거, 앞뒤 공백 제거.
func normalizeSoul(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.TrimSpace(strings.TrimPrefix(s, "\ufeff"))
}

// IsDefaultSoul은 고치지 않은 Hermes 기본 문구(또는 빈 글)인가다.
func IsDefaultSoul(content string) bool {
	n := normalizeSoul(content)
	return n == "" || defaultSouls[n]
}

// profileName은 Hermes 프로필 이름으로 받는 모양이다. 경로 조각으로 쓰이므로 /·..·숨김 이름을 막는다(path traversal).
var profileName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// SoulPath는 프로필의 SOUL.md 경로다: 기본 프로필(profile "")은 <hermesHome>/SOUL.md, 이름 있는 프로필은
// <hermesHome>/profiles/<이름>/SOUL.md(Hermes agent/prompt_builder.py load_soul_md, hermes_cli/profiles.py).
func SoulPath(hermesHome, profile string) (string, error) {
	if !filepath.IsAbs(hermesHome) {
		return "", fmt.Errorf("hermes: HERMES_HOME은 절대 경로: %q", hermesHome)
	}
	if profile == "" || profile == "default" {
		return filepath.Join(hermesHome, "SOUL.md"), nil
	}
	if !profileName.MatchString(profile) {
		return "", fmt.Errorf("hermes: 프로필 이름은 영문 소문자·숫자·_·-로 64자 이하: %q", profile)
	}
	return filepath.Join(hermesHome, "profiles", profile, "SOUL.md"), nil
}

func (d *Driver) ReadSoul(ctx context.Context) (agent.Soul, error) {
	if err := ctx.Err(); err != nil {
		return agent.Soul{}, err
	}
	return d.Soul.Read()
}

func (d *Driver) WriteSoul(ctx context.Context, content, baseSHA256 string) (agent.SoulWrite, error) {
	if err := ctx.Err(); err != nil {
		return agent.SoulWrite{}, err
	}
	return d.Soul.Write(content, baseSHA256)
}

// RefreshSoul은 내장 명령 `hermes [-p 프로필] sessions refresh-prompts --json`을 부른다. 이어지는 세션마다 다음 턴에 시스템 프롬프트를
// 다시 만들게 하는 표시(state.db의 epoch)를 남길 뿐이고 게이트웨이 재시작은 필요 없다. 출력은 {"epoch", "session_id", "sessions"}
// ([소스] hermes_cli/sessions_cmd.py _cmd_refresh_prompts. 맥미니에서는 모든 세션에 영향을 주는 쓰기라 실행 캡처는 하지 않았다).
func (d *Driver) RefreshSoul(ctx context.Context) error {
	if d.Bin == "" {
		return errors.New("hermes: Bin(hermes CLI 경로)이 비어 있음")
	}
	var args []string
	if d.Profile != "" && d.Profile != "default" {
		args = append(args, "-p", d.Profile)
	}
	args = append(args, "sessions", "refresh-prompts", "--json")
	cmd := exec.CommandContext(ctx, d.Bin, args...)
	cmd.WaitDelay = 5 * time.Second // ctx 취소로 죽인 뒤에도 자식이 출력 파이프를 쥐고 있으면 Output이 끝나지 않는다
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("hermes sessions refresh-prompts: %w", err)
	}
	return parseRefresh(out)
}

// parseRefresh는 refresh-prompts --json 출력의 마지막 줄을 읽는다. epoch가 없으면 요청이 기록되지 않은 것으로 본다.
func parseRefresh(out []byte) error {
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	var r struct {
		Epoch *int64 `json:"epoch"`
	}
	if err := json.Unmarshal(lines[len(lines)-1], &r); err != nil || r.Epoch == nil {
		return fmt.Errorf("hermes sessions refresh-prompts: 알 수 없는 출력(%d바이트)", len(out)) // 출력 원문은 남기지 않는다
	}
	return nil
}

// Once는 대화와 따로 도는 한 번짜리 실행이다(agent.OneShot). 일회용 session_id로 POST /v1/runs(instructions = 지시, input = 데이터)를
// 보내고 run.completed의 output을 돌려준다. 이벤트는 앱으로 내보내지 않는다.
//   - Hermes API에는 실행마다 도구를 끄는 옵션이 없다(도구 목록은 플랫폼 설정 api_server 하나, [소스] gateway/platforms/api_server.py
//     _create_agent). 그래서 지시로 막고, 도구·승인·되묻기 이벤트가 오면 실행을 멈추고 실패로 본다. 도구가 시작된 뒤라 읽기 도구는
//     이미 돌았을 수 있다(승인이 필요한 도구는 멈출 때 거절된다).
//   - SOUL.md 신원은 늘 함께 실린다(실행마다 빼는 옵션 없음).
//   - 끝나면 세션을 지운다(DELETE /api/sessions/{id}). 도구 때문에 멈춘 실행의 세션은 흔적으로 남긴다(RefusedError.Session). Hermes가 실행 중에 세션 제목을 만드는 보조 모델 호출도 한다(soul-*.session.json).
func (d *Driver) Once(ctx context.Context, instructions, input string) (string, error) {
	sid := "antee-once-" + strings.ToLower(rand.Text())
	runID, err := d.c.StartRun(ctx, RunRequest{Input: input, SessionID: sid, Model: d.SoulModel, Instructions: instructions})
	if err != nil {
		return "", err
	}
	var out string
	done, refused := false, false
	var tool string
	defer func() {
		if !refused {
			d.dropSession(sid)
		}
	}()
	err = d.c.Events(ctx, runID, func(e RunEvent) error {
		switch e.Event {
		case EventToolStarted, EventApprovalRequest, EventClarifyRequest:
			if !refused {
				var t struct {
					Tool string `json:"tool"`
				}
				e.Decode(&t)
				tool, refused = t.Tool, true
				if tool == "" {
					tool = e.Event // 승인·되묻기 요청
				}
				d.stop(runID) // 승인·되묻기도 멈추면 Hermes가 정리한다. 이벤트는 run.cancelled까지 마저 읽는다
			}
		case EventRunCompleted:
			var r struct {
				Output string `json:"output"`
			}
			if e.Decode(&r) == nil {
				out, done = r.Output, true
			}
			return errClosed
		case EventRunCancelled:
			return errClosed
		}
		return nil
	})
	switch {
	case refused:
		return "", &agent.RefusedError{Tool: tool, Session: sid}
	case ctx.Err() != nil:
		d.stop(runID)
		return "", ctx.Err()
	case done:
		return out, nil
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()
	if st, serr := d.c.Run(sctx, runID); serr == nil && st.Status == "completed" {
		return st.Output, nil // 스트림이 run.completed 없이 닫힘(§3.3 차이 5)
	}
	if err != nil && !errors.Is(err, errClosed) {
		return "", fmt.Errorf("hermes: 한 번짜리 실행: %w", err)
	}
	return "", errors.New("hermes: 한 번짜리 실행이 끝나지 않음")
}

func (d *Driver) stop(runID string) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	d.c.Stop(ctx, runID) // 실패하면 Hermes 대기 시간이 지나 정리된다
}

// dropSession은 일회용 세션을 지운다. 요청 ctx가 취소됐어도 지운다.
func (d *Driver) dropSession(sid string) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	d.c.DeleteSession(ctx, sid) // 실패하면 Hermes 세션 목록에 남는다(내용은 분석 지시와 데이터뿐)
}
