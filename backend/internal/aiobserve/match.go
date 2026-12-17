package aiobserve

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

// ValueLink is a local observation, not an enforcement credential. Neither
// value, content digest nor matcher salt is part of the wire protocol.
// Event is in this batch; Peer can arrive before or after it at the platform.
type ValueLink struct {
	Event    string `json:"event"`
	Peer     string `json:"peer"`
	Category string `json:"category"`
}

const (
	valueWindow = 10 * time.Minute
	maxMarks    = 16384
	maxPerKey   = 16
	maxPerPoint = 8
)

func eligibleValueEvent(e Event) bool {
	return e.Trace != "" && (e.Outcome == "succeeded" || e.Outcome == "observed") &&
		(e.Inspection == "sampled" || e.Inspection == "limited") &&
		slices.Contains([]string{"retrieval", "tool", "chat", "generation", "completion"}, e.Operation)
}
func (b Batch) validLinks() bool {
	if len(b.ValueLinks) == 0 {
		return true
	}
	if len(b.ValueLinks) > MaxBatch {
		return false
	}
	events := make(map[string]Event, len(b.Events))
	for _, e := range b.Events {
		events[e.ID] = e
	}
	seen := make(map[ValueLink]bool)
	counts := map[string]int{}
	for _, v := range b.ValueLinks {
		e, ok := events[v.Event]
		if !ok || v.Event == v.Peer || !ref(v.Peer) || !eligibleValueEvent(e) || !slices.Contains(e.Categories, v.Category) ||
			!slices.Contains([]string{"phone", "email", "national_id", "financial_account"}, v.Category) ||
			seen[v] || counts[v.Event] >= maxPerPoint {
			return false
		}
		if peer, ok := events[v.Peer]; ok && (!eligibleValueEvent(peer) || e.Trace != peer.Trace || !slices.Contains(peer.Categories, v.Category) ||
			!validDirection(e.Operation == "retrieval", e.ObservedMS, peer.Operation == "retrieval", peer.ObservedMS)) {
			return false
		}
		seen[v] = true
		counts[v.Event]++
	}
	return true
}

func validDirection(aRetrieval bool, a int64, bRetrieval bool, b int64) bool {
	if aRetrieval == bRetrieval {
		return false
	}
	if !aRetrieval {
		a, b = b, a
	}
	return b > a && b-a <= valueWindow.Milliseconds()
}

// A ring bounds live correlations, including a single noisy trace. Only
// ephemeral, process-keyed tags and opaque event references enter this cache.
type observationMark struct {
	tag          [32]byte
	id, category string
	ms           int64
	retrieval    bool
}
type cachedMark struct {
	observationMark
	expires time.Time
}
type ValueMatcher struct {
	mu          sync.Mutex
	key         [32]byte
	ring        [maxMarks]cachedMark
	start, size int
	byTag       map[[32]byte][]int
}

func NewValueMatcher() *ValueMatcher {
	m := &ValueMatcher{byTag: make(map[[32]byte][]int)}
	rand.Read(m.key[:])
	return m
}
func (m *ValueMatcher) expire(now time.Time) {
	for m.size > 0 && !m.ring[m.start].expires.After(now) {
		m.removeFirst()
	}
}
func (m *ValueMatcher) removeFirst() {
	mark := m.ring[m.start]
	indices := m.byTag[mark.tag]
	if len(indices) > 0 && indices[0] == m.start {
		if len(indices) == 1 {
			delete(m.byTag, mark.tag)
		} else {
			m.byTag[mark.tag] = indices[1:]
		}
	}
	m.ring[m.start] = cachedMark{}
	m.start = (m.start + 1) % maxMarks
	m.size--
}

// Sweep drops expired tags even when the listener receives no traffic.
func (m *ValueMatcher) Sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expire(time.Now())
}
func (m *ValueMatcher) correlate(marks []observationMark) []ValueLink {
	if m == nil || len(marks) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.expire(now)
	var result []ValueLink
	seen := map[ValueLink]bool{}
	count := map[string]int{}
	for _, next := range marks {
		indices := m.byTag[next.tag]
		known := false
		for i := len(indices) - 1; i >= 0; i-- {
			prev := m.ring[indices[i]]
			if prev.id == next.id {
				known = true
				continue
			}
			if len(result) >= MaxBatch || count[next.id] >= maxPerPoint || !validDirection(next.retrieval, next.ms, prev.retrieval, prev.ms) {
				continue
			}
			v := ValueLink{Event: next.id, Peer: prev.id, Category: next.category}
			reverse := ValueLink{Event: v.Peer, Peer: v.Event, Category: v.Category}
			if !seen[v] && !seen[reverse] {
				result = append(result, v)
				count[next.id]++
				seen[v] = true
			}
		}
		if known {
			continue
		}
		if m.size == maxMarks {
			m.removeFirst()
		}
		i := (m.start + m.size) % maxMarks
		m.ring[i] = cachedMark{observationMark: next, expires: now.Add(valueWindow)}
		indices = m.byTag[next.tag]
		if len(indices) >= maxPerKey {
			indices = indices[1:]
		}
		m.byTag[next.tag] = append(indices, i)
		m.size++
	}
	return result
}

// Match the entire supported scalar token, byte for byte. In particular do
// not equate different mailboxes, phone suffixes or truncated identifiers.
// The process key plus source-scoped trace prevent stable cross-trace tags.
var scalarToken = regexp.MustCompile("[a-zA-Z0-9!#$%&'*+/=?^_`{|}~@.-]+")

func (p *projection) markValues(e Event, values []string) {
	if p.Matcher == nil || len(values) == 0 || len(e.Categories) == 0 || !eligibleValueEvent(e) {
		return
	}
	seen := map[[32]byte]bool{}
	for _, raw := range values {
		clipped := utf8.RuneCountInString(raw) > 256
		for _, pos := range scalarToken.FindAllStringIndex(raw, -1) {
			if clipped && pos[1] == len(raw) {
				continue
			}
			value := strings.TrimRight(raw[pos[0]:pos[1]], ".")
			if len(value) < 5 || !strings.ContainsAny(value, "@0123456789") {
				continue
			}
			for _, category := range dataformat.Categories(value) {
				if !slices.Contains(e.Categories, category) {
					continue
				}
				h := hmac.New(sha256.New, p.Matcher.key[:])
				h.Write([]byte(e.Trace + "\x00" + category + "\x00" + value))
				var tag [32]byte
				h.Sum(tag[:0])
				if seen[tag] {
					continue
				}
				seen[tag] = true
				p.marks = append(p.marks, observationMark{tag: tag, id: e.ID, category: category, ms: e.ObservedMS, retrieval: e.Operation == "retrieval"})
				if len(seen) >= maxPerPoint {
					return
				}
			}
		}
	}
}
