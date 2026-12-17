package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestStartupRequiresSchemaBeforeStartingWorkers(t *testing.T) {
	var checked bool
	err := serve(serviceStores{}, func(ctx context.Context) error {
		checked = true
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > readinessTimeout {
			t.Error("unbounded startup probe")
		}
		return errors.New("private database diagnostic")
	}, "", "", "", false, "", "")
	if !checked || err == nil || err.Error() != "database is not ready; check access and apply required migrations before serving" {
		t.Fatalf("unexpected startup result: checked=%v error=%v", checked, err)
	}
}

func TestReadinessSharesOnlyOverlappingChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		shutdown, stop := context.WithCancel(t.Context())
		defer stop()
		release := make(chan struct{})
		var probes int
		handler, err := newHandler(http.NotFoundHandler(), "", sharedReadiness(shutdown, func(ctx context.Context) error {
			probes++
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}))
		if err != nil {
			t.Fatal(err)
		}
		request := func(ctx context.Context, path string) int {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", path, nil))
			if w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s probe returned a body or cacheable status", path)
			}
			return w.Code
		}
		parent := t.Context()
		leader, disconnect := context.WithCancel(parent)
		leaderStatus := make(chan int, 1)
		go func() { leaderStatus <- request(leader, "/readyz") }()
		synctest.Wait()
		const clients = 32
		results := make(chan int, clients)
		for range clients {
			go func() { results <- request(parent, "/readyz") }()
		}
		synctest.Wait()
		if probes != 1 || len(results) != 0 || request(parent, "/healthz") != 204 {
			t.Fatalf("overlapping requests made %d database probes", probes)
		}
		waiter, cancel := context.WithTimeout(parent, 50*time.Millisecond)
		defer cancel()
		if request(waiter, "/readyz") != 503 || probes != 1 || len(results) != 0 {
			t.Fatal("a short waiter deadline must not cancel the shared query")
		}
		disconnect()
		synctest.Wait()
		if <-leaderStatus != 503 || probes != 2 || len(results) != 0 {
			t.Fatalf("expected one replacement query after disconnect, got %d total", probes)
		}
		close(release)
		for range clients {
			if got := <-results; got != 204 {
				t.Fatalf("shared probe status = %d", got)
			}
		}
		if request(parent, "/readyz") != 204 || probes != 3 {
			t.Fatal("completed probes must not be cached")
		}
		stop()
		if request(parent, "/readyz") != 503 || probes != 3 || request(parent, "/healthz") != 204 {
			t.Fatal("draining must reject readiness without touching the database")
		}
	})
}

func TestReadinessRejectsLateSuccessOnShutdownOrTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		shutdown, stop := context.WithCancel(t.Context())
		defer stop()
		ready := sharedReadiness(shutdown, func(ctx context.Context) error {
			<-ctx.Done()
			return nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), readinessTimeout)
		defer cancel()
		if ready(ctx) == nil {
			t.Fatal("expired probe reported ready")
		}
		wake := make(chan error, 1)
		go func() { wake <- ready(t.Context()) }()
		synctest.Wait()
		stop()
		if <-wake == nil {
			t.Fatal("in-flight probe reported ready after shutdown")
		}
	})
}
