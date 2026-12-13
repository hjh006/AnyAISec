package store

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestOTLPReceiptReorderedWireBatchAndSourceScope(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	observation := runtimesecurity.Observation{Method: "GET", Route: "/orders", Status: 200, ObservedAt: time.Now().UTC(), TraceRef: "11111111111111111111111111111111", SpanRef: "1111111111111111"}
	another := observation
	another.SpanRef = "2222222222222222"
	batch := []runtimesecurity.Observation{observation, another}
	reversed := slices.Clone(batch)
	slices.Reverse(reversed)
	wireID := func(obs []runtimesecurity.Observation) string {
		t.Helper()
		body, err := json.Marshal(obs)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%x", sha256.Sum256(body))
	}
	firstID, secondID := wireID(batch), wireID(reversed)
	if firstID == secondID {
		t.Fatal("fixture wire order did not change")
	}
	for _, name := range []string{"source-one", "source-two", "gateway"} {
		kind := "otlp"
		if name == "gateway" {
			kind = "gateway"
		}
		token := fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug+name)))
		source, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, name, name, kind, token)
		if err != nil {
			t.Fatal(err)
		}
		first, err := f.repo.DeliverRuntimeBatch(ctx, kind, token, firstID, batch)
		if err != nil || first.Accepted != 2 || first.Replayed {
			t.Fatal("distinct source lost first delivery", name, err)
		}
		second, err := f.repo.DeliverRuntimeBatch(ctx, kind, token, secondID, reversed)
		if err != nil || second.Accepted != 2 || second.Replayed != (kind == "otlp") {
			t.Fatalf("%s reordered receipt = %+v, %v", kind, second, err)
		}
		var requests int
		err = f.pool.QueryRow(ctx, `SELECT requests FROM plume.runtime_security_routes WHERE source_id=$1 AND route='/orders'`, source.ID).Scan(&requests)
		if err != nil || kind == "otlp" && requests != 2 || kind == "gateway" && requests != 4 {
			t.Fatal("route count", name, requests, err)
		}
		// A separately accepted digest must not mask a conflict on the original batch ID.
		subset, err := f.repo.DeliverRuntimeBatch(ctx, kind, token, wireID(batch[:1]), batch[:1])
		if err != nil || subset.Replayed || subset.Accepted != 1 {
			t.Fatal("distinct batch was rejected", err)
		}
		if _, err := f.repo.DeliverRuntimeBatch(ctx, kind, token, firstID, batch[:1]); !errors.Is(err, ErrConflict) {
			t.Fatal("changed payload for existing receipt did not conflict", err)
		}
	}
}
