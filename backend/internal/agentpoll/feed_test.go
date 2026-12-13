package agentpoll

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFeedBindsEndpointsAndSeparateCredentials(t *testing.T) {
	const customer = "https://customer.invalid/v1/latest"
	const platform = "https://platform.invalid"
	for _, bad := range []string{"", "http://customer.invalid", "http://localhost:8888", platform + "/path", "https://PLATFORM.INVALID.:443/latest", "https://customer.invalid:0", "https://customer.invalid:65536", "https://customer.invalid:", "https://secret@customer.invalid", customer + "?secret", customer + "#", customer + "?", customer + "#secret", customer + "/%2f", customer + "/%00"} {
		_, e := NewFeed(bad, "source-private", platform, "platform-private", true)
		if e == nil || strings.Contains(e.Error(), "private") || strings.Contains(e.Error(), "secret") {
			t.Error("invalid input accepted or echoed")
		}
	}
	for _, token := range []string{"", strings.Repeat("a", 8193), "source\r\n", "platform-private", "secret extra"} {
		if _, e := NewFeed(customer, token, platform, "platform-private", false); e == nil {
			t.Error("invalid credentials")
		}
	}
	if _, e := NewFeed(customer, "source-key", platform+"/v1", "platform-private", false); e == nil {
		t.Error("platform path accepted")
	}
	if _, e := NewFeed(customer, "source-key", platform, "platform-private", false); e != nil {
		t.Fatal(e)
	}
	if _, e := NewFeed("http://[::ffff:127.0.0.1]:8890/source", "source-key", "http://127.0.0.1:8890", "platform-private", true); e == nil {
		t.Error("same IP alias accepted")
	}
}

func TestFeedRejectsRedirectsCachesPartialBodiesAndBusyResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer source-private" ||
			r.Header.Get("Cache-Control") != "no-cache, no-store" || r.Header.Get("Accept") != "application/json" || r.URL.RawQuery != "" {
			t.Error("bad request")
		}
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
			return
		case "/other":
			t.Error("unexpected redirect")
		case "/cached":
			w.Header().Set("Age", "5")
		case "/double":
			w.Header().Add("Content-Type", "text/plain")
		case "/encoded":
			w.Header().Set("Content-Encoding", "gzip")
		case "/large":
			w.(http.Flusher).Flush()
			w.Write([]byte(strings.Repeat("x", 300)))
		case "/partial":
			w.WriteHeader(206)
		case "/busy":
			w.Header().Set("Retry-After", "1800")
			w.WriteHeader(429)
		case "/busy-long":
			w.Header().Set("Retry-After", "99999999")
			w.WriteHeader(503)
		case "/valid":
			w.Write([]byte("{}"))
			return
		}
		w.Write([]byte("private-body"))
	}))
	defer server.Close()
	client := Client()
	defer client.CloseIdleConnections()
	if client.Transport.(*http.Transport).Proxy != nil || client.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify {
		t.Fatal("unsafe client")
	}
	for _, path := range []string{"/valid", "/redirect", "/cached", "/double", "/encoded", "/large", "/partial", "/busy", "/busy-long"} {
		feed, e := NewFeed(server.URL+path, "source-private", "https://platform.invalid", "platform-private", true)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := feed.Fetch(t.Context(), client, 64)
		if path == "/valid" {
			if e != nil || string(raw) != "{}" {
				t.Fatal("valid JSON lost", e)
			}
			continue
		}
		if !errors.Is(e, ErrSource) || raw != nil || strings.Contains(e.Error(), "private") || strings.Contains(e.Error(), server.URL) {
			t.Fatal(path, "bad failure result")
		}
		if path == "/busy" && Delay(time.Minute, 1, e) != 30*time.Minute || path == "/busy-long" && Delay(time.Minute, 1, e) != 24*time.Hour {
			t.Fatal("retry-after lost")
		}
	}
}

func TestBoundedLoopCancellationAndRetryRecovery(t *testing.T) {
	if Delay(time.Minute, 7, ErrSource) != 32*time.Minute || Delay(time.Minute, 8, nil) != time.Minute || Delay(6*time.Hour, 4, ErrSource) != 6*time.Hour {
		t.Fatal("invalid backoff")
	}
	n := 0
	collect := func(ctx context.Context) error { n++; return ErrSource }
	for _, interval := range []time.Duration{time.Second, 25 * time.Hour} {
		if Run(t.Context(), interval, true, collect, nil) == nil || n != 0 {
			t.Fatal("bad cadence ran")
		}
	}
	if !errors.Is(Run(t.Context(), time.Minute, true, collect, nil), ErrSource) || n != 1 {
		t.Fatal("single run not propagated")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !errors.Is(Run(ctx, 30*time.Second, false, collect, func(err error) { cancel() }), context.Canceled) || n != 2 {
		t.Fatal("canceled loop repeated")
	}
}
