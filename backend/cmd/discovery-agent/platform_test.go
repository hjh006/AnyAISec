package main

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestPlatformLocalDockerIsFixedService(t *testing.T) {
	for _, endpoint := range []string{"http://app:8080", "http://app:8080/"} {
		if e := validatePlatform(endpoint, false, true); e != nil {
			t.Fatal(e)
		}
	}
	for _, endpoint := range []string{"http://10.0.0.4:8080", "http://example.com:8080", "https://example.com", "http://app:8081", "http://app.evil:8080", "http://user@app:8080", "http://app:8080/api", "http://127.0.0.1:8080", "http://app:8080?x=1"} {
		if e := validatePlatform(endpoint, true, true); e == nil {
			t.Fatalf("Docker mode accepted %s", endpoint)
		}
	}
	if validatePlatform("http://app:8080", true, false) == nil {
		t.Fatal("loopback mode expanded to Docker hostname")
	}
	if validatePlatform("http://127.0.0.1:8890", true, false) != nil {
		t.Fatal("literal loopback development rejected")
	}
	if validatePlatform("https://example.com", false, false) != nil {
		t.Fatal("production HTTPS rejected")
	}
}

type responseTransport func(*http.Request) (*http.Response, error)

func (f responseTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestPlatformResponseIsOneBoundedDocumentAndErrorsAreSafe(t *testing.T) {
	for _, body := range []string{
		`{"observedAt":"synthetic-log-canary"}`,
		`{"id":1} {"extra":"synthetic-log-canary"}`,
		`{"id":1}` + strings.Repeat(" ", 4<<20),
	} {
		p := platformClient{client: &http.Client{Transport: responseTransport(func(*http.Request) (*http.Response, error) {
			return reply(200, body), nil
		})}, endpoint: "https://example.invalid"}
		var run store.DiscoveryRun
		if err := p.post(t.Context(), "/test", []byte("{}"), &run); err == nil || strings.Contains(err.Error(), "synthetic-log-canary") {
			t.Error("invalid response was accepted or decoder disclosed remote response text")
		}
	}
}

func TestPlatformClaimResponse(t *testing.T) {
	for _, tc := range []struct {
		body        string
		valid, task bool
	}{
		{`{"claim":null}`, true, false},
		{`{"claim":{"sourceId":1,"revision":2,"runRef":"0123456789abcdef0123456789abcdef"}}`, true, true},
		{`{}`, false, false},
		{`{"claim":{}}`, false, false},
		{`{"claim":{"sourceId":1,"revision":2,"runRef":"synthetic-log-canary"}}`, false, false},
	} {
		p := platformClient{client: &http.Client{Transport: responseTransport(func(*http.Request) (*http.Response, error) {
			return reply(200, tc.body), nil
		})}, endpoint: "https://example.invalid"}
		claim, err := p.claim(t.Context())
		if (err == nil) != tc.valid || (claim != nil) != tc.task {
			t.Fatalf("claim contract mismatch: valid=%t task=%t", tc.valid, tc.task)
		}
	}
}

func TestSubmissionChecksReceiptAndRetriesIdenticalBody(t *testing.T) {
	submission := store.DiscoverySubmission{SourceID: 1, Revision: 2, RunRef: "0123456789abcdef0123456789abcdef", Status: "error", ErrorCode: "collection_failed"}
	const ack = `{"id":3,"sourceId":1,"revision":2,"runRef":"0123456789abcdef0123456789abcdef","status":"error"}`
	for _, tc := range []struct {
		name             string
		firstStatus      int
		body, retryAfter string
		wantCalls        int
		valid            bool
	}{
		{"valid", 200, ack, "", 1, true},
		{"lost_ack", 0, ack, "", 2, true},
		{"unavailable", 503, ack, "", 2, true},
		{"consecutive_outage", 502, ack, "", 3, true},
		{"retry_after", 503, ack, "60", 1, false},
		{"obsolete_lease", 409, ack, "", 1, false},
		{"auth_denied", 401, ack, "", 1, false},
		{"empty", 200, "{}", "", 1, false},
		{"wrong_id", 200, strings.Replace(ack, `"id":3`, `"id":0`, 1), "", 1, false},
		{"wrong_source", 200, strings.Replace(ack, `"sourceId":1`, `"sourceId":2`, 1), "", 1, false},
		{"wrong_revision", 200, strings.Replace(ack, `"revision":2`, `"revision":3`, 1), "", 1, false},
		{"wrong_run", 200, strings.Replace(ack, "0123456789abcdef0123456789abcdef", "synthetic-log-canary", 1), "", 1, false},
		{"wrong_status", 200, strings.Replace(ack, "error", "synthetic-log-canary", 1), "", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bodies []string
			p := platformClient{client: &http.Client{Transport: responseTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != discoveryResultsPath || req.Header.Get("Authorization") != "Bearer synthetic-token" {
					t.Fatal("submission endpoint or authorization mismatch")
				}
				b, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatal(err)
				}
				req.Body.Close()
				bodies = append(bodies, string(b))
				if len(bodies) == 1 || (tc.firstStatus == 502 && len(bodies) == 2) {
					if tc.firstStatus == 0 {
						return nil, errors.New("synthetic-log-canary")
					}
					r := reply(tc.firstStatus, tc.body)
					r.Header = http.Header{}
					if tc.retryAfter != "" {
						r.Header.Set("Retry-After", tc.retryAfter)
					}
					return r, nil
				}
				return reply(200, ack), nil
			})}, endpoint: "https://example.invalid", token: "synthetic-token"}
			err := p.submit(t.Context(), submission)
			if (err == nil) != tc.valid || (err != nil && strings.Contains(err.Error(), "synthetic-log-canary")) || len(bodies) != tc.wantCalls {
				t.Fatalf("incorrect submission result, calls=%d", len(bodies))
			}
			for _, b := range bodies {
				if b != bodies[0] {
					t.Fatal("retry changed submission")
				}
			}
		})
	}
}

func TestSubmissionDeadlineFitsLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		p := platformClient{client: &http.Client{Timeout: 15 * time.Second, Transport: responseTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			<-r.Context().Done()
			return nil, r.Context().Err()
		})}, endpoint: "https://example.invalid"}
		start := time.Now()
		err := p.submit(t.Context(), store.DiscoverySubmission{})
		if !errors.Is(err, errPlatformUnavailable) || calls != 3 || time.Since(start) != 40*time.Second {
			t.Fatal("unbounded retry", err, calls, time.Since(start))
		}
	})
}
