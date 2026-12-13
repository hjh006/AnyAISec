package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCatalogDiscoveryHTTPBoundaries(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("set PLUME_STORE_TEST_DSN to a disposable PostgreSQL database")
	}
	ctx := t.Context()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(pool.Close)
	repo := store.New(pool)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(repo.Migrate(ctx))
	slug := fmt.Sprintf("catalog-http-%d", time.Now().UnixNano())
	must(repo.Bootstrap(ctx, slug, "unused", slug, "Catalog HTTP"))
	must(repo.ProvisionReviewer(ctx, slug, slug+"-viewer", "unused"))
	owner, e := repo.FindUser(ctx, slug)
	must(e)
	viewer, e := repo.FindUser(ctx, slug+"-viewer")
	must(e)
	ws, e := repo.Membership(ctx, owner.ID, slug)
	must(e)
	_, e = pool.Exec(ctx, `UPDATE plume.memberships SET role='viewer' WHERE workspace_id=$1 AND user_id=$2`, ws.ID, viewer.ID)
	must(e)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(c, `DELETE FROM plume.workspaces WHERE id=$1`, ws.ID)
		_, _ = pool.Exec(c, `DELETE FROM plume.users WHERE username=ANY($1)`, []string{slug, slug + "-viewer"})
	})
	session := func(id int64) string {
		v, e := sessionToken()
		must(e)
		must(repo.CreateSession(ctx, id, sessionHash(v), time.Now().Add(time.Hour)))
		return v
	}
	ownerSession, viewerSession := session(owner.ID), session(viewer.ID)
	handler := New(repo, "https://example.invalid", true)
	base := "/api/v1/workspaces/" + slug
	call := func(method, path, body, cookie, bearer, origin string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-scarlet-session", Value: cookie})
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned%d want%d %.300s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	call("GET", base+"/catalog", "", "", "", "", 401)
	call("POST", base+"/discovery/sources", `{}`, ownerSession, "", "https://other.invalid", 403)
	source := `{"source":"mysql-local","provider":"mysql","system":"mysql","database":"approved","scopes":[],"service":"","intervalMinutes":15,"enabled":true,"revision":0}`
	call("POST", base+"/discovery/sources", source, viewerSession, "", "https://example.invalid", 403)
	response := call("POST", base+"/discovery/sources", source, ownerSession, "", "https://example.invalid", 200)
	var issued struct {
		Source store.DiscoverySource `json:"source"`
		Token  string                `json:"token"`
	}
	must(json.Unmarshal(response.Body.Bytes(), &issued))
	if len(issued.Token) != 43 {
		t.Fatal("no task credential")
	}
	list := call("GET", base+"/discovery/sources", "", viewerSession, "", "", 200)
	if strings.Contains(list.Body.String(), issued.Token) {
		t.Fatal("task credential disclosed")
	}
	call("GET", "/api/v1/workspaces/not-my-workspace/catalog", "", ownerSession, "", "", 404)
	t.Run("machine requirements are read-only", func(t *testing.T) {
		p := CatalogDiscoveryPreflightPath
		call("POST", p, `{}`, "", "", "", 401)
		call("POST", p, `{}`, viewerSession, issued.Token, "", 403)
		call("POST", p, `{}`, "", issued.Token, "https://example.invalid", 403)
		call("POST", p, `{"configuration":"private"}`, "", issued.Token, "", 400)
		call("POST", p+"?unexpected=true", `{}`, "", issued.Token, "", 400)
		call("POST", p, `{}`, "", strings.Repeat("a", 43), "", 404)
		res := call("POST", p, `{}`, "", issued.Token, "", 200)
		var req store.DiscoveryRequirements
		must(json.Unmarshal(res.Body.Bytes(), &req))
		if res.Header().Get("Cache-Control") != "no-store" || req.Revision != 1 || req.Config.Database != "approved" || len(req.Config.Rules) == 0 || strings.Contains(res.Body.String(), "mysql-local") || strings.Contains(res.Body.String(), issued.Token) {
			t.Fatal("incomplete or unprojected requirements")
		}
		for _, r := range req.Config.Rules {
			if r.Name != "" || r.Expression != "" || r.Dictionary != nil {
				t.Fatal("rule material escaped")
			}
		}
		var unchanged bool
		must(pool.QueryRow(ctx, `SELECT last_contact_at IS NULL AND lease_id IS NULL AND latest_run_id IS NULL AND next_run_at=$2 FROM plume.discovery_sources WHERE id=$1`, issued.Source.ID, issued.Source.NextRunAt).Scan(&unchanged))
		if !unchanged {
			t.Fatal("preview advanced the source")
		}
	})
	claimed := call("POST", CatalogDiscoveryClaimPath, `{}`, "", issued.Token, "", 200)
	var result struct {
		Claim store.DiscoveryClaim `json:"claim"`
	}
	must(json.Unmarshal(claimed.Body.Bytes(), &result))
	for _, r := range result.Claim.Config.Rules {
		if r.Expression != "" || r.Dictionary != nil || r.Name != "" {
			t.Fatal("claim included rule material")
		}
	}
	if result.Claim.SourceID != issued.Source.ID {
		t.Fatal("wrong source claimed")
	}
	call("POST", CatalogDiscoveryRunPath, `{"rawValues":["prohibited"]}`, "", issued.Token, "", 400)
	submission := fmt.Sprintf(`{"sourceId":%d,"revision":1,"runRef":%q,"status":"success","errorCode":"","observedAt":%q,"result":{"tables":[],"coverage":{"metadata":"projected","content":"bounded_sample","permissions":"unknown","lineage":"unknown","rowLimit":200,"tableLimit":100,"warnings":[]}}}`, issued.Source.ID, result.Claim.RunRef, time.Now().UTC().Format(time.RFC3339Nano))
	call("POST", CatalogDiscoveryRunPath, submission, "", issued.Token, "", 200)
	const marker = "synthetic-legacy-coverage@example.invalid"
	var oldID int64
	var rawSnapshot string
	must(pool.QueryRow(ctx, `UPDATE plume.discovery_runs SET coverage = jsonb_build_object(
		'metadata',$2::text,'content','bounded_sample','permissions',$2::text,'lineage',$2::text,'rowLimit',200,'tableLimit',100,
		'warnings',jsonb_build_array('sample_is_not_full_database',$2::text)), error_code=$2, mode=$2
		WHERE source_id=$1 AND run_ref=$3 RETURNING id,coverage::text`, issued.Source.ID, marker, result.Claim.RunRef).Scan(&oldID, &rawSnapshot))
	for _, read := range []struct{ method, path, body, session, bearer string }{
		{"GET", base + "/discovery/sources", "", viewerSession, ""},
		{"GET", fmt.Sprintf("%s/discovery/sources/%d/runs", base, issued.Source.ID), "", viewerSession, ""},
		{"POST", CatalogDiscoveryRunPath, submission, "", issued.Token},
	} {
		body := call(read.method, read.path, read.body, read.session, read.bearer, "", 200).Body.String()
		if strings.Contains(body, marker) || !strings.Contains(body, "bounded_sample") || !strings.Contains(body, "sample_is_not_full_database") || !strings.Contains(body, "source_reported_limits") {
			t.Errorf("%s lost valid coverage or exposed historical text", read.path)
		}
	}
	var unchanged bool
	must(pool.QueryRow(ctx, `SELECT coverage::text=$2 AND mode=$3 AND error_code=$3 FROM plume.discovery_runs WHERE id=$1`, oldID, rawSnapshot, marker).Scan(&unchanged))
	if !unchanged {
		t.Fatal("coverage read changed historical data")
	}

	call("POST", base+"/discovery/sources/"+fmt.Sprint(issued.Source.ID)+"/token", `{"revision":1}`, ownerSession, "", "https://example.invalid", 200)
	call("POST", CatalogDiscoveryClaimPath, `{}`, "", issued.Token, "", 404)
	call("POST", CatalogDiscoveryPreflightPath, `{}`, "", issued.Token, "", 404)
	t.Run("default automation and private health", func(t *testing.T) {
		const origin = "https://example.invalid"
		preview := base + "/discovery/automation/preview"
		call("POST", preview, `{"schedule":{"window":{"timeZone":"invalid","start":"22:00","end":"02:30"}}}`, ownerSession, "", origin, 400)
		call("POST", preview, `{"schedule":{"retry":"automatic","retry":"interval"}}`, ownerSession, "", origin, 400)
		call("POST", preview, `{"raw":"synthetic"}`, viewerSession, "", origin, 400)
		checked := call("POST", preview, `{"schedule":{"window":{"timeZone":"Asia/Shanghai","start":"22:00","end":"02:30"}}}`, viewerSession, "", origin, 200)
		var plan store.DiscoveryPlan
		must(json.Unmarshal(checked.Body.Bytes(), &plan))
		if !plan.WindowMayExceedFreshness || plan.IntervalMinutes != 15 || len(plan.Starts) != 5 {
			t.Fatal("preview lacks schedule")
		}
		call("POST", base+"/discovery/sources", `{"source":"denied","provider":"mysql","database":"approved","enabled":null}`, ownerSession, "", origin, 400)
		call("POST", base+"/discovery/sources", `{"source":"denied","provider":"mysql","database":"approved","intervalMinutes":0}`, ownerSession, "", origin, 400)
		call("POST", base+"/discovery/sources", `{"source":"denied","provider":"postgresql","database":"approved"}`, ownerSession, "", origin, 400)
		created := call("POST", base+"/discovery/sources", `{"source":"approved-only","provider":"mysql","database":"approved"}`, ownerSession, "", origin, 200)
		must(json.Unmarshal(created.Body.Bytes(), &issued))
		if issued.Source.System != "mysql" || !issued.Source.Enabled || issued.Source.IntervalMinutes != 15 || issued.Source.Health.State != "awaiting_agent" {
			t.Fatal("creation did not apply defaults")
		}
		pagePath := base + "/discovery/sources"
		var page struct {
			Items   []store.DiscoverySource `json:"items"`
			HasMore bool                    `json:"hasMore"`
			Next    int64                   `json:"nextAfter"`
		}
		must(json.Unmarshal(call("GET", pagePath+"?limit=1", "", viewerSession, "", "", 200).Body.Bytes(), &page))
		if !page.HasMore || len(page.Items) != 1 || page.Next != page.Items[0].ID {
			t.Fatal("missing first page cursor")
		}
		next := fmt.Sprintf("%s?limit=1&after=%d", pagePath, page.Next)
		page.Items = nil
		must(json.Unmarshal(call("GET", next, "", viewerSession, "", "", 200).Body.Bytes(), &page))
		if page.HasMore || len(page.Items) != 1 || page.Items[0].ID != issued.Source.ID {
			t.Fatal("second page incorrect")
		}
		for _, bad := range []string{"?after=-1", "?limit=0", "?limit=101", "?limit=x", "?after=0&after=0"} {
			call("GET", pagePath+bad, "", viewerSession, "", "", 400)
		}
		call("POST", pagePath, `{"source":"small","provider":"mysql","database":"bounded","scopes":["table"]}`, ownerSession, "", origin, 400)
		path := base + "/automation/status"
		call("GET", path, "", "", "", "", 401)
		call("GET", path+"?unexpected=true", "", viewerSession, "", "", 400)
		summary := call("GET", path, "", viewerSession, "", "", 200)
		var status store.AutomationStatus
		must(json.Unmarshal(summary.Body.Bytes(), &status))
		if summary.Header().Get("Cache-Control") != "no-store" || strings.Contains(summary.Body.String(), issued.Token) || strings.Contains(summary.Body.String(), "approved") || len(status.Channels) != 10 || status.Channels[0].Total != 2 {
			t.Fatal("automation summary scope mismatch")
		}
		batch := base + "/discovery/automation/batch"
		payload := fmt.Sprintf(`{"targets":[{"id":%d,"revision":1}],"changes":{"intervalMinutes":30,"retry":"interval"}}`, issued.Source.ID)
		apply := strings.Replace(payload, "{", `{"apply":true,`, 1)
		call("POST", batch, apply, viewerSession, "", origin, 403)
		call("POST", batch, apply, ownerSession, "", "", 403)
		for _, bad := range []string{
			strings.Replace(apply, `"retry":`, `"scopes":["x"],"retry":`, 1),
			strings.Replace(apply, `"retry":`, `"fileScan":"full","retry":`, 1),
			strings.Replace(apply, `"retry":`, `"Retry":"automatic","retry":`, 1),
			strings.Replace(apply, `"retry":"interval"`, `"retry":"bad"`, 1),
			strings.Replace(apply, `"intervalMinutes":30`, `"intervalMinutes":0`, 1),
		} {
			call("POST", batch, bad, ownerSession, "", origin, 400)
		}
		for _, run := range []bool{false, true} {
			body := payload
			if run {
				body = apply
			}
			v := call("POST", batch, body, ownerSession, "", origin, 200)
			var result store.DiscoveryBatchResult
			must(json.Unmarshal(v.Body.Bytes(), &result))
			if result.Applied != run || result.Changed != 1 || len(result.Items) != 1 || result.Items[0].Plan.IntervalMinutes != 30 ||
				!result.Items[0].RestartsCycle || strings.Contains(v.Body.String(), "approved") || strings.Contains(v.Body.String(), issued.Token) {
				t.Fatal("unsafe preview or apply")
			}
		}
		call("POST", batch, apply, ownerSession, "", origin, 409)
		check := call("GET", pagePath+"?limit=2", "", viewerSession, "", "", 200)
		must(json.Unmarshal(check.Body.Bytes(), &page))
		if page.Items[1].IntervalMinutes != 30 || page.Items[1].Revision != 2 || page.Items[1].Schedule.Retry != "interval" || page.Items[1].Database != "approved" {
			t.Fatal("patch altered scope or did not change policy")
		}
	})
	t.Run("transfer a legacy inventory job without returning a connection", func(t *testing.T) {
		const origin = "https://example.invalid"
		const canary = "private-label-001"
		job, e := repo.CreateManagedPostgresJob(ctx, ws.ID, owner.ID, "Legacy job", sessionHash(slug), store.ManagedPostgresInput{
			Host: canary, Port: 5432, Database: canary, User: canary, Schemas: []string{canary}, IntervalMinutes: 5, Enabled: true, EncryptedPassword: []byte(canary),
		})
		must(e)
		path := fmt.Sprintf("%s/automation/jobs/%d/customer-node", base, job.ID)
		check := func(result *httptest.ResponseRecorder) {
			if result.Header().Get("Cache-Control") != "no-store" || strings.Contains(result.Body.String(), canary) || strings.Contains(result.Body.String(), "tokenDigest") {
				t.Fatal("private transfer response")
			}
		}
		check(call("GET", base+"/automation/jobs", "", viewerSession, "", "", 200))
		check(call("POST", path, `{}`, ownerSession, "", origin, 200))
		call("POST", path, `{}`, viewerSession, "", origin, 403)
		call("POST", path, `{"password":"synthetic"}`, ownerSession, "", origin, 400)
		call("POST", path, `{"apply":true,"revision":1}`, ownerSession, "", origin, 400)
		random, e := sessionToken()
		must(e)
		request := fmt.Sprintf(`{"apply":true,"revision":1,"tokenDigest":%q}`, sessionHash(automationTokenPrefix+random))
		call("POST", path, request, ownerSession, "", "https://other.invalid", 403)
		check(call("POST", path, request, ownerSession, "", origin, 200))
		call("POST", path, request, ownerSession, "", origin, 404)
	})
	t.Log("verified actual routes, CSRF boundary, unauthenticated/viewer/foreign-workspace denial, one-time credentials, bearer-only agent input, raw-field rejection and credential rotation")
}
