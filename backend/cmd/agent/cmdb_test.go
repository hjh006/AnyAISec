package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
)

func TestCMDBAgentKeepsInputsAtSource(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second)
	const originToken = "cmdb-read-token"
	const reportToken = "platform-job-token"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+originToken || r.URL.RawQuery != "" || r.Header.Get("Cache-Control") != "no-cache, no-store" {
			t.Error("source did not get a scoped direct request")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/busy" {
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprintf(w, `{"version":1,"source":"site-only","observedAt":"%s","records":[{"sourceRef":"private-app","name":"private-name","kind":"application","metadata":{"ownerTeam":"private-owner","description":"private-text"}}]}`, at.Format(time.RFC3339))
	}))
	defer upstream.Close()
	received := make(chan runResult, 2)
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/automation/runs" || r.Header.Get("Authorization") != "Bearer "+reportToken {
			t.Error("platform token or endpoint mismatch")
		}
		raw, _ := io.ReadAll(r.Body)
		for _, v := range []string{"private-", "site-only", originToken, upstream.URL} {
			if strings.Contains(string(raw), v) {
				t.Error("customer input in delivery")
			}
		}
		var result runResult
		if json.Unmarshal(raw, &result) != nil {
			t.Error("invalid body")
		}
		received <- result
		status := "success"
		if result.ErrorCode != "" {
			status = "error"
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": 2, "jobId": 1, "runId": result.RunID, "observedAt": result.ObservedAt.Truncate(time.Microsecond), "status": status, "code": result.ErrorCode})
	}))
	defer platform.Close()
	t.Setenv("SCARLET_CATALOG_KEY_HEX", strings.Repeat("4a", 32))
	t.Setenv("SCARLET_CMDB_API_TOKEN", originToken)
	t.Setenv("SCARLET_AGENT_URL", platform.URL)
	t.Setenv("SCARLET_AGENT_TOKEN", reportToken)
	client := directHTTPClient(3 * time.Second)
	defer client.CloseIdleConnections()
	report, err := newDelivery(client, platform.URL, reportToken, true, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/catalog", "/busy"} {
		t.Setenv("SCARLET_CMDB_API_URL", upstream.URL+path)
		get, err := sourceCollector(client, "cmdb", "site-only", "", nil, true, false, false)
		if err != nil {
			t.Fatal(err)
		}
		err = collectAndDeliver(t.Context(), "cmdb", get, report)
		if len(received) != 1 {
			t.Fatal("no receipt", err)
		}
		r := <-received
		if path == "/catalog" {
			if err != nil || r.CMDB == nil || r.CMDB.Version != 2 || !at.Equal(r.ObservedAt) || r.ErrorCode != "" {
				t.Fatal("projection or timestamp", err)
			}
		} else {
			var retry agentpoll.WaitError
			if !errors.As(err, &retry) || retry.After != time.Hour || r.CMDB != nil || r.ErrorCode != "collection_failed" {
				t.Fatal("busy response leaked partial data or lost delay", err)
			}
		}
	}
	t.Setenv("SCARLET_CMDB_API_TOKEN", reportToken)
	if _, err := cmdbCollector(client, "site-only", true); err == nil {
		t.Fatal("reused token accepted")
	}
}

func TestInventoryUnavailableOrDeniedNeverReadsSource(t *testing.T) {
	const token = "test-only-platform-token"
	binding, err := inventoryBinding("postgresql", "customer-source")
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{200, 204, 401, 403, 404, 429, 503} {
		var reads int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			if r.URL.Path != "/api/v1/automation/runs/preflight" || r.Header.Get("Authorization") != "Bearer "+token ||
				string(raw) != `{"bindingDigest":"`+binding+`"}` {
				t.Error("unexpected information or submission")
			}
			w.WriteHeader(status) // An unmarked 204 is not a verified binding.
		}))
		client, err := newDelivery(directHTTPClient(time.Second), server.URL, token, true, false)
		if err != nil {
			t.Fatal(err)
		}
		err = collectAuthorized(t.Context(), "postgresql", binding, func(context.Context, *runResult) error { reads++; return nil }, client)
		server.Close()
		if err == nil || reads != 0 {
			t.Fatal("read before verification", status)
		}
	}
}
