package httpapi

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestStructuredResultsPaginationAndPolling(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	other := newIdentityHTTPFixture(t)
	path := "/api/v1/workspaces/" + f.ws.Slug + "/ai-gateway/results"
	for _, query := range []string{"after=", "after=1&after=0", "limit=1&limit=2", "limit=501", "after=-1", "after=%XX"} {
		identityHTTPRequest(t, f.handler, "GET", path+"?"+query, "", f.viewerCookie, "", 400)
	}
	page := func(after int64) store.StructuredResultPage {
		t.Helper()
		view := identityHTTPRequest(t, f.handler, "GET", fmt.Sprintf("%s?after=%d&limit=2", path, after), "", f.viewerCookie, "", 200)
		var result store.StructuredResultPage
		var wire map[string]json.RawMessage
		if json.Unmarshal(view.Body.Bytes(), &result) != nil || json.Unmarshal(view.Body.Bytes(), &wire) != nil || wire["hasMore"] == nil || result.Items == nil {
			t.Fatal("missing result page fields")
		}
		return result
	}
	write := func(tenant identityHTTPFixture, n int) int64 {
		t.Helper()
		r := aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{
			EventID: fmt.Sprintf("%032x", n), ObservedAt: time.Now().UTC(), Stage: "completed", Kind: "openapi_scan",
			Decision: "allow", Code: "processed", Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded"},
		}}
		out, err := tenant.repo.ReceiveGatewayResult(t.Context(), tenant.ws.Slug, r)
		if err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	if p := page(0); p.HasMore || p.NextCursor != 0 || len(p.Items) != 0 {
		t.Fatal("bad empty first page")
	}
	ids := []int64{}
	for i := range 4 {
		ids = append(ids, write(f, i+1))
		write(other, i+1)
	}
	first := page(0)
	if !first.HasMore || len(first.Items) != 2 || first.Items[0].ID != ids[0] || first.Items[1].ID != ids[1] || first.NextCursor != ids[1] {
		t.Fatal("first page missed records or exposed foreign results")
	}
	// Expiration of the cursor row must not invalidate its numeric high-water mark.
	if _, err := f.pool.Exec(t.Context(), `UPDATE plume.structured_results SET observed_at=now()-interval '8 days' WHERE id=$1`, first.NextCursor); err != nil {
		t.Fatal(err)
	}
	last := page(first.NextCursor)
	if last.HasMore || len(last.Items) != 2 || last.Items[0].ID != ids[2] || last.Items[1].ID != ids[3] || last.NextCursor != ids[3] {
		t.Fatal("exactly full terminal page not recognized")
	}
	if p := page(last.NextCursor); p.HasMore || p.NextCursor != last.NextCursor || len(p.Items) != 0 {
		t.Fatal("polling lost its high-water mark")
	}
	next := write(f, 5)
	if p := page(last.NextCursor); p.HasMore || p.NextCursor != next || len(p.Items) != 1 || p.Items[0].ID != next {
		t.Fatal("polling failed to resume after the terminal page")
	}
}
