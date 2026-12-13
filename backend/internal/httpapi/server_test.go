package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/managed"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPageReadCancellationIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		request := func(method, path string) context.Context {
			r, release := pageRead(httptest.NewRequestWithContext(parent, method, path, nil))
			t.Cleanup(release)
			return r.Context()
		}
		read := request("GET", "/api/v1/workspaces/local/data-flows")
		immediate := []context.Context{
			request("GET", "/api/v1/workspaces/local/data-flows/export"),
			request("GET", "/api/v1/workspaces/local/classification/publications/12/export.json"),
			request("GET", "/api/v1/workspaces/local/classification/publications/12/export.csv"),
			request("POST", "/api/v1/workspaces/local/data-flows/snapshots"),
			request("PUT", "/api/v1/workspaces/local/automation/listeners/policy"),
			request("DELETE", "/api/v1/session"),
		}
		cancel()
		synctest.Wait()
		for _, ctx := range append(immediate, request("GET", "/api/v1/session")) {
			if ctx.Err() != context.Canceled {
				t.Fatal("cancellation delayed outside an in-flight read")
			}
		}
		if read.Err() != nil {
			t.Fatal("short read cannot finish after navigation")
		}
		time.Sleep(pageReadGrace)
		synctest.Wait()
		if read.Err() != context.Canceled {
			t.Fatal("abandoned query outlived the cancellation grace period")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		r, release := pageRead(httptest.NewRequestWithContext(parent, "GET", "/api/v1/session", nil))
		defer release()
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if r.Context().Err() != context.DeadlineExceeded {
			t.Fatal("parent deadline was extended or treated as a client cancellation")
		}
	})
}

func TestStoreFailureDistinguishesClientCancellation(t *testing.T) {
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	const private = "private-query-value"
	for _, tc := range []struct {
		name              string
		err               error
		canceled, timeout bool
	}{
		{"cancel", context.Canceled, true, false},
		{"wrapped cancel", fmt.Errorf("%s: %w", private, context.Canceled), true, false},
		{"deadline", fmt.Errorf("%s: %w", private, context.DeadlineExceeded), false, true},
		{"statement canceled by database", &pgconn.PgError{Code: "57014", Message: private}, false, false},
		{"unavailable", errors.New(private), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			w := httptest.NewRecorder()
			storeFailure(w, tc.err)
			if tc.canceled {
				if logs.Len() != 0 || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "" {
					t.Fatal("client cancellation caused a response or an outage log")
				}
				return
			}
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(logs.String(), "database operation failed") ||
				!strings.Contains(logs.String(), fmt.Sprintf("timeout=%t", tc.timeout)) ||
				strings.Contains(logs.String()+w.Body.String(), private) {
				t.Fatal("store failure was lost, misclassified, or disclosed details")
			}
		})
	}
}

func TestInvalidStoreInputIsNotAnOutage(t *testing.T) {
	w := httptest.NewRecorder()
	const marker = "private-value@example.invalid"
	storeFailure(w, fmt.Errorf("%w: %s", store.ErrInvalid, marker))
	if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), marker) {
		t.Fatal("invalid input exposed the value or was reported as a service failure")
	}
}

func TestReadSelectorsRejectAmbiguousScope(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug
	for _, path := range []string{
		"/data-flows?category=one&category=two",
		"/data-flows/export?traceRef=%zz",
		"/data-flows/investigation?service=a&service=b",
		"/data-flows/compare?from=1&from=2&to=3",
		"/api-security/lifecycle?sourceId=1&sourceId=2",
		"/api-security/lifecycle/export?service=%zz",
		"/api-security/runtime/policies/history?rule=subject_repeated_access&rule=other",
		"/classification/ai/input?assetId=1&revision=1&revision=2",
		"/ai-security/decisions?kind=%zz",
		"/ai-gateway/config/export?providerId=",
		"/ai-gateway/config/export?providerId=%zz",
		"/ai-gateway/config/export?providerId=&providerId=any",
		"/ai-gateway/config/export?provider=any",
		"/ai-gateway/config/export?providerId=missing",
		"/ai-gateway/audit/export?providerId=",
		"/audit/runtime?sourceId=1&sourceId=2",
		"/audit/runtime/export?sourceId=%zz",
		"/audit/runtime/export?sourceId=",
		"/audit/runtime/export?source=1",
		"/api-security/runtime/monitor?sourceId=1&sourceId=2",
		"/api-security/runtime/monitor?sourceId=",
		"/audit/actions/export?hours=24&hours=168",
		"/runtime-evidence?sourceId=",
		"/reports/compliance/export?activity=1",
		"/reports/compliance/export?activityId=1&activityId=2",
		"/reports/compliance/export?activityId=",
		"/reports/compliance/export?activityId=%zz",
		"/discovery/sources?after=%zz",
		"/discovery/sources?offset=10",
		"/ai-security/inventory/agents?applicationId=a&applicationId=b",
		"/ai-security/inventory/agents?applicationId=",
		"/ai-security/inventory/agents?principalId=%20",
		"/catalog?sourceId=1",
		"/classification/assets?status=reviewed&status=pending",
		"/catalog?q=%00",
		"/catalog?q=%ff",
	} {
		t.Run(path, func(t *testing.T) {
			response := identityHTTPRequest(t, f.handler, "GET", base+path, "", f.cookie, "", http.StatusBadRequest)
			if response.Header().Get("Content-Disposition") != "" {
				t.Fatal("invalid filter produced a download")
			}
		})
	}
	for _, path := range []string{"/ai-gateway/config/export", "/catalog?kind=&q=", "/discovery/sources?after=0&limit=10"} {
		identityHTTPRequest(t, f.handler, "GET", base+path, "", f.cookie, "", http.StatusOK)
	}
}

func TestRequestCancellationDuringSessionLookup(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	for _, path := range []string{"/api/v1/session", "/api/v1/workspaces/" + f.ws.Slug + "/data-flows"} {
		ctx, cancel := context.WithCancel(t.Context())
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		r.AddCookie(f.cookie)
		w := httptest.NewRecorder()
		cancel()
		f.handler.ServeHTTP(w, r)
		if logs.Len() != 0 || w.Body.Len() != 0 || w.Code >= 400 {
			t.Fatal("cancellation during authentication reported an outage")
		}
	}
	identityHTTPRequest(t, f.handler, "GET", "/api/v1/session", "", f.cookie, "", http.StatusOK)
}

func TestSessionWorkspaceUsesCurrentMembership(t *testing.T) {
	f, other := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	path := "/api/v1/workspaces/" + other.ws.Slug + "/assets"
	call := func(method string, want int) {
		t.Helper()
		identityHTTPRequest(t, f.handler, method, path, "{}", f.cookie, "", want)
	}
	membership := func(sql string) {
		t.Helper()
		cmd, err := f.pool.Exec(t.Context(), sql, other.ws.ID, f.owner.ID)
		if err != nil || cmd.RowsAffected() != 1 {
			t.Fatal("could not change fixture membership", err)
		}
	}
	call("GET", 404)
	membership(`INSERT INTO plume.memberships(workspace_id,user_id,role) VALUES($1,$2,'operator')`)
	call("GET", 200)
	// An empty asset is invalid, but only an editor reaches input validation.
	call("POST", 400)
	membership(`UPDATE plume.memberships SET role='viewer' WHERE workspace_id=$1 AND user_id=$2`)
	call("POST", 403)
	membership(`DELETE FROM plume.memberships WHERE workspace_id=$1 AND user_id=$2`)
	call("GET", 404)
	path = "/api/v1/workspaces/" + f.ws.Slug + "/assets"
	call("GET", 200)
	identityHTTPRequest(t, f.handler, "DELETE", "/api/v1/session", "", f.cookie, "", 204)
	call("GET", 401)
	if _, err := f.pool.Exec(t.Context(), "UPDATE plume.sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1", sessionHash(f.viewerCookie.Value)); err != nil {
		t.Fatal(err)
	}
	identityHTTPRequest(t, f.handler, "GET", path, "", f.viewerCookie, "", 401)
}

func TestManifestValidation(t *testing.T) {
	base := manifest{Version: 2, Provider: "postgresql", Source: "CRM", BatchID: strings.Repeat("1", 32), Assets: []store.CollectedAsset{
		{SourceRef: "asset-" + strings.Repeat("b", 32), Name: "asset-" + strings.Repeat("b", 32)}, {SourceRef: "asset-" + strings.Repeat("a", 32), Name: "asset-" + strings.Repeat("a", 32)},
	}}
	first, ok := base.digest()
	if !ok {
		t.Fatal("valid snapshot rejected")
	}
	base.Assets[0], base.Assets[1] = base.Assets[1], base.Assets[0]
	if reordered, ok := base.digest(); !ok || first != reordered {
		t.Fatal("identical snapshot with reordered rows has a different digest")
	}
	base.Assets = append(base.Assets, base.Assets[0])
	if _, ok := base.digest(); ok {
		t.Fatal("duplicate asset reference accepted")
	}
	base.Assets = nil
	if _, ok := base.digest(); ok {
		t.Fatal("missing asset array accepted")
	}
	base.Assets = []store.CollectedAsset{}
	if _, ok := base.digest(); !ok {
		t.Fatal("empty snapshot rejected")
	}
}

func TestUnauthenticatedAndCrossOrigin(t *testing.T) {
	handler := New(nil, "https://example.invalid", true)
	for _, tc := range []struct {
		method string
		origin string
		path   string
		want   int
	}{
		{"GET", "", "/api/v1/session", 401},
		{"POST", "https://other.invalid", "/api/v1/session", 403},
		{"DELETE", "", "/api/v1/session", 403},
		{"POST", "https://example.invalid", "/api/v1/workspaces/demo/imports", 401},
		{"POST", "", "/api/v1/internal/ai-gateway/cache/get", 410},
		{"POST", "", "/api/v1/internal/ai-gateway/cache/put", 410},
		{"PUT", "", "/api/v1/internal/ai-gateway/cache/get", 403},
		{"POST", "", "/api/v1/internal/ai-gateway/cache/unknown", 403},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Origin", tc.origin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s returned %d, expected %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}
}

func TestPostgreSQLWorkflow(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("set PLUME_STORE_TEST_DSN to a disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("could not configure test database")
	}
	t.Cleanup(pool.Close)
	repo := store.New(pool)
	if err := repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprint(time.Now().UnixNano())
	owner, other, reviewer := "web-owner-"+suffix, "web-other-"+suffix, "web-reviewer-"+suffix
	a, b := "web-a-"+suffix, "web-b-"+suffix
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, "DELETE FROM plume.workspaces WHERE slug = ANY($1)", []string{a, b}); err != nil {
			t.Error(err)
		}
		if _, err := pool.Exec(ctx, "DELETE FROM plume.users WHERE username = ANY($1)", []string{owner, other, reviewer}); err != nil {
			t.Error(err)
		}
	})
	password := "test-only-passphrase"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Bootstrap(ctx, owner, hash, a, "A"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Bootstrap(ctx, other, hash, b, "B"); err != nil {
		t.Fatal(err)
	}
	const origin = "https://example.invalid"
	manager, err := managed.New(repo, strings.Repeat("01", 32), "managed.example", false)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewWithManaged(repo, origin, true, manager)
	do := func(method, path, body string, cookie *http.Cookie, expected int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, expected, w.Body)
		}
		return w
	}
	session := "/api/v1/session"
	do("POST", session, fmt.Sprintf(`{"username":%q,"password":"bad"}`, owner), nil, 401)
	login := do("POST", session, fmt.Sprintf(`{"username":%q,"password":%q}`, owner, password), nil, 204)
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly ||
		cookies[0].Name != "__Host-scarlet-session" || cookies[0].Path != "/" {
		t.Fatal("invalid session cookie")
	}
	cookie := cookies[0]
	do("GET", session, "", cookie, 200)
	otherWorkspace := "/api/v1/workspaces/" + b
	do("GET", otherWorkspace+"/assets", "", cookie, 404)
	do("POST", otherWorkspace+"/imports", "{}", cookie, 404)

	workspace := "/api/v1/workspaces/" + a
	importPath := workspace + "/imports"
	ref := "asset-" + strings.Repeat("1", 32)
	first := fmt.Sprintf(`{"version":2,"provider":"postgresql","source":"source-%032x","batchId":"%032x","assets":[{"sourceRef":%q,"name":%q}]}`, 1, 1, ref, ref)
	firstResult := do("POST", importPath, first, cookie, 200)
	retry := do("POST", importPath, first, cookie, 200)
	var original, replayed store.ImportRun
	if json.Unmarshal(firstResult.Body.Bytes(), &original) != nil ||
		json.Unmarshal(retry.Body.Bytes(), &replayed) != nil ||
		original.Replayed || !replayed.Replayed {
		t.Fatal("responses did not distinguish a replay")
	}
	original.Replayed = true
	if original != replayed {
		t.Fatal("same batch did not replay the original result")
	}
	do("POST", importPath, strings.ReplaceAll(first, ref, "asset-"+strings.Repeat("2", 32)), cookie, 409)
	do("POST", importPath, `{"version":1,"provider":"postgresql","source":"CRM","batchId":"new","assets":[{"sourceRef":"public.orders","name":"orders","sample":"raw"}]}`, cookie, 400)

	rec := do("GET", workspace+"/assets", "", cookie, 200)
	var page struct{ Items []store.Asset }
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil ||
		len(page.Items) != 1 || page.Items[0].SourceRef != ref {
		t.Fatalf("unexpected asset page: %s", rec.Body)
	}
	if err := repo.ProvisionReviewer(ctx, a, reviewer, hash); err != nil {
		t.Fatal(err)
	}
	if err := repo.ProvisionReviewer(ctx, a, owner, hash); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("reviewer provision unexpectedly accepted the workspace owner: %v", err)
	}
	reviewerLogin := do("POST", session, fmt.Sprintf(`{"username":%q,"password":%q}`, reviewer, password), nil, 204)
	reviewerCookie := reviewerLogin.Result().Cookies()[0]
	checks := workspace + "/checks"
	target := strings.Repeat("a", 64)
	makeCheck := fmt.Sprintf(`{"assetId":%d,"requirementCode":"G03","ownerTeam":"QA","note":"指定直接协作者","feishuTargetDigest":%q}`, page.Items[0].ID, target)
	do("GET", workspace+"/requirements", "", cookie, 200)
	do("POST", checks, makeCheck, reviewerCookie, 403)
	created := do("POST", checks, makeCheck, cookie, 201)
	var check store.Check
	if err := json.Unmarshal(created.Body.Bytes(), &check); err != nil || check.ID < 1 {
		t.Fatalf("check was not created: %s", created.Body)
	}
	path := fmt.Sprintf("%s/%d", checks, check.ID)
	do("GET", fmt.Sprintf("%s/checks/%d/export", otherWorkspace, check.ID), "", cookie, 404)
	do("POST", path+"/submit", "{}", cookie, 409)

	snapshot := func(target string, present bool, observedAt time.Time) string {
		permission := ""
		if present {
			permission = "edit"
		}
		return fmt.Sprintf(`{"version":1,"targetDigest":%q,"observedAt":%q,"present":%t,"permission":%q}`,
			target, observedAt.UTC().Format(time.RFC3339Nano), present, permission)
	}
	readDetail := func() store.CheckDetail {
		t.Helper()
		reply := do("GET", path, "", reviewerCookie, 200)
		var detail store.CheckDetail
		if err := json.Unmarshal(reply.Body.Bytes(), &detail); err != nil {
			t.Fatal(err)
		}
		return detail
	}
	// Evidence ordering is authoritative in PostgreSQL; a host clock can be
	// slightly behind the persisted remediation timestamp under -race.
	observedNow := func() time.Time {
		t.Helper()
		var at time.Time
		if e := pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&at); e != nil {
			t.Fatal(e)
		}
		return at.UTC()
	}
	baseline := snapshot(target, true, observedNow())
	do("POST", path+"/feishu", snapshot(strings.Repeat("b", 64), true, time.Now()), cookie, 400)
	do("POST", path+"/feishu", snapshot(target, true, time.Now().Add(time.Second)), cookie, 400)
	do("POST", path+"/feishu", baseline, cookie, 204)
	do("POST", path+"/feishu", baseline, cookie, 409)
	do("POST", path+"/submit", "{}", cookie, 204)
	detail := readDetail()
	if !detail.CanReview || detail.CanVerify || detail.ReviewRevision < 1 {
		t.Fatalf("unexpected permissions for a still-present grant: %+v", detail)
	}
	review := func(revision int64, decision string) string {
		return fmt.Sprintf(`{"reviewRevision":%d,"decision":%q,"note":"核对测试协作者的直接权限"}`, revision, decision)
	}
	firstRevision := detail.ReviewRevision
	do("POST", path+"/review", review(firstRevision, "changes"), cookie, 403)
	do("POST", path+"/review", review(firstRevision, "verified"), reviewerCookie, 409)
	do("POST", path+"/review", review(firstRevision, "changes"), reviewerCookie, 204)
	do("POST", path+"/submit", "{}", cookie, 409)
	remediation := fmt.Sprintf(`{"kind":"remediation","observedAt":%q}`,
		observedNow().Format(time.RFC3339Nano))
	do("POST", path+"/evidence/results", remediation, cookie, 204)
	do("POST", path+"/feishu", snapshot(target, false, observedNow()), cookie, 204)
	do("POST", path+"/submit", "{}", cookie, 204)
	detail = readDetail()
	if !detail.CanReview || !detail.CanVerify || detail.ReviewRevision <= firstRevision {
		t.Fatalf("unexpected permissions for an absent grant: %+v", detail)
	}
	do("POST", path+"/review", review(firstRevision, "verified"), reviewerCookie, 409)
	do("POST", path+"/review", review(detail.ReviewRevision, "verified"), reviewerCookie, 204)
	detail = readDetail()
	if detail.Status != "verified" || len(detail.Evidence) != 3 {
		t.Fatalf("unexpected verified check: %+v", detail)
	}
	export := do("GET", path+"/export", "", reviewerCookie, 200)
	if !strings.Contains(export.Header().Get("Content-Disposition"), "attachment") ||
		!strings.Contains(export.Body.String(), `"memberPresent":false`) ||
		!strings.Contains(export.Body.String(), `"action":"verified"`) {
		t.Fatalf("invalid audit export: %s", export.Body)
	}
	activities := workspace + "/activities"
	for _, scenario := range []struct {
		kind        string
		rule        string
		templateKey string
	}{
		{"sharing", "T01", "sharing-baseline"},
		{"cross_border", "T03", "cross-border-baseline"},
		{"ai", "X01", "ai-use-baseline"},
	} {
		input := fmt.Sprintf(`{"assetId":%d,"name":%q,"kind":%q,"purpose":"核验处理边界","recipient":"测试接收方","region":"测试地域","retentionPolicy":"按审批期限"}`,
			page.Items[0].ID, scenario.kind, scenario.kind)
		do("POST", activities, input, reviewerCookie, 403)
		createdActivity := do("POST", activities, input, cookie, 201)
		var activity store.Activity
		if err := json.Unmarshal(createdActivity.Body.Bytes(), &activity); err != nil || activity.ID < 1 {
			t.Fatalf("activity was not created: %s", createdActivity.Body)
		}
		do("GET", fmt.Sprintf("%s/%d", activities, activity.ID), "", reviewerCookie, 200)
		do("GET", fmt.Sprintf("%s/activities/%d", otherWorkspace, activity.ID), "", cookie, 404)
		templateResponse := do("GET", workspace+"/templates?kind="+scenario.kind, "", reviewerCookie, 200)
		var library struct{ Items []store.Template }
		if err := json.Unmarshal(templateResponse.Body.Bytes(), &library); err != nil {
			t.Fatalf("invalid template list: %s", templateResponse.Body)
		}
		var template store.Template
		for _, candidate := range library.Items {
			if candidate.Key == scenario.templateKey && candidate.BuiltIn {
				template = candidate
				break
			}
		}
		if template.ID == 0 || len(template.Items) < 3 {
			t.Fatalf("expected builtin scenario template: %s", templateResponse.Body)
		}
		item := template.Items[0]
		reply := do("POST", checks, fmt.Sprintf(`{"assetId":%d,"activityId":%d,"requirementCode":%q,"ownerTeam":"QA","note":"核对证据引用","templateRevisionId":%d,"templateItemKey":%q}`,
			activity.AssetID, activity.ID, scenario.rule, template.ID, item.Key), cookie, 201)
		var linked store.Check
		if err := json.Unmarshal(reply.Body.Bytes(), &linked); err != nil || linked.Activity == nil || linked.Activity.ID != activity.ID ||
			linked.Template == nil || linked.Template.RevisionID != template.ID || linked.Template.Item != item {
			t.Fatalf("activity link was not returned: %s", reply.Body)
		}
		result := do("GET", fmt.Sprintf("%s?activityId=%d&status=draft", checks, activity.ID), "", reviewerCookie, 200)
		var scoped struct{ Items []store.Check }
		if err := json.Unmarshal(result.Body.Bytes(), &scoped); err != nil || len(scoped.Items) != 1 || scoped.Items[0].ID != linked.ID {
			t.Fatalf("unexpected linked check list: %s", result.Body)
		}
		download := do("GET", fmt.Sprintf("%s/%d/export", checks, linked.ID), "", reviewerCookie, 200)
		var exported struct{ Activity store.Activity }
		if err := json.Unmarshal(download.Body.Bytes(), &exported); err != nil ||
			exported.Activity.ID != activity.ID || exported.Activity.Kind != activity.Kind || exported.Activity.Recipient != "" {
			t.Fatalf("activity reference or result boundary was lost in export: %s", download.Body)
		}
	}
	const customTemplate = `{"key":"workspace-ai","title":"工作区 AI 模板","kind":"ai","items":[{"key":"policy","title":"模型网关策略","requirementCode":"G03","applicability":"存在模型网关","evidenceRequirements":"策略版本和测试编号","acceptanceCriteria":"受限请求被拒绝"}]}`
	do("POST", workspace+"/templates", customTemplate, reviewerCookie, 403)
	published := do("POST", workspace+"/templates", customTemplate, cookie, 201)
	var version store.Template
	if err := json.Unmarshal(published.Body.Bytes(), &version); err != nil || version.Version != 1 || version.BuiltIn {
		t.Fatalf("custom template publication failed: %s", published.Body)
	}
	do("GET", fmt.Sprintf("%s/templates/%d", workspace, version.ID), "", reviewerCookie, 200)
	do("POST", workspace+"/templates", customTemplate, cookie, 409)
	do("GET", activities+"?kind=invalid", "", cookie, 400)
	do("GET", checks+"?activityId=-1", "", cookie, 400)
	jobs := workspace + "/automation/jobs"
	const jobInput = `{"provider":"postgresql","source":"定时目录"}`
	do("POST", jobs, jobInput, reviewerCookie, 403)
	jobResponse := do("POST", jobs, jobInput, cookie, 201)
	var createdJob struct {
		Job   store.AutomationJob
		Token string
	}
	if err := json.Unmarshal(jobResponse.Body.Bytes(), &createdJob); err != nil ||
		createdJob.Job.ID == 0 || !strings.HasPrefix(createdJob.Token, "spl_") {
		t.Fatal("could not create a scoped automation job")
	}
	observedAt := time.Now().UTC().Format(time.RFC3339Nano)
	delivery := fmt.Sprintf(`{"runId":"11111111111111111111111111111111","provider":"postgresql","observedAt":%q,"assets":{"version":2,"provider":"postgresql","source":"定时目录","batchId":"11111111111111111111111111111111","assets":[{"name":"asset-22222222222222222222222222222222","sourceRef":"asset-22222222222222222222222222222222"}]}}`, observedAt)
	send := func(token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("POST", automationRunPath, strings.NewReader(delivery))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("automation run got HTTP %d, want %d: %s", w.Code, status, w.Body)
		}
		return w
	}
	send("", 401)
	run := send(createdJob.Token, 200)
	replay := send(createdJob.Token, 200)
	if !strings.Contains(run.Body.String(), `"createdCount":1`) ||
		!strings.Contains(replay.Body.String(), `"replayed":true`) {
		t.Fatal("automatic asset delivery did not import once")
	}
	list := do("GET", jobs, "", reviewerCookie, 200)
	if strings.Contains(list.Body.String(), createdJob.Token) {
		t.Fatal("list disclosed the automation credential")
	}
	jobPath := fmt.Sprintf("%s/%d", jobs, createdJob.Job.ID)
	do("GET", jobPath+"/runs", "", reviewerCookie, 200)
	do("DELETE", jobPath, "", cookie, 204)
	send(createdJob.Token, 401)
	managedPath := workspace + "/automation/managed"
	const managedInput = `{"source":"PostgreSQL managed fixture","host":"managed.example","port":5432,"database":"inventory","user":"metadata_reader","password":"fixture-only-password","schemas":["inventory"],"intervalMinutes":5,"enabled":false}`
	do("POST", managedPath+"/jobs", managedInput, reviewerCookie, 403)
	do("POST", managedPath+"/jobs", strings.ReplaceAll(managedInput, "managed.example", "unapproved.example"), cookie, 400)
	jobRecord := do("POST", managedPath+"/jobs", managedInput, cookie, 201)
	var configured store.AutomationJob
	if err := json.Unmarshal(jobRecord.Body.Bytes(), &configured); err != nil || configured.Managed == nil ||
		configured.Managed.IntervalMinutes != 5 || strings.Contains(jobRecord.Body.String(), "fixture-only-password") {
		t.Fatal("managed task did not save a safe configuration")
	}
	queuedPath := fmt.Sprintf("%s/jobs/%d/run", managedPath, configured.ID)
	do("POST", queuedPath, "", reviewerCookie, 403)
	queued := do("POST", queuedPath, "", cookie, 202)
	if !strings.Contains(queued.Body.String(), `"queued":true`) {
		t.Fatal("managed task did not acknowledge a queued run")
	}
	if _, err := pool.Exec(ctx, `UPDATE plume.memberships AS m SET role = 'viewer'
		FROM plume.workspaces AS w WHERE m.workspace_id = w.id AND w.slug = $1`, a); err != nil {
		t.Fatal(err)
	}
	do("GET", workspace+"/integrations", "", cookie, 200)
	do("POST", importPath, first, cookie, 403)
	do("POST", workspace+"/assets", `{"name":"record","system":"CRM","ownerTeam":""}`, cookie, 403)
	do("DELETE", session, "", cookie, 204)
	do("GET", session, "", cookie, 401)
}
