package governanceops

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"
)

// A legacy reference identifies a slot within one case. Its value is
// independent of the source text, including for low-entropy names.
func legacyCaseRef(id int64, field string, slot int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("governance-case:%d:%s:%d", id, field, slot)))
	return "ref:" + hex.EncodeToString(sum[:16])
}

func legacyCaseCode(value, allowed string) string {
	if caseCode(value, allowed) {
		return value
	}
	return ""
}

// ResultView preserves the typed case and receipt links. Free narrative cannot
// establish a decision such as successful delivery or reviewer independence.
func (in Input) ResultView(id int64, now time.Time) Input {
	fallback := Input{Revision: in.Revision, ActivityID: in.ActivityID, Applicability: "unknown", ApplicabilityReason: "pending_evidence"}
	if slices.Contains(Kinds, in.Kind) {
		fallback.Kind, fallback.Title = in.Kind, in.Kind
	}
	if in.Validate(now) != nil {
		return fallback
	}
	in = in.LegacyConsentResult(id)
	if in.ResultFields() {
		return in
	}
	alias := func(value, field, codes string) string {
		if caseRefOrCode(value, codes) {
			return value
		}
		return legacyCaseRef(id, field, 0)
	}
	if in.Title != in.Kind && !caseRef.MatchString(in.Title) {
		in.Title = in.Kind
	}
	in.Owner = alias(in.Owner, "owner", "privacy legal security operations governance compliance")
	if !caseCode(in.ApplicabilityReason, "scope_verified scope_excluded pending_evidence statutory_trigger prior_decision") {
		in.ApplicabilityReason = "prior_decision"
	}
	d := &in.Details
	d.SubjectRef = alias(d.SubjectRef, "subject", "")
	d.ArtifactDigest = alias(d.ArtifactDigest, "artifact", "")
	d.Purpose = alias(d.Purpose, "purpose", "inference service_delivery compliance analytics research")
	d.LawfulBasis = alias(d.LawfulBasis, "basis", "consent contract legal_obligation public_interest vital_interest lawful_disclosure")
	d.ProcessingScope = alias(d.ProcessingScope, "processing-scope", "personal_data important_data general_data")
	d.Scope = alias(d.Scope, "scope", "personal_data important_data enterprise")
	d.Name = alias(d.Name, "vendor", "")
	d.ContractRef = alias(d.ContractRef, "contract", "")
	d.Auditor = alias(d.Auditor, "auditor", "")
	d.LeadAuditor = alias(d.LeadAuditor, "lead", "")
	d.ReportRef = alias(d.ReportRef, "report", "")
	d.ProviderCode = alias(d.ProviderCode, "provider", "")
	d.ContentID = alias(d.ContentID, "content", "")
	d.IndustryRule = alias(d.IndustryRule, "industry-rule", "applicable not_applicable")
	if !noticeVersion.MatchString(d.NoticeVersion) {
		d.NoticeVersion = alias(d.NoticeVersion, "notice", "")
	}
	if d.StandardVersion != "GB 45438-2025" {
		d.StandardVersion = alias(d.StandardVersion, "standard", "")
	}
	d.Outcome = legacyCaseCode(d.Outcome, "delivered completed pending failed")
	d.RetentionException = legacyCaseCode(d.RetentionException, "statutory_retention legal_hold identity_unverified other_rights")
	d.IndependenceNote = legacyCaseCode(d.IndependenceNote, "independence_verified conflict_declared")

	group := make(map[string]string)
	refs := func(values []string, field, codes string, links map[string]string) []string {
		out := slices.Clone(values)
		for i, v := range values {
			ref, ok := links[v]
			if !ok {
				ref = v
				if !caseRefOrCode(v, codes) {
					ref = legacyCaseRef(id, field, i)
				}
				links[v] = ref
			}
			out[i] = ref
		}
		return out
	}
	// Preserve repeated auditor groups for the historical independence check.
	allGroups := append([]string{d.AuditorGroup}, d.PreviousAuditorGroups...)
	groups := refs(allGroups, "auditor-group", "", group)
	d.AuditorGroup, d.PreviousAuditorGroups = groups[0], groups[1:]
	d.Subprocessors = refs(d.Subprocessors, "subprocessor", "", map[string]string{})
	systems, channels := map[string]string{}, map[string]string{}
	d.Systems = refs(d.Systems, "system", "gateway archive", systems)
	d.Channels = refs(d.Channels, "channel", "cac industry police regulator", channels)
	in.Receipts = slices.Clone(in.Receipts)
	for i, receipt := range in.Receipts {
		if ref, ok := systems[receipt.System]; ok {
			in.Receipts[i].System = ref
		} else if ref, ok := channels[receipt.System]; ok {
			in.Receipts[i].System = ref
		} else if !caseRefOrCode(receipt.System, "gateway archive cac industry police regulator") {
			in.Receipts[i].System = legacyCaseRef(id, "receipt", i)
		}
	}
	if !in.ResultFields() || in.Validate(now) != nil {
		return fallback
	}
	return in
}

// ActionNoteResult retains only the published review reasons.
func ActionNoteResult(note string) string {
	if actionNoteAllowed(note) {
		return note
	}
	return ""
}
