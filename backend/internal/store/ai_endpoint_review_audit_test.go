package store

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/jackc/pgx/v5"
)

func TestEndpointReviewAuditProtectsHistoryAndPreservesChain(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, actor := f.ws.ID, f.user.ID
	const directory = "synthetic-private-skill-directory"
	marker := strings.Repeat("ac", 32)
	err := pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		if err := identityAudit(ctx, tx, ws, actor, "endpoint_ai_review", "1/device/skill/"+directory,
			map[string]any{"revision": 1, "status": "approved", "markerDigest": marker}); err != nil {
			return err
		}
		return identityAudit(ctx, tx, ws, actor, "endpoint_ai_review", endpointAIReviewAuditTarget,
			json.RawMessage(`{"summaryVersion":1,"kind":"skill","revision":2,"status":"synthetic-private-skill-directory","status":"risk","hasException":false}`))
	})
	if err != nil {
		t.Fatal(err)
	}
	digest := assessmentDigest(f.ws.Slug)
	source, err := f.repo.CreateOperationsSource(ctx, ws, actor, OperationsSourceInput{Name: "Synthetic review", Kind: "security_events", OwnerTeam: "Security"}, digest)
	if err != nil {
		t.Fatal(err)
	}
	device := strings.Repeat("e", 64)
	observed := time.Now().UTC().Truncate(time.Microsecond)
	report := aiendpointdiscovery.Report{DeviceRef: device, ObservedAt: observed, OS: "linux", ProcessScan: aiendpointdiscovery.Complete, Tools: []string{"codex"}}
	if _, err := f.repo.ReceiveEndpointAIDiscovery(ctx, digest, report); err != nil {
		t.Fatal(err)
	}
	until := observed.Add(time.Hour)
	if err := f.repo.ReviewEndpointAI(ctx, ws, actor, EndpointAIReviewInput{SourceID: source.ID, DeviceRef: device, Kind: "tool", ItemKey: "codex",
		ObservedAt: observed, Status: "exception", Reason: "policy_exception", ExceptionUntil: &until}); err != nil {
		t.Fatal(err)
	}
	var legacyHash, newPayload, newTarget string
	if err = f.pool.QueryRow(ctx, `SELECT hash FROM plume.ai_gateway_audit WHERE workspace_id=$1
		AND sequence=1 AND strpos(target,$2)>0 AND strpos(payload,$3)>0`, ws, directory, marker).Scan(&legacyHash); err != nil {
		t.Fatal("old audit evidence missing", err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT target,payload FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND sequence=3`, ws).
		Scan(&newTarget, &newPayload); err != nil || newTarget != endpointAIReviewAuditTarget ||
		newPayload != `{"summaryVersion":1,"kind":"tool","revision":1,"status":"exception","hasException":true}` {
		t.Fatal("new audit evidence exceeded its result schema", err)
	}
	verify := func(page GatewayAuditPage, err error) {
		t.Helper()
		if err != nil || !page.Valid || page.NextCursor != 3 || len(page.Items) != 3 {
			t.Fatal("invalid audit page", err)
		}
		wire, err := json.Marshal(page)
		if err != nil || bytes.Contains(wire, []byte(directory)) || bytes.Contains(wire, []byte(marker)) {
			t.Fatal("private endpoint evidence in audit projection", err)
		}
		previous := ""
		for i, event := range page.Items {
			if event.Sequence != int64(i+1) || event.WorkspaceID != ws || event.PreviousHash != previous {
				t.Fatal("chain discontinuity")
			}
			if i < 2 {
				if !event.PayloadWithheld || event.Target != "" || event.Payload != nil || event.ActorID != 0 || event.Action != "" ||
					!event.OccurredAt.IsZero() || len(event.Hash) != 64 || i == 0 && event.Hash != legacyHash {
					t.Fatal("expected a withheld original chain anchor")
				}
			} else if event.PayloadWithheld || event.Hash != gatewayAuditHash(event) || string(event.Payload) != newPayload {
				t.Fatal("result summary is not independently verifiable")
			}
			previous = event.Hash
		}
		if previous != page.HeadHash {
			t.Fatal("chain head mismatch")
		}
	}
	verify(f.repo.GatewayAudit(ctx, ws, actor, 0, 20))
	verify(f.repo.GatewayAuditMachine(ctx, f.ws.Slug, 0, 20))
	// A route filter must identify a current management channel.
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_settings(workspace_id,configuration) VALUES($1,$2::jsonb)`, ws, `{"providers":[{"id":"synthetic"}]}`); err != nil {
		t.Fatal(err)
	}
	verify(f.repo.GatewayAuditRoute(ctx, ws, actor, 0, 20, "synthetic"))
}
