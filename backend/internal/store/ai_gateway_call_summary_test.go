package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestGatewayCallAuditUsesExactTerminalAcrossUnknownAndSettlement(t *testing.T) {
	f, in := gatewayTestSetup(t, 1000, 100, 1000)
	ctx := t.Context()
	const marker = "private-synthetic-task-and-caller"
	in.RequestID = marker + "-request"
	grant, err := f.repo.AuthorizeGateway(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_gateway_credentials SET name=$2 WHERE id=$1`, grant.CredentialID, marker+"-credential"); err != nil {
		t.Fatal(err)
	}
	unknown := gatewayTestSettlement(in, grant, true, "unknown")
	unknown.Audit.EventID = marker + "-first"
	done := gatewayTestSettlement(in, grant, true, "succeeded")
	done.Audit.EventID = marker + "-second"
	for _, x := range []GatewaySettlement{unknown, done, done} {
		if err := f.repo.SettleGateway(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	p, err := f.repo.GatewayAuditMachine(ctx, f.ws.Slug, 0, 100)
	if err != nil || !p.Valid {
		t.Fatal(err)
	}
	want := map[string]string{"gateway.call_reserved": "awaiting_result", "gateway.call_unknown": "unknown", "gateway.call_settled": "succeeded"}
	for _, e := range p.Items {
		status, ok := want[e.Action]
		if !ok {
			continue
		}
		if e.PayloadWithheld || gatewayAuditHash(e) != e.Hash || bytes.Contains(e.Payload, []byte(marker)) || bytes.Contains(e.Payload, []byte(in.RequestDigest)) {
			t.Fatal("new chain event included an original identifier or lost its commitment")
		}
		r, err := f.repo.GatewayAuditResponseTarget(ctx, f.ws.ID, f.user.ID, e.Sequence)
		if err != nil || r.ExecutionStatus != status || r.ReservationID != grant.ReservationID || r.RequestID != "call-"+grant.ReservationID ||
			r.Credential == nil || r.Credential.ID != grant.CredentialID || r.PrincipalID == in.PrincipalID || r.ApplicationID == in.ApplicationID {
			t.Fatal("wrong terminal or authority", r, err)
		}
		raw, _ := json.Marshal(r)
		if bytes.Contains(raw, []byte(marker)) {
			t.Fatal("private target result")
		}
		delete(want, e.Action)
	}
	if len(want) != 0 {
		t.Fatal("missing terminal event")
	}
	var n int
	if err = f.pool.QueryRow(ctx, `SELECT count(DISTINCT audit_sequence) FROM plume.ai_gateway_runtime_events WHERE workspace_id=$1 AND reservation_id=$2`, f.ws.ID, grant.ReservationID).Scan(&n); err != nil || n != 2 {
		t.Fatal("terminal receipts reused the same audit sequence", err)
	}
	archived := map[string]any{"audit": unknown.Audit, "applicationId": in.ApplicationID, "oldPrivateField": marker + "-metadata"}
	fake := *done.Audit
	fake.Decision.Code = marker + "-foreign"
	err = pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		for _, x := range []struct {
			action string
			v      any
		}{
			{"gateway.call_reserved", map[string]any{"requestId": in.RequestID, "requestDigest": in.RequestDigest, "applicationId": in.ApplicationID, "credentialId": grant.CredentialID, "kind": in.Kind, "other": marker}},
			{"gateway.call_unknown", unknown.Audit}, {"gateway.call_settled", map[string]any{"audit": done.Audit, "private": marker}},
			{"gateway.call_settled", map[string]any{"audit": &fake}}, {"gateway.call_settled", terminalCallSummary(*done.Audit)},
			{"gateway.call_denied", archived},
		} {
			if err := identityAudit(ctx, tx, f.ws.ID, 0, x.action, grant.ReservationID, x.v); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	browser, err := f.repo.GatewayAudit(ctx, f.ws.ID, f.user.ID, p.HeadSequence, 10)
	if err != nil || !browser.Valid || len(browser.Items) != 6 {
		t.Fatal("legacy listing", err)
	}
	export, err := f.repo.GatewayAuditMachine(ctx, f.ws.Slug, p.HeadSequence, 10)
	if err != nil || !export.Valid || len(export.Items) != 6 {
		t.Fatal("legacy export", err)
	}
	for i, e := range browser.Items {
		raw, _ := json.Marshal(e)
		if bytes.Contains(raw, []byte(marker)) || bytes.Contains(raw, []byte(in.RequestDigest)) {
			t.Fatal("private legacy chain fields")
		}
		if i != 4 && (!e.PayloadWithheld || !export.Items[i].PayloadWithheld || export.Items[i].Action != "" || export.Items[i].Target != "" || export.Items[i].Payload != nil || export.Items[i].Hash != e.Hash) {
			t.Fatal("legacy archive anchor lost")
		}
		r, e2 := f.repo.GatewayAuditResponseTarget(ctx, f.ws.ID, f.user.ID, e.Sequence)
		if i >= 3 {
			if !errors.Is(e2, ErrConflict) && !errors.Is(e2, ErrNotFound) {
				t.Fatal("unbound receipt became a control", i, r, e2)
			}
		} else if e2 != nil || r.Credential == nil || r.Credential.ID != grant.CredentialID || r.ExecutionStatus != []string{"awaiting_result", "unknown", "succeeded"}[i] {
			t.Fatal("legacy target lost its verified event", i, e2)
		}
	}
	// The original immutable historical evidence still exists behind its hash.
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND sequence>$2 AND payload LIKE $3`, f.ws.ID, p.HeadSequence, "%"+marker+"%").Scan(&n); err != nil || n != 5 {
		t.Fatal("archived rows changed", n, err)
	}
	if yes := strings.Contains(string(export.Items[3].Payload), marker); yes {
		t.Fatal("unexpected original in export")
	}
}
