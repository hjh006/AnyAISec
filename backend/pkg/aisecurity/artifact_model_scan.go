package aisecurity

import (
	"crypto/ed25519"
	"slices"
	"strings"
	"time"
)

const modelScanMaxAge = 7 * 24 * time.Hour

type ModelScanPolicy struct {
	RequiredModelIDs []string               `json:"requiredModelIds"`
	Scanners         []ModelScanner         `json:"scanners"`
	Attestations     []ModelScanAttestation `json:"attestations"`
}

type ModelScanner struct {
	ID            string `json:"id"`
	PublicKey     string `json:"publicKey"`
	ProfileSHA256 string `json:"profileSha256"`
}

type ModelScanAttestation struct {
	ModelID        string    `json:"modelId"`
	ModelVersion   string    `json:"modelVersion"`
	SourceRef      string    `json:"sourceRef"`
	ArtifactSHA256 string    `json:"artifactSha256"`
	ScannerID      string    `json:"scannerId"`
	ProfileSHA256  string    `json:"profileSha256"`
	ReportSHA256   string    `json:"reportSha256"`
	Outcome        string    `json:"outcome"`
	ScannedAt      time.Time `json:"scannedAt"`
	ExpiresAt      time.Time `json:"expiresAt"`
	Signature      string    `json:"signature"`
}

type ModelScanAdmission struct {
	ModelID        string     `json:"modelId"`
	ArtifactSHA256 string     `json:"artifactSha256,omitempty"`
	Status         string     `json:"status"`
	ScannerID      string     `json:"scannerId,omitempty"`
	ReportSHA256   string     `json:"reportSha256,omitempty"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
}

func validModelScanPolicy(policy *ModelScanPolicy, models map[string]bool, publishers []ArtifactPublisher) bool {
	if policy == nil {
		return true
	}
	if len(policy.Scanners) > 32 || len(policy.Attestations) > 256 ||
		!list(policy.RequiredModelIDs, 256, func(id string) bool { return models[id] }) {
		return false
	}
	scannerIDs := map[string]bool{}
	publicKeys := map[string]bool{}
	for _, publisher := range publishers {
		scannerIDs[publisher.ID] = true
		publicKeys[publisher.PublicKey] = true
	}
	for _, scanner := range policy.Scanners {
		if !addID(scannerIDs, scanner.ID) || publicKeys[scanner.PublicKey] ||
			artifactPublicKey(scanner.PublicKey) == nil || !digest.MatchString(scanner.ProfileSHA256) {
			return false
		}
		publicKeys[scanner.PublicKey] = true
	}
	seenModels := map[string]bool{}
	for _, evidence := range policy.Attestations {
		if !models[evidence.ModelID] || seenModels[evidence.ModelID] || !validID(evidence.ScannerID) ||
			!validArtifactText(evidence.ModelVersion, 80) || !validArtifactText(evidence.SourceRef, 240) ||
			!digest.MatchString(evidence.ArtifactSHA256) || !digest.MatchString(evidence.ProfileSHA256) ||
			!digest.MatchString(evidence.ReportSHA256) || (evidence.Outcome != "completed_pass" && evidence.Outcome != "completed_fail") ||
			evidence.ScannedAt.IsZero() || !evidence.ExpiresAt.After(evidence.ScannedAt) || evidence.ExpiresAt.Sub(evidence.ScannedAt) > modelScanMaxAge ||
			artifactSignature(evidence.Signature) == nil {
			return false
		}
		seenModels[evidence.ModelID] = true
	}
	return true
}

// ModelScanSignatureMessage binds a completed report and the selected catalog artifact.
func ModelScanSignatureMessage(evidence ModelScanAttestation) []byte {
	return []byte(strings.Join([]string{
		"scarlet-model-scan-v1", evidence.ModelID, evidence.ModelVersion, evidence.SourceRef, evidence.ArtifactSHA256,
		evidence.ScannerID, evidence.ProfileSHA256, evidence.ReportSHA256, evidence.Outcome,
		evidence.ScannedAt.UTC().Format(time.RFC3339Nano), evidence.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}, "\n"))
}

// BindModelScanResult reconstructs the signed statement from the expected
// model and approved scanners. Granting admission still requires full policy,
// freshness and outcome checks in ModelScanAdmissions.
func BindModelScanResult(model Model, trusted []ModelScanner, result ModelScanAttestation) (ModelScanAttestation, bool) {
	sig := artifactSignature(result.Signature)
	if sig == nil || !model.Enabled || !digest.MatchString(model.IntegrityDigest) || !validArtifactText(model.Version, 80) || !validArtifactText(model.SourceRef, 240) || len(trusted) > 32 {
		return ModelScanAttestation{}, false
	}
	result.ModelID, result.ModelVersion, result.SourceRef, result.ArtifactSHA256 = model.ID, model.Version, model.SourceRef, model.IntegrityDigest
	for _, v := range trusted {
		result.ScannerID, result.ProfileSHA256 = v.ID, v.ProfileSHA256
		key := artifactPublicKey(v.PublicKey)
		if key != nil && ed25519.Verify(key, ModelScanSignatureMessage(result), sig) {
			return result, true
		}
	}
	return ModelScanAttestation{}, false
}

func (admission ModelScanAdmission) allowed() bool {
	return admission.Status == "not_required" || admission.Status == "disabled" || admission.Status == "passed"
}

func modelScanAdmission(policy *ArtifactProvenancePolicy, model Model, now time.Time) ModelScanAdmission {
	result := ModelScanAdmission{ModelID: model.ID, ArtifactSHA256: model.IntegrityDigest, Status: "not_required"}
	if policy == nil || policy.ModelScan == nil || !slices.Contains(policy.ModelScan.RequiredModelIDs, model.ID) {
		return result
	}
	if !model.Enabled {
		result.Status = "disabled"
		return result
	}
	if !digest.MatchString(model.IntegrityDigest) || !validArtifactText(model.Version, 80) || !validArtifactText(model.SourceRef, 240) {
		result.Status = "model_pin_missing"
		return result
	}
	index := slices.IndexFunc(policy.ModelScan.Attestations, func(v ModelScanAttestation) bool { return v.ModelID == model.ID })
	if index < 0 {
		result.Status = "evidence_missing"
		return result
	}
	evidence := policy.ModelScan.Attestations[index]
	if evidence.ArtifactSHA256 != model.IntegrityDigest || evidence.SourceRef != model.SourceRef || evidence.ModelVersion != model.Version {
		result.Status = "model_pin_mismatch"
		return result
	}
	index = slices.IndexFunc(policy.ModelScan.Scanners, func(scanner ModelScanner) bool {
		return scanner.ID == evidence.ScannerID && scanner.ProfileSHA256 == evidence.ProfileSHA256
	})
	if index < 0 {
		result.Status = "scanner_profile_unapproved"
		return result
	}
	key := artifactPublicKey(policy.ModelScan.Scanners[index].PublicKey)
	signature := artifactSignature(evidence.Signature)
	if key == nil || signature == nil || !ed25519.Verify(key, ModelScanSignatureMessage(evidence), signature) {
		result.Status = "signature_invalid"
		return result
	}
	result.ScannerID, result.ReportSHA256, result.ExpiresAt = evidence.ScannerID, evidence.ReportSHA256, &evidence.ExpiresAt
	switch {
	case now.Before(evidence.ScannedAt) || !evidence.ExpiresAt.After(now):
		result.Status = "evidence_not_current"
	case evidence.Outcome != "completed_pass":
		result.Status = "scan_failed"
	default:
		result.Status = "passed"
	}
	return result
}

// ModelScanAdmissions projects required catalog evidence without claiming deployment verification.
func ModelScanAdmissions(config Config, now time.Time) []ModelScanAdmission {
	policy := config.Policy.ArtifactProvenance
	if policy == nil || policy.ModelScan == nil {
		return nil
	}
	// A persisted draft can predate the current validation rules. Check all
	// mandatory references before walking present models, including empty catalogs.
	if ValidateConfig(config) != nil {
		return []ModelScanAdmission{{Status: "catalog_invalid"}}
	}
	var results []ModelScanAdmission
	for _, model := range config.Models {
		result := modelScanAdmission(policy, model, now)
		if result.Status != "not_required" {
			results = append(results, result)
		}
	}
	return results
}

func ModelScanPublicationAllowed(config Config, now time.Time) bool {
	for _, result := range ModelScanAdmissions(config, now) {
		if !result.allowed() {
			return false
		}
	}
	return true
}
