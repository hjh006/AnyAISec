package governanceops

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Sensitive case identities and file/system references must be assigned opaque
// random identifiers by the customer. Keep the lookup table at the customer.
var caseRef = regexp.MustCompile("^ref:[0-9a-f]{32}$")
var noticeVersion = regexp.MustCompile("^v[0-9]{1,5}([.][0-9]{1,5}){0,2}$")

func caseCode(value, codes string) bool {
	return value == "" || slices.Contains(strings.Fields(codes), value)
}

func caseRefOrCode(value, codes string) bool {
	return caseRef.MatchString(value) || caseCode(value, codes)
}

// ResultFields accepts only decisions, references and already-typed facts.
// Historical records use the ordinary decoding and workflow validation.
func (in Input) ResultFields() bool {
	d := in.Details
	if (d.SubjectRef != "" && !caseRef.MatchString(d.SubjectRef)) || (d.ArtifactDigest != "" && !caseRef.MatchString(d.ArtifactDigest)) || (in.Title != in.Kind && !caseRef.MatchString(in.Title)) ||
		!caseRefOrCode(in.Owner, "privacy legal security operations governance compliance") ||
		!caseCode(in.ApplicabilityReason, "scope_verified scope_excluded pending_evidence statutory_trigger prior_decision") ||
		!caseCode(d.Outcome, "delivered completed pending failed") ||
		!caseCode(d.RetentionException, "statutory_retention legal_hold identity_unverified other_rights") ||
		!caseRefOrCode(d.Purpose, "inference service_delivery compliance analytics research") ||
		!caseRefOrCode(d.LawfulBasis, "consent contract legal_obligation public_interest vital_interest lawful_disclosure") ||
		!caseRefOrCode(d.ProcessingScope, "personal_data important_data general_data") ||
		!caseRefOrCode(d.Scope, "personal_data important_data enterprise") ||
		!caseCode(d.IndependenceNote, "independence_verified conflict_declared") ||
		!caseRefOrCode(d.IndustryRule, "applicable not_applicable") ||
		(d.NoticeVersion != "" && !noticeVersion.MatchString(d.NoticeVersion) && !caseRef.MatchString(d.NoticeVersion)) ||
		(d.StandardVersion != "" && d.StandardVersion != "GB 45438-2025" && !caseRef.MatchString(d.StandardVersion)) {
		return false
	}
	for _, value := range []string{d.Name, d.ContractRef, d.Auditor, d.AuditorGroup, d.LeadAuditor, d.ReportRef, d.ProviderCode, d.ContentID} {
		if value != "" && !caseRef.MatchString(value) {
			return false
		}
	}
	for _, groups := range [][]string{d.Subprocessors, d.PreviousAuditorGroups} {
		for _, value := range groups {
			if !caseRef.MatchString(value) {
				return false
			}
		}
	}
	for _, system := range d.Systems {
		if !caseRefOrCode(system, "gateway archive") {
			return false
		}
	}
	for _, channel := range d.Channels {
		if !caseRefOrCode(channel, "cac industry police regulator") {
			return false
		}
	}
	for _, r := range in.Receipts {
		if !caseRefOrCode(r.System, "gateway archive cac industry police regulator") {
			return false
		}
	}
	return true
}

func actionNoteAllowed(note string) bool {
	return caseCode(note, "evidence_reviewed scope_changed missing_evidence conflict_declared corrected withdrawn cancelled")
}

// LegacyConsentResult preserves the historical grant binding during withdrawal.
// Each surrogate refers to a field or system slot in the original immutable
// case, without making a digest of the subject, system name or local evidence.
func (in Input) LegacyConsentResult(id int64) Input {
	if in.Kind != "consent" || in.ResultFields() {
		return in
	}
	ref := func(field string, slot int) string {
		sum := sha256.Sum256([]byte(fmt.Sprintf("governance-consent:%d:%s:%d", id, field, slot)))
		return "ref:" + hex.EncodeToString(sum[:16])
	}
	alias := func(value, field string) string {
		if value == "" || caseRef.MatchString(value) {
			return value
		}
		return ref(field, 0)
	}
	in.Title = ref("case", 0)
	in.Owner = alias(in.Owner, "owner")
	in.ApplicabilityReason = "prior_decision"
	d := in.Details
	d.SubjectRef = alias(d.SubjectRef, "subject")
	d.Purpose = alias(d.Purpose, "purpose")
	d.LawfulBasis = alias(d.LawfulBasis, "basis")
	d.NoticeVersion = alias(d.NoticeVersion, "notice")
	systems := make(map[string]string, len(d.Systems))
	d.Systems = slices.Clone(d.Systems)
	for i, s := range d.Systems {
		systems[s] = ref("system", i)
		d.Systems[i] = systems[s]
	}
	in.Receipts = slices.Clone(in.Receipts)
	for i, r := range in.Receipts {
		in.Receipts[i].System = systems[r.System]
	}
	in.Details = d
	return in
}
