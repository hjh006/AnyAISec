package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

// Disjoint budgets. A stalled inference or a polling client cannot borrow a
// permit reserved for a terminal receipt, an alert acknowledgement or control.
const (
	modelLane       = "model"
	observationLane = "observation"
	receiptLane     = "receipt"
	pullLane        = "alertPull"
	ackLane         = "alertAck"
	controlLane     = "gateway"
	heartbeatLane   = "heartbeat"
	ingestLane      = "ingest"
	batchLane       = "batch"
)

type gate struct {
	slots   chan struct{}
	busy    atomic.Uint64
	mu      sync.Mutex
	readers map[string]int
}
type Traffic struct {
	gates     map[string]*gate
	tokenHash string
	critical  *store.Store
	Worker    *store.Store // optional worker pool in the combined deployment
}

func NewTraffic(critical *store.Store, config, token string) (Traffic, error) {
	limits := map[string]int{modelLane: 8, observationLane: 8, receiptLane: 8, pullLane: 4, ackLane: 4, controlLane: 16, heartbeatLane: 4, ingestLane: 8, batchLane: 4}
	if config != "" {
		var input map[string]int
		if len(config) > 2048 || !dataformat.UniqueJSONKeys(json.NewDecoder(strings.NewReader(config))) || json.Unmarshal([]byte(config), &input) != nil || input == nil {
			return Traffic{}, errors.New("invalid SCARLET_CONCURRENCY JSON")
		}
		for k, n := range input {
			if _, ok := limits[k]; !ok || n < 1 || n > 512 {
				return Traffic{}, errors.New("invalid SCARLET_CONCURRENCY lane or value")
			}
			limits[k] = n
		}
	}
	v := Traffic{gates: make(map[string]*gate, len(limits)), critical: critical}
	if token != "" {
		if len(token) < 32 || len(token) > 512 {
			return Traffic{}, errors.New("invalid SCARLET_CAPACITY_TOKEN length")
		}
		v.tokenHash = sessionHash(token)
	}
	for k, n := range limits {
		v.gates[k] = &gate{slots: make(chan struct{}, n)}
	}
	return v, nil
}

func (s *server) priority() *server {
	copy := *s
	if s.traffic.critical != nil {
		copy.store = s.traffic.critical
	}
	return &copy
}

func (s *server) take(w http.ResponseWriter, lane string) func() {
	g := s.traffic.gates[lane]
	select {
	case g.slots <- struct{}{}:
		return func() { <-g.slots }
	default:
		g.busy.Add(1)
		delay := 2
		if lane == modelLane || lane == batchLane {
			delay = 5
		}
		w.Header().Set("Retry-After", strconv.Itoa(delay))
		w.Header().Set("X-Scarlet-Limit", lane)
		fail(w, 429, "此类请求繁忙，请按重试时间稍后再试。")
		return nil
	}
}

// A slow subscriber may occupy at most half the pull lane. Retain digests
// only for in-flight requests, never raw credentials or subscriber labels.
func (s *server) takeAlert(w http.ResponseWriter, lane, digest string) func() {
	release := s.take(w, lane)
	if release == nil || lane != pullLane {
		return release
	}
	g := s.traffic.gates[lane]
	g.mu.Lock()
	if g.readers[digest] >= (cap(g.slots)+1)/2 {
		g.mu.Unlock()
		release()
		g.busy.Add(1)
		w.Header().Set("Retry-After", "2")
		w.Header().Set("X-Scarlet-Limit", "alertReader")
		fail(w, 429, "订阅方的并行拉取已达上限，请稍后再试。")
		return nil
	}
	if g.readers == nil {
		g.readers = make(map[string]int)
	}
	g.readers[digest]++
	g.mu.Unlock()
	return func() {
		g.mu.Lock()
		g.readers[digest]--
		if g.readers[digest] == 0 {
			delete(g.readers, digest)
		}
		g.mu.Unlock()
		release()
	}
}

func (s *server) bounded(lane string, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		release := s.take(w, lane)
		if release == nil {
			return
		}
		defer release()
		fn(w, r)
	}
}

func (s *server) classificationAISlot(w http.ResponseWriter, r *http.Request, ws, actor int64) (func(), bool) {
	release := s.take(w, modelLane)
	if release == nil {
		return nil, false
	}
	id, err := s.store.AcquireTenantModel(r.Context(), ws, actor)
	if err != nil {
		release()
		if errors.Is(err, store.ErrTenantCapacity) {
			w.Header().Set("Retry-After", "3")
			w.Header().Set("X-Scarlet-Limit", "tenantModel")
			fail(w, 429, "组织模型并发已满，请稍后重试。")
		} else {
			storeFailure(w, err)
		}
		return nil, false
	}
	return func() {
		defer release()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Second)
		defer cancel()
		_ = s.store.ReleaseTenantModel(ctx, ws, id) // the 15s DB lease covers cancellation and process exit
	}, true
}

// Opt-in, operator-only. Never expose other customers' activity to a tenant.
func (s *server) capacity(w http.ResponseWriter, r *http.Request) {
	if s.traffic.tokenHash == "" || len(r.Header.Values("Authorization")) != 1 || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	auth := r.Header.Get("Authorization")
	if len(auth) < 39 || len(auth) > 519 || auth[:7] != "Bearer " || subtle.ConstantTimeCompare([]byte(sessionHash(auth[7:])), []byte(s.traffic.tokenHash)) != 1 {
		http.NotFound(w, r)
		return
	}
	out := map[string]any{}
	for k, g := range s.traffic.gates {
		out[k] = map[string]any{"inUse": len(g.slots), "capacity": cap(g.slots), "rejected": g.busy.Load()}
	}
	pools := make(map[string]map[string]int64)
	for name, st := range map[string]*store.Store{"primary": s.store, "critical": s.traffic.critical, "worker": s.traffic.Worker} {
		if st != nil {
			pools[name] = st.PoolUsage()
		}
	}
	respond(w, 200, map[string]any{"scope": "process", "lanes": out, "pools": pools})
}
