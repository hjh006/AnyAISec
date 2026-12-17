package store

import (
	"encoding/json"
	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"strings"
	"testing"
	"time"
)

func TestDefenseQualityReconcilesRejectedAndDuplicateEvents(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, actor, s := t.Context(), f.ws.ID, f.user.ID, f.repo
	token := gatewayDigest(ws)
	src, e := s.CreateAIObserver(ctx, ws, actor, AIObserverInput{"质量检查", "listen", true}, token)
	defenseOK(t, e)
	a := aiobserve.Event{ID: strings.Repeat("1", 32), Trace: strings.Repeat("2", 32), Format: "otlp_trace", Framework: "langgraph", Operation: "retrieval", Signal: "none", Outcome: "succeeded", Inspection: "limited", Provider: "other", ObservedMS: time.Now().Add(-time.Minute).UnixMilli()}
	ingest := func(v ...aiobserve.Event) error {
		_, e := s.ReceiveAIObservations(ctx, token, aiobserve.Batch{Version: 1, Events: v})
		return e
	}
	defenseOK(t, ingest(a, a))
	for i := 0; i < 65; i++ {
		defenseOK(t, ingest(a))
	}
	b := a
	b.ID = strings.Repeat("3", 32)
	b.Format = "secret-unrecognized"
	if ingest(a, b) == nil {
		t.Fatal("format")
	}
	b.Format = "otlp_trace"
	b.ObservedMS -= 48 * 3600 * 1000
	if ingest(b) == nil {
		t.Fatal("window")
	}
	b = a
	b.Signal = "unexpected"
	if ingest(b) == nil {
		t.Fatal("unknown signal")
	}
	b.Signal = "secret"
	if ingest(b) == nil {
		t.Fatal("identity conflict")
	}
	s.RecordUnreadableObservation(ctx, token)
	s.RecordUnreadableObservation(ctx, gatewayDigest("someone else"))
	out, e := s.DefenseQuality(ctx, ws, actor, 24, src.ID)
	defenseOK(t, e)
	if len(out.Sources) != 1 || len(out.Recent) != 64 {
		t.Fatalf("ring %d %d", len(out.Sources), len(out.Recent))
	}
	var attempted int64
	for _, v := range out.Trend {
		attempted += v.Batches
	}
	if attempted != 71 || len(out.Trend) != 24 {
		t.Fatal("trend", attempted, len(out.Trend))
	}
	q := out.Sources[0].QualityCounts
	if q.Accepted != 1 || q.Duplicates != 66 || q.Batches != 71 || q.Failed != 5 || q.Unsupported != 1 || q.Invalid != 1 || q.OutsideWindow != 1 || q.Rejected != 2 || q.Unreadable != 1 || q.Checked != 1 || q.Limited != 1 {
		t.Fatalf("counts %+v", q)
	}
	raw, _ := json.Marshal(out)
	for _, secret := range []string{token, a.ID, a.Trace, "secret-unrecognized", "unexpected"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("non-projected data")
		}
	}
	if out.Recent[0].Summary.Reason != "unreadable" || out.Recent[1].Summary.Reason != "conflict" {
		t.Fatal("wrong ring order")
	}
	other := assessmentSourceTestStore(t)
	if _, e = s.DefenseQuality(ctx, ws, other.user.ID, 24, src.ID); e == nil {
		t.Fatal("unrelated workspace member")
	}
	if _, e = s.DefenseQuality(ctx, ws, actor, 48, 0); e == nil {
		t.Fatal("range")
	}
}
