package aisecurity

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func modelScanFixture(t *testing.T, now time.Time) (Config, ed25519.PrivateKey) {
	t.Helper()
	key, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog := fixture()
	model := &catalog.Models[0]
	model.Version, model.SourceRef, model.IntegrityDigest = "v1", "private-registry/model", strings.Repeat("a", 64)
	scanner := ModelScanner{ID: "qa-scanner", PublicKey: hex.EncodeToString(key), ProfileSHA256: strings.Repeat("b", 64)}
	evidence := ModelScanAttestation{
		ModelID: model.ID, ModelVersion: model.Version, SourceRef: model.SourceRef, ArtifactSHA256: model.IntegrityDigest,
		ScannerID: scanner.ID, ProfileSHA256: scanner.ProfileSHA256, ReportSHA256: strings.Repeat("c", 64),
		Outcome: "completed_pass", ScannedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
	}
	evidence.Signature = hex.EncodeToString(ed25519.Sign(signer, ModelScanSignatureMessage(evidence)))
	catalog.Policy.ArtifactProvenance = &ArtifactProvenancePolicy{ModelScan: &ModelScanPolicy{
		RequiredModelIDs: []string{model.ID}, Scanners: []ModelScanner{scanner}, Attestations: []ModelScanAttestation{evidence},
	}}
	return catalog, signer
}

func TestModelScanAdmissionRequiresCurrentSignedEvidenceForExactPin(t *testing.T) {
	now := time.Now().UTC()
	catalog, signer := modelScanFixture(t, now)
	request := testRequest("model")
	request.ModelID, request.Input = "enterprise", `{"prompt":"hello"}`
	if err := ValidateConfig(catalog); err != nil {
		t.Fatal(err)
	}
	if result := Evaluate(catalog, request, now); result.Outcome != "allow" || !slices.Contains(result.Coverage, "model_scan_attestation_and_catalog_pin_verified") {
		t.Fatalf("valid model scan did not release the approved request: %+v", result)
	}
	for _, test := range []struct {
		name, status string
		change       func(*Config)
	}{
		{"missing", "evidence_missing", func(c *Config) { c.Policy.ArtifactProvenance.ModelScan.Attestations = nil }},
		{"unpinned", "model_pin_missing", func(c *Config) { c.Models[0].Version = "" }},
		{"weights changed", "model_pin_mismatch", func(c *Config) { c.Models[0].IntegrityDigest = strings.Repeat("d", 64) }},
		{"source changed", "model_pin_mismatch", func(c *Config) { c.Models[0].SourceRef = "another-registry/model" }},
		{"version changed", "model_pin_mismatch", func(c *Config) { c.Models[0].Version = "v2" }},
		{"scanner revoked", "scanner_profile_unapproved", func(c *Config) { c.Policy.ArtifactProvenance.ModelScan.Scanners = nil }},
		{"profile changed", "scanner_profile_unapproved", func(c *Config) {
			c.Policy.ArtifactProvenance.ModelScan.Scanners[0].ProfileSHA256 = strings.Repeat("d", 64)
		}},
		{"report changed", "signature_invalid", func(c *Config) {
			c.Policy.ArtifactProvenance.ModelScan.Attestations[0].ReportSHA256 = strings.Repeat("d", 64)
		}},
		{"expired", "evidence_not_current", func(c *Config) {
			e := &c.Policy.ArtifactProvenance.ModelScan.Attestations[0]
			e.ExpiresAt = now
			e.Signature = hex.EncodeToString(ed25519.Sign(signer, ModelScanSignatureMessage(*e)))
		}},
		{"future", "evidence_not_current", func(c *Config) {
			e := &c.Policy.ArtifactProvenance.ModelScan.Attestations[0]
			e.ScannedAt = now.Add(time.Minute)
			e.Signature = hex.EncodeToString(ed25519.Sign(signer, ModelScanSignatureMessage(*e)))
		}},
		{"failed", "scan_failed", func(c *Config) {
			e := &c.Policy.ArtifactProvenance.ModelScan.Attestations[0]
			e.Outcome = "completed_fail"
			e.Signature = hex.EncodeToString(ed25519.Sign(signer, ModelScanSignatureMessage(*e)))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := clone(catalog)
			test.change(&changed)
			result := ModelScanAdmissions(changed, now)
			if len(result) != 1 || result[0].Status != test.status || ModelScanPublicationAllowed(changed, now) {
				t.Fatalf("incorrect admission status or publishable model: %+v", result)
			}
			if result := Evaluate(changed, request, now); result.Outcome != "deny" || result.Code != "model_scan_evidence_required" {
				t.Fatalf("invalid evidence admitted at runtime: %+v", result)
			}
		})
	}
	disabled := clone(catalog)
	disabled.Models[0].Enabled = false
	disabled.Policy.ArtifactProvenance.ModelScan.Attestations = nil
	if !ModelScanPublicationAllowed(disabled, now) || ModelScanAdmissions(disabled, now)[0].Status != "disabled" {
		t.Fatal("disabled required model should not block publication")
	}
}

func TestModelScanCatalogSeparatesPublisherTrust(t *testing.T) {
	now := time.Now().UTC()
	catalog, signer := modelScanFixture(t, now)
	requireBlocked := func() {
		t.Helper()
		results := ModelScanAdmissions(catalog, now)
		if ValidateConfig(catalog) == nil || ModelScanPublicationAllowed(catalog, now) ||
			len(results) != 1 || results[0] != (ModelScanAdmission{Status: "catalog_invalid"}) {
			t.Fatal("invalid model scan catalog produced trusted evidence or allowed publication")
		}
	}
	policy := catalog.Policy.ArtifactProvenance
	scanner := policy.ModelScan.Scanners[0]
	policy.Publishers = []ArtifactPublisher{{ID: "different-label", PublicKey: scanner.PublicKey}}
	requireBlocked()
	policy.Publishers = nil
	evidence := &policy.ModelScan.Attestations[0]
	evidence.ExpiresAt = evidence.ScannedAt.Add(modelScanMaxAge + time.Second)
	evidence.Signature = hex.EncodeToString(ed25519.Sign(signer, ModelScanSignatureMessage(*evidence)))
	requireBlocked()
	evidence.ExpiresAt = evidence.ScannedAt.Add(modelScanMaxAge)
	evidence.Signature = hex.EncodeToString(ed25519.Sign(signer, ModelScanSignatureMessage(*evidence)))
	if !ModelScanPublicationAllowed(catalog, now) {
		t.Fatal("current scan at maximum permitted lifetime must still be accepted")
	}
	catalog.Models[0].SourceRef = "　 "
	evidence.SourceRef = catalog.Models[0].SourceRef
	evidence.Signature = hex.EncodeToString(ed25519.Sign(signer, ModelScanSignatureMessage(*evidence)))
	requireBlocked()
}

func TestModelScanPublicationRequiresEveryMandatoryModelInCatalog(t *testing.T) {
	now := time.Now().UTC()
	catalog, _ := modelScanFixture(t, now)
	scan := catalog.Policy.ArtifactProvenance.ModelScan
	scan.RequiredModelIDs = append(scan.RequiredModelIDs, "retired")
	results := ModelScanAdmissions(catalog, now)
	if ModelScanPublicationAllowed(catalog, now) || len(results) != 1 || results[0] != (ModelScanAdmission{Status: "catalog_invalid"}) {
		t.Fatal("missing required model silently disappeared from the admission decision")
	}
}

func TestModelScanRuntimeFencesActualDispatch(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"result":"ok"}`)
	}))
	defer upstream.Close()
	now := time.Now().UTC()
	catalog, _ := modelScanFixture(t, now)
	valid := clone(catalog)
	catalog.Policy.ArtifactProvenance.ModelScan.Attestations = nil
	h, _ := runtimeFixture(t, func(context.Context) (Config, error) { return catalog, nil }, upstream.URL, nil, nil)
	r := testRequest("model")
	r.ModelID, r.Input = "enterprise", `{"prompt":"hello"}`
	if out := callRuntime(t, h, aliceToken, wire(r)); out.Code != 403 || hits.Load() != 0 || !strings.Contains(out.Body.String(), "model_scan_evidence_required") {
		t.Fatalf("unverified model reached upstream: %d %s", out.Code, out.Body.String())
	}
	catalog = valid
	if out := callRuntime(t, h, aliceToken, wire(r)); out.Code != 200 || hits.Load() != 1 {
		t.Fatalf("verified model did not reach upstream: %d %s", out.Code, out.Body.String())
	}
}

func TestCompactScanReconstructsOnlyApprovedBindings(t *testing.T) {
	now := time.Now().UTC()
	c, key := modelScanFixture(t, now)
	p := c.Policy.ArtifactProvenance.ModelScan
	e := p.Attestations[0]
	e.Outcome = "completed_fail"
	e.Signature = hex.EncodeToString(ed25519.Sign(key, ModelScanSignatureMessage(e)))
	compact := ModelScanAttestation{ReportSHA256: e.ReportSHA256, ScannedAt: e.ScannedAt, ExpiresAt: e.ExpiresAt, Outcome: e.Outcome, Signature: e.Signature}
	other := p.Scanners[0]
	other.ProfileSHA256 = strings.Repeat("1", 64)
	if _, ok := BindModelScanResult(c.Models[0], []ModelScanner{other}, compact); ok {
		t.Fatal("unapproved profile")
	}
	signed, ok := BindModelScanResult(c.Models[0], append([]ModelScanner{other}, p.Scanners...), compact)
	if !ok || signed != e {
		t.Fatal("incorrect statement")
	}
	p.Attestations[0] = signed
	if ModelScanPublicationAllowed(c, now) || ModelScanAdmissions(c, now)[0].Status != "scan_failed" {
		t.Fatal("negative result granted approval")
	}
	compact.Outcome = "completed_pass"
	if _, ok = BindModelScanResult(c.Models[0], p.Scanners, compact); ok {
		t.Fatal("altered scan outcome accepted")
	}
}
