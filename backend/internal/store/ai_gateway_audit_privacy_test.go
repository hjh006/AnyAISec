package store

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestAuditSettingsAndCredentialWritesKeepOnlyResults(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, actor := f.ws.ID, f.user.ID
	const marker = "synthetic-private-config-label"
	err := pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		for _, action := range []string{"identity.settings", "gateway.config_saved", "gateway.credential_created"} {
			if err := identityAudit(ctx, tx, ws, actor, action, marker, map[string]any{"name": marker}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.repo.SaveIdentitySettings(ctx, ws, actor, IdentitySettings{
		DefaultRole: "viewer", GroupRoles: map[string]string{marker: "operator"},
	})
	if err != nil {
		t.Fatal(err)
	}
	config := gatewayTestConfig(100, 60, 600)
	config.Applications[0].Name = marker
	if _, err = f.repo.SaveGatewayConfig(ctx, ws, actor, 0, config); err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.repo.CreateGatewayCredential(ctx, ws, actor, "app", marker); err != nil {
		t.Fatal(err)
	}
	var persisted int
	if err = f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND strpos(payload,$2)>0", ws, marker).Scan(&persisted); err != nil || persisted != 3 {
		t.Fatalf("original marker persisted outside legacy events: count=%d err=%v", persisted, err)
	}
	verify := func(page GatewayAuditPage, err error) {
		t.Helper()
		if err != nil || !page.Valid || len(page.Items) != 6 {
			t.Fatalf("unexpected audit page: valid=%t items=%d error=%v", page.Valid, len(page.Items), err)
		}
		raw, err := json.Marshal(page)
		if err != nil || bytes.Contains(raw, []byte(marker)) {
			t.Fatal("archived source fields entered the audit response")
		}
		previous := ""
		for i, item := range page.Items {
			if item.PreviousHash != previous || item.Sequence != int64(i+1) {
				t.Fatal("broken audit chain")
			}
			if i < 3 {
				if !item.PayloadWithheld || item.Target != "" || item.Action != "" || item.ActorID != 0 || !item.OccurredAt.IsZero() || item.Payload != nil || len(item.Hash) != 64 {
					t.Fatal("legacy event was not reduced to its chain anchor")
				}
			} else if item.PayloadWithheld || item.Hash != gatewayAuditHash(item) {
				t.Fatal("new result is not independently verifiable")
			}
			previous = item.Hash
		}
		if previous != page.HeadHash {
			t.Fatal("head mismatch")
		}
	}
	verify(f.repo.GatewayAudit(ctx, ws, actor, 0, 20))
	verify(f.repo.GatewayAuditMachine(ctx, f.ws.Slug, 0, 20))
}

func TestRetiredGatewayLedgerAndCacheAuditReturnsChainAnchors(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ws, actor := f.ws.ID, f.user.ID
	const private = "synthetic-private-ledger-reference"
	const reservation = "11223344556677889900aabbccddeeff"
	ctx := t.Context()
	err := pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		for _, action := range []string{"gateway.invoice_recorded", "gateway.cache_stored", "gateway.cache_hit", "gateway.cache_completed"} {
			if err := identityAudit(ctx, tx, ws, actor, action, reservation, map[string]string{"requestId": private}); err != nil {
				return err
			}
		}
		for _, test := range []struct{ target, body string }{
			{private, `{"invoiceMatched":true,"summaryVersion":1}`},
			{reservation, `{"invoiceMatched":true,"summaryVersion":1,"lineRef":"` + private + `"}`},
			{reservation, `{"invoiceMatched":true,"summaryVersion":1}`},
		} {
			if err := identityAudit(ctx, tx, ws, actor, "gateway.invoice_recorded", test.target, json.RawMessage(test.body)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(page GatewayAuditPage, err error) {
		t.Helper()
		if err != nil || !page.Valid || len(page.Items) != 7 || page.NextCursor != page.HeadSequence {
			t.Fatal("audit page missing chain history", err)
		}
		wire, err := json.Marshal(page)
		if err != nil || bytes.Contains(wire, []byte(private)) {
			t.Fatal("historical ledger reference reached an audit reader")
		}
		prev := ""
		for i, event := range page.Items {
			if event.PreviousHash != prev || event.Sequence != int64(i+1) {
				t.Fatal("audit page skipped an original chain anchor")
			}
			prev = event.Hash
			if i < 6 {
				if !event.PayloadWithheld || event.Target != "" || event.Action != "" || event.Payload != nil {
					t.Fatal("legacy record exposed audit metadata")
				}
			} else if event.PayloadWithheld || gatewayAuditHash(event) != event.Hash || event.Target != reservation {
				t.Fatal("fixed reconciliation result not independently verifiable")
			}
		}
		if prev != page.HeadHash {
			t.Fatal("audit head mismatch")
		}
	}
	check(f.repo.GatewayAudit(ctx, ws, actor, 0, 10))
	// A route filter must identify a current management channel.
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_settings(workspace_id,configuration) VALUES($1,$2::jsonb)`, ws, `{"providers":[{"id":"test-provider"}]}`); err != nil {
		t.Fatal(err)
	}
	check(f.repo.GatewayAuditRoute(ctx, ws, actor, 0, 10, "test-provider"))
	check(f.repo.GatewayAuditMachine(ctx, f.ws.Slug, 0, 10))
}
