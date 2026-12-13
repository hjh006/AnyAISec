package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/apisecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestBrowserAnnotationHTTPBoundaries(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("set PLUME_STORE_TEST_DSN to a disposable PostgreSQL database")
	}
	ctx := t.Context()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	repo := store.New(pool)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(repo.Migrate(ctx))
	slug := fmt.Sprintf("browser-%d", time.Now().UnixNano())
	other := slug + "-other"
	must(repo.Bootstrap(ctx, slug, "unused", slug, "Synthetic browser"))
	must(repo.ProvisionReviewer(ctx, slug, slug+"-reader", "unused"))
	must(repo.Bootstrap(ctx, other, "unused", other, "Other workspace"))
	owner, e := repo.FindUser(ctx, slug)
	must(e)
	reader, e := repo.FindUser(ctx, slug+"-reader")
	must(e)
	ws, e := repo.Membership(ctx, owner.ID, slug)
	must(e)
	outsider, e := repo.FindUser(ctx, other)
	must(e)
	otherWS, e := repo.Membership(ctx, outsider.ID, other)
	must(e)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM plume.workspaces WHERE slug=ANY($1)`, []string{slug, other})
		_, _ = pool.Exec(ctx, `DELETE FROM plume.users WHERE username=ANY($1)`, []string{slug, slug + "-reader", other})
	})
	asset, e := repo.CreateAsset(ctx, ws.ID, "Synthetic form", "business", "QA")
	must(e)
	foreign, e := repo.CreateAsset(ctx, otherWS.ID, "Foreign", "business", "QA")
	must(e)
	session := func(id int64) string {
		v, e := sessionToken()
		must(e)
		must(repo.CreateSession(ctx, id, sessionHash(v), time.Now().Add(time.Hour)))
		return v
	}
	ownerToken, readerToken := session(owner.ID), session(reader.ID)
	handler := New(repo, "https://platform.invalid", true)
	base := "/api/v1/workspaces/" + slug + "/browser-annotations"
	call := func(method, path, body, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if method != "GET" {
			r.Header.Set("Origin", "https://platform.invalid")
		}
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-scarlet-session", Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got%d want%d %.300s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	const marker = "PRIVATE-BROWSER-CANARY"
	legacyBody := fmt.Sprintf(`{"assetId":%d,"page":{"origin":"https://synthetic.invalid","path":"/%s","title":"%s"},"fields":[{"name":"%s","label":"%s","elementKind":"input","locator":"%s","note":"%s"}]}`, asset.ID, marker, marker, marker, marker, marker, marker)
	call("GET", base, "", "", 401)
	for _, retired := range []string{base, base + "/match"} {
		call("POST", retired, legacyBody, ownerToken, 410)
		// The authenticated sunset handler must not even read the legacy payload.
		r := httptest.NewRequest("POST", retired, nil)
		r.Body = neverReadBrowserPayload{t}
		r.Header.Set("Origin", "https://platform.invalid")
		r.AddCookie(&http.Cookie{Name: "__Host-scarlet-session", Value: ownerToken})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 410 {
			t.Fatalf("retired status = %d", w.Code)
		}
	}
	create := base + "/results"
	match := create + "/match"
	noMarker := func(value string) {
		t.Helper()
		if strings.Contains(value, marker) {
			t.Fatal("private browser fixture escaped")
		}
	}
	encode := func(v any) string { b, e := json.Marshal(v); must(e); return string(b) }
	input := store.BrowserAnnotationInput{AssetID: asset.ID, PageRef: strings.Repeat("a", 32), Fields: []store.BrowserAnnotationField{
		{Slot: 2, ElementKind: "input", Category: "phone"}, {Slot: 1, ElementKind: "label", Category: "email"},
	}}
	body := encode(input)
	for _, path := range []string{create, match} {
		call("POST", path, body, readerToken, 403)
		call("POST", path, body, "", 401)
		for _, invalid := range []string{
			legacyBody,
			strings.Replace(body, `"pageRef"`, `"title":"`+marker+`","pageRef"`, 1),
			strings.Replace(body, `"category"`, `"note":"`+marker+`","category"`, 1),
			strings.Replace(body, `"category"`, `"category":"`+marker+`","category"`, 1),
			strings.Replace(body, `"category"`, `"CATEGORY":"`+marker+`","category"`, 1),
			strings.Replace(body, `"input"`, `"`+marker+`"`, 1),
			strings.Replace(body, `"phone"`, `"`+marker+`"`, 1),
			strings.Replace(body, input.PageRef, marker, 1),
			strings.Replace(body, `"slot":2`, `"slot":1`, 1),
			strings.Replace(body, `"slot":2`, `"apiFieldSlot":1,"slot":2`, 1),
		} {
			noMarker(call("POST", path, invalid, ownerToken, 400).Body.String())
		}
	}
	var first, replay store.BrowserAnnotation
	must(json.Unmarshal(call("POST", create, body, ownerToken, 201).Body.Bytes(), &first))
	if first.ActorID != owner.ID || first.AssetID != asset.ID || len(first.SnapshotDigest) != 64 || first.Fields[0].Slot != 1 || first.Page.PageRef != input.PageRef {
		t.Fatalf("invalid result: %+v", first)
	}
	input.Fields[0], input.Fields[1] = input.Fields[1], input.Fields[0]
	_, e = pool.Exec(ctx, `UPDATE plume.memberships SET role='operator' WHERE workspace_id=$1 AND user_id=$2`, ws.ID, reader.ID)
	must(e)
	must(json.Unmarshal(call("POST", create, encode(input), readerToken, 201).Body.Bytes(), &replay))
	if !replay.Replayed || replay.ID != first.ID || replay.ActorID != owner.ID {
		t.Fatal("retry did not preserve result and owner")
	}
	_, e = pool.Exec(ctx, `UPDATE plume.memberships SET role='reviewer' WHERE workspace_id=$1 AND user_id=$2`, ws.ID, reader.ID)
	must(e)
	detail := call("GET", fmt.Sprintf("%s/%d", base, first.ID), "", readerToken, 200)
	if !strings.Contains(detail.Body.String(), first.SnapshotDigest) {
		t.Fatal("read lost result digest")
	}
	call("GET", base+"?assetId="+fmt.Sprint(foreign.ID), "", readerToken, 404)
	call("GET", "/api/v1/workspaces/"+other+"/browser-annotations/"+fmt.Sprint(first.ID), "", session(outsider.ID), 404)
	input.AssetID = foreign.ID
	call("POST", create, encode(input), ownerToken, 404)
	scan, e := repo.ImportAPISecurityScan(ctx, ws.ID, owner.ID, "synthetic-api", strings.Repeat("a", 64), apisecurity.Scan{Version: "3.0.3", Operations: []apisecurity.Operation{
		{Method: "GET", Path: "/" + marker, Auth: "required", SensitiveFields: []apisecurity.SensitiveField{
			{Name: marker + "-email", Location: "response", Category: "email"},
			{Name: marker + "-phone", Location: "response", Category: "phone"},
		}},
	}})
	must(e)
	input.AssetID, input.ScanID = asset.ID, scan.ID
	for _, path := range []string{create, match} {
		call("POST", path, encode(input), ownerToken, 404)
	}
	input.AssetID = scan.Operations[0].AssetID
	matched := call("POST", match, encode(input), ownerToken, 200)
	noMarker(matched.Body.String())
	var candidates struct {
		Candidates []store.BrowserAnnotationCandidate `json:"candidates"`
	}
	must(json.Unmarshal(matched.Body.Bytes(), &candidates))
	if len(candidates.Candidates) != 2 || candidates.Candidates[0] != (store.BrowserAnnotationCandidate{Slot: 1, ScanID: scan.ID, APIFieldSlot: 1, Category: "email", Status: "candidate"}) {
		t.Fatalf("unexpected candidates: %+v", candidates)
	}
	input.Fields[0].APIFieldSlot = 1
	noMarker(call("POST", create, encode(input), ownerToken, 201).Body.String())
	for _, invalid := range []int{2, 9999} {
		input.Fields[0].APIFieldSlot = invalid
		for _, path := range []string{create, match} {
			call("POST", path, encode(input), ownerToken, 400)
		}
	}
	// Dense categories can yield more candidates than one bounded response.
	var apiFields []apisecurity.SensitiveField
	for i := 1; i <= 11; i++ {
		apiFields = append(apiFields, apisecurity.SensitiveField{Name: fmt.Sprintf("fixture%d", i), Location: "response", Category: "email"})
	}
	dense, e := repo.ImportAPISecurityScan(ctx, ws.ID, owner.ID, "candidate-pages", strings.Repeat("b", 64), apisecurity.Scan{Version: "3.0.3", Operations: []apisecurity.Operation{{Method: "GET", Path: "/candidate-pages", Auth: "required", SensitiveFields: apiFields}}})
	must(e)
	paged := store.BrowserAnnotationInput{AssetID: dense.Operations[0].AssetID, ScanID: dense.ID, PageRef: input.PageRef}
	for i := 1; i <= 100; i++ {
		paged.Fields = append(paged.Fields, store.BrowserAnnotationField{Slot: i, ElementKind: "input", Category: "email"})
	}
	type candidatePage struct {
		Candidates []store.BrowserAnnotationCandidate
		NextCursor int64
		HasMore    bool
	}
	var page candidatePage
	must(json.Unmarshal(call("POST", match, encode(paged), ownerToken, 200).Body.Bytes(), &page))
	if len(page.Candidates) != 1000 || !page.HasMore || page.NextCursor == 0 {
		t.Fatal("bounded first page did not expose remaining candidates")
	}
	all := append([]store.BrowserAnnotationCandidate{}, page.Candidates...)
	for i, j := 0, len(paged.Fields)-1; i < j; i, j = i+1, j-1 {
		paged.Fields[i], paged.Fields[j] = paged.Fields[j], paged.Fields[i]
	}
	must(json.Unmarshal(call("POST", fmt.Sprintf("%s?after=%d&limit=100", match, page.NextCursor), encode(paged), ownerToken, 200).Body.Bytes(), &page))
	if page.HasMore || len(page.Candidates) != 100 {
		t.Fatal("incorrect exact-size final page")
	}
	all = append(all, page.Candidates...)
	for n, c := range all {
		if c.Slot != 1+n/11 || c.APIFieldSlot != 1+n%11 || c.ScanID != dense.ID {
			t.Fatalf("missing or repeated candidate at %d: %+v", n, c)
		}
	}
	for _, bad := range []string{"after=-1", "limit=0", "limit=1001", "after=1&after=2"} {
		call("POST", match+"?"+bad, encode(paged), ownerToken, 400)
	}

	// Synthetic legacy fixture models rows which predate this protocol.
	var oldID int64
	must(pool.QueryRow(ctx, `INSERT INTO plume.browser_annotations(workspace_id,asset_id,actor_id,page,fields,snapshot_digest)
		VALUES($1,$2,$3,jsonb_build_object('title',$4::text),jsonb_build_array(jsonb_build_object('label',$4::text)),$4) RETURNING id`, ws.ID, asset.ID, owner.ID, marker).Scan(&oldID))
	payload := call("GET", fmt.Sprintf("%s/%d", base, oldID), "", readerToken, 200).Body.String()
	noMarker(payload)
	var legacy store.BrowserAnnotation
	must(json.Unmarshal([]byte(payload), &legacy))
	if !legacy.Legacy || legacy.AssetID != asset.ID || len(legacy.Fields) != 0 || legacy.SnapshotDigest != "" {
		t.Fatal("legacy read was not metadata-only")
	}
	noMarker(call("GET", base, "", readerToken, 200).Body.String())
	var total, leaked int
	must(pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER(WHERE concat(page::text, fields::text, snapshot_digest) LIKE '%' || $2::text || '%') FROM plume.browser_annotations WHERE workspace_id=$1 AND id<>$3`, ws.ID, marker, oldID).Scan(&total, &leaked))
	if total != 2 || leaked != 0 {
		t.Fatalf("unexpected new result rows: %d, leaked %d", total, leaked)
	}
}

type neverReadBrowserPayload struct{ t *testing.T }

func (b neverReadBrowserPayload) Read([]byte) (int, error) {
	b.t.Fatal("read retired browser annotation payload")
	return 0, io.EOF
}
func (neverReadBrowserPayload) Close() error { return nil }
