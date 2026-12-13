package store

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestPrivacyReportProjectsNestedHistory(t *testing.T) {
	const marker = "customer-private-document"
	raw := ComplianceReport{Workspace: ReportWorkspace{Slug: marker, Name: marker}, Scope: ReportScope{Source: &ReportSource{JobID: 4, Source: marker, RunID: marker}}, Counts: ReportCounts{Total: 1}, Checks: []ReportCheck{{Check: Check{ID: 3, AssetName: marker, Note: marker, Status: "draft"}, Evidence: []Evidence{{ID: 5, Kind: "observation", Summary: marker, SourceRecord: marker, Postgres: &PostgresObservation{Database: marker, ColumnCount: 4}}}, Events: []CheckEvent{{Note: marker, Actor: marker, Action: marker}}}}, Operations: &ReportOperations{Controls: []ControlAction{{Reason: marker, Spec: ControlSpec{Role: marker}}}, SecurityEvents: []OperationsSecurityEvent{{SecurityEventInput: SecurityEventInput{ObservedAt: time.Now().UTC(), Route: marker, Count: 1}}}}}
	projected := resultComplianceReport(raw)
	b, err := json.Marshal(projected)
	if err != nil || bytes.Contains(b, []byte(marker)) || projected.Counts.Total != 1 || projected.Checks[0].Evidence[0].Postgres.ColumnCount != 4 {
		t.Fatal("report contained source metadata or lost counts")
	}
	again, err := json.Marshal(resultComplianceReport(projected))
	if err != nil || !bytes.Equal(b, again) {
		t.Fatal("archive projection changes when re-read")
	}
}

func TestAssessmentReportReferencesPreserveOnlyWorkflowResults(t *testing.T) {
	const label = "legacy-custom-title"
	for _, tc := range []struct{ kind, status, wantKind, wantStatus string }{{"pia", "submitted", "pia", "submitted"}, {"ai", "needs_work", "ai", "needs_work"}, {"cross_border", "approved", "cross_border", "approved"}, {"business_change", "draft", "business_change", "draft"}, {"", "", "", ""}, {label, label, "", ""}} {
		r := ComplianceReport{AssessmentReferences: &ReportAssessmentReferences{Basis: label, Items: []ReportAssessmentReference{{ID: 9, Title: label, Kind: tc.kind, Status: tc.status}}}}
		ref := resultComplianceReport(r).AssessmentReferences.Items[0]
		if ref.ID != 9 || ref.Title != "" || ref.Kind != tc.wantKind || ref.Status != tc.wantStatus {
			t.Fatalf("incorrect workflow projection: %+v", ref)
		}
	}
}
