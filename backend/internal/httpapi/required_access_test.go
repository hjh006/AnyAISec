package httpapi

import (
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

// A session valid in a different workspace must be rejected before any
// object lookup. Machine and SCIM contracts require their own credentials.
// Successful, authorized calls use the actual object fixtures in the feature
// tests. This matrix deliberately exercises the same registered routes.
func TestRequiredContractAccessBoundaries(t *testing.T) {
	c := newContractClient(t)
	other := newIdentityHTTPFixture(t)
	unknown := *c.cookie
	unknown.Value = strings.Repeat("x", 43)
	raw, err := os.ReadFile("testdata/contracts/required.txt")
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := os.ReadFile("testdata/contracts/sessions.txt")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	id := regexp.MustCompile(`\{[a-zA-Z]+\}`)
	for _, pattern := range strings.Split(strings.TrimSpace(string(raw))+"\n"+strings.TrimSpace(string(sessions)), "\n") {
		if seen[pattern] {
			continue
		}
		seen[pattern] = true
		method, path, ok := strings.Cut(strings.TrimSpace(pattern), " ")
		if !ok {
			t.Fatal("invalid contract template")
		}
		path = id.ReplaceAllString(strings.ReplaceAll(path, "{slug}", c.ws.Slug), "1")
		t.Run(pattern, func(t *testing.T) {
			body := "{}"
			if method == http.MethodGet || method == http.MethodDelete {
				body = ""
			}
			if strings.HasPrefix(path, "/api/v1/workspaces/") {
				identityHTTPRequest(t, c.handler, method, path, body, &unknown, "", 401)
				identityHTTPRequest(t, c.handler, method, path, body, other.cookie, "", 404)
				return
			}
			identityHTTPRequest(t, c.handler, method, path, body, nil, runtimeTokenPrefix+strings.Repeat("z", 43), 401)
		})
	}
}
