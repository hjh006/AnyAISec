package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestArtifactPollResumesOnlyPendingFindingsAndValidatesEverySnapshot(t *testing.T) {
	report := artifactScanFixture("dataset", time.Now())
	report.Findings = append(report.Findings, artifactScanFinding{RuleID: "private-second", Class: "integrity_violation", Severity: "low", Count: 1})
	pin := artifactScanPin{report.Kind, report.SHA256, report.ScannerID}
	var post, pulls, checks, summaries atomic.Int32
	var revoked atomic.Bool
	var secondID atomic.Value
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer customer-key" || r.Method != "GET" {
			t.Error("bad customer credential or method")
		}
		w.Header().Set("Content-Type", "application/json")
		snapshot := report
		switch pulls.Add(1) {
		case 3:
			snapshot.Findings = []artifactScanFinding{}
		case 4:
			snapshot.ScannerID = "private-wrong"
		case 5:
			snapshot.ReportID = "private-new"
			snapshot.Findings = snapshot.Findings[:1]
		}
		json.NewEncoder(w).Encode(snapshot)
	}))
	defer source.Close()
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == agentpoll.PreflightPath {
			var check agentpoll.PreflightRequest
			checks.Add(1)
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer receipt-key" || json.NewDecoder(r.Body).Decode(&check) != nil || check.Scope != (agentpoll.Scope{Channel: "artifact", AssetID: 23}) || len(check.Nonce) != 32 {
				t.Error("unexpected artifact preflight")
				w.WriteHeader(400)
				return
			}
			if revoked.Load() {
				w.WriteHeader(401)
				return
			}
			w.Header().Set(agentpoll.PreflightHeader, "v1."+check.Nonce)
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == store.ArtifactCheckPath {
			raw, _ := io.ReadAll(r.Body)
			var result store.ArtifactCheck
			n := summaries.Add(1)
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer receipt-key" || strings.Contains(string(raw), "private") || strings.Contains(string(raw), pin.SHA256) || json.Unmarshal(raw, &result) != nil || result.Method != "scanner_report" || result.IntervalSeconds != 900 || result.Kind != "dataset" || result.AssetID != 23 || n > 4 || result.Status != []string{"findings", "no_findings", "error", "findings"}[n-1] || result.Findings != []int{2, 0, 0, 1}[n-1] || (result.ScannedAt == nil) != (n == 3) {
				t.Error("invalid report summary")
				w.WriteHeader(400)
				return
			}
			w.Header().Set(store.ArtifactReceiptHeader, result.Receipt())
			w.WriteHeader(204)
			return
		}
		var event store.SecurityEventInput
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer receipt-key" || r.Method != "POST" || r.URL.Path != "/api/v1/operations/security-events" ||
			strings.Contains(string(body), "private") || json.Unmarshal(body, &event) != nil || event.AssetID != 23 {
			t.Error("bad event projection")
		}
		switch n := post.Add(1); n {
		case 2:
			secondID.Store(event.EventID)
			w.Header().Set("Retry-After", "1800")
			w.WriteHeader(503)
			return
		case 3:
			if secondID.Load() != event.EventID {
				t.Error("retried a confirmed finding")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"event": store.OperationsSecurityEvent{SecurityEventInput: event, ID: 12, SourceID: 7}, "replayed": false})
	}))
	defer receiver.Close()
	feed, e := agentpoll.NewFeed(source.URL, "customer-key", receiver.URL, "receipt-key", true)
	if e != nil {
		t.Fatal(e)
	}
	p := artifactPull{feed: feed, client: agentpoll.Client(), pin: pin, assetID: 23, endpoint: receiver.URL + "/api/v1/operations/security-events", token: "receipt-key", interval: 15 * time.Minute}
	defer p.client.CloseIdleConnections()
	if e := p.collect(t.Context()); e == nil || agentpoll.Delay(time.Minute, 1, e) != 30*time.Minute || len(p.pending) != 1 || post.Load() != 2 {
		t.Fatal("backpressure ignored", e)
	}
	if strings.Contains(string(p.pending[0]), "private") {
		t.Fatal("stored raw counterpart")
	}
	revoked.Store(true)
	if e := p.collect(t.Context()); e == nil || pulls.Load() != 1 || post.Load() != 2 || len(p.pending) != 1 {
		t.Fatal("revocation did not pause outstanding work")
	}
	revoked.Store(false)
	for i, want := range []int32{3, 3, 3, 4} {
		err := p.collect(t.Context())
		if (i == 2) != (err != nil) || post.Load() != want || len(p.pending) != 0 {
			t.Fatalf("cycle %d posts=%d: %v", i, post.Load(), err)
		}
	}
	revoked.Store(true)
	if e := p.collect(t.Context()); e == nil || pulls.Load() != 5 || post.Load() != 4 || checks.Load() != 8 || summaries.Load() != 4 {
		t.Fatal("revocation did not stop source reads", checks.Load())
	}
}
