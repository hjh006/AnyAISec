package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestOperationsReportListUsesBoundSummary(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug)))
	source, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, "Synthetic collector", "fixture-service", "gateway", hash)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(-time.Minute)
	fields := make([]runtimesecurity.DataField, 24)
	for i := range fields {
		fields[i] = runtimesecurity.DataField{Name: fmt.Sprintf("field_%02d", i), Location: "request", Category: "email", Method: "metadata", Count: 1, Observed: 1}
	}
	observations := make([]runtimesecurity.Observation, 64)
	for i := range observations {
		observations[i] = runtimesecurity.Observation{ObservedAt: now.Add(time.Duration(i) * time.Millisecond), Method: "POST", Route: "/fixture", Status: 202, DataFields: fields}
	}
	if _, err = f.repo.DeliverRuntimeBatch(ctx, "gateway", hash, hash, observations); err != nil {
		t.Fatal(err)
	}
	scope := RuntimeEvidenceScope{SourceID: source.ID, From: now.Add(-time.Second), To: now.Add(time.Second)}
	report, err := f.repo.CreateOperationsReport(ctx, f.ws.ID, f.user.ID, OperationsReportInput{Title: "Synthetic report", Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	list := func() time.Duration {
		t.Helper()
		start := time.Now()
		for i := 0; i < 3; i++ {
			rows, err := f.repo.ListOperationsReports(ctx, f.ws.ID, f.user.ID, scope)
			if err != nil || len(rows) != 1 || rows[0].SnapshotDigest != report.SnapshotDigest || rows[0].Window.Total != int64(len(observations)) || rows[0].Window.Items != nil {
				t.Fatal("list entry lost report identity or retained full evidence", err)
			}
		}
		return time.Since(start)
	}
	var fullBytes, summaryBytes int
	err = f.pool.QueryRow(ctx, `SELECT octet_length(snapshot::text),octet_length(list_summary::text) FROM plume.operations_investigation_reports WHERE id=$1`, report.ID).Scan(&fullBytes, &summaryBytes)
	if err != nil || fullBytes < 50000 || summaryBytes > fullBytes/10 {
		t.Fatal("list entry still carries the detailed evidence", fullBytes, summaryBytes, err)
	}
	fast := list()
	// An altered cached projection cannot provide a different report or private string.
	if _, err = f.pool.Exec(ctx, `UPDATE plume.operations_investigation_reports SET list_summary=jsonb_set(list_summary,'{title}','"private fixture"') WHERE id=$1`, report.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.ListOperationsReports(ctx, f.ws.ID, f.user.ID, scope); !errors.Is(err, ErrConflict) {
		t.Fatal("changed list summary trusted", err)
	}
	// An old writer need not know about list metadata. Any archive assignment
	// invalidates the summary; subsequent reads verify the original snapshot.
	if _, err = f.pool.Exec(ctx, `UPDATE plume.operations_investigation_reports SET snapshot=snapshot WHERE id=$1`, report.ID); err != nil {
		t.Fatal(err)
	}
	original := list()
	t.Logf("one 64-observation report: wire input %d vs %d bytes; 3 list reads %v vs fallback %v", summaryBytes, fullBytes, fast, original)
	if _, err = f.pool.Exec(ctx, `UPDATE plume.operations_investigation_reports SET snapshot=jsonb_set(snapshot,'{title}','"changed"') WHERE id=$1`, report.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.ListOperationsReports(ctx, f.ws.ID, f.user.ID, scope); !errors.Is(err, ErrConflict) {
		t.Fatal("changed archive trusted", err)
	}
}
