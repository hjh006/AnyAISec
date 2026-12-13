package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestRuntimeBaselineRequiresExplicitUnambiguousDecisions(t *testing.T) {
	const operation = `{"method":"GET","routeRef":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","deprecated":false}`
	body := `{"keyRef":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","complete":true,"operations":[` + operation + `]}`
	got, err := decodeRuntimeBaseline([]byte(body))
	if err != nil || got.KeyRef != strings.Repeat("a", 32) || !got.Complete || len(got.Operations) != 1 || got.Operations[0].Deprecated {
		t.Fatal("complete projection rejected", err)
	}
	for _, bad := range []string{
		strings.Replace(body, `,"deprecated":false`, "", 1),
		strings.Replace(body, `"deprecated":false`, `"deprecated":null`, 1),
		strings.Replace(body, `"deprecated":false`, `"deprecated":"false"`, 1),
		strings.Replace(body, `"deprecated":false`, `"deprecated":true,"deprecated":false`, 1),
		strings.Replace(body, `"operations"`, `"Operations"`, 1),
		strings.Replace(body, `"method":`, `"path":"/synthetic-private","method":`, 1),
		body + body,
	} {
		if _, err := decodeRuntimeBaseline([]byte(bad)); err == nil {
			t.Error("accepted an incomplete or ambiguous approval")
		}
	}
}

func TestRuntimeBaselineOwnerEnrollmentAndRetirementHTTP(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	token := runtimesecurity.SourceTokenPrefix + strings.Repeat("C", 43)
	source, err := f.repo.CreateRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, "Synthetic gateway", "synthetic-test", "gateway", sessionHash(token))
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/workspaces/%s/api-security/runtime/sources/%d/contract", f.ws.Slug, source.ID)
	first := path + "?expectedRevision=0"
	body := `{"keyRef":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","complete":true,"operations":[{"method":"GET","routeRef":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","deprecated":false}]}`
	call := func(method, p, b string, c *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		return identityHTTPRequest(t, f.handler, method, p, b, c, "", status)
	}
	call("GET", path, "", f.cookie, 404)
	call("GET", path, "", f.viewerCookie, 403)
	call("PUT", first, body, f.viewerCookie, 403)
	r := httptest.NewRequest("PUT", first, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://app.example.invalid")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("source token could manage a contract: %d", w.Code)
	}
	for _, q := range []string{"", "?expectedRevision=", "?expectedRevision=-1", "?expectedRevision=0&expectedRevision=0", "?expectedRevision=0&unknown=1"} {
		call("PUT", path+q, body, f.cookie, 400)
	}
	call("PUT", first, strings.Replace(body, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "/synthetic-private", 1), f.cookie, 400)
	call("PUT", first, strings.Replace(body, `"complete":true`, `"complete":false`, 1), f.cookie, 400)
	call("PUT", first, `{"openapi":"3.1.0","paths":{"/synthetic-private":{}}}`, f.cookie, 400)
	call("PUT", first, strings.Repeat(" ", (128<<10)+1), f.cookie, 413)
	check := func(w *httptest.ResponseRecorder, revision int64, active bool) {
		t.Helper()
		var saved store.RuntimeRouteBaselineRecord
		if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil || saved.SourceID != source.ID || saved.Revision != revision || saved.Active != active {
			t.Fatal("wrong approved source/revision/state", err)
		}
	}
	check(call("PUT", first, body, f.cookie, 200), 1, true)
	check(call("PUT", first, body, f.cookie, 200), 1, true)
	check(call("GET", path, "", f.cookie, 200), 1, true)
	changed := strings.Replace(body, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccc", 1)
	call("PUT", first, changed, f.cookie, 409)
	check(call("PUT", path+"?expectedRevision=1", changed, f.cookie, 200), 2, true)
	call("PUT", first, body, f.cookie, 409)
	call("DELETE", path+"?expectedRevision=2", `{"note":"private"}`, f.cookie, 400)
	check(call("DELETE", path+"?expectedRevision=2", "", f.cookie, 200), 3, false)
	check(call("DELETE", path+"?expectedRevision=2", "", f.cookie, 200), 3, false)
	check(call("GET", path, "", f.cookie, 200), 3, false)
	if err := f.repo.RevokeRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, source.ID); err != nil {
		t.Fatal(err)
	}
	call("PUT", path+"?expectedRevision=3", body, f.cookie, 422)
}
