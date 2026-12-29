package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

// Exercise the standard deployment. Dedicated tests cover explicitly mounted
// legacy managers. Never send documents or credentials to retired endpoints.
func TestLifecycleContracts(t *testing.T) {
	body, err := os.ReadFile("testdata/contracts/lifecycle.json")
	if err != nil {
		t.Fatal(err)
	}
	var routes []struct {
		Route                                                   string
		ExpectedStatus                                          int
		Role, Component, MinimumProtocol, Replacement, Guidance string
	}
	if err = json.Unmarshal(body, &routes); err != nil {
		t.Fatal(err)
	}
	counters := map[int]int{}
	seen := map[string]bool{}
	f := newIdentityHTTPFixture(t)
	for _, c := range routes {
		verb, pattern, ok := strings.Cut(c.Route, " ")
		if !ok || seen[c.Route] || c.Role == "" || c.Component == "" || c.MinimumProtocol == "" || c.Guidance == "" ||
			(c.ExpectedStatus != 410 && c.ExpectedStatus != 503) || (c.Replacement == "" && c.MinimumProtocol != "停用") {
			t.Fatalf("invalid transition %q", c.Route)
		}
		seen[c.Route] = true
		counters[c.ExpectedStatus]++
		t.Run(c.Route, func(t *testing.T) {
			path := strings.NewReplacer("{slug}", f.ws.Slug, "{job}", "1", "{id}", "1", "{reservationId}", "1", "{check}", "1").Replace(pattern)
			var cookie *http.Cookie
			if strings.Contains(pattern, "{slug}") {
				cookie = f.cookie
			}
			identityHTTPRequest(t, f.handler, verb, path, "{}", cookie, "", c.ExpectedStatus)
		})
	}
	if counters[410] < 20 || counters[503] < 4 {
		t.Fatalf("legacy endpoints dropped from the compatibility register: %v", counters)
	}
}
