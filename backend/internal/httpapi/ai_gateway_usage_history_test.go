package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestGatewayHistoricalUsageReferencesAndPagination(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	other := newIdentityHTTPFixture(t)
	const mark = "private-legacy-canary"
	const calls = 53
	responseHash := strings.Repeat("c", 64)
	documentHash := strings.Repeat("e", 64)
	hex32, hex64, hexParent := strings.Repeat("1", 32), strings.Repeat("2", 64), strings.Repeat("3", 64)
	seed := func(f identityHTTPFixture, count int) {
		t.Helper()
		ctx := t.Context()
		if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_accounts(workspace_id,application_id) VALUES($1,$2)`, f.ws.ID, mark+"-app"); err != nil {
			t.Fatal(err)
		}
		_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_reservations
			(id,workspace_id,application_id,credential_id,request_id,request_hash,model_id,reserved_micros,reserved_tokens,
			input_price,output_price,authorized,window_start,state,actual_micros,created_at,parent_request_id,attempt,last_audit,provider_usage)
			SELECT md5($1::bigint::text||'/'||i::text),$1,$2||'-app',1,
				CASE i WHEN 3 THEN $2||'-parent' WHEN 5 THEN $6 WHEN 6 THEN $7 ELSE $2||'-request-'||i::text END,'',$2||'-model',10,10,
				1000000,1000000,jsonb_build_object('kind','model','provider',$2||'-family','providerId',$2||'-channel'),now(),'settled',10,
				now() + i * interval '1 second', CASE WHEN i IN (3,4) THEN $2||'-parent' WHEN i IN (5,6) THEN $8 ELSE '' END,CASE WHEN i IN (4,6) THEN 1 ELSE 0 END,
				CASE WHEN i=1 THEN jsonb_build_object('execution',jsonb_build_object('attempted',$2::text))
					ELSE '{"execution":{"attempted":true}}'::jsonb END,
				jsonb_build_object('source',CASE WHEN i=1 THEN $2 ELSE $3 END,'inputTokens',2,'outputTokens',3,'totalTokens',5,'responseIdHash',$4::text)
			FROM generate_series(1,$5::integer) i`, f.ws.ID, mark, aisecurity.GatewayUsageDirect, responseHash, count, hex32, hex64, hexParent)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_invoice_lines(workspace_id,request_id,provider,statement_ref,line_ref,currency,amount_micros,document_sha256,match_basis,recorded_by)
			VALUES ($1,$2||'-request-4',$2||'-family',$2||'-statement',$2||'-line','USD',8,$3,'owner_mapping',$4)`,
			f.ws.ID, mark, documentHash, f.owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	seed(f, calls)
	seed(other, 4)
	get := func(f identityHTTPFixture, path string) store.GatewayFinOpsPage {
		t.Helper()
		w := identityHTTPRequest(t, f.handler, "GET", "/api/v1/workspaces/"+f.ws.Slug+"/ai-gateway/"+path, "", f.cookie, "", 200)
		raw := w.Body.String()
		for _, forbidden := range []string{mark, responseHash, documentHash, hex32, hex64, hexParent, "responseIdHash", "documentSha256"} {
			if strings.Contains(raw, forbidden) {
				t.Fatal("unexpected private historical data", path)
			}
		}
		if strings.HasPrefix(path, "usage") && (strings.Contains(raw, "invoice") || strings.Contains(raw, "Micros")) {
			t.Fatal("ordinary usage includes financial fields")
		}
		var page store.GatewayFinOpsPage
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("invalid response", err)
		}
		return page
	}
	// The workspace reservation ledger is also visible to viewers. It must
	// never return the original key hidden on the owner-only usage page.
	type reservationPage struct {
		Items      []struct{ ID, RequestID, ModelID, ApplicationID string }
		NextCursor string
	}
	listReservations := func(f identityHTTPFixture, query string) reservationPage {
		t.Helper()
		w := identityHTTPRequest(t, f.handler, "GET", "/api/v1/workspaces/"+f.ws.Slug+"/ai-gateway/reservations"+query, "", f.viewerCookie, "", 200)
		data := w.Body.String()
		var page reservationPage
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || strings.Contains(data, mark) || strings.Contains(data, hex64) || strings.Contains(data, hex32) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("reservation ledger included a historical private label", err)
		}
		return page
	}
	reservations := listReservations(f, "?limit=1")
	if len(reservations.Items) != 1 || reservations.NextCursor != reservations.Items[0].ID || reservations.Items[0].RequestID != "call-"+reservations.NextCursor {
		t.Fatal("reservation link or cursor missing")
	}
	link := reservations.Items[0]
	matched := get(f, "usage?requestId="+link.RequestID)
	if len(matched.Items) != 1 || matched.Items[0].ReservationID != link.ID || matched.Items[0].ApplicationID != link.ApplicationID || matched.Items[0].ModelID != link.ModelID {
		t.Fatal("usage and reservation references disagree")
	}
	if page := listReservations(f, "?limit=1&after="+reservations.NextCursor); len(page.Items) != 1 || page.Items[0].ID <= link.ID {
		t.Fatal("reservation cursor did not advance")
	}
	if page := listReservations(other, "?after="+reservations.NextCursor); len(page.Items) != 0 {
		t.Fatal("foreign cursor accepted as a position")
	}
	for _, q := range []string{"?after=invalid", "?after=%zz", "?after=&after=", "?befor=x"} {
		identityHTTPRequest(t, f.handler, "GET", "/api/v1/workspaces/"+f.ws.Slug+"/ai-gateway/reservations"+q, "", f.viewerCookie, "", 400)
	}
	first := get(f, "usage")
	if len(first.Items) != 50 || first.NextCursor != first.Items[49].ReservationID {
		t.Fatal("incorrect first page")
	}
	second := get(f, "usage?before="+first.NextCursor)
	if len(second.Items) != 3 || second.NextCursor != "" {
		t.Fatal("incorrect second page")
	}
	seen := map[string]bool{}
	for _, x := range append(first.Items, second.Items...) {
		if seen[x.ReservationID] {
			t.Fatal("duplicate item across pages")
		}
		seen[x.ReservationID] = true
	}
	child, root, malformed := first.Items[49], second.Items[0], second.Items[2]
	if !strings.HasPrefix(root.RequestID, "group-") || root.RequestID != root.ParentRequestID ||
		root.ParentRequestID != child.ParentRequestID || !strings.HasPrefix(child.RequestID, "call-") ||
		child.Attempt != 1 || child.Attempted == nil || !*child.Attempted || child.ProviderUsage == nil || child.ProviderUsage.TotalTokens != 5 ||
		!strings.HasPrefix(child.ApplicationID, "application-") || !strings.HasPrefix(child.ModelID, "model-") ||
		!strings.HasPrefix(child.Provider, "provider-") || child.Provider != root.Provider || malformed.ProviderUsage != nil || malformed.Attempted != nil {
		t.Fatal("invalid history facts or broken grouping")
	}
	for _, old := range []string{hex32, hex64} {
		p := get(f, "usage?requestId="+old)
		if len(p.Items) != 1 || !strings.HasPrefix(p.Items[0].RequestID, "call-") || !strings.HasPrefix(p.Items[0].ParentRequestID, "group-") {
			t.Fatal("original protocol lookup lost a result or disclosed its key")
		}
	}
	if p := get(f, "usage?requestId="+hexParent); len(p.Items) != 2 || p.Items[0].ParentRequestID != p.Items[1].ParentRequestID {
		t.Fatal("original protocol group lookup lost an attempt")
	}
	if matched := get(f, "usage?requestId="+root.RequestID); len(matched.Items) != 2 || matched.Items[0].RequestID != child.RequestID {
		t.Fatal("group lookup did not recover both attempts")
	}
	if matched := get(f, "finops?requestId="+child.RequestID); len(matched.Items) != 1 || matched.Items[0].RequestID != child.RequestID {
		t.Fatal("child lookup returned multiple attempts")
	} else {
		c := matched.Items[0]
		if c.Invoice == nil || !strings.HasPrefix(c.Invoice.StatementRef, "statement-") || c.Invoice.LineRef != "line-"+c.ReservationID ||
			c.Invoice.Currency != "USD" || c.Invoice.AmountMicros != 8 || c.Invoice.MatchBasis != "owner_mapping" ||
			!strings.HasPrefix(c.ProviderID, "channel-") || c.Reconciliation != "amount_difference" || c.InvoiceDeltaMicros == nil || *c.InvoiceDeltaMicros != 3 {
			t.Fatal("financial result lost reconciliation")
		}
	}
	if x := get(other, "usage"); len(x.Items) != 4 || x.Items[0].Provider == child.Provider {
		t.Fatal("workspace aliases collide")
	}
	for _, q := range []string{"?requestId=" + child.RequestID, "?requestId=" + root.RequestID, "?before=" + child.ReservationID} {
		if p := get(other, "usage"+q); len(p.Items) != 0 {
			t.Fatal("foreign reference matched")
		}
	}
	if p := get(f, "usage?requestId=group-"+malformed.ReservationID); len(p.Items) != 0 {
		t.Fatal("ungrouped call provided a group")
	}
	var unchanged bool
	if err := f.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM plume.ai_gateway_invoice_lines WHERE workspace_id=$1 AND
		statement_ref=$2 AND document_sha256=$3)`, f.ws.ID, mark+"-statement", documentHash).Scan(&unchanged); err != nil || !unchanged {
		t.Fatal("historical receipt changed", err)
	}
}
