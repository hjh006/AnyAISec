package aisecurity

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestExternalModelRequiresBothPolicyAndDeclaredDataClass(t *testing.T) {
	upstreamCalls := atomic.Int32{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := upstreamCalls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if call > 1 && !strings.Contains(string(raw), "[REDACTED email]") {
			t.Error("approved mask missing from actual provider payload")
		}
		if strings.Contains(string(raw), "customer@example.invalid") || r.Header.Get("X-Scarlet-Data-Class") != "" {
			t.Error("sensitive marker or control header forwarded")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"object":"chat.completion","model":"enterprise","choices":[{"index":0,"message":{"role":"assistant","content":"safe answer"},"finish_reason":"stop"}]}`)
	}))
	defer up.Close()
	c := fixture()
	c.Documents = nil
	c.Applications[0].DocumentIDs = nil
	c.Models[0].ResponseFormat = "openai_chat"
	c.Models[0].Handling = &DataHandling{EvidenceRef: "contract", TrainingUse: "prohibited", AuthorizationExpiresAt: time.Now().Add(time.Hour)}
	c.Models[0].RedactTextCategories = []string{"email"}
	c.Policy.AllowedInputCategories = []string{"email"}
	c.Policy.AllowedOutputCategories = []string{"email"}
	c.Models[0].AllowedInputCategories = []string{"email"}
	c.Models[0].AllowedOutputCategories = []string{"email"}
	h, _ := runtimeFixture(t, func(context.Context) (Config, error) { return c, nil }, up.URL, nil, nil)
	o := h.(*runtimeHandler).options
	o.externalTextClasses = map[string][]string{up.URL: {"public", "redacted"}}
	g, err := NewGateway(GatewayOptions{Runtime: o})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		text   string
		header []string
		status int
		count  int32
	}{
		{"unclassified company plans", nil, 403, 0},
		{"public announcement", []string{"public"}, 200, 1},
		{"请联系13800138000再确认", []string{"public"}, 403, 1},
		{"Call 13800138000.", []string{"public"}, 403, 1},
		{"company plans", []string{"redacted"}, 403, 1},
		{"contact customer@example.invalid", []string{"redacted"}, 200, 2},
		{"api_key=6eb08edc32687b15668a", []string{"public"}, 403, 2},
		{"password=qa-fixture", []string{"public"}, 403, 2},
		{"测试 Bearer qa-credential-fixture", []string{"public"}, 403, 2},
		{"内部凭据sgw_" + strings.Repeat("a", 64), []string{"public"}, 403, 2},
		{"sk-" + strings.Repeat("q", 32), []string{"public"}, 403, 2},
		{"临时口令：示例内容", []string{"public"}, 403, 2},
		{`{"refresh_token":"qa-fixture"}`, []string{"public"}, 403, 2},
		{"postgres://test:fixture@localhost/db", []string{"public"}, 403, 2},
		{"public announcement", []string{"public", "redacted"}, 400, 2},
		{"customer@example.invalid", []string{"redacted"}, 200, 3},
		{"customer@example.invalid customer@example.invalid", []string{"redacted"}, 200, 4},
		{"[REDACTED email]", []string{"redacted"}, 403, 4},
		{"[REDACTED email] and customer@example.invalid", []string{"redacted"}, 403, 4},
		{"customer@example.invalid {", []string{"redacted"}, 403, 4},
		{`customer@example.invalid {"api_key":"6eb08edc32687b15668a"}`, []string{"redacted"}, 403, 4},
		{"请发到customer@example.invalid确认", []string{"redacted"}, 200, 5},
	}
	for i, tc := range tests {
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(fmt.Sprintf(`{"model":"enterprise","messages":[{"role":"user","content":%q}]}`, tc.text)))
		r.Header.Set("Authorization", "Bearer "+aliceToken)
		r.Header.Set("Content-Type", "application/json")
		for _, v := range tc.header {
			r.Header.Add("X-Scarlet-Data-Class", v)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != tc.status || upstreamCalls.Load() != tc.count {
			t.Fatalf("case %d: status=%d, calls=%d, body=%s", i, w.Code, upstreamCalls.Load(), w.Body)
		}
	}
	// Real redaction of one message cannot attest to a caller-provided mask in another.
	request := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"enterprise","messages":[{"role":"user","content":"[REDACTED email]"},{"role":"user","content":"customer@example.invalid"}]}`))
	request.Header.Set("Authorization", "Bearer "+aliceToken)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Scarlet-Data-Class", "redacted")
	result := httptest.NewRecorder()
	g.ServeHTTP(result, request)
	if result.Code != http.StatusForbidden || upstreamCalls.Load() != 5 {
		t.Fatal("user-authored mask was treated as local redaction")
	}
	// Empty local class policy and expired destination contracts both keep an
	// explicitly labelled request inside the node.
	class := context.WithValue(t.Context(), gatewayDataClassKey{}, "public")
	body := []byte(`{"model":"enterprise","messages":[{"role":"user","content":"announcement"}]}`)
	if externalTextAllowed(class, nil, body, c.Models[0], Request{}, Decision{}, time.Now()) || externalTextAllowed(class, []string{"public"}, body, c.Models[0], Request{}, Decision{}, time.Now().Add(2*time.Hour)) {
		t.Fatal("external call allowed without current local operator approval")
	}
	for _, bound := range []Request{{DocumentIDs: []string{"doc"}}, {sourceEvidence: []SourceEvidence{{DocumentID: "doc"}}}} {
		if externalTextAllowed(class, []string{"public"}, body, c.Models[0], bound, Decision{}, time.Now()) {
			t.Fatal("a declared class authorized source-bound data")
		}
	}
}

func TestGatewayFallbackPreservesCustomerNetwork(t *testing.T) {
	c := fixture()
	h := gatewayHandler{runtime: &runtimeHandler{options: RuntimeOptions{Targets: map[string]Target{"model": {URL: "private"}, "othermodel": {URL: "external"}}, externalTextClasses: map[string][]string{"external": {"public"}}}}}
	if h.fallbackPreservesLocality(c, "enterprise", "public") || !h.fallbackPreservesLocality(c, "public", "enterprise") {
		t.Fatal("unsafe cross-boundary fallback")
	}
	for _, tc := range []struct {
		url            string
		approved, want bool
	}{
		{"https://10.0.3.4", true, true}, {"https://10.0.3.4", false, false}, {"https://203.0.113.8", true, false}, {"https://private-name.example", true, false},
	} {
		if (BifrostProfile{BaseURL: tc.url, PrivateEndpointApproved: tc.approved}).customerLocal() != tc.want {
			t.Fatal("incorrect destination boundary", tc.url)
		}
	}
	if _, err := dialCustomerNetwork(t.Context(), "tcp", "203.0.113.8:443"); err == nil {
		t.Fatal("public media/tool destination dialled")
	}
}
