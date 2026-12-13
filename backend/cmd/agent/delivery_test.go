package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func TestAgentRetriesSameObservation(t *testing.T) {
	var requests [][]byte
	var lock sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/api/v1/automation/runs" ||
			req.Header.Get("Authorization") != "Bearer sample-collector-token" {
			t.Error("unexpected request")
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
		}
		lock.Lock()
		defer lock.Unlock()
		requests = append(requests, body)
		if len(requests) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var sent runResult
		if json.Unmarshal(body, &sent) != nil {
			t.Error("invalid payload")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": 1, "jobId": 1, "status": "success", "runId": sent.RunID, "observedAt": sent.ObservedAt.Truncate(time.Microsecond)})
	}))
	defer server.Close()
	client, err := newDelivery(directHTTPClient(time.Second), server.URL, "sample-collector-token", true, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SCARLET_CATALOG_KEY_HEX", fmt.Sprintf("%064x", 1))
	scans := 0
	collect := assetCollector("postgresql", "示例", func(context.Context) ([]collector.Asset, error) {
		scans++
		return []collector.Asset{{SourceRef: "app.logs", Name: "logs"}}, nil
	})
	if err := collectAndDeliver(t.Context(), "postgresql", collect, client); err != nil {
		t.Fatal(err)
	}
	lock.Lock()
	defer lock.Unlock()
	if scans != 1 || len(requests) != 2 || !bytes.Equal(requests[0], requests[1]) {
		t.Fatalf("expected one scan with an identical retry, got %d scans and %d requests", scans, len(requests))
	}
	var result runResult
	if err := json.Unmarshal(requests[0], &result); err != nil || len(result.RunID) != 32 ||
		result.Provider != "postgresql" || result.ObservedAt.IsZero() || len(result.Assets) == 0 ||
		result.Feishu != nil || result.ErrorCode != "" {
		t.Fatal("invalid run envelope")
	}
}

func TestAgentDoesNotSendCredentialToRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("followed redirect")
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	client, err := newDelivery(directHTTPClient(time.Second), redirect.URL, "sample-collector-token", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.submit(t.Context(), runResult{RunID: "run"}); err == nil {
		t.Fatal("accepted redirect")
	}
	for _, origin := range []string{"http://example.com", "http://localhost", "https://user:pass@example.com", "https://example.com/extra"} {
		if _, err := newDelivery(nil, origin, "sample-collector-token", true, false); err == nil {
			t.Errorf("allowed unsafe origin %s", origin)
		}
	}
}

func TestRunReceiptRejectsUnboundOrAmbiguousSuccess(t *testing.T) {
	when := time.Date(2026, 12, 12, 0, 1, 0, 123456789, time.UTC)
	expected := runResult{Provider: "postgresql", ObservedAt: when, RunID: "job-observation"}
	ok := `{"id":2,"jobId":1,"status":"success","runId":"job-observation","observedAt":"2026-12-12T00:01:00.123456Z"}`
	confirmed := func(body string, code int) bool {
		r := &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(body))}
		return confirmsRun(r, expected)
	}
	if !confirmed(ok, 200) || confirmed(ok, 204) {
		t.Fatal("bad result status check")
	}
	for _, bad := range []string{"", "{}", "<html>ok</html>", ok + "{}", ok + strings.Repeat(" ", 8192),
		strings.Replace(ok, "job-observation", "foreign", 1), strings.Replace(ok, "123456", "123457", 1),
		strings.Replace(ok, "\"jobId\":1", "\"jobId\":0", 1), strings.Replace(ok, "\"id\":2", "\"ID\":0,\"id\":2", 1),
		strings.Replace(ok, "success", "error", 1)} {
		if confirmed(bad, 200) {
			t.Fatal("unbound result accepted")
		}
	}
	expected.ErrorCode = "source_unavailable"
	fail := strings.Replace(ok, `"success"`, `"error","code":"source_unavailable"`, 1)
	if confirmed(ok, 200) || !confirmed(fail, 200) || confirmed(strings.Replace(fail, "source_unavailable", "wrong-code", 1), 200) {
		t.Fatal("bad failure receipt")
	}
}

func TestInventoryDockerRestrictedToFixedService(t *testing.T) {
	for _, origin := range []string{"https://outside.example.invalid", "http://app:8080/path", "http://app:8080?query=invalid", "http://127.0.0.1:8890", "http://sample-db:5432"} {
		if _, err := newDelivery(nil, origin, "token", false, true); err == nil {
			t.Fatal("local mode escaped the platform service")
		}
	}
	if _, err := newDelivery(nil, "http://app:8080", "token", false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := newDelivery(nil, "http://app:8080", "token", false, false); err == nil {
		t.Fatal("production mode used plaintext")
	}
}
