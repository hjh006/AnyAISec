package aidranalysis

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalModelWithBoundedReview(t *testing.T) {
	events := gateway("sensitive_read", "model", "tool", "credential_rebind")
	events[0].ID = "gateway:SECRET_ID"
	f := finding(t, events, "sensitive_model_tool")
	f.Title = "SECRET_TITLE"
	f.Recommendation = "SECRET_NOTE"
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", "")
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "")
	offline := InvestigateOffline(f, events)
	if !reflect.DeepEqual(Investigate(t.Context(), f, events), offline) {
		t.Fatal("optional model not disabled by default")
	}
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		payload, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "" || !json.Valid(payload) {
			t.Error("unexpected model request")
		}
		for _, token := range []string{"SECRET", "test-subject", "gateway:", "2026-", "2026\\u002d", "observedAt", "entityRef", "evidence", "tools"} {
			if strings.Contains(string(payload), token) {
				t.Errorf("unexpected model input %q", token)
			}
		}
		for _, token := range []string{"gateway/tool", "gateway/credential_rebind", "sensitive_model_tool", "choices", "spanSeconds"} {
			if !strings.Contains(string(payload), token) {
				t.Errorf("missing bounded fact %q", token)
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"3,2","tool_calls":null},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", srv.URL+"/v1/chat/completions")
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "fixture-v1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	plan := Investigate(t.Context(), f, events)
	if calls.Load() != 1 || plan.Mode != "local_model" || plan.Focus == offline.Focus || len(plan.Steps) != 6 || !strings.Contains(plan.Steps[2].Summary, "凭据变更") || !strings.Contains(plan.Steps[3].Summary, "资料") || !strings.Contains(plan.Gaps[len(plan.Gaps)-2], "变更审批") {
		t.Fatalf("bad hypothesis selection: %+v", plan)
	}
	for _, i := range []int{0, 1, 4, 5} {
		if !reflect.DeepEqual(plan.Steps[i], offline.Steps[i]) {
			t.Fatalf("model altered %s", plan.Steps[i].Role)
		}
	}
	InvestigateOffline(f, events)
	Investigate(t.Context(), f, events[1:])
	if calls.Load() != 1 {
		t.Fatal("offline or incomplete evidence called model")
	}
}

func TestMalformedRepliesAndNoRedirect(t *testing.T) {
	events := gateway("injection", "tool")
	f := finding(t, events, "injection_then_tool")
	offline := InvestigateOffline(f, events)
	offline.Mode = "fallback"
	var redirects atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
	defer target.Close()
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "test")
	for _, tc := range []struct {
		name, reply string
		status      int
	}{
		{"duplicate", `{"choices":[{"message":{"content":"2,2"}}]}`, 200},
		{"too_many", `{"choices":[{"message":{"content":"1,2,3"}}]}`, 200},
		{"bad_index", `{"choices":[{"message":{"content":"1,9"}}]}`, 200},
		{"zero", `{"choices":[{"message":{"content":"0"}}]}`, 200},
		{"commentary", `{"choices":[{"message":{"content":"1 untrusted"}}]}`, 200},
		{"interrupted", `{"choices":[{"message":{"content":"1"},"finish_reason":"length"}]}`, 200},
		{"tool_call", `{"choices":[{"message":{"content":"2","tool_calls":[{}]}}]}`, 200},
		{"function_call", `{"choices":[{"message":{"content":"3","function_call":{}}}]}`, 200},
		{"multiple", `{"choices":[{"message":{"content":"1"}},{"message":{"content":"2"}}]}`, 200},
		{"trailing", `{"choices":[{"message":{"content":"1"}}]}{}`, 200},
		{"oversized", strings.Repeat(" ", 1<<15) + `{"choices":[{"message":{"content":"1"}}]}`, 200},
		{"redirect", "", 307},
		{"error", "", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 307 {
					http.Redirect(w, r, target.URL, 307)
					return
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.reply)
			}))
			defer server.Close()
			t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", server.URL+"/v1/chat/completions")
			plan := Investigate(t.Context(), f, events)
			if !reflect.DeepEqual(plan, offline) {
				t.Errorf("unexpected model influence: %+v", plan)
			}
		})
	}
	if redirects.Load() != 0 {
		t.Fatal("followed model redirect")
	}
}

func TestModelGuardrails(t *testing.T) {
	events := gateway("sensitive_read", "tool")
	f := finding(t, events, "sensitive_then_tool")
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "test")
	for _, url := range []string{
		"http://localhost:80/v1/chat/completions",
		"https://127.0.0.1:80/v1/chat/completions",
		"http://127.0.0.1:9090/v1/chat/completions?other=1",
		"http://anon@127.0.0.1:9090/v1/chat/completions",
		"http://[::1]:9090/v1/chat/completions#",
		"http://example.invalid:80/v1/chat/completions",
	} {
		if loopbackURL.MatchString(url) {
			t.Errorf("allowed noncanonical URL %s", url)
		}
	}
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", "http://[::1]:99999/v1/chat/completions")
	if plan := Investigate(t.Context(), f, events); plan.Mode != "fallback" {
		t.Error("allowed out-of-range port")
	}
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"2"}}]}`)
	}))
	defer server.Close()
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", server.URL+"/v1/chat/completions")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if plan := Investigate(ctx, f, events); plan.Mode != "fallback" || calls.Load() != 0 {
		t.Fatal("cancelled request reached model")
	}
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "bad\nname")
	if plan := Investigate(t.Context(), f, events); plan.Mode != "fallback" || calls.Load() != 0 {
		t.Fatal("bad model configuration accepted")
	}
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "test")
	for range cap(localSlots) {
		localSlots <- struct{}{}
	}
	plan := Investigate(t.Context(), f, events)
	for range cap(localSlots) {
		<-localSlots
	}
	if plan.Mode != "fallback" || calls.Load() != 0 {
		t.Fatal("ignored local capacity limit")
	}
	if plan = Investigate(t.Context(), f, events); plan.Mode != "local_model" || len(plan.Steps) != 5 || calls.Load() != 1 {
		t.Fatalf("single hypothesis not handled: %+v", plan)
	}
}

func TestContextDeadline(t *testing.T) {
	events := gateway("tool_unknown")
	f := finding(t, events, "tool_unknown")
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer server.Close()
	defer close(release)
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "test")
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", server.URL+"/v1/chat/completions")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if plan := Investigate(ctx, f, events); plan.Mode != "fallback" || ctx.Err() == nil {
		t.Fatal("request deadline not respected")
	}
}
