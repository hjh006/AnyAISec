package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

// The frozen browser previews the authoring document, imports preview.pack,
// and takes its CAS token from the most recent matching list result.
func TestAIRegressionPackPrivateMetadataLegacyExportAndBrowserCAS(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	path := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security/regression-packs"
	const marker = "synthetic-private-pack-"
	legacy := store.BaselineAISecurityRegressionPack()
	legacy.PackID, legacy.Version, legacy.Digest = marker+"family", marker+"v1", ""
	legacy.RiskTags = []string{marker + "tag", "authorization"}
	legacy.Cases[0].Name, legacy.Cases[0].ID = marker+"name", marker+"case"
	legacy.Cases[0].RiskTags = []string{marker + "case-tag"}
	frozen, err := store.ValidateAISecurityRegressionPack(legacy, false)
	if err != nil {
		t.Fatal(err)
	}
	legacy = frozen.Pack
	raw, _ := json.Marshal(legacy)
	var id int64
	if e := f.pool.QueryRow(ctx, `INSERT INTO plume.ai_security_regression_packs(workspace_id,pack_id,version,digest,pack,created_by) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, f.ws.ID, legacy.PackID, legacy.Version, legacy.Digest, raw, f.owner.ID).Scan(&id); e != nil {
		t.Fatal(e)
	}
	read := func(suffix string) []byte {
		t.Helper()
		b := identityHTTPRequest(t, f.handler, "GET", path+suffix, "", f.viewerCookie, "", 200).Body.Bytes()
		if strings.Contains(string(b), marker) {
			t.Fatal("legacy pack metadata reached a member surface", suffix)
		}
		return b
	}
	var page struct {
		Items []store.AISecurityRegressionPackSummary
	}
	if e := json.Unmarshal(read(""), &page); e != nil || len(page.Items) != 1 {
		t.Fatal("missing legacy member summary", e)
	}
	old := page.Items[0]
	read("/export")
	var result store.AISecurityRegressionPack
	if e := json.Unmarshal(read(fmt.Sprintf("/%d", id)), &result); e != nil {
		t.Fatal(e)
	}
	if old.Digest != legacy.Digest || old.ResultDigest == legacy.Digest || result.Digest != old.ResultDigest || old.Version != result.Version || old.PackID != result.PackID || result.Cases[0].Probe != legacy.Cases[0].Probe || result.Cases[0].NameRef == "" {
		t.Fatal("legacy integrity and result projection are not distinguishable")
	}
	if _, e := store.ValidateAISecurityRegressionPack(result, true); e != nil {
		t.Fatal("result export cannot be verified", e)
	}
	body := func(v any) string {
		t.Helper()
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	preview := func(p store.AISecurityRegressionPack) store.AISecurityRegressionPack {
		t.Helper()
		res := identityHTTPRequest(t, f.handler, "POST", path+"/validate", body(map[string]any{"pack": p}), f.cookie, "", 200)
		if strings.Contains(res.Body.String(), marker) {
			t.Fatal("authoring metadata echoed")
		}
		var v store.AISecurityRegressionPreview
		if e := json.Unmarshal(res.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		return v.Pack
	}
	if p := preview(result); p.Digest != result.Digest {
		t.Fatal("export preview changed frozen result digest")
	}
	legacy.Version, legacy.Digest = marker+"v2", ""
	next := preview(legacy)
	if old.PackID != next.PackID || old.Version == next.Version || next.Cases[0].ID != result.Cases[0].ID || next.Cases[0].NameRef != result.Cases[0].NameRef {
		t.Fatal("stable case/family identity or version CAS lost")
	}
	post := func(p store.AISecurityRegressionPack, previous string, status int) []byte {
		t.Helper()
		return identityHTTPRequest(t, f.handler, "POST", path, body(map[string]any{"pack": p, "expectedLatestVersion": previous}), f.cookie, "", status).Body.Bytes()
	}
	post(next, "", 409)
	var saved store.AISecurityRegressionPackSummary
	if e := json.Unmarshal(post(next, old.Version, 201), &saved); e != nil {
		t.Fatal(e)
	}
	if saved.ResultDigest != saved.Digest || saved.Digest != next.Digest {
		t.Fatal("new stored result digest differs from preview")
	}
	post(result, saved.Version, 409)
	post(next, old.Version, 409)
	var dbRow string
	if e := f.pool.QueryRow(ctx, `SELECT to_jsonb(p)::text FROM plume.ai_security_regression_packs p WHERE id=$1`, saved.ID).Scan(&dbRow); e != nil || strings.Contains(dbRow, marker) {
		t.Fatal("raw pack persisted", e)
	}
	if e := f.pool.QueryRow(ctx, `SELECT pack::text FROM plume.ai_security_regression_packs WHERE id=$1`, id).Scan(&dbRow); e != nil || !strings.Contains(dbRow, marker) {
		t.Fatal("historical frozen document was rewritten", e)
	}
	read("")
	read("/export?limit=1")
	var stored store.AISecurityRegressionPack
	if e := json.Unmarshal(read(fmt.Sprintf("/%d", saved.ID)), &stored); e != nil || stored.Digest != next.Digest {
		t.Fatal("new result not readable", e)
	}
	foreign := newIdentityHTTPFixture(t)
	other := "/api/v1/workspaces/" + foreign.ws.Slug + "/ai-security/regression-packs"
	identityHTTPRequest(t, foreign.handler, "POST", other+"/validate", body(map[string]any{"pack": next}), foreign.cookie, "", 400)
	next.Digest = ""
	identityHTTPRequest(t, foreign.handler, "POST", other+"/validate", body(map[string]any{"pack": next}), foreign.cookie, "", 400)
	identityHTTPRequest(t, foreign.handler, "GET", other+fmt.Sprintf("/%d", saved.ID), "", foreign.cookie, "", 404)
}
