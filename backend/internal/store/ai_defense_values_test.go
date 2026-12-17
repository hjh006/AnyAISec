package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
)

func TestDefenseValueLinksVerifiedAtBothEnds(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, actor, s := t.Context(), f.ws.ID, f.user.ID, f.repo
	key, other := gatewayDigest("match-one"), gatewayDigest("match-two")
	for i, k := range []string{key, other} {
		_, e := s.CreateAIObserver(ctx, ws, actor, AIObserverInput{fmt.Sprintf("原值核对%d", i), "listen", false}, k)
		defenseOK(t, e)
	}
	now := time.Now().Add(-time.Minute)
	opts := aiobserve.Options{Key: []byte(key), InspectContent: true, Matcher: aiobserve.NewValueMatcher()}
	makeBatch := func(op, field, val string, at time.Time) aiobserve.Batch {
		v := map[string]any{"id": op, "operation": op, "trace_id": "private-chain", "timestamp": at.UnixMilli(), field: val}
		raw, _ := json.Marshal(v)
		b, _, e := aiobserve.Project(raw, "events", opts)
		defenseOK(t, e)
		return b
	}
	get := makeBatch("retrieval", "result", "客户 sample@example.test", now)
	send := makeBatch("tool", "arguments", "sample@example.test", now.Add(time.Second))
	diff := makeBatch("chat", "input", "other@example.test", now.Add(2*time.Second))
	if len(send.ValueLinks) != 1 || len(diff.ValueLinks) != 0 {
		t.Fatal("local comparison")
	}
	submit := func(k string, b aiobserve.Batch) int {
		r, e := s.ReceiveAIObservations(ctx, k, b)
		defenseOK(t, e)
		if !b.Verify(r) {
			t.Fatal("invalid receipt")
		}
		return r.Received
	}
	find := func(n int) []DefenseCase {
		list, e := s.DefenseCases(ctx, ws, actor, DefenseFilter{Origin: "observer_chain", Page: 1, Limit: 10})
		defenseOK(t, e)
		if len(list.Items) != n {
			t.Fatal(list.Items)
		}
		return list.Items
	}
	// The receiver may see a delayed source or an inverted delivery order.
	submit(key, send)
	submit(other, get)
	find(0)
	submit(key, diff)
	submit(key, get)
	if submit(key, send) != 0 {
		t.Fatal("replayed comparison")
	}
	for _, item := range find(2) {
		if item.CredentialID != 0 || item.Denied != 0 || item.Hits != 1 {
			t.Fatal("untrusted link actuated")
		}
		if item.Operation == "tool" {
			if item.Signal != "retrieval_value_tool" || item.Priority != 1 {
				t.Fatal(item.Signal)
			}
		} else if item.Signal != "retrieval_then_model" {
			t.Fatal("different value elevated", item.Signal)
		}
		detail, e := s.DefenseCaseDetail(ctx, ws, actor, item.ID, 0)
		defenseOK(t, e)
		if len(detail.Trace) != 3 || len(detail.ValueMatches) != 1 || detail.ValueMatches[0] != (DefenseValueMatch{From: detail.Trace[0].ID, To: detail.Trace[1].ID, Category: "email"}) {
			t.Fatalf("invalid matched trace %+v", detail)
		}
		raw, _ := json.Marshal(detail)
		for _, secret := range []string{"@example", "private-chain", send.Events[0].ID, get.Events[0].ID, send.Events[0].Trace} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("local reference in detail")
			}
		}
	}
	// Claims without supporting records never become usable evidence.
	orphan := send
	orphan.Events = []aiobserve.Event{send.Events[0]}
	orphan.Events[0].ID = strings.Repeat("9", 32)
	orphan.Events[0].Trace = strings.Repeat("4", 32)
	orphan.ValueLinks = []aiobserve.ValueLink{{Event: orphan.Events[0].ID, Peer: get.Events[0].ID, Category: "email"}}
	submit(key, orphan)
	find(2)
}
func TestDefenseMatchCannotBridgeScopes(t *testing.T) {
	a := chainPoint{ID: 1, Trace: "A", EventID: "a", Seen: time.Now(), Operation: "retrieval", Inspection: "sampled", Outcome: "observed", Classes: []string{"email"}}
	b := chainPoint{ID: 2, Trace: "A", EventID: "b", Seen: a.Seen.Add(time.Minute), Operation: "chat", Inspection: "limited", Outcome: "succeeded", Classes: []string{"email"}, Links: []aiobserve.ValueLink{{Event: "b", Peer: "a", Category: "email"}}}
	links := func(p chainPoint) int { return len(matchChainValues([]chainPoint{p, b})) }
	if links(a) != 1 {
		t.Fatal("lost match")
	}
	for _, change := range []func(*chainPoint){
		func(v *chainPoint) { v.Trace = "B" }, func(v *chainPoint) { v.Outcome = "denied" }, func(v *chainPoint) { v.Seen = b.Seen.Add(-11 * time.Minute) }, func(v *chainPoint) { v.Seen = b.Seen },
		func(v *chainPoint) { v.Inspection = "metadata" }, func(v *chainPoint) { v.Classes = []string{"phone"} }, func(v *chainPoint) { v.Operation = "tool" },
	} {
		copy := a
		change(&copy)
		if links(copy) != 0 {
			t.Fatal("invalid value match", copy)
		}
	}
}
