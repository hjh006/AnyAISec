package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestGatewayDeniedEventsMachineHTTP(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	cfg := gatewayHTTPConfig()
	if _, e := f.repo.SaveGatewayConfig(t.Context(), f.ws.ID, f.owner.ID, 0, cfg); e != nil {
		t.Fatal(e)
	}
	token := strings.Repeat("e", 40)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: token}))
	path := "/api/v1/internal/ai-gateway/events"
	in := store.GatewayDeniedEvent{WorkspaceSlug: f.ws.Slug, Audit: &aisecurity.AuditRecord{AttemptID: "deny-http-attempt-0001", EventID: strings.Repeat("e", 32), RequestID: "deny-http-request-0001", Stage: "decision", RuntimeProtocolVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion, ObservedAt: time.Now().UTC(), Decision: aisecurity.Decision{Outcome: "deny", Code: "model_input_data_denied", CatalogVersion: "catalog-v1", CatalogDigest: cfg.CatalogDigest, RequestDigest: strings.Repeat("b", 64), ApplicationID: "app", PrincipalID: "principal", Kind: "model", Rules: []string{"model_input_data_denied"}}, Execution: aisecurity.Execution{Outcome: "not_attempted"}}}
	identityHTTPRequest(t, f.handler, "POST", path, gatewayHTTPJSON(t, in), nil, token, 410)
	body := resultEnvelopeJSON(t, *in.Audit, "", "")
	postGatewayResultFixture(t, f, "", body, 401)
	postGatewayResultFixture(t, f, token, body, 200)
	postGatewayResultFixture(t, f, token, body, 200)
	postGatewayResultFixture(t, f, token, strings.Replace(body, aisecurity.RuntimeProtocolVersion, "future-runtime-v99", 1), 400)
	page, e := f.repo.GatewayAudit(t.Context(), f.ws.ID, f.owner.ID, 0, 500)
	if e != nil || !page.Valid || len(page.Items) != 2 || page.Items[1].Action != "gateway.call_denied" || !strings.Contains(string(page.Items[1].Payload), `"verified":false`) {
		t.Fatalf("machine denial not exported %+v %v", page, e)
	}
}
