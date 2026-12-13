package aisecurity

import (
	"slices"
	"time"
)

// DataUsePolicy constrains source data wherever it goes, including later task
// steps. An omitted policy preserves legacy category controls. A present policy
// with no purposes permits no use; zero retention requires zero declared retention.
type DataUsePolicy struct {
	AllowedPurposes   []string `json:"allowedPurposes"`
	MaxRetentionHours int      `json:"maxRetentionHours"`
	AllowTraining     bool     `json:"allowTraining"`
}

// DataHandling is an operator-approved destination contract with an expiring
// evidence reference, not independent attestation of a remote provider's conduct.
type DataHandling struct {
	RetentionHours         int       `json:"retentionHours"`
	TrainingUse            string    `json:"trainingUse"`
	EvidenceRef            string    `json:"evidenceRef"`
	AuthorizationExpiresAt time.Time `json:"authorizationExpiresAt"`
}

func validateDataUse(p *DataUsePolicy) bool {
	return p == nil || list(p.AllowedPurposes, 64, validID) && p.MaxRetentionHours >= 0 && p.MaxRetentionHours <= 8760
}

func validateDataHandling(h *DataHandling) bool {
	return h == nil || h.RetentionHours >= 0 && h.RetentionHours <= 8760 && slices.Contains([]string{"prohibited", "permitted"}, h.TrainingUse) && validID(h.EvidenceRef) && !h.AuthorizationExpiresAt.IsZero()
}

func currentDataHandling(h *DataHandling, now time.Time) bool {
	return h != nil && validateDataHandling(h) && h.AuthorizationExpiresAt.After(now)
}

// AllowsDestination checks the destination independently of document rules.
// A declared authorization has an expiry even if declarations are optional.
// Strict processing applies to tools and fallbacks as well as primary models.
func (p Policy) AllowsDestination(h *DataHandling, now time.Time) bool {
	return p.destinationDenial(h, now) == ""
}

func (p Policy) destinationDenial(h *DataHandling, now time.Time) string {
	if h == nil && !p.RequireDataHandling && !p.RequireZeroRetentionNoTraining {
		return ""
	}
	if !currentDataHandling(h, now) {
		return "destination_handling_missing_or_expired"
	}
	if p.RequireZeroRetentionNoTraining && (h.RetentionHours != 0 || h.TrainingUse != "prohibited") {
		return "destination_privacy_terms_denied"
	}
	return ""
}

func sourceUseAllowed(doc Document, purpose string, handling *DataHandling, destination bool, now time.Time) string {
	if doc.UsePolicy == nil {
		return ""
	}
	if purpose == "" || !slices.Contains(doc.UsePolicy.AllowedPurposes, purpose) {
		return "source_purpose_denied"
	}
	if !destination {
		return ""
	}
	if !currentDataHandling(handling, now) {
		return "destination_handling_missing_or_expired"
	}
	if handling.RetentionHours > doc.UsePolicy.MaxRetentionHours {
		return "source_retention_denied"
	}
	if !doc.UsePolicy.AllowTraining && handling.TrainingUse != "prohibited" {
		return "source_training_use_denied"
	}
	return ""
}

// DestinationPublicationAllowed prevents a strict catalog with a nonconforming
// enabled route (including a fallback) from going live. The request-time checks
// remain necessary because the authorization can expire after publication.
func DestinationPublicationAllowed(c Config, now time.Time) bool {
	if !c.Policy.RequireZeroRetentionNoTraining {
		return true
	}
	for _, m := range c.Models {
		if m.Enabled && !c.Policy.AllowsDestination(m.Handling, now) {
			return false
		}
	}
	for _, t := range c.Tools {
		if t.Enabled && !c.Policy.AllowsDestination(t.Handling, now) {
			return false
		}
	}
	return true
}
