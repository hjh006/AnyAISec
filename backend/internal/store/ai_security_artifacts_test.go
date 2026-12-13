package store

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestAISecurityModelScanIndependentPublishGateAndInventory(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	reviewer := gatewayTestMember(t, f, "reviewer")
	operator := gatewayTestMember(t, f, "operator")
	publicKey, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog := aiTestConfig()
	// Scope the configured regression to the original model, so a passing regression
	// cannot satisfy the separate release condition for an enabled, undeployed model.
	model := aisecurity.Model{ID: "new-model", EndpointRef: "new-endpoint", Region: "CN", Enabled: true,
		Version: "v1", SourceRef: "private-registry/new-model", IntegrityDigest: strings.Repeat("a", 64)}
	catalog.Models = append(catalog.Models, model)
	scanner := aisecurity.ModelScanner{ID: "qa-scanner", PublicKey: hex.EncodeToString(publicKey), ProfileSHA256: strings.Repeat("b", 64)}
	policy := &aisecurity.ModelScanPolicy{RequiredModelIDs: []string{model.ID}, Scanners: []aisecurity.ModelScanner{scanner}}
	catalog.Policy.ArtifactProvenance = &aisecurity.ArtifactProvenancePolicy{ModelScan: policy}
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, operator, 0, catalog); !errors.Is(err, ErrForbidden) {
		t.Fatalf("operator registered scanner authority: %v", err)
	}
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 0, catalog); err != nil {
		t.Fatal(err)
	}
	policy.RequiredModelIDs = nil
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, operator, 1, catalog); !errors.Is(err, ErrForbidden) {
		t.Fatalf("operator removed mandatory admission: %v", err)
	}
	policy.RequiredModelIDs = []string{model.ID}
	pack, err := f.repo.ImportAISecurityRegressionPack(ctx, f.ws.ID, f.user.ID, "", BaselineAISecurityRegressionPack())
	if err != nil {
		t.Fatal(err)
	}
	gate, err := f.repo.RunAISecurityRegression(ctx, f.ws.ID, operator, pack.ID)
	if err != nil || !gate.GateEligible {
		t.Fatalf("unrelated model invalidated regression scope: %+v %v", gate, err)
	}
	if _, err := f.repo.PublishAISecurity(ctx, f.ws.ID, reviewer, 1, gate.ID, "Review required model evidence"); !errors.Is(err, ErrEvidenceRequired) {
		t.Fatalf("valid regression substituted for missing scan: %v", err)
	}
	before, err := f.repo.AISecurityArtifacts(ctx, f.ws.ID, reviewer)
	if err != nil || len(before.DraftModelScans) != 1 || before.DraftModelScans[0].Status != "evidence_missing" || len(before.PublishedModelScans) != 0 {
		t.Fatalf("artifact inventory does not show the missing draft scan: %+v %v", before, err)
	}
	now := time.Now().UTC()
	report := aisecurity.ModelScanAttestation{
		ModelID: model.ID, ModelVersion: model.Version, SourceRef: model.SourceRef, ArtifactSHA256: model.IntegrityDigest,
		ScannerID: scanner.ID, ProfileSHA256: scanner.ProfileSHA256, ReportSHA256: strings.Repeat("c", 64),
		Outcome: "completed_pass", ScannedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
	}
	report.Signature = hex.EncodeToString(ed25519.Sign(signer, aisecurity.ModelScanSignatureMessage(report)))
	policy.Attestations = []aisecurity.ModelScanAttestation{report}
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, operator, 1, catalog); err != nil {
		t.Fatal(err)
	}
	gate, err = f.repo.RunAISecurityRegression(ctx, f.ws.ID, operator, pack.ID)
	if err != nil || !gate.GateEligible {
		t.Fatalf("valid catalog failed regression: %+v %v", gate, err)
	}
	if _, err := f.repo.PublishAISecurity(ctx, f.ws.ID, reviewer, 2, gate.ID, "Review signed model scan and pinned version"); err != nil {
		t.Fatal(err)
	}
	after, err := f.repo.AISecurityArtifacts(ctx, f.ws.ID, reviewer)
	if err != nil || len(after.PublishedModelScans) != 1 || after.PublishedModelScans[0].Status != "passed" || after.PublishedModelScans[0].ReportSHA256 != report.ReportSHA256 {
		t.Fatalf("published artifact evidence missing: %+v %v", after, err)
	}
	report.ScannedAt, report.ExpiresAt = now.Add(-2*time.Hour), now.Add(-time.Hour)
	report.Signature = hex.EncodeToString(ed25519.Sign(signer, aisecurity.ModelScanSignatureMessage(report)))
	policy.Attestations[0] = report
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, operator, 2, catalog); err != nil {
		t.Fatal(err)
	}
	gate, err = f.repo.RunAISecurityRegression(ctx, f.ws.ID, operator, pack.ID)
	if err != nil || !gate.GateEligible {
		t.Fatalf("unrelated model invalidated regression scope: %+v %v", gate, err)
	}
	if _, err := f.repo.PublishAISecurity(ctx, f.ws.ID, reviewer, 3, gate.ID, "Review expired model evidence"); !errors.Is(err, ErrEvidenceRequired) {
		t.Fatalf("expired scan allowed publication: %v", err)
	}
	after, err = f.repo.AISecurityArtifacts(ctx, f.ws.ID, reviewer)
	if err != nil || after.PublishedRevision != 2 || len(after.DraftModelScans) != 1 || after.DraftModelScans[0].Status != "evidence_not_current" || len(after.PublishedModelScans) != 1 || after.PublishedModelScans[0].Status != "passed" {
		t.Fatalf("failed publish changed previous catalog evidence: %+v %v", after, err)
	}
}
