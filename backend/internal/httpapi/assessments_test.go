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

func TestAssessmentHTTPWorkspaceAndWorkflowBoundaries(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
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
	slug := fmt.Sprintf("assessment-http-%d", time.Now().UnixNano())
	must(repo.Bootstrap(ctx, slug, "unused", slug, "Assessments HTTP"))
	must(repo.ProvisionReviewer(ctx, slug, slug+"-reviewer", "unused"))
	owner, err := repo.FindUser(ctx, slug)
	must(err)
	reviewer, err := repo.FindUser(ctx, slug+"-reviewer")
	must(err)
	ws, err := repo.Membership(ctx, owner.ID, slug)
	must(err)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(c, `DELETE FROM plume.workspaces WHERE id=$1`, ws.ID)
		_, _ = pool.Exec(c, `DELETE FROM plume.users WHERE username=ANY($1)`, []string{slug, slug + "-reviewer"})
	})
	session := func(id int64) string {
		t.Helper()
		token, e := sessionToken()
		must(e)
		must(repo.CreateSession(ctx, id, sessionHash(token), time.Now().Add(time.Hour)))
		return token
	}
	ownerSession, reviewSession := session(owner.ID), session(reviewer.ID)
	handler := New(repo, "https://console.invalid", true)
	base := "/api/v1/workspaces/" + slug + "/assessments"
	call := func(method, path string, body any, cookie, origin string, status int) *httptest.ResponseRecorder {
		t.Helper()
		data, e := json.Marshal(body)
		must(e)
		r := httptest.NewRequest(method, path, strings.NewReader(string(data)))
		r.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-scarlet-session", Value: cookie})
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got%d want%d %.400s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	call("GET", base, nil, "", "", 401)
	call("POST", base, map[string]any{}, ownerSession, "https://untrusted.invalid", 403)
	call("POST", base, map[string]any{}, reviewSession, "https://console.invalid", 400)
	call("GET", "/api/v1/workspaces/unknown-workspace/assessments", nil, ownerSession, "", 404)
	var templates struct {
		Items []store.AssessmentTemplate `json:"items"`
	}
	must(json.Unmarshal(call("GET", base+"/templates", nil, reviewSession, "", 200).Body.Bytes(), &templates))
	if len(templates.Items) != 4 {
		t.Fatal("builtin templates unavailable over HTTP")
	}
	var pia store.AssessmentTemplate
	for _, v := range templates.Items {
		if v.Kind == "pia" {
			pia = v
		}
	}
	custom := pia.Questions[0]
	custom.Key, custom.Title, custom.Options = "local-question", "Local question", []string{"present", "none"}
	def := store.AssessmentTemplateInput{Key: "local-pia", Title: "Local assessment", Kind: "pia", BaseRevisionID: pia.RevisionID, Questions: append(append([]store.AssessmentQuestion{}, pia.Questions...), custom)}
	templatesPath := base + "/templates"
	const origin = "https://console.invalid"
	call("POST", templatesPath, def, reviewSession, origin, 403)
	inherited := def
	inherited.Key = "inherited-pia"
	inherited.Questions = nil
	baseCopy := contractDecode[store.AssessmentTemplate](t, call("POST", templatesPath, inherited, ownerSession, origin, 201))
	if len(baseCopy.Questions) != len(pia.Questions) || len(baseCopy.Questions) == 0 {
		t.Fatal("base questions not inherited")
	}
	badTemplate := def
	badTemplate.Key = ""
	call("POST", templatesPath, badTemplate, ownerSession, origin, 400)
	draft := contractDecode[store.AssessmentTemplate](t, call("POST", templatesPath, def, ownerSession, origin, 201))
	def.Revision = draft.Revision
	dpath := fmt.Sprintf("%s/%d", templatesPath, draft.ID)
	def.Title = "Revised assessment"
	call("PUT", dpath+"/draft", def, reviewSession, origin, 403)
	changed := contractDecode[store.AssessmentTemplate](t, call("PUT", dpath+"/draft", def, ownerSession, origin, 200))
	call("PUT", dpath+"/draft", def, ownerSession, origin, 409)
	publish := map[string]int64{"revision": changed.Revision}
	call("POST", dpath+"/publish", publish, reviewSession, origin, 403)
	call("POST", dpath+"/publish", map[string]int64{"revision": draft.Revision}, ownerSession, origin, 409)
	published := contractDecode[store.AssessmentTemplate](t, call("POST", dpath+"/publish", publish, ownerSession, origin, 201))
	disable := fmt.Sprintf("%s/%d/disable", templatesPath, published.ID)
	call("POST", disable, nil, reviewSession, origin, 403)
	call("POST", templatesPath+"/0/disable", nil, ownerSession, origin, 404)
	call("POST", disable, nil, ownerSession, origin, 200)
	asset, err := repo.CreateAsset(ctx, ws.ID, "Dataset", "sample", "Data")
	must(err)
	activity, err := repo.CreateActivity(ctx, ws.ID, owner.ID, store.ActivityInput{AssetID: asset.ID, Name: "Approved synthetic activity", Kind: "internal", Purpose: "Test effects"})
	must(err)
	input := store.AssessmentInput{ActivityID: activity.ID, TemplateRevisionID: pia.ID, DueAt: time.Now().Add(time.Hour), RefreshMinutes: 5}
	call("POST", base, input, reviewSession, "https://console.invalid", 403)
	badTitle := input
	badTitle.Title = "<script>alert(1)</script>"
	call("POST", base, badTitle, ownerSession, "https://console.invalid", 400)
	var created store.AssessmentDetail
	must(json.Unmarshal(call("POST", base, input, ownerSession, "https://console.invalid", 201).Body.Bytes(), &created))
	detailPath := fmt.Sprintf("%s/%d", base, created.ID)
	answers := store.AssessmentAnswersInput{Revision: created.Revision, Answers: []store.AssessmentAnswer{{Key: "applicable", Value: "yes"}}}
	call("PUT", detailPath+"/answers", answers, reviewSession, origin, 403)
	saved := contractDecode[store.AssessmentDetail](t, call("PUT", detailPath+"/answers", answers, ownerSession, origin, 200))
	call("PUT", detailPath+"/answers", answers, ownerSession, origin, 409)
	refreshPolicy := store.AssessmentRefreshPolicy{Revision: saved.Revision, RefreshMinutes: 30, RefreshMode: "automatic"}
	call("PUT", detailPath+"/refresh-policy", refreshPolicy, reviewSession, origin, 403)
	created = contractDecode[store.AssessmentDetail](t, call("PUT", detailPath+"/refresh-policy", refreshPolicy, ownerSession, origin, 200))
	if created.Revision <= saved.Revision || created.RefreshMinutes != 30 || len(created.Events) == 0 || created.Events[0].Action != "refresh_policy_changed" {
		t.Fatal("policy not audited")
	}
	call("PUT", detailPath+"/refresh-policy", refreshPolicy, ownerSession, origin, 409)
	const legacyText = "historical-assessment-private@example.invalid"
	_, err = pool.Exec(ctx, `UPDATE plume.assessments SET title=$2,review_note=$2 WHERE id=$1`, created.ID, legacyText)
	must(err)
	_, err = pool.Exec(ctx, `UPDATE plume.assessment_events SET note=$2 WHERE assessment_id=$1`, created.ID, legacyText)
	must(err)
	for _, path := range []string{base, detailPath, detailPath + "/export?format=json", detailPath + "/export?format=html"} {
		body := call("GET", path, nil, reviewSession, "", 200).Body.String()
		if strings.Contains(body, legacyText) || !strings.Contains(body, pia.Title) {
			t.Errorf("historical text escaped or built-in label lost at %s", path)
		}
	}

	call("GET", base+"/0", nil, ownerSession, "", 404)
	call("GET", base+"?kind=not-a-kind", nil, ownerSession, "", 400)
	call("PUT", detailPath+"/answers", store.AssessmentAnswersInput{Revision: created.Revision, Answers: []store.AssessmentAnswer{{Key: "purpose", Value: "bad", Number: new(float64)}}}, ownerSession, "https://console.invalid", 400)
	for _, answer := range []store.AssessmentAnswer{
		{Key: "purpose", Value: "private-identity@example.invalid"}, {Key: "applicable", Value: "yes", Note: "private-identity@example.invalid"},
	} {
		w := call("PUT", detailPath+"/answers", store.AssessmentAnswersInput{Revision: created.Revision, Answers: []store.AssessmentAnswer{answer}}, ownerSession, "https://console.invalid", 400)
		if strings.Contains(w.Body.String(), "private-identity") {
			t.Fatal("validation error echoed submitted source")
		}
	}
	call("POST", detailPath+"/review", store.AssessmentReviewInput{Revision: created.Revision, Action: "submit", Note: "private-identity@example.invalid"}, ownerSession, "https://console.invalid", 400)
	html := call("GET", detailPath+"/export?format=html", nil, ownerSession, "", 200)
	if strings.Contains(html.Body.String(), "<script>alert(1)</script>") || strings.Contains(html.Body.String(), "&lt;script&gt;") {
		t.Fatal("assessment exported a caller-supplied title")
	}
	call("GET", detailPath+"/export?format=csv", nil, ownerSession, "", 400)
	var report store.AssessmentDetail
	must(json.Unmarshal(call("GET", detailPath+"/export?format=json", nil, reviewSession, "", 200).Body.Bytes(), &report))
	if report.Template.ID != pia.ID || len(report.Gaps) == 0 || report.CanEdit || report.CanApprove {
		t.Fatal("export missing adopted clauses/gaps or exposes edit state")
	}
	var submitted store.AssessmentDetail
	must(json.Unmarshal(call("POST", detailPath+"/review", store.AssessmentReviewInput{Revision: created.Revision, Action: "submit"}, ownerSession, "https://console.invalid", 200).Body.Bytes(), &submitted))
	// Frozen legacy bytes stay intact when either export format is requested.
	var frozen string
	must(pool.QueryRow(ctx, `UPDATE plume.assessments SET frozen_report=frozen_report || jsonb_build_object(
		'basis',$2::text,'automaticApplicability',jsonb_build_object('reason',$2::text),
		'facts',jsonb_build_array(jsonb_build_object('key',$2::text,'state','known','value',$2::text)))
		WHERE id=$1 RETURNING frozen_report::text`, created.ID, legacyText).Scan(&frozen))
	for _, format := range []string{"json", "html"} {
		body := call("GET", detailPath+"/export?format="+format, nil, reviewSession, "", 200).Body.String()
		if strings.Contains(body, legacyText) || !strings.Contains(body, pia.Title) {
			t.Errorf("frozen export exposed historical text or lost its template (%s)", format)
		}
	}
	var stored string
	must(pool.QueryRow(ctx, `SELECT frozen_report::text FROM plume.assessments WHERE id=$1`, created.ID).Scan(&stored))
	if stored != frozen {
		t.Fatal("read changed frozen assessment")
	}

	call("POST", detailPath+"/review", store.AssessmentReviewInput{Revision: submitted.Revision, Action: "approve", Note: "evidence_reviewed"}, ownerSession, "https://console.invalid", 403)
	call("POST", detailPath+"/review", store.AssessmentReviewInput{Revision: submitted.Revision, Action: "approve", Note: "evidence_reviewed"}, reviewSession, "https://console.invalid", 409)
	call("POST", detailPath+"/review", store.AssessmentReviewInput{Revision: submitted.Revision, Action: "return", Note: "evidence_reviewed"}, reviewSession, "https://console.invalid", 200)
	call("POST", detailPath+"/refresh", map[string]any{}, reviewSession, "https://console.invalid", 403)
	call("POST", detailPath+"/refresh", map[string]any{}, ownerSession, "https://console.invalid", 200)
	activityPath := fmt.Sprintf("/api/v1/workspaces/%s/activities/%d", slug, activity.ID)
	update := store.ActivityUpdateInput{ActivityInput: activity.ActivityInput, Revision: activity.Revision}
	call("PUT", activityPath, update, reviewSession, "https://console.invalid", 403)
	call("PUT", activityPath, update, ownerSession, "https://untrusted.invalid", 403)
	call("PUT", activityPath, update, ownerSession, "https://console.invalid", 200)
	var noHistory struct {
		Items []store.ActivityChange `json:"items"`
	}
	must(json.Unmarshal(call("GET", activityPath+"/history", nil, ownerSession, "", 200).Body.Bytes(), &noHistory))
	if len(noHistory.Items) != 0 {
		t.Fatal("no-op HTTP save wrote history")
	}
	update.Purpose = "Changed through authorized HTTP"
	var updated store.Activity
	must(json.Unmarshal(call("PUT", activityPath, update, ownerSession, "https://console.invalid", 200).Body.Bytes(), &updated))
	if updated.Revision != activity.Revision+1 {
		t.Fatal("missing optimistic activity revision")
	}
	call("PUT", activityPath, update, ownerSession, "https://console.invalid", 409)
	history := call("GET", activityPath+"/history/export", nil, reviewSession, "", 200)
	var exported struct {
		Items []store.ActivityChange `json:"items"`
	}
	must(json.Unmarshal(history.Body.Bytes(), &exported))
	if strings.Contains(history.Body.String(), update.Purpose) || updated.Purpose == "" ||
		len(exported.Items) != 1 || exported.Items[0].After.Purpose != updated.Purpose ||
		exported.Items[0].Before.Purpose != activity.Purpose || updated.Purpose == activity.Purpose ||
		!strings.Contains(history.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("change export exposed the purpose or lost its before/after references")
	}
	call("GET", activityPath+"/history?limit=101", nil, ownerSession, "", 400)
	var stale store.AssessmentDetail
	must(json.Unmarshal(call("GET", detailPath, nil, ownerSession, "", 200).Body.Bytes(), &stale))
	if !stale.Stale || !stale.ReassessmentPending {
		t.Fatal("HTTP change did not create reassessment task")
	}

	// Full report snapshots can be large or use earlier schemas. Listing
	// summaries must not deserialize them or force a 100-record cutoff.
	_, err = pool.Exec(ctx, `INSERT INTO plume.assessments (
		workspace_id,activity_id,template_revision_id,creator_id,kind,title,
		activity_snapshot,activity_digest,facts_digest,due_at)
		SELECT workspace_id,activity_id,template_revision_id,creator_id,kind,title,
		       activity_snapshot,activity_digest,facts_digest,due_at
		FROM plume.assessments CROSS JOIN generate_series(1,102) WHERE id=$1`, created.ID)
	must(err)
	type page struct {
		Items      []store.Assessment `json:"items"`
		NextCursor *int64             `json:"nextCursor"`
		Limit      int                `json:"limit"`
	}
	readPage := func(query string) page {
		var result page
		must(json.Unmarshal(call("GET", base+query, nil, reviewSession, "", 200).Body.Bytes(), &result))
		return result
	}
	foreignSlug := slug + "-pagination-foreign"
	var foreignWS int64
	must(pool.QueryRow(ctx, `INSERT INTO plume.workspaces(slug,name) VALUES($1,'Synthetic foreign workspace') RETURNING id`, foreignSlug).Scan(&foreignWS))
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, e := pool.Exec(c, `DELETE FROM plume.workspaces WHERE id=$1`, foreignWS)
		if e != nil {
			t.Error(e)
		}
	})
	foreignAsset, err := repo.CreateAsset(ctx, foreignWS, "Synthetic foreign asset", "fixture", "QA")
	must(err)
	call("GET", fmt.Sprintf("%s?assetId=%d&limit=1", base, foreignAsset.ID), nil, ownerSession, "", 404)
	call("GET", "/api/v1/workspaces/"+foreignSlug+"/assessments?limit=1", nil, ownerSession, "", 404)
	scope := fmt.Sprintf("?activityId=%d&assetId=%d&kind=pia&status=draft", activity.ID, asset.ID)
	first := readPage(scope)
	if len(first.Items) != 100 || first.Limit != 100 || first.NextCursor == nil || *first.NextCursor != first.Items[99].ID {
		t.Fatal("first 100 assessment summaries did not provide a continuation")
	}
	last := readPage(fmt.Sprintf("%s&before=%d&limit=2", scope, *first.NextCursor))
	if len(last.Items) != 2 || last.Limit != 2 || last.NextCursor != nil || last.Items[0].ID >= *first.NextCursor || last.Items[1].ID >= last.Items[0].ID {
		t.Fatal("assessment summaries did not finish the filtered result set in order")
	}
	empty := readPage(fmt.Sprintf("%s&before=%d", scope, last.Items[1].ID))
	if len(empty.Items) != 0 || empty.NextCursor != nil {
		t.Fatal("exhausted assessment cursor restarted the list")
	}
	// A valid JSON document from an older snapshot shape cannot poison the ledger.
	_, err = pool.Exec(ctx, `UPDATE plume.assessments SET activity_snapshot='[]'::jsonb WHERE id=$1`, first.Items[0].ID)
	must(err)
	summary := readPage(scope + "&limit=1")
	if len(summary.Items) != 1 || summary.Items[0].ID != first.Items[0].ID {
		t.Fatal("summary list depended on the internal shape of the activity snapshot")
	}
	for _, query := range []string{"?before=0", "?before=-1", "?before=1&before=2", "?limit=0", "?limit=101", "?limit=invalid", "?limit=1&limit=2", "?activityId=&activityId=1", "?status=draft&status=approved"} {
		call("GET", base+query, nil, ownerSession, "", 400)
	}

}
