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
	"github.com/hjh006/scarlet-plume/backend/pkg/governanceops"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestGovernanceOpsHTTPAuthStrictInputAndIndependentReview(t *testing.T) {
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
	slug := fmt.Sprintf("govops-http-%d", time.Now().UnixNano())
	must(repo.Bootstrap(ctx, slug, "unused", slug, "Governance HTTP"))
	must(repo.ProvisionReviewer(ctx, slug, slug+"-reviewer", "unused"))
	owner, err := repo.FindUser(ctx, slug)
	must(err)
	reviewer, err := repo.FindUser(ctx, slug+"-reviewer")
	must(err)
	ws, err := repo.Membership(ctx, owner.ID, slug)
	must(err)
	t.Cleanup(func() {
		c, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_, _ = pool.Exec(c, `DELETE FROM plume.workspaces WHERE id=$1`, ws.ID)
		_, _ = pool.Exec(c, `DELETE FROM plume.users WHERE id=ANY($1::bigint[])`, []int64{owner.ID, reviewer.ID})
	})
	session := func(id int64) string {
		token, e := sessionToken()
		must(e)
		must(repo.CreateSession(ctx, id, sessionHash(token), time.Now().Add(time.Hour)))
		return token
	}
	ownerCookie, reviewCookie := session(owner.ID), session(reviewer.ID)
	handler := New(repo, "https://console.invalid", true)
	base := "/api/v1/workspaces/" + slug + "/governance-ops"
	call := func(method, path, cookie, origin string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		b, e := json.Marshal(body)
		must(e)
		r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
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
			t.Fatalf("%s %s got %d want %d %.400s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	call("GET", base+"/catalog", "", "", nil, 401)
	catalog := call("GET", base+"/catalog", reviewCookie, "", nil, 200)
	if !strings.Contains(catalog.Body.String(), "cn-small-pi-2026") {
		t.Fatal("missing versioned catalog")
	}
	call("GET", base+"/records?limit=101", ownerCookie, "", nil, 400)
	call("GET", base+"/records?kind=invalid", ownerCookie, "", nil, 400)
	call("POST", base+"/records", ownerCookie, "https://foreign.invalid", map[string]any{}, 403)
	bad := map[string]any{"kind": "audit", "title": "bad", "owner": "privacy", "applicability": "unknown", "applicabilityReason": "pending", "details": map[string]any{"scope": "audit", "rawPrompt": "must not store arbitrary metadata"}}
	call("POST", base+"/records", ownerCookie, "https://console.invalid", bad, 400)
	asset, err := repo.CreateAsset(ctx, ws.ID, "Records", "fixture", "privacy")
	must(err)
	check, err := repo.CreateCheck(ctx, ws.ID, owner.ID, store.CheckInput{AssetID: asset.ID, RequirementCode: "P01", OwnerTeam: "privacy", Note: "source evidence"})
	must(err)
	now := time.Now().UTC().Add(-time.Minute)
	must(repo.AddEvidence(ctx, ws.ID, owner.ID, check.ID, store.EvidenceInput{Kind: "observation", SourceSystem: "fixture", SourceRecord: "response-1", Summary: "Manually recorded response receipt", ObservedAt: now}))
	var evidenceID int64
	must(pool.QueryRow(ctx, `SELECT id FROM plume.check_evidence WHERE check_id=$1`, check.ID).Scan(&evidenceID))
	in := governanceops.Input{Kind: "rights_request", Title: "rights_request", Owner: "privacy", CheckIDs: []int64{check.ID}, EvidenceIDs: []int64{evidenceID}, RegulationIDs: []string{"cn-pipl-2021"}, Applicability: "applicable", ApplicabilityReason: "scope_verified", Details: governanceops.Details{RequestType: "copy", SubjectRef: "ref:" + strings.Repeat("a", 32), ReceivedAt: &now, IdentityStatus: "verified", IdentityEvidenceID: evidenceID, Outcome: "delivered", Resolution: "fulfilled"}, Receipts: []governanceops.Receipt{{Purpose: "identity_verification", EvidenceID: evidenceID}, {Purpose: "response_delivery", EvidenceID: evidenceID}}}
	call("POST", base+"/records", reviewCookie, "https://console.invalid", in, 403)
	rawCase := in
	rawCase.Details.Outcome = "private-identity@example.invalid"
	invalidResponse := call("POST", base+"/records", ownerCookie, "https://console.invalid", rawCase, 400)
	if strings.Contains(invalidResponse.Body.String(), rawCase.Details.Outcome) {
		t.Fatal("validation error echoed case details")
	}
	var record store.GovernanceOpsRecord
	must(json.Unmarshal(call("POST", base+"/records", ownerCookie, "https://console.invalid", in, 201).Body.Bytes(), &record))
	path := fmt.Sprintf("%s/records/%d", base, record.ID)
	act := func(name, cookie string, status int) {
		t.Helper()
		w := call("POST", path+"/actions", cookie, "https://console.invalid", governanceops.Action{Revision: record.Revision, Action: name, Note: "evidence_reviewed"}, status)
		if status == 200 {
			must(json.Unmarshal(w.Body.Bytes(), &record))
		}
	}
	act("start", ownerCookie, 200)
	act("submit", ownerCookie, 200)
	for _, tc := range []struct {
		cookie    string
		canReview bool
	}{{ownerCookie, false}, {reviewCookie, true}} {
		var out struct {
			CanReview *bool `json:"canReview"`
		}
		must(json.Unmarshal(call("GET", path, tc.cookie, "", nil, 200).Body.Bytes(), &out))
		if out.CanReview == nil || *out.CanReview != tc.canReview {
			t.Fatalf("unexpected governance review eligibility: want %t", tc.canReview)
		}
	}
	act("approve", ownerCookie, 403)
	act("approve", reviewCookie, 200)
	if record.Status != "completed" || record.Revision != 4 || len(record.History) != 4 || record.Evidence[0].Provenance != "recorded_evidence" {
		t.Fatal("incorrect final record", record)
	}
	call("POST", path+"/actions", ownerCookie, "https://console.invalid", governanceops.Action{Revision: 1, Action: "cancel", Note: "evidence_reviewed"}, 409)
	call("GET", path+"/history?limit=1", reviewCookie, "", nil, 200)
	call("GET", path+"/history?cursor=bad", reviewCookie, "", nil, 400)

	activity, err := repo.CreateActivity(ctx, ws.ID, owner.ID, store.ActivityInput{AssetID: asset.ID, Name: "AI fixture", Kind: "ai", Purpose: "scoped governance"})
	must(err)
	otherActivity, err := repo.CreateActivity(ctx, ws.ID, owner.ID, store.ActivityInput{AssetID: asset.ID, Name: "Another AI fixture", Kind: "ai", Purpose: "unrelated scope"})
	must(err)
	query := fmt.Sprintf("activityId=%d&assetId=%d", activity.ID, asset.ID)
	call("GET", base+"/records?activityId=invalid", reviewCookie, "", nil, 400)
	call("GET", base+fmt.Sprintf("/records?assetId=%d", asset.ID), reviewCookie, "", nil, 400)
	call("GET", base+fmt.Sprintf("/records?activityId=%d&assetId=%d", activity.ID, asset.ID+1), reviewCookie, "", nil, 400)
	call("POST", base+"/records?"+query, ownerCookie, "https://console.invalid", in, 400)
	in.ActivityID = activity.ID
	var one, two store.GovernanceOpsRecord
	must(json.Unmarshal(call("POST", base+"/records?"+query, ownerCookie, "https://console.invalid", in, 201).Body.Bytes(), &one))
	must(json.Unmarshal(call("POST", base+"/records?"+query, ownerCookie, "https://console.invalid", in, 201).Body.Bytes(), &two))
	edit := in
	edit.Revision = one.Revision
	updatePath := fmt.Sprintf("%s/records/%d", base, one.ID)
	call("PUT", updatePath, reviewCookie, "https://console.invalid", edit, 403)
	revised := contractDecode[store.GovernanceOpsRecord](t, call("PUT", updatePath, ownerCookie, "https://console.invalid", edit, 200))
	if revised.Revision != one.Revision+1 || len(revised.History) <= len(one.History) {
		t.Fatal("missing revision history")
	}
	call("PUT", updatePath, ownerCookie, "https://console.invalid", edit, 409)
	one = revised
	in.ActivityID = otherActivity.ID
	call("POST", base+"/records", ownerCookie, "https://console.invalid", in, 201)

	var scoped store.GovernanceOpsPage
	must(json.Unmarshal(call("GET", base+"/records?limit=1&"+query, reviewCookie, "", nil, 200).Body.Bytes(), &scoped))
	if scoped.Scope == nil || scoped.Scope.ID != activity.ID || scoped.Scope.AssetID != asset.ID ||
		len(scoped.Items) != 1 || scoped.Items[0].ID != two.ID || !scoped.HasMore || scoped.NextCursor != two.ID {
		t.Fatalf("scope or first page invalid: %+v", scoped)
	}
	must(json.Unmarshal(call("GET", base+fmt.Sprintf("/records?limit=1&cursor=%d&", scoped.NextCursor)+query, reviewCookie, "", nil, 200).Body.Bytes(), &scoped))
	if len(scoped.Items) != 1 || scoped.Items[0].ID != one.ID || scoped.HasMore {
		t.Fatalf("unrelated case affected scoped pagination: %+v", scoped)
	}
	scopedRecord := fmt.Sprintf("%s/records/%d", base, one.ID)
	otherQuery := fmt.Sprintf("activityId=%d", otherActivity.ID)
	call("GET", scopedRecord+"?"+query, reviewCookie, "", nil, 200)
	call("GET", scopedRecord+"?"+otherQuery, reviewCookie, "", nil, 404)
	call("GET", scopedRecord+"/history?"+otherQuery, reviewCookie, "", nil, 404)
	in.Revision = one.Revision
	call("PUT", scopedRecord+"?"+otherQuery, ownerCookie, "https://console.invalid", in, 404)
	action := governanceops.Action{Revision: one.Revision, Action: "start", Note: "evidence_reviewed"}
	call("POST", scopedRecord+"/actions?"+otherQuery, ownerCookie, "https://console.invalid", action, 404)
	call("POST", scopedRecord+"/actions?"+query, ownerCookie, "https://console.invalid", action, 200)
	// A historical result and immutable event can both carry private evidence.
	// Listing, reading history, and taking the next action must retain the links only.
	const legacyMarker = "synthetic-private-governance-record"
	oldInput := governanceops.Input{Kind: "vendor", Title: legacyMarker, Owner: legacyMarker, ActivityID: activity.ID, Applicability: "applicable", ApplicabilityReason: legacyMarker,
		RegulationIDs: []string{"cn-pipl-2021"}, CheckIDs: []int64{check.ID}, EvidenceIDs: []int64{evidenceID},
		Details: governanceops.Details{Name: legacyMarker, Relationship: "joint", CrossBorder: "unknown", ProcessingScope: legacyMarker, ContractRef: legacyMarker}}
	oldEvidence := []store.GovernanceOpsEvidence{{ID: evidenceID, CheckID: check.ID, Kind: "observation", Summary: legacyMarker, SourceRecord: legacyMarker, SourceSystem: legacyMarker, Provenance: "recorded_evidence", ObservedAt: now, SnapshotDigest: strings.Repeat("b", 64)}}
	oldRule, _ := governanceops.RegulationByID("cn-pipl-2021")
	oldRule.SourceURL = legacyMarker
	var oldID int64
	must(pool.QueryRow(ctx, `INSERT INTO plume.governance_ops_records(workspace_id,kind,input,regulations,evidence,contributors,created_by,updated_by) VALUES($1,'vendor',$2,$3,$4,$5,$6,$6) RETURNING id`, ws.ID, oldInput, []governanceops.Regulation{oldRule}, oldEvidence, []int64{owner.ID}, owner.ID).Scan(&oldID))
	_, err = pool.Exec(ctx, `INSERT INTO plume.governance_ops_events(workspace_id,record_id,revision,action,actor_id,note,snapshot,snapshot_digest) VALUES($1,$2,1,'created',$3,$4,jsonb_build_object('legacy',$4::text),$5)`, ws.ID, oldID, owner.ID, legacyMarker, strings.Repeat("c", 64))
	must(err)
	oldPath := fmt.Sprintf("%s/records/%d", base, oldID)
	for _, url := range []string{base + "/records?kind=vendor&" + query, oldPath, oldPath + "/history"} {
		body := call("GET", url, reviewCookie, "", nil, 200).Body.String()
		if strings.Contains(body, legacyMarker) || strings.Contains(body, owner.Username) {
			t.Fatal("legacy record or event exposed a private value")
		}
	}
	var oldView store.GovernanceOpsRecord
	must(json.Unmarshal(call("GET", oldPath, reviewCookie, "", nil, 200).Body.Bytes(), &oldView))
	if !oldView.Input.ResultFields() || len(oldView.Evidence) != 1 || oldView.Evidence[0].SnapshotDigest != oldEvidence[0].SnapshotDigest || len(oldView.History) != 1 || oldView.History[0].SnapshotDigest != strings.Repeat("c", 64) {
		t.Fatal("legacy result lost original evidence anchors")
	}
	call("POST", oldPath+"/actions", ownerCookie, "https://console.invalid", governanceops.Action{Revision: 1, Action: "start", Note: "evidence_reviewed"}, 200)
	var retained, derived bool
	must(pool.QueryRow(ctx, `SELECT strpos(input::text||regulations::text||evidence::text,$2)>0
		OR EXISTS(SELECT 1 FROM plume.governance_ops_events WHERE record_id=$1 AND revision=2 AND strpos(snapshot::text||note,$2)>0),
		EXISTS(SELECT 1 FROM plume.governance_ops_events WHERE record_id=$1 AND revision=1 AND strpos(snapshot::text,$2)>0)
		FROM plume.governance_ops_records WHERE id=$1`, oldID, legacyMarker).Scan(&derived, &retained))
	if derived || !retained {
		t.Fatal("new revision copied legacy source text or changed original evidence")
	}

}
