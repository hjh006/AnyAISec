package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestShutdownDrainsInFlightRequestBeforeReturning(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	started := make(chan struct{})
	release, finishRequest := context.WithCancel(context.Background())
	defer finishRequest()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release.Done():
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	})}
	shutdown, stop := context.WithCancel(context.Background())
	defer stop()
	listenerClosed, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		stopped <- serveUntilShutdown(shutdown, server, func() error {
			defer close(listenerClosed)
			return server.Serve(listener)
		}, 4*time.Second)
	}()
	status := make(chan int, 1)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		res, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			status <- 0
			return
		}
		res.Body.Close()
		status <- res.StatusCode
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not start")
	}
	stop()
	select {
	case <-listenerClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("listener did not stop")
	}
	select {
	case <-stopped:
		t.Fatal("server returned while the handler was still processing")
	case <-time.After(25 * time.Millisecond):
	}
	finishRequest()
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if got := <-status; got != http.StatusNoContent {
		t.Fatalf("in-flight request status = %d", got)
	}
}

func TestServeReturnsStartupError(t *testing.T) {
	bindErr := errors.New("listener unavailable")
	err := serveUntilShutdown(context.Background(), &http.Server{}, func() error { return bindErr }, time.Second)
	if !errors.Is(err, bindErr) {
		t.Fatalf("startup error = %v", err)
	}
}

func TestHTTPDiagnosticsCannotLogRequestData(t *testing.T) {
	server := &http.Server{}
	err := serveUntilShutdown(context.Background(), server, func() error {
		// net/http defaults to logging peer addresses, TLS errors and panic
		// values (including any request data in them) to the process logger.
		if server.ErrorLog == nil || server.ErrorLog.Writer() != io.Discard {
			t.Error("raw HTTP diagnostics may reach process logs")
		}
		return http.ErrServerClosed
	}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
}

func TestConsoleRoutes(t *testing.T) {
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("Scarlet Plume"), 0600); err != nil {
		t.Fatal(err)
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	handler, err := newHandler(api, web, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}

	for _, route := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/", http.StatusOK},
		{http.MethodHead, "/", http.StatusOK},
		{http.MethodPost, "/", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/v1/session", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/session", http.StatusUnauthorized},
		{http.MethodGet, "/scim/v2/local/ServiceProviderConfig", http.StatusUnauthorized},
		{http.MethodPost, "/scim/v2/local/Users", http.StatusUnauthorized},
		{http.MethodPatch, "/scim/v2/local/Groups/1", http.StatusUnauthorized},
		{http.MethodGet, "/healthz", http.StatusNoContent},
		{http.MethodGet, "/readyz", http.StatusNoContent},
		{http.MethodHead, "/readyz", http.StatusNoContent},
		{http.MethodPost, "/readyz", http.StatusMethodNotAllowed},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(route.method, route.path, nil))
		if w.Code != route.status {
			t.Errorf("%s %s: got %d, want %d", route.method, route.path, w.Code, route.status)
		}
	}
}

func TestReadinessReportsOnlyStatusAndKeepsLivenessIndependent(t *testing.T) {
	var probes int
	probeErr := errors.New("private dependency diagnostic")
	handler, err := newHandler(http.NotFoundHandler(), "", func(context.Context) error {
		probes++
		return probeErr
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, check := range []struct {
		path   string
		status int
		probes int
	}{
		{"/readyz", http.StatusServiceUnavailable, 1},
		{"/healthz", http.StatusNoContent, 1},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, check.path, nil))
		if response.Code != check.status || response.Body.Len() != 0 || response.Header().Get("Set-Cookie") != "" || probes != check.probes {
			t.Fatalf("%s returned status %d, body %q, cookie %q after %d probes",
				check.path, response.Code, response.Body.String(), response.Header().Get("Set-Cookie"), probes)
		}
		if check.path == "/readyz" && response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("readiness failure must not be cached")
		}
	}

	probeErr = nil
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if response.Code != http.StatusNoContent || response.Header().Get("Cache-Control") != "no-store" || probes != 2 {
		t.Fatalf("readiness did not recover: status %d after %d probes", response.Code, probes)
	}
}

func TestReadinessBoundsAndCancelsDatabaseProbe(t *testing.T) {
	handler, err := newHandler(http.NotFoundHandler(), "", func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > readinessTimeout {
			t.Fatal("database probe did not receive the readiness deadline")
		}
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, "/readyz", nil))
	if response.Code != http.StatusServiceUnavailable || response.Body.Len() != 0 {
		t.Fatalf("canceled readiness request returned status %d and body %q", response.Code, response.Body.String())
	}
}

func TestLocalDockerOrigin(t *testing.T) {
	const localOrigin = "http://127.0.0.1:8890"
	const containerAddress = "0.0.0.0:8080"

	if secure, err := validateOrigin(localOrigin, containerAddress, true, false); err != nil || secure {
		t.Fatalf("local Docker origin rejected: secure=%v err=%v", secure, err)
	}
	for _, tc := range []struct {
		origin string
		addr   string
		docker bool
	}{
		{localOrigin, containerAddress, false},
		{localOrigin, "0.0.0.0:80", true},
		{"https://example.com", containerAddress, true},
		{"http://example.com", containerAddress, true},
	} {
		if _, err := validateOrigin(tc.origin, tc.addr, tc.docker, false); err == nil {
			t.Errorf("unexpectedly allowed origin %s with address %s and Docker=%v", tc.origin, tc.addr, tc.docker)
		}
	}
}

func TestLocalDockerHTTPSCompanionOrigin(t *testing.T) {
	const addr = "0.0.0.0:8080"
	if err := validateLocalDockerHTTPSOrigin("https://127.0.0.1:18944", addr); err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{
		"http://127.0.0.1:18944", "https://localhost:18944", "https://example.com:18944", "https://127.0.0.1",
		"https://127.0.0.1:0", "https://127.0.0.1:018944", "https://127.0.0.1:18944/", "https://127.0.0.1:18944?test",
	} {
		if err := validateLocalDockerHTTPSOrigin(origin, addr); err == nil {
			t.Errorf("accepted origin %s outside the HTTPS companion profile", origin)
		}
	}
	if err := validateLocalDockerHTTPSOrigin("https://127.0.0.1:18944", "0.0.0.0:8081"); err == nil {
		t.Fatal("accepted alternate container listener")
	}
}

func TestCanonicalLocalhostOriginRequiresExplicitDevelopmentMode(t *testing.T) {
	for _, tc := range []struct {
		origin, addr          string
		docker, allow, secure bool
	}{
		{"http://localhost:18912", "127.0.0.1:8080", false, true, false},
		{"http://localhost", "127.0.0.1:8080", false, true, false},
		{"http://localhost:18912", "0.0.0.0:8080", true, false, false},
		{"http://127.0.0.1:18912", "127.0.0.1:8080", false, false, false},
		{"https://example.com", "0.0.0.0:8080", false, false, true},
		{"https://LOCALHOST", "0.0.0.0:8080", false, false, true},
	} {
		if secure, err := validateOrigin(tc.origin, tc.addr, tc.docker, tc.allow); err != nil || secure != tc.secure {
			t.Errorf("valid origin %q rejected or secure flag changed: %v %v", tc.origin, secure, err)
		}
	}
	for _, origin := range []string{"http://LOCALHOST:18912", "http://LocalHost:18912", "http://localhost.evil:18912", "http://child.localhost:18912", "http://localhost.:18912", "http://[localhost]:18912", "http://example.com:18912", "http://user@localhost:18912", "http://localhost:18912/", "http://localhost:18912?", "http://localhost:18912?a=b", "http://localhost:18912#fragment", "localhost:18912", "//localhost:18912", "http:localhost", "http://localhost:", "http://localhost:0", "http://localhost:65536", "http://localhost:0018912", "http://localhost:abc"} {
		for _, docker := range []bool{false, true} {
			if _, err := validateOrigin(origin, "0.0.0.0:8080", docker, true); err == nil {
				t.Errorf("unsafe or noncanonical development origin allowed: %q Docker=%v", origin, docker)
			}
		}
	}
	for _, tc := range []struct {
		addr          string
		docker, allow bool
	}{{"127.0.0.1:8080", false, false}, {"0.0.0.0:8080", false, true}, {"0.0.0.0:8081", true, false}} {
		if _, err := validateOrigin("http://localhost:18912", tc.addr, tc.docker, tc.allow); err == nil {
			t.Errorf("localhost broadened development mode/listener: %+v", tc)
		}
	}
}
