package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestAIDRTracewingHTTP(t *testing.T) {
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", "")
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "")
	c, other := newContractClient(t), newContractClient(t)
	const aidr = "/ai-security/aidr"
	const tw = "/ai-security/tracewing"
	const opening = tw + "/investigations"
	const plan = tw + "/automation"
	for _, path := range []string{aidr, tw} {
		c.call("GET", path, nil, nil, 401)
		c.call("GET", path, nil, other.cookie, 404)
		for _, q := range []string{"?hours=024", "?hours=168&hours=168", "?scope=other", "?hours=0"} {
			c.call("GET", path+q, nil, c.cookie, 400)
		}
		w := c.call("GET", path+"?hours=168", nil, c.viewerCookie, 200)
		if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), `"canOperate":true`) {
			t.Fatal("unsafe dashboard")
		}
		if path == aidr && strings.Contains(w.Body.String(), `"cases":`) || path == tw && strings.Contains(w.Body.String(), `"policy":`) {
			t.Fatal("module views mixed")
		}
	}
	for _, path := range []string{opening, opening + "/1", plan} {
		method := "POST"
		if path == plan {
			method = "PUT"
		}
		c.call(method, path, "{}", &http.Cookie{Name: c.cookie.Name, Value: "invalid"}, 401)
		c.call(method, path, "{}", other.cookie, 404)
		c.call(method, path, "{}", c.viewerCookie, 403)
		for _, body := range []string{`{}`, `null`, `{"workspace":"fake"}`, `{"revision":1,"revision":1,"action":"close"}`} {
			c.call(method, path, body, c.cookie, 400)
		}
		c.call(method, path+"?untrusted=1", "{}", c.cookie, 400)
	}
	issue := func(channel string, n int) string {
		w := c.call("POST", "/operations/sources", fmt.Sprintf(`{"name":"source-%032x","ownerTeam":"security","kind":"aidr","signalChannel":%q}`, n, channel), c.cookie, 201)
		return contractDecode[struct{ Token string }](t, w).Token
	}
	endpoint, edr := issue("endpoint", 1), issue("edr", 2)
	push := func(n int, token, source, kind, product, severity string) {
		// Project immediately against the database snapshot, even if the host
		// and disposable PostgreSQL container clocks differ slightly.
		var observed time.Time
		if e := c.pool.QueryRow(t.Context(), "SELECT clock_timestamp()").Scan(&observed); e != nil {
			t.Fatal(e)
		}
		body := aidrsignal.Report{EventRef: fmt.Sprintf("%064x", n), EntityRef: strings.Repeat("b", 64), Source: source, Kind: kind, Product: product, Severity: severity, ObservedAt: observed.UTC()}
		r := httptest.NewRequest("POST", aidrsignal.Path, strings.NewReader(gatewayHTTPJSON(t, body)))
		r.Header.Set(receipt.GatewayNonceHeader, endpointTestNonce)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		IngestOnly(c.handler).ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("event status %d", w.Code)
		}
	}
	push(1, endpoint, "coding", "process_start", "cursor", "P3")
	push(2, edr, "edr", "endpoint_alert", "edr", "P1")
	w := c.call("GET", aidr, nil, c.cookie, 200)
	if strings.Contains(w.Body.String(), strings.Repeat("b", 64)) || strings.Contains(w.Body.String(), endpoint) {
		t.Fatal("collector identity leaked")
	}
	view := contractDecode[store.AIDRDashboard](t, w)
	if len(view.Events) != 2 || len(view.Findings) < 2 || view.Findings[0].Severity != "P1" || view.Proofs == nil || !view.CanConfigure {
		t.Fatalf("bad projection %d/%d", len(view.Events), len(view.Findings))
	}
	key := view.Findings[0].Key
	request := map[string]any{"key": key, "hours": 24}
	other.call("POST", opening, request, other.cookie, 404)
	c.call("POST", opening, `{"key":"invalid","hours":24}`, c.cookie, 400)
	first := contractDecode[store.TracewingCase](t, c.call("POST", opening, request, c.cookie, 200))
	if first.ID < 1 || first.Automatic || first.Status != "open" || first.Finding.Key != key || len(first.Investigation.Steps) < 4 || first.Investigation.Mode != "rules" {
		t.Fatal("missing evidence assessment")
	}
	replay := contractDecode[store.TracewingCase](t, c.call("POST", opening, request, c.cookie, 200))
	if first.ID != replay.ID {
		t.Fatal("duplicate incident")
	}
	route := fmt.Sprintf("%s/%d", opening, first.ID)
	touch := func(action string, revision int64, code int) store.TracewingCase {
		body := map[string]any{"action": action, "revision": revision}
		if action == "close" {
			body["resolution"] = "accepted_risk"
		}
		out := c.call("POST", route, body, c.cookie, code)
		if code != 200 {
			return store.TracewingCase{}
		}
		return contractDecode[store.TracewingCase](t, out)
	}
	other.call("POST", route, `{"revision":1,"action":"retest"}`, other.cookie, 404)
	touch("close", 1, 409)
	touch("execute", 1, 400)
	push(3, edr, "edr", "endpoint_alert", "edr", "P1")
	review := touch("retest", 1, 200)
	if review.Status != "review" || review.Verification == nil || review.Verification.FollowUp != "recurring" || review.Verification.RunID == 0 || review.Verification.Result != "incomplete" {
		t.Fatalf("invalid verification %+v", review.Verification)
	}
	touch("retest", 1, 409)
	c.call("POST", route, `{"action":"close","revision":2}`, c.cookie, 400)
	c.call("POST", route, `{"action":"close","revision":2,"resolution":"other"}`, c.cookie, 400)
	c.call("POST", route, `{"action":"retest","revision":2,"resolution":"false_positive"}`, c.cookie, 400)
	c.call("POST", route, `{"action":"close","revision":2,"resolution":"verified"}`, c.cookie, 422)
	if r := touch("close", 2, 200); r.Status != "closed" || r.Resolution != "accepted_risk" || r.Verification.FollowUp != "recurring" {
		t.Fatal("review overwrote evidence")
	}
	touch("retest", 3, 409)
	if r := touch("reopen", 3, 200); r.Status != "open" || r.Resolution != "" || r.Revision != 4 {
		t.Fatal("reopen failed")
	}
	c.role("operator")
	enable := `{"revision":0,"enabled":true}`
	c.call("PUT", plan, enable, c.viewerCookie, 403)
	c.call("PUT", plan, enable, c.cookie, 200)
	c.call("PUT", plan, enable, c.cookie, 409)
	next := contractDecode[store.TracewingDashboard](t, c.call("GET", tw, nil, c.viewerCookie, 200))
	if !next.Automation.Enabled || len(next.Cases) != 1 || !next.CanOperate || next.CanConfigure {
		t.Fatal("plan or case authority")
	}
	c.call("PUT", plan, `{"revision":1,"enabled":false}`, c.cookie, 200)
}
