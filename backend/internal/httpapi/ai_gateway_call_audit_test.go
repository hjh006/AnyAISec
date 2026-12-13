package httpapi

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"github.com/jackc/pgx/v5"
)

func TestGatewayHistoricalAuditDrilldownAndMachineDownload(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	const mark = "synthetic-private-call-history"
	cfg := gatewayHTTPConfig()
	if _, err := f.repo.SaveGatewayConfig(ctx, f.ws.ID, f.owner.ID, 0, cfg); err != nil {
		t.Fatal(err)
	}
	cred, token, err := f.repo.CreateGatewayCredential(ctx, f.ws.ID, f.owner.ID, "app", mark+"-credential")
	if err != nil {
		t.Fatal(err)
	}
	in := store.GatewayAuthorizeInput{WorkspaceSlug: f.ws.Slug, TokenHash: sessionHash(token), ApplicationID: "app", PrincipalID: "principal", Kind: "model",
		RequestID: mark + "-request", RequestDigest: strings.Repeat("a", 64), CatalogDigest: cfg.CatalogDigest, ModelID: "model", InputBytes: 1, MaxOutputTokens: 1}
	grant, err := f.repo.AuthorizeGateway(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	// Import a previously committed v1 reservation event into this disposable
	// workspace. The exact serialized body and its hash must remain untouched.
	raw, _ := json.Marshal(map[string]any{"requestId": in.RequestID, "requestDigest": in.RequestDigest, "applicationId": in.ApplicationID, "credentialId": cred.ID, "kind": "model", "providerId": "fixed", "legacyName": mark})
	e := gatewaygovernance.AuditEvent{WorkspaceID: f.ws.ID, Action: "gateway.call_reserved", Target: grant.ReservationID, Payload: raw, OccurredAt: time.Now().UTC().Truncate(time.Microsecond)}
	err = pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT sequence+1,head_hash FROM plume.ai_gateway_audit_heads WHERE workspace_id=$1 FOR UPDATE`, f.ws.ID).Scan(&e.Sequence, &e.PreviousHash); err != nil {
			return err
		}
		e.Hash = gatewaygovernance.HashEvent(e)
		if _, err := tx.Exec(ctx, `INSERT INTO plume.ai_gateway_audit(workspace_id,sequence,actor_id,action,target,payload,occurred_at,previous_hash,hash)
			VALUES ($1,$2,0,$3,$4,$5,$6,$7,$8)`, e.WorkspaceID, e.Sequence, e.Action, e.Target, string(e.Payload), e.OccurredAt, e.PreviousHash, e.Hash); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE plume.ai_gateway_audit_heads SET sequence=$2,head_hash=$3 WHERE workspace_id=$1`, e.WorkspaceID, e.Sequence, e.Hash)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-gateway/audit"
	q := "?providerId=fixed&after=" + strconv.FormatInt(e.Sequence-1, 10)
	machine := "/api/v1/internal/ai-gateway/audit/export?workspaceSlug=" + f.ws.Slug + "&after=" + strconv.FormatInt(e.Sequence-1, 10)
	machineToken := strings.Repeat("d", 40)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: machineToken}))
	for _, path := range []string{base + q, base + "/export" + q, machine} {
		cookie, bearer := f.viewerCookie, ""
		if path == machine {
			cookie, bearer = nil, machineToken
		}
		w := identityHTTPRequest(t, f.handler, "GET", path, "", cookie, bearer, 200)
		if bytes.Contains(w.Body.Bytes(), []byte(mark)) || bytes.Contains(w.Body.Bytes(), []byte(in.RequestDigest)) {
			t.Fatal("request content escaped into audit read")
		}
		var p store.GatewayAuditPage
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || !p.Valid || len(p.Items) != 1 || p.Items[0].Hash != e.Hash || !p.Items[0].PayloadWithheld {
			t.Fatal("lost the original chain anchor", err)
		}
		item := p.Items[0]
		if path == base+q {
			if item.Action != e.Action || !item.OccurredAt.Equal(e.OccurredAt) || len(p.RouteSequences) != 1 || p.RouteSequences[0] != e.Sequence {
				t.Fatal("browser lost its historical drilldown")
			}
		} else if item.Action != "" || item.Target != "" || len(item.Payload) != 0 && string(item.Payload) != "null" || !item.OccurredAt.IsZero() {
			t.Fatal("noncanonical export anchor")
		}
	}
	for _, basePath := range []string{base, base + "/export"} {
		for _, query := range []string{"?providerId=fixed&providerId=", "?unknown=" + mark, "?limit=1&limit=2", "?providerId=%ZZ"} {
			invalid := identityHTTPRequest(t, f.handler, "GET", basePath+query, "", f.viewerCookie, "", 400)
			if bytes.Contains(invalid.Body.Bytes(), []byte(mark)) {
				t.Fatal("malformed filter echoed private input")
			}
		}
	}
	badFilter := identityHTTPRequest(t, f.handler, "GET", base+"?providerId="+mark, "", f.viewerCookie, "", 400)
	if bytes.Contains(badFilter.Body.Bytes(), []byte(mark)) {
		t.Fatal("unknown private channel was echoed")
	}
	target := base + "/" + strconv.FormatInt(e.Sequence, 10) + "/response-target"
	w := identityHTTPRequest(t, f.handler, "GET", target, "", f.viewerCookie, "", 200)
	var out store.GatewayResponseTarget
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || bytes.Contains(w.Body.Bytes(), []byte(mark)) ||
		out.RequestID != "call-"+grant.ReservationID || out.PrincipalID == in.PrincipalID || out.ApplicationID == in.ApplicationID ||
		out.Credential == nil || out.Credential.ID != cred.ID || out.Destination != "model" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("response target exposed an original or lost its authority", err)
	}
	identityHTTPRequest(t, f.handler, "GET", target, "", nil, "", 401)
	identityHTTPRequest(t, f.handler, "GET", machine, "", f.cookie, "", 401)
}
