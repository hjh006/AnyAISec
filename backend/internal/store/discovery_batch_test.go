package store

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
)

func TestDiscoveryBatchAtomicOptInAndAudit(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	var ids []DiscoveryTarget
	for i := range 2 {
		input := DiscoverySourceInput{Source: fmt.Sprintf("private-sample-%d", i), Provider: "mysql", System: "mysql", Database: "private-sample-db", IntervalMinutes: 15, Enabled: true}
		if i == 1 {
			input.Schedule = &DiscoverySchedule{Window: &DiscoveryWindow{TimeZone: "Asia/Shanghai", Start: "23:00", End: "06:00"}}
		}
		s, e := f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, 0, input, fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug+input.Source))))
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, DiscoveryTarget{s.ID, s.Revision})
	}
	apply := func(in DiscoveryBatch) (DiscoveryBatchResult, error) {
		return f.repo.PlanDiscoveryBatch(ctx, f.ws.ID, f.user.ID, in)
	}
	minutes := 30
	update := DiscoveryBatch{Targets: ids, Changes: DiscoverySettings{IntervalMinutes: &minutes}, Apply: true}
	for _, cas := range []struct {
		b    DiscoveryTarget
		want error
	}{
		{ids[0], ErrInvalid}, {DiscoveryTarget{ids[1].ID, 2}, ErrConflict}, {DiscoveryTarget{1 << 56, 1}, ErrConflict},
	} {
		bad := update
		bad.Targets = []DiscoveryTarget{ids[0], cas.b}
		r, e := apply(bad)
		if !errors.Is(e, cas.want) || r.Changed != 0 || len(r.Items) != 0 {
			t.Fatal("partial save", e)
		}
	}
	if e := f.repo.QueueDiscoverySource(ctx, f.ws.ID, f.user.ID, ids[0].ID, 1, "collect"); e != nil {
		t.Fatal(e)
	}
	if _, e := apply(update); !errors.Is(e, ErrDiscoveryInProgress) {
		t.Fatal("pending work cancelled without consent", e)
	}
	preview := update
	preview.Apply = false
	r, e := apply(preview)
	if e != nil || r.Applied || !r.Items[0].CancelsPending || r.Items[1].Plan.Schedule.Window == nil {
		t.Fatal("incorrect dry run", e)
	}
	update.CancelPending = true
	outcomes := make(chan error, 2)
	go func() { _, e := apply(update); outcomes <- e }()
	reversed := update
	reversed.Targets = []DiscoveryTarget{ids[1], ids[0]}
	go func() { _, e := apply(reversed); outcomes <- e }()
	first, second := <-outcomes, <-outcomes
	if first == nil {
		first, second = second, first
	}
	if !errors.Is(first, ErrConflict) || second != nil {
		t.Fatalf("lost conflict or deadlock: %v %v", first, second)
	}
	ids[0].Revision, ids[1].Revision = 2, 2
	r, e = apply(update)
	if e != nil || r.Changed != 0 || len(r.Items) != 2 || r.Items[1].Plan.Schedule.Window == nil ||
		r.Items[0].Plan.Schedule.Window != nil || r.Items[0].CancelsPending {
		t.Fatal("idempotent apply changed source", e)
	}
	paused := false
	update.Changes = DiscoverySettings{Enabled: &paused}
	r, e = apply(update)
	if e != nil || r.Changed != 2 || len(r.Items[0].Plan.Starts) != 0 || r.Items[1].Enabled {
		t.Fatal("batch pause", e)
	}
	audit, e := f.repo.GatewayAudit(ctx, f.ws.ID, f.user.ID, 0, 100)
	if e != nil || !audit.Valid {
		t.Fatal("invalid audit", e)
	}
	var events int
	for _, v := range audit.Items {
		if v.Action == "discovery.schedule_changed" {
			if v.PayloadWithheld || bytes.Contains(v.Payload, []byte("private-sample")) {
				t.Fatal("source data leaked")
			}
			events++
		}
	}
	if events != 6 {
		t.Fatal("missing or duplicate events", events)
	}
}
