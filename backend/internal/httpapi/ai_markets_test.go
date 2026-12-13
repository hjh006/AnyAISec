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

func TestMarketReadinessScopeAndPublication(t *testing.T) {
	f, other := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security"
	path := base + "/market-readiness"
	selected := path + "?markets=DE,CN,AF"
	get := func(url string, cookie *http.Cookie, status int) string {
		return identityHTTPRequest(t, f.handler, "GET", url, "", cookie, "", status).Body.String()
	}
	for _, url := range []string{base + "/markets", selected} {
		get(url, nil, 401)
		get(url, other.cookie, 404)
	}
	for _, suffix := range []string{"", "?markets=XX", "?markets=CN&markets=DE", "?markets=DE,DE", "?markets=US,&other=1", "?markets=CN&text=private-value"} {
		if strings.Contains(get(path+suffix, f.viewerCookie, 400), "private-value") {
			t.Fatal("input echoed")
		}
	}
	get(base+"/markets?markets=CN", f.viewerCookie, 400)
	read := func() store.AIMarketReadiness {
		t.Helper()
		res := identityHTTPRequest(t, f.handler, "GET", selected, "", f.viewerCookie, "", 200)
		if res.Header().Get("Cache-Control") != "no-store" || strings.Contains(res.Body.String(), "private-value") {
			t.Fatal("unsafe response")
		}
		var report store.AIMarketReadiness
		if err := json.Unmarshal(res.Body.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
		return report
	}
	readSelection := func(mode string) store.AIMarketReadiness {
		t.Helper()
		body := get(path+"?markets="+mode, f.viewerCookie, 200)
		var report store.AIMarketReadiness
		if err := json.Unmarshal([]byte(body), &report); err != nil || strings.Contains(body, "private-value") || !report.ManualReviewRequired {
			t.Fatal("invalid market selection", err)
		}
		return report
	}
	auto := readSelection("auto")
	if auto.Selection.Mode != "auto" || len(auto.Reviews) != 0 || auto.Catalog.Markets == nil || auto.Selection.Guidance == "" {
		t.Fatal("empty catalog inferred a region")
	}
	get(path+"?markets=auto,CN", f.viewerCookie, 400)
	empty := read()
	if empty.TechnicalStatus != "gaps" || !empty.ManualReviewRequired || len(empty.Reviews) != 3 || empty.Reviews[0].Code != "AF" || !slices.Contains(empty.Reviews[0].ReviewTopics, "local_sources_required") {
		t.Fatal("empty workspace or unreviewed market given clearance")
	}
	c := aisecurity.DefaultConfig()
	c.Models = []aisecurity.Model{{ID: "private-value", Region: "CN", Enabled: true, EndpointRef: "private-value"}, {ID: "alt", Region: "local", Enabled: true, EndpointRef: "alt"}}
	c.Policy.AllowedModelRegions = []string{"CN", "local"}
	c.Applications = []aisecurity.Application{{ID: "private-value", Enabled: true}}
	published, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(t.Context(), `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at) VALUES ($1,2,$2,$3,1,$4,$5,$3,now())`, f.ws.ID, aisecurity.DefaultConfig(), f.owner.ID, published, aisecurity.ConfigDigest(c)); err != nil {
		t.Fatal(err)
	}
	auto = readSelection("auto")
	if len(auto.Reviews) != 1 || auto.Reviews[0].Code != "CN" || auto.Selection.UnresolvedModelRegions != 1 ||
		!slices.Equal(auto.Selection.ProcessingMarkets, []string{"CN"}) || len(auto.Selection.AdditionalMarkets) != 0 {
		t.Fatal("region inference did not use published codes")
	}
	all := readSelection("all")
	if len(all.Reviews) != 249 || len(all.Catalog.Markets) != 249 || all.Selection.Mode != "all" {
		t.Fatal("missing territories")
	}
	grouped := map[string][]string{}
	for _, task := range all.ReviewTasks {
		if task.Guidance == "" || !slices.Contains([]string{"owner", "operator", "reviewer"}, task.Role) || !slices.IsSorted(task.Markets) || grouped[task.Topic] != nil {
			t.Fatal("invalid group")
		}
		grouped[task.Topic] = task.Markets
	}
	if len(grouped["post_market_monitoring"]) != 27 || len(grouped["model_data_protection"]) != 30 || len(grouped["content_provenance"]) != 28 {
		t.Fatal("mixed regional applicability")
	}
	if len(grouped["territorial_applicability"]) != 12 || len(grouped["review_country_readiness"]) != 8 ||
		!slices.Equal(grouped["insurance_tool_usage"], []string{"BS"}) || !slices.Equal(grouped["employment_decision_evidence"], []string{"AM"}) ||
		slices.Contains(grouped["local_sources_required"], "CU") || !slices.Contains(grouped["review_country_readiness"], "CU") ||
		!slices.Contains(grouped["confirm_binding_local_rules"], "ST") || slices.Contains(grouped["track_pending_policy"], "CF") ||
		slices.Contains(grouped["post_market_monitoring"], "NC") {
		t.Fatal("mixed regulatory and assessment scopes")
	}
	if !slices.Equal(grouped["health_data_cloud_scope"], []string{"AS", "GU", "MP", "PR", "US", "VI"}) ||
		!slices.Equal(grouped["significant_decision_disclosure"], []string{"AU", "CC", "CX", "HM", "NF"}) ||
		!slices.Equal(grouped["local_storage_and_transfers"], []string{"TM"}) ||
		!slices.Equal(grouped["classified_data_transfers"], []string{"BD"}) ||
		!slices.Equal(grouped["automated_profiling_safeguards"], []string{"CG", "GN", "KI", "LS", "MR", "SO", "SZ"}) ||
		!slices.Contains(grouped["track_pending_policy"], "BD") || slices.Contains(grouped["local_sources_required"], "BD") {
		t.Fatal("market-specific role and review scope")
	}
	if !slices.Equal(grouped["resolve_processing_jurisdiction"], grouped["local_sources_required"]) ||
		!slices.Equal(grouped["protect_private_communications"], []string{"FK", "GW", "PN", "SH"}) ||
		!slices.Equal(grouped["protect_outsourced_data"], []string{"GM", "PG", "TC"}) ||
		!slices.Contains(grouped["verify_sector_scope"], "KP") || !slices.Contains(grouped["verify_sector_scope"], "TC") {
		t.Fatal("unresolved jurisdictions and limited sector rules must stay distinct")
	}
	for _, market := range all.Reviews {
		for _, topic := range market.ReviewTopics {
			if !slices.Contains(grouped[topic], market.Code) {
				t.Fatal("missing ownership", topic, market.Code)
			}
		}
	}
	if extra := readSelection("DE").Selection; extra.Mode != "explicit" || !slices.Equal(extra.AdditionalMarkets, []string{"CN"}) {
		t.Fatal("missing out-of-scope processing region")
	}
	// A busy tenant must not trigger an unbounded scan, return arbitrary
	// input kinds, count expired records, or mix another workspace's data.
	_, err = f.pool.Exec(t.Context(), `INSERT INTO plume.structured_results(workspace_id,event_id,result,observed_at)
		SELECT $1,md5(i::text),jsonb_build_object('kind',CASE WHEN i=1001 THEN 'private-value' ELSE 'discovery' END,
		'code','incomplete'),now()-i*interval '1 second' FROM generate_series(1,1001) i`, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.pool.Exec(t.Context(), `INSERT INTO plume.structured_results(workspace_id,event_id,result,observed_at) VALUES
		($1,md5('expired'),'{"kind":"api_validation"}',now()-interval '365 days'),
		($1,md5('fresh'),'{"kind":"private-value"}',now()),
		($2,md5('foreign'),'{"kind":"api_validation"}',now())`, f.ws.ID, other.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	result := read()
	if !result.Intake.Truncated || !result.Intake.ExpiredPending || result.Intake.RetentionDays != 7 {
		t.Fatal(result.Intake)
	}
	for _, g := range result.Intake.Groups {
		switch g.Kind {
		case "discovery":
			if g.Received != 999 || g.Incomplete != 999 {
				t.Fatal(g)
			}
		case "other":
			if g.Received != 1 {
				t.Fatal(g)
			}
		default:
			if g.Received != 0 {
				t.Fatal(g)
			}
		}
	}
	if result.PublishedRevision != 1 || result.Coverage.PublishedApps != 1 || result.Reviews[1].OtherMarketModels != 0 || result.Reviews[2].OtherMarketModels != 1 || result.Reviews[2].UnresolvedModelRegions != 1 || !slices.Contains(result.Reviews[1].ReviewTopics, "assess_international_transfers") {
		t.Fatal("published, draft or jurisdiction counts mixed")
	}
	for _, key := range []string{"publication_review", "strict_destination_policy", "signed_model_scan", "zero_retention_no_training", "recent_execution_receipt"} {
		if !slices.ContainsFunc(result.Controls, func(c store.AIControlCoverage) bool { return c.Code == key && c.Status == "gap" }) {
			t.Error("missing gap", key)
		}
	}
}
