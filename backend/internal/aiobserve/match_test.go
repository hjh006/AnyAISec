package aiobserve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func matchedFixture(t *testing.T, o Options, id, trace, op, key, value string, at time.Time) Batch {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"id": id, "trace_id": trace, "operation": op, "timestamp": at.UnixMilli(), key: value})
	b, stats, e := Project(raw, "events", o)
	if e != nil || stats.Rejected != 0 || len(b.Events) != 1 || !b.Valid() {
		t.Fatalf("fixture %s: %+v, %+v %v", id, b, stats, e)
	}
	return b
}
func TestValueMatchRequiresSameScalarTraceDirectionAndScope(t *testing.T) {
	o := options(true)
	o.Matcher = NewValueMatcher()
	at := time.Now().Add(-20 * time.Minute)
	const email = "same-private@example.test"
	retrieve := matchedFixture(t, o, "e1", "trace-A", "retrieve", "result", "查询得到 "+email, at)
	tool := matchedFixture(t, o, "e2", "trace-A", "tool", "arguments", "发给 "+email, at.Add(time.Second))
	if len(retrieve.ValueLinks) != 0 || len(tool.ValueLinks) != 1 || tool.ValueLinks[0].Peer != retrieve.Events[0].ID || tool.ValueLinks[0].Category != "email" {
		t.Fatalf("missing exact match %+v to %+v", retrieve, tool)
	}
	raw, _ := json.Marshal(tool)
	for _, secret := range []string{email, "trace-A", "example.test"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("customer detail transmitted")
		}
	}
	for i, v := range []struct {
		trace, op, key, val string
		dt                  time.Duration
	}{
		{"trace-A", "chat", "input", "different@example.test", time.Second},
		{"trace-B", "chat", "input", email, time.Second},
		{"trace-A", "chat", "input", email, 0},
		{"trace-A", "tool", "arguments", email, 10*time.Minute + time.Millisecond},
		{"trace-A", "tool", "arguments", email, -time.Second},
		{"trace-A", "tool", "result", email, time.Second},
		{"trace-A", "chat", "output", email, time.Second},
		{"trace-A", "chat", "prompt", strings.Repeat(" ", 256-len(email)) + email + "xyz", time.Second},
	} {
		b := matchedFixture(t, o, fmt.Sprint("test-", i), v.trace, v.op, v.key, v.val, at.Add(v.dt))
		if len(b.ValueLinks) != 0 {
			t.Fatal("unexpected correlation", i)
		}
	}
	other := o
	other.Key = bytes.Repeat([]byte{98}, 32)
	if len(matchedFixture(t, other, "e3", "trace-A", "chat", "prompt", email, at.Add(time.Second)).ValueLinks) != 0 {
		t.Fatal("crossed source")
	}
	no := options(false)
	no.Matcher = o.Matcher
	if len(matchedFixture(t, no, "e3", "trace-A", "chat", "prompt", email, at.Add(time.Second)).ValueLinks) != 0 {
		t.Fatal("metadata only")
	}
	o.Matcher.expire(time.Now().Add(11 * time.Minute))
	if o.Matcher.size != 0 || len(o.Matcher.byTag) != 0 {
		t.Fatal("expired evidence")
	}
	if len(matchedFixture(t, o, "e4", "trace-A", "chat", "input", email, at.Add(time.Second)).ValueLinks) != 0 {
		t.Fatal("stale match")
	}
}
func TestValueMatchesLateRetrievalAndLimits(t *testing.T) {
	o := options(true)
	o.Matcher = NewValueMatcher()
	at := time.Now().Add(-time.Minute)
	b := matchedFixture(t, o, "downstream", "tr", "chat", "messages", "电话：13800000000", at.Add(time.Second))
	a := matchedFixture(t, o, "upstream", "tr", "retrieval", "result", "联系方式 13800000000", at)
	if len(a.ValueLinks) != 1 || a.ValueLinks[0].Peer != b.Events[0].ID || a.ValueLinks[0].Category != "phone" {
		t.Fatalf("out of order %+v %+v", a, b)
	}
	for _, bad := range []ValueLink{
		{Event: a.Events[0].ID, Peer: "raw", Category: "phone"},
		{Event: a.Events[0].ID, Peer: a.Events[0].ID, Category: "phone"},
		{Event: b.Events[0].ID, Peer: a.Events[0].ID, Category: "phone"},
		{Event: a.Events[0].ID, Peer: b.Events[0].ID, Category: "credential"},
		{Event: a.Events[0].ID, Peer: b.Events[0].ID, Category: "email"},
	} {
		v := a
		v.ValueLinks = []ValueLink{bad}
		if v.Valid() {
			t.Fatal("accepted invalid link")
		}
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range maxMarks / 2 {
				entry := observationMark{id: fmt.Sprint(i, n), tag: [32]byte{byte(i), byte(n % 16)}}
				o.Matcher.correlate([]observationMark{entry})
			}
			o.Matcher.Sweep()
		}()
	}
	wg.Wait()
	if o.Matcher.size != maxMarks || len(o.Matcher.byTag) > 64 {
		t.Fatal("cache overflow")
	}
	for _, indices := range o.Matcher.byTag {
		if len(indices) > maxPerKey {
			t.Fatal("tag overflow")
		}
	}
	o.Matcher.expire(time.Now().Add(11 * time.Minute))
	if len(o.Matcher.byTag) > 0 {
		t.Fatal("tag eviction")
	}
}
