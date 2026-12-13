package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOTLPNodeResultsUseSourceAuthWithoutBrowserOrigin(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	random, err := sessionToken()
	if err != nil {
		t.Fatal(err)
	}
	token := runtimeTokenPrefix + random
	if _, err = f.repo.CreateRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, "test collector", "service", "otlp", sessionHash(token)); err != nil {
		t.Fatal(err)
	}
	batch, err := json.Marshal([]map[string]any{{"routeRef": strings.Repeat("a", 32), "traceRef": strings.Repeat("b", 32), "spanRef": strings.Repeat("c", 16), "method": "POST", "status": 200, "observedAt": time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	post := func(origin, bearer string, expected int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, otlpResultsPath, strings.NewReader(string(batch)))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("node results returned %d, want %d", w.Code, expected)
		}
		return w.Body.String()
	}
	post("", "", 401)
	post("https://unrelated.invalid", token, 403)
	if body := post("", token, 200); !strings.Contains(body, `"accepted":1`) {
		t.Fatal("missing accepted count")
	}
	if body := post("", token, 200); !strings.Contains(body, `"replayed":true`) {
		t.Fatal("duplicate delivery not recognized")
	}
}
