package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestGatewayReceiptUpgradesExactLegacyRetryAndBindsEvents(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	token := gatewayDigest(f.ws.Slug)
	source, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, "Synthetic gateway", "edge", "gateway", token)
	if err != nil {
		t.Fatal(err)
	}
	first := runtimesecurity.Observation{Method: "GET", Route: "/fixture", Status: 200, ObservedAt: time.Now().UTC()}
	second := first
	second.Status = 202
	legacyWire := gatewayDigest("synthetic wire")
	send := func(wire string, replayed bool, batch ...runtimesecurity.Observation) {
		t.Helper()
		got, err := f.repo.DeliverRuntimeBatch(ctx, "gateway", token, wire, batch)
		if err != nil || got.Accepted != len(batch) || got.Replayed != replayed {
			t.Fatalf("accepted=%d replayed=%t error=%v", got.Accepted, got.Replayed, err)
		}
	}
	send(legacyWire, false, first, second)
	first.GatewayEventID, second.GatewayEventID = strings.Repeat("a", 32), strings.Repeat("b", 32)
	send(legacyWire, true, first, second)
	send(gatewayDigest("reordered"), true, second, first)
	swappedA, swappedB := first, second
	swappedA.GatewayEventID, swappedB.GatewayEventID = second.GatewayEventID, first.GatewayEventID
	_, err = f.repo.DeliverRuntimeBatch(ctx, "gateway", token, gatewayDigest("swapped"), []runtimesecurity.Observation{swappedA, swappedB})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("reassigned IDs: got %v", err)
	}
	first.GatewayEventID, second.GatewayEventID = strings.Repeat("c", 32), strings.Repeat("d", 32)
	send(gatewayDigest("independent"), false, first, second)
	var rows, requests int
	if err = f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM plume.runtime_security_batches WHERE source_id=$1),
		(SELECT sum(requests) FROM plume.runtime_security_routes WHERE source_id=$1)`, source.ID).Scan(&rows, &requests); err != nil || rows != 2 || requests != 4 {
		t.Fatalf("receipts=%d requests=%d err=%v", rows, requests, err)
	}
}
