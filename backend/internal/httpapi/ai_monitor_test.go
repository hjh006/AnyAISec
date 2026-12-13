package httpapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestAIMonitorDefaultsAccessAndOverrides(t *testing.T) {
	f, other := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	path := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security/automation"
	call := func(method, url, body string, cookie *http.Cookie, code int) store.AIMonitor {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, method, url, body, cookie, "", code)
		var got store.AIMonitor
		if strings.Contains(r.Body.String(), "private-marker") {
			t.Fatal("input or catalog details returned")
		}
		if code == 200 && (r.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(r.Body.Bytes(), &got) != nil) {
			t.Fatal("bad monitor response")
		}
		return got
	}
	call("GET", path, "", nil, 401)
	call("GET", path, "", other.cookie, 404)
	call("GET", path+"?raw=private-marker", "", f.viewerCookie, 400)
	initial := call("GET", path, "", f.viewerCookie, 200)
	if initial.Revision != 0 || initial.State != "awaiting_publication" || initial.Mode != "automatic" || initial.NextCheckAt != nil || initial.RenewalDays != 30 || initial.IntervalMinutes != 15 {
		t.Fatal("default plan missing")
	}
	call("POST", path+"/check", "{}", f.cookie, 409)
	call("POST", path+"/check", "{}", f.viewerCookie, 403)
	call("PUT", path, `{"revision":0,"mode":"manual"}`, f.viewerCookie, 403)
	for _, bad := range []string{`{}`, `{"mode":"manual"}`, `{"revision":0}`, `{"revision":0,"mode":"accept_all"}`, `{"revision":0,"intervalMinutes":1441}`, `{"revision":0,"renewalDays":91}`, `{"revision":0,"mode":"manual","Mode":"automatic"}`, `{"revision":0,"mode":"interval","name":"private-marker"}`} {
		call("PUT", path, bad, f.cookie, 400)
	}
	one := call("PUT", path, `{"revision":0,"mode":"manual","renewalDays":7}`, f.cookie, 200)
	if one.Revision != 1 || one.IntervalMinutes != 15 || one.RenewalDays != 7 || one.Mode != "manual" {
		t.Fatal("unrelated options changed")
	}
	call("PUT", path, `{"revision":0,"intervalMinutes":10}`, f.cookie, 409)
	c := aisecurity.DefaultConfig()
	c.Models = []aisecurity.Model{{ID: "private-marker", EndpointRef: "private-marker", Region: "CN", Enabled: true}}
	_, e := f.pool.Exec(t.Context(), `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at) VALUES ($1,2,$2,$3,1,$4,$5,$3,now())`, f.ws.ID, aisecurity.DefaultConfig(), f.owner.ID, c, aisecurity.ConfigDigest(c))
	if e != nil {
		t.Fatal(e)
	}
	call("POST", path+"/check", `{"model":"private-marker"}`, f.cookie, 400)
	m := call("POST", path+"/check", "{}", f.cookie, 200)
	if m.State != "gaps" || m.LastCheck == nil || len(m.LastCheck.Renewals) != 5 || len(m.Actions) == 0 || m.NextCheckAt != nil {
		t.Fatal("manual check missing")
	}
	after := call("PUT", path, `{"revision":1,"intervalMinutes":120,"mode":"interval"}`, f.cookie, 200)
	if after.Revision != 2 || after.NextCheckAt == nil || after.Mode != "interval" || after.IntervalMinutes != 120 || after.RenewalDays != 7 {
		t.Fatal("custom cadence lost")
	}
	report, e := f.repo.AIMarketReadiness(t.Context(), f.ws.ID, f.owner.ID, []string{"CN"})
	if e != nil || report.RenewalDays != 7 {
		t.Fatal("market view not using chosen reminder horizon", e)
	}
}

func TestServiceMarketsDefaultUnionOverrideAndClear(t *testing.T) {
	f, other := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security/"
	path := base + "automation"
	change := func(body string, want int) store.AIMonitor {
		t.Helper()
		w := identityHTTPRequest(t, f.handler, "PUT", path, body, f.cookie, "", want)
		if strings.Contains(w.Body.String(), "private-marker") {
			t.Fatal("echoed market input")
		}
		var m store.AIMonitor
		if want == 200 && json.Unmarshal(w.Body.Bytes(), &m) != nil {
			t.Fatal("invalid policy")
		}
		return m
	}
	check := func(mode string) store.AIMarketReadiness {
		t.Helper()
		w := identityHTTPRequest(t, f.handler, "GET", base+"market-readiness?markets="+mode, "", f.viewerCookie, "", 200)
		var m store.AIMarketReadiness
		if json.Unmarshal(w.Body.Bytes(), &m) != nil || !m.ManualReviewRequired {
			t.Fatal("market approval inferred")
		}
		return m
	}
	const request = `{"revision":0,"serviceMarkets":["DE","AF","CN"]}`
	identityHTTPRequest(t, f.handler, "PUT", path, request, f.viewerCookie, "", 403)
	for _, bad := range []string{`["cn"]`, `["CN","CN"]`, `["XX"]`, `["private-marker"]`, `[""]`, `[null]`, `null`, `"CN"`, `["all"]`} {
		change(`{"revision":0,"serviceMarkets":`+bad+"}", 400)
	}
	initial := change(request, 200)
	if initial.Revision != 1 || !slices.Equal(initial.ServiceMarkets, []string{"AF", "CN", "DE"}) || initial.Mode != "automatic" || initial.IntervalMinutes != 15 {
		t.Fatal("defaults lost")
	}
	pre := check("auto")
	if len(pre.Reviews) != 3 || len(pre.Selection.ProcessingMarkets) != 0 || len(pre.Selection.AdditionalMarkets) != 0 {
		t.Fatal("unpublished markets")
	}
	otherView, e := other.repo.AIMarketReadiness(t.Context(), other.ws.ID, other.owner.ID, []string{"auto"})
	if e != nil || len(otherView.Selection.ServiceMarkets) != 0 || len(otherView.Reviews) != 0 {
		t.Fatal("service markets crossed workspace", e)
	}
	change(request, 409)
	again := change(`{"revision":1,"serviceMarkets":["CN","AF","DE"]}`, 200)
	if again.Revision != 1 {
		t.Fatal("reordering changed the schedule")
	}
	after := change(`{"revision":1,"renewalDays":10}`, 200)
	if after.Revision != 2 || !slices.Equal(initial.ServiceMarkets, after.ServiceMarkets) {
		t.Fatal("partial update erased markets")
	}
	c := aisecurity.DefaultConfig()
	c.Models = []aisecurity.Model{{ID: "one", Region: "CN", Enabled: true}, {ID: "two", Region: "JP", Enabled: true}, {ID: "three", Region: "cloud-zone", Enabled: true}, {ID: "four", Region: "GB"}}
	_, e = f.pool.Exec(t.Context(), `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at)
		VALUES($1,2,$2,$3,1,$4,$5,$3,now())`, f.ws.ID, aisecurity.DefaultConfig(), f.owner.ID, c, aisecurity.ConfigDigest(c))
	if e != nil {
		t.Fatal(e)
	}
	auto := check("auto")
	if len(auto.Reviews) != 4 || len(auto.Selection.AdditionalMarkets) != 0 || auto.Selection.UnresolvedModelRegions != 1 ||
		!slices.Equal(auto.Selection.ProcessingMarkets, []string{"CN", "JP"}) || !slices.Equal(auto.Selection.ServiceMarkets, initial.ServiceMarkets) {
		t.Fatal("model markets merged incorrectly", auto.Selection)
	}
	manual := check("DE")
	if len(manual.Reviews) != 1 || !slices.Equal(manual.Selection.AdditionalMarkets, []string{"AF", "CN", "JP"}) {
		t.Fatal("omitted service markets hidden")
	}
	summary, e := f.repo.CheckAIMonitor(t.Context(), f.ws.ID, f.owner.ID)
	if e != nil || summary.LastCheck == nil || summary.LastCheck.MarketReview == nil {
		t.Fatal("automated summary missing", e)
	}
	s := summary.LastCheck.MarketReview
	if s.Selected != 4 || s.MissingLocalSources != 1 || s.UnresolvedModelRegions != 1 || !s.ManualReviewRequired || s.ReviewTaskGroups != len(auto.ReviewTasks) {
		t.Fatal(s)
	}
	audit, e := f.repo.GatewayAudit(t.Context(), f.ws.ID, f.owner.ID, 0, 100)
	if e != nil || !audit.Valid || len(audit.Items) != 2 {
		t.Fatal("unexpected audit events", e)
	}
	for _, v := range audit.Items {
		if !strings.Contains(string(v.Payload), `"serviceMarkets":["AF","CN","DE"]`) {
			t.Fatal("missing bounded audit")
		}
	}
	change(`{"revision":2,"serviceMarkets":[]}`, 200)
	if got := check("auto"); len(got.Reviews) != 2 || len(got.Selection.ServiceMarkets) != 0 {
		t.Fatal("clear did not restore model-only selection")
	}
}
