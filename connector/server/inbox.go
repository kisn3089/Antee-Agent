package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"time"

	"antee/connector/protocol"
)

// Stored는 저장했지만 아직 처리를 끝내지 못한 앱 프레임이다.
type Stored struct {
	Device string
	Frame  protocol.Envelope
	At     time.Time // 처음 받은 시각(커넥터 시계). 이 값을 적기 전의 기록이면 0
}

// Inbox는 앱 → 커넥터 프레임의 영속 저장소다. 저장 방식(지금은 파일, 나중에 SQLite)을 바꿀 수 있게 계약으로 둔다.
//
//  1. Put은 프레임이 디스크에 내려간 뒤에만 nil을 돌려준다(2xx의 근거). 같은 (기기, id)는 처음 한 번만 first=true.
//     at은 그 프레임을 처음 받은 시각이다(다시 온 것이어도 처음 시각, 모르는 옛 기록이면 0). 킬 스위치가 "정지 전에 받은 프레임"을 가린다.
//  2. Done은 처리를 끝냈다고 기록한다. 그 전에 프로세스가 죽으면 다음 실행의 Pending에 나온다.
//  3. Pending은 이전 실행에서 저장하고 Done하지 못한 프레임을 받은 순서대로 돌려준다.
type Inbox interface {
	Put(device string, frame protocol.Envelope) (first bool, at time.Time, err error)
	Done(device, id string) error
	Pending() []Stored
}

type frameKey struct{ device, id string }

// line은 파일 한 줄이다. Frame이 있으면 저장, Done이 있으면 그 id의 처리 완료.
type line struct {
	Device string             `json:"device"`
	Frame  *protocol.Envelope `json:"frame,omitempty"`
	Done   string             `json:"done,omitempty"`
	At     string             `json:"at,omitempty"` // Frame을 받은 시각(RFC 3339, UTC)
}

// FileInbox는 줄 단위 JSON을 이어 쓰는 Inbox다.
//
// shortcut: 파일을 줄이지 않고 본 id를 모두 메모리에 둔다 — 파일이 수십 MB가 되거나 SQLite를 들이면 오래된 처리 완료 줄을 정리.
type FileInbox struct {
	mu      sync.Mutex
	f       *os.File
	size    int64                  // 온전히 쓴 마지막 줄의 끝
	broken  error                  // 쓰다 만 줄을 잘라 내지 못함. 이 뒤로 쓰면 파일이 깨지므로 모두 거절한다
	seen    map[frameKey]time.Time // 받은 프레임 → 처음 받은 시각
	pending []Stored
}

// OpenInbox는 path를 열고(없으면 0600으로 만들고) 지난 기록을 읽는다.
// 쓰다가 죽어 줄바꿈 없이 끝난 마지막 줄은 2xx를 보내기 전이므로 버린다. 그 밖의 깨진 줄은 에러다.
func OpenInbox(path string) (*FileInbox, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	in := &FileInbox{f: f, seen: map[frameKey]time.Time{}}
	if err := in.load(); err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return in, nil
}

func (in *FileInbox) load() error {
	// 커넥터 두 개가 같은 파일을 덮어쓰지 않게 잠근다. 잠금은 파일을 닫거나 프로세스가 끝나면 풀린다.
	if err := syscall.Flock(int(in.f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("다른 커넥터가 쓰는 중: %w", err)
	}
	done := map[frameKey]bool{}
	r := bufio.NewReader(in.f)
	for {
		b, err := r.ReadBytes('\n')
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		var l line
		if err := json.Unmarshal(b, &l); err != nil {
			return fmt.Errorf("%d바이트 위치의 줄: %w", in.size, err)
		}
		if l.Frame != nil {
			at, _ := time.Parse(time.RFC3339Nano, l.At) // 없거나 못 읽으면 0: 받은 시각을 모르는 것으로 다룬다
			in.seen[frameKey{l.Device, l.Frame.ID}] = at
			in.pending = append(in.pending, Stored{l.Device, *l.Frame, at})
		} else {
			done[frameKey{l.Device, l.Done}] = true
		}
		in.size += int64(len(b))
	}
	var left []Stored
	for _, s := range in.pending {
		if !done[frameKey{s.Device, s.Frame.ID}] {
			left = append(left, s)
		}
	}
	in.pending = left
	return in.f.Truncate(in.size)
}

func (in *FileInbox) Put(device string, frame protocol.Envelope) (bool, time.Time, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	k := frameKey{device, frame.ID}
	if at, ok := in.seen[k]; ok {
		return false, at, nil
	}
	at := time.Now().UTC()
	if err := in.write(line{Device: device, Frame: &frame, At: at.Format(time.RFC3339Nano)}); err != nil {
		return false, time.Time{}, err
	}
	in.seen[k] = at
	return true, at, nil
}

func (in *FileInbox) Done(device, id string) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.write(line{Device: device, Done: id})
}

func (in *FileInbox) Pending() []Stored { return in.pending }

// Close는 파일을 닫고 잠금을 푼다.
func (in *FileInbox) Close() error { return in.f.Close() }

// write는 한 줄을 쓰고 디스크에 내려갈 때까지 기다린다. 실패하면 쓰다 만 부분을 잘라 다음 줄이 깨지지 않게 한다.
func (in *FileInbox) write(l line) error {
	if in.broken != nil {
		return in.broken
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if _, err = in.f.WriteAt(b, in.size); err == nil {
		err = in.f.Sync() // macOS에서는 F_FULLFSYNC라 디스크 캐시까지 비운다
	}
	if err != nil {
		if terr := in.f.Truncate(in.size); terr != nil {
			in.broken = errors.Join(err, terr)
		}
		return err
	}
	in.size += int64(len(b))
	return nil
}
