package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Canonical unpadded base64url for 32 synthetic zero bytes.
const syntheticSourceToken = "spai_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestReceiptRejectsMalformedCredentialBeforeTransmission(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":1,"replayed":false}`)
	}))
	defer server.Close()
	for _, body := range []string{strings.Repeat("a", 42) + "@", strings.Repeat("a", 43)} {
		token := "spai_" + body
		count, err := forwardReceipts(t.Context(), strings.NewReader(projectedLine), server.Client(), server.URL, token, 1)
		if err == nil || strings.Contains(err.Error(), body) || count != 0 || calls.Load() != 0 {
			t.Fatal("malformed token was transmitted, exposed or accepted")
		}
	}
}

func TestReceiptRetriesTemporaryIngestionLimit(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != projectedLine {
			t.Error("retry must preserve the exact projected result")
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":2,"replayed":false}`)
	}))
	defer server.Close()
	count, err := forwardReceipts(t.Context(), strings.NewReader(projectedLine), server.Client(), server.URL, syntheticSourceToken, 1)
	if err != nil || count != 1 || calls.Load() != 2 {
		t.Fatalf("acknowledged=%d attempts=%d err=%v", count, calls.Load(), err)
	}
}

func TestResumeFromFirstUnacknowledgedPhysicalLine(t *testing.T) {
	second := strings.Replace(projectedLine, "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210", 1)
	input := strings.Join([]string{"", projectedLine, "", second}, "\n")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != second {
			t.Error("a previously acknowledged row was resent")
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":23,"replayed":false}`)
	}))
	defer server.Close()
	for _, from := range []int{0, 5} {
		n, err := forwardReceipts(t.Context(), strings.NewReader(input), server.Client(), server.URL, syntheticSourceToken, from)
		if err == nil || n != 0 || calls.Load() != 0 {
			t.Fatal("invalid resume line did not stop without sending")
		}
	}
	n, err := forwardReceipts(t.Context(), strings.NewReader(input), server.Client(), server.URL, syntheticSourceToken, 4)
	if err != nil || n != 1 || calls.Load() != 1 {
		t.Fatalf("resume acknowledged=%d attempts=%d err=%v", n, calls.Load(), err)
	}
}

func TestReceiptOriginRestrictsCredentialsAndCleartext(t *testing.T) {
	for _, value := range []string{"http://example.com", "https://user:password@example.com", "https://example.com?token=secret", "https://example.com/path", "https://example.com/#fragment"} {
		if _, err := receiptURL(value, true); err == nil {
			t.Fatalf("accepted invalid origin %q", value)
		}
	}
	if _, err := receiptURL("http://127.0.0.1:9000", false); err == nil {
		t.Fatal("loopback cleartext silently allowed")
	}
	if got, err := receiptURL("http://127.0.0.1:9000", true); err != nil || got != "http://127.0.0.1:9000"+receiptPath {
		t.Fatal("local fixture not supported")
	}
}

func TestReceiptForwardingNeverSendsUnknownContentAndDoesNotFollowRedirect(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), "private-original-canary") || !strings.Contains(string(body), `"code":"policy_denied"`) {
			t.Error("report did not project the original evidence")
		}
		if r.Header.Get("Authorization") != "Bearer "+syntheticSourceToken {
			t.Error("missing independent source authentication")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"replayed":false}`))
	}))
	defer upstream.Close()
	token := syntheticSourceToken
	if _, err := forwardReceipts(context.Background(), strings.NewReader(`{"input":"customer secret"}`), upstream.Client(), upstream.URL, token, 1); err == nil || calls != 0 {
		t.Fatal("unknown raw content reached platform")
	}
	if count, err := forwardReceipts(context.Background(), strings.NewReader(`{"eventId":"0123456789abcdef0123456789abcdef","observedAt":"2026-01-01T00:00:00Z","stage":"decision","requestId":"private-original-canary","decision":{"kind":"model","outcome":"deny","code":"private-original-canary","rules":["private-original-canary"]},"execution":{"attempted":false,"outcome":"not_attempted"}}`), upstream.Client(), upstream.URL, token, 1); err != nil || count != 1 || calls != 1 {
		t.Fatalf("receipt not acknowledged %d %v", count, err)
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, upstream.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	client := redirect.Client()
	if _, err := forwardReceipts(context.Background(), strings.NewReader(`{"eventId":"0123456789abcdef0123456789abcdef","observedAt":"2026-01-01T00:00:00Z","stage":"decision","requestId":"private-original-canary","decision":{"kind":"model","outcome":"deny","code":"private-original-canary","rules":["private-original-canary"]},"execution":{"attempted":false,"outcome":"not_attempted"}}`), client, redirect.URL, token, 1); err == nil || calls != 1 {
		t.Fatal("redirect exposed source token or falsely acknowledged receipt")
	}
}

const projectedLine = `{"version":1,"result":{"eventId":"0123456789abcdef0123456789abcdef","observedAt":"2026-12-12T00:00:00Z","stage":"decision","kind":"model","decision":"deny","code":"policy_denied","execution":{"attempted":false,"outcome":"not_attempted"}}}`

func TestReceiptRecoversLostAcknowledgement(t *testing.T) {
	const marker = "test-original-not-for-transport"
	const legacy = `{"eventId":"0123456789abcdef0123456789abcdef","observedAt":"2026-12-12T00:00:00Z","stage":"decision","requestId":"test-original-not-for-transport","decision":{"kind":"model","outcome":"deny","code":"policy_denied"},"execution":{"attempted":false,"outcome":"not_attempted"}}`
	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(body, []byte(marker)) || !bytes.Equal(body, []byte(projectedLine)) {
			t.Error("received unexpected result body")
		}
		w.Header().Set("Content-Type", "application/json")
		if attempts.Add(1) == 1 {
			// The platform accepted the result but the reply was truncated.
			w.Header().Set("Content-Length", "200")
			_, _ = io.WriteString(w, `{"id":1`)
			return
		}
		_, _ = io.WriteString(w, `{"id":1,"replayed":true}`)
	}))
	defer upstream.Close()
	count, err := forwardReceipts(t.Context(), strings.NewReader(legacy), upstream.Client(), upstream.URL, syntheticSourceToken, 1)
	if err != nil || count != 1 || attempts.Load() != 2 {
		t.Fatalf("count=%d sends=%d err=%v", count, attempts.Load(), err)
	}
}

func TestReceiptBatchStopsAtFirstUnacknowledgedLine(t *testing.T) {
	for _, tc := range []struct {
		status       int
		retryAfter   string
		wantAttempts int
	}{
		{http.StatusUnauthorized, "", 1}, {http.StatusConflict, "", 1}, {http.StatusServiceUnavailable, "120", 1}, {http.StatusBadGateway, "", 2}, {http.StatusTooManyRequests, "2", 1}, {http.StatusTooManyRequests, "", 2},
	} {
		t.Run(fmt.Sprintf("%d-retryAfter-%s", tc.status, tc.retryAfter), func(t *testing.T) {
			var sends atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if sends.Add(1) == 1 {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"id":1,"replayed":false}`)
					return
				}
				w.Header().Set("Retry-After", tc.retryAfter)
				http.Error(w, "sensitive-upstream-error-text", tc.status)
			}))
			defer upstream.Close()
			second := strings.Replace(projectedLine, "0123456789abcdef0123456789abcdef", "abcdef0123456789abcdef0123456789", 1)
			input := strings.Join([]string{"", projectedLine, "", second, projectedLine}, "\n")
			count, err := forwardReceipts(t.Context(), strings.NewReader(input), upstream.Client(), upstream.URL, syntheticSourceToken, 1)
			if count != 1 || sends.Load() != int32(1+tc.wantAttempts) || err == nil || !strings.Contains(err.Error(), "line 4") || strings.Contains(err.Error(), "sensitive-upstream-error-text") {
				t.Fatalf("count=%d sends=%d err=%v", count, sends.Load(), err)
			}
		})
	}
}

func TestReceiptAcknowledgementRequiresSourceProtocol(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, body string
		wantAccepted            bool
	}{
		{"created", "application/json; charset=utf-8", `{"id":1,"replayed":false}`, true},
		{"historical replay", "application/json", `{"replayed":true,"id":9223372036854775807}`, true},
		{"proxy", "text/html", `{"id":9,"replayed":true}`, false},
		{"missing replay flag", "application/json", `{"id":3}`, false},
		{"missing ID", "application/json", `{"replayed":false}`, false},
		{"zero ID", "application/json", `{"id":0,"replayed":true}`, false},
		{"null replay flag", "application/json", `{"id":1,"replayed":null}`, false},
		{"wrong key case", "application/json", `{"ID":1,"replayed":false}`, false},
		{"different response", "application/json", `{"id":3,"replayed":true,"body":"original-test-marker"}`, false},
		{"ambiguous id", "application/json", `{"id":0,"id":3,"replayed":true}`, false},
		{"ambiguous replay flag", "application/json", `{"id":3,"replayed":true,"replayed":false}`, false},
		{"extra document", "application/json", `{"id":1,"replayed":true}{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			got, err := forwardReceipts(t.Context(), strings.NewReader(projectedLine), server.Client(), server.URL, syntheticSourceToken, 1)
			if (err == nil) != tc.wantAccepted || (got == 1) != tc.wantAccepted || calls.Load() != 1 {
				t.Fatalf("accepted=%t count=%d calls=%d", err == nil, got, calls.Load())
			}
			if err != nil && strings.Contains(err.Error(), "original-test-marker") {
				t.Fatal("error echoed response body")
			}
		})
	}
}

func TestLegacyReceiptRejectsAmbiguousFieldsBeforeDelivery(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":1,"replayed":false}`)
	}))
	defer server.Close()
	const line = `{"eventId":"0123456789abcdef0123456789abcdef","observedAt":"2026-01-01T00:00:00Z","stage":"decision","requestId":"private-canary","decision":{"kind":"model","outcome":"deny","code":"policy_denied"},"execution":{"attempted":false,"outcome":"not_attempted"}}`
	for _, bad := range []string{
		strings.Replace(line, `"eventId":`, `"eventId":"private-canary","eventId":`, 1),
		strings.Replace(line, `"eventId":`, `"EventId":"private-canary","eventId":`, 1),
		strings.Replace(line, `"kind":`, `"kind":"private-canary","kind":`, 1),
		strings.Replace(line, `"code":`, `"Code":"private-canary","code":`, 1),
	} {
		count, err := forwardReceipts(t.Context(), strings.NewReader(bad), server.Client(), server.URL, syntheticSourceToken, 1)
		if count != 0 || err == nil || strings.Contains(err.Error(), "private-canary") || calls.Swap(0) != 0 {
			t.Error("ambiguous legacy record reached the wire or exposed contents")
		}
	}
}
