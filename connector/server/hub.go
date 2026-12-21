package server

import (
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"time"

	"antee/connector/protocol"
	norm "antee/connector/status" // 테스트의 status() 도우미와 이름이 겹쳐 별칭
)

// event는 이미 JSON으로 만든 봉투 하나와 그 순번이다.
type event struct {
	seq  int64
	data []byte
}

type recordKey struct {
	agent, id string
	root      bool // 루트 레코드(id null)와 id ""를 구분
}

// Hub는 커넥터 → 앱 이벤트의 순번·최근 이벤트 보관(링 버퍼)·현재 상태 레코드를 갖는다(PROTOCOL.md §2).
// 모든 기기가 같은 이벤트를 받으므로 버퍼와 순번은 하나를 함께 쓴다.
type Hub struct {
	mu      sync.Mutex
	seq     int64 // 마지막으로 매긴 순번
	events  []event
	size    int // events의 data 합계(바이트)
	max     int
	records map[recordKey]protocol.StatusRecord
	changed chan struct{} // 새 이벤트가 오면 닫고 새로 만든다. 닫힌 채널은 기다리던 고루틴을 모두 깨운다
}

// NewHub는 최근 이벤트를 maxBytes까지 보관하는 허브를 만든다.
// 순번은 시작 시각(마이크로초)부터 센다. 재시작 뒤 순번이 이전 실행보다 항상 커서, 앱이 들고 있던 옛 순번이
// 새 실행의 순번과 겹쳐 이벤트를 조용히 건너뛰는 일이 없다.
func NewHub(maxBytes int) *Hub {
	return &Hub{seq: time.Now().UnixMicro(), max: maxBytes,
		records: map[recordKey]protocol.StatusRecord{}, changed: make(chan struct{})}
}

// Publish는 봉투들을 순서대로 모든 스트림에 보낸다. 하나라도 JSON으로 만들 수 없으면 아무것도 보내지 않는다.
// 실행별 레코드(run/<runId>)나 킬 스위치 레코드(halt)가 바뀌면 그 에이전트의 루트 레코드를 norm.Summarize로 다시 만들어 바로 뒤에 보낸다.
func (h *Hub) Publish(envs ...protocol.Envelope) error {
	evs := make([]event, len(envs))
	bodies := make([]protocol.StatusBody, len(envs))
	for i, env := range envs {
		b, err := json.Marshal(env) // RawMessage도 한 줄로 압축되므로 SSE data 한 줄에 들어간다
		if err != nil {
			return err
		}
		evs[i].data = b
		if env.Ch == protocol.ChStatus {
			if err := json.Unmarshal(env.Body, &bodies[i]); err != nil {
				return err
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, ev := range evs {
		if r := bodies[i].Record; r != nil {
			if r.AgentID == "" {
				r.AgentID = envs[i].AgentID // 레코드의 agentId는 선택이라 봉투에만 있을 수 있다(§4.7)
			}
			k := recordKey{agent: r.AgentID, root: r.ID == nil}
			if r.ID != nil {
				k.id = *r.ID
			}
			if bodies[i].Op == protocol.OpClear {
				delete(h.records, k)
			} else {
				h.records[k] = *r
			}
			h.append(ev.data)
			if !k.root && norm.Summarized(k.id) {
				h.summarize(r.AgentID)
			}
			continue
		}
		h.append(ev.data)
	}
	for h.size > h.max && len(h.events) > 1 { // 방금 온 이벤트 하나는 상한보다 커도 남긴다
		h.size -= len(h.events[0].data)
		h.events[0] = event{} // 잘라 낸 자리가 data를 계속 붙잡지 않게
		h.events = h.events[1:]
	}
	close(h.changed)
	h.changed = make(chan struct{})
	return nil
}

func (h *Hub) append(data []byte) {
	h.seq++
	h.events = append(h.events, event{seq: h.seq, data: data})
	h.size += len(data)
}

// summarize는 에이전트의 루트 레코드를 실행별 레코드들의 요약으로 바꾸고, 바뀌었으면 이벤트로 보낸다.
// 실행이 하나도 남지 않으면 루트는 idle이다.
func (h *Hub) summarize(agent string) {
	var runs []protocol.StatusRecord
	for k, r := range h.records {
		if k.agent == agent && !k.root && norm.Summarized(k.id) {
			runs = append(runs, r)
		}
	}
	root, ok := norm.Summarize(runs)
	if !ok {
		root = protocol.StatusRecord{AgentID: agent, State: protocol.StateIdle, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	}
	k := recordKey{agent: agent, root: true}
	if old, had := h.records[k]; had && (reflect.DeepEqual(old, root) || !ok && old.State == protocol.StateIdle) {
		return
	}
	h.records[k] = root
	env := protocol.NewEnvelope(protocol.ChStatus, protocol.StatusBody{Op: protocol.OpUpsert, Record: &root})
	env.AgentID = agent
	h.append(marshal(env))
}

// since는 last 뒤의 이벤트들을 돌려준다. 보관 범위 밖이면 ok=false(스냅숏부터 다시 보내야 함).
// changed는 다음 Publish 때 닫힌다.
func (h *Hub) since(last int64) (evs []event, ok bool, changed <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.seq - last // 못 받은 개수. 순번은 빈 곳 없이 이어진다
	if n < 0 || n > int64(len(h.events)) {
		return nil, false, h.changed
	}
	return slices.Clone(h.events[len(h.events)-int(n):]), true, h.changed
}

// Seq는 마지막으로 매긴 순번이다.
func (h *Hub) Seq() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

// snapshot은 현재 상태 레코드 전체와, 그 상태가 반영한 마지막 순번이다. 이 순번 뒤부터 이어 보내면 빠짐도 겹침도 없다.
func (h *Hub) snapshot() ([]protocol.StatusRecord, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	recs := make([]protocol.StatusRecord, 0, len(h.records))
	for _, r := range h.records {
		recs = append(recs, r)
	}
	return recs, h.seq
}
