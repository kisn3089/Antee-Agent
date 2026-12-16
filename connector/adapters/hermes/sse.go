// Package hermes는 맥미니의 Hermes Agent API 서버(127.0.0.1:8642)와 통신하는 커넥터 어댑터다.
// 형식은 추측하지 않고 testdata/의 실제 캡처를 기준으로 한다 (PROTOCOL.md §3.3 확정 사항).
package hermes

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

// Frame은 SSE(Server-Sent Events) 이벤트 하나다.
// Hermes Runs API는 Event를 비우고 Data(JSON) 안의 "event" 필드로 종류를 구분하고,
// Chat Completions는 "event: hermes.tool.progress" 같은 이름 있는 이벤트도 쓴다.
type Frame struct {
	ID    string
	Event string
	Data  string
}

// maxLine은 한 줄의 최대 길이다. run.completed의 output이 길 수 있어 기본값(64KiB)보다 크게 잡는다.
// maxFrame은 data 여러 줄을 합친 이벤트 하나의 최대 크기다. 빈 줄 없이 data 줄만 계속 오면 메모리가 끝없이 늘어나므로 막는다.
const (
	maxLine  = 4 << 20
	maxFrame = 4 << 20
)

// ErrFrameTooLarge는 이벤트 하나의 data 합계가 maxFrame을 넘었을 때 돌려준다.
var ErrFrameTooLarge = errors.New("hermes: SSE frame too large")

// ReadSSE는 r에서 SSE 이벤트를 읽어 하나씩 fn에 넘긴다. fn이 에러를 돌려주면 거기서 멈춘다.
// 규칙은 WHATWG SSE 스펙을 따른다: ':'로 시작하는 줄은 주석(keepalive), 빈 줄에서 이벤트 확정,
// data 여러 줄은 "\n"으로 잇고, 끝에 빈 줄 없이 끊긴 이벤트는 버린다.
func ReadSSE(r io.Reader, fn func(Frame) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), maxLine)

	var f Frame
	var data []string
	size := 0
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			if len(data) > 0 {
				f.Data = strings.Join(data, "\n")
				if err := fn(f); err != nil {
					return err
				}
			}
			f, data, size = Frame{ID: f.ID}, nil, 0 // 스펙: 마지막 id는 다음 이벤트에도 유지
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "data":
			if size += len(value) + 1; size > maxFrame {
				return ErrFrameTooLarge
			}
			data = append(data, value)
		case "event":
			f.Event = value
		case "id":
			f.ID = value
		}
	}
	return sc.Err()
}
