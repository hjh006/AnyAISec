package store

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/applicationresult"
)

func resultEvidenceKind(kind string) bool {
	return slices.Contains([]string{"observation", "retest", "artifact", "attestation", "configuration", "verification", "remediation", "document"}, kind)
}

func resultActivity(a Activity) Activity {
	if !validActivityKind(a.Kind) {
		a.Kind = ""
	}
	return Activity{ID: a.ID, Revision: a.Revision, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt, ActivityInput: ActivityInput{AssetID: a.AssetID, Kind: a.Kind}}
}

func matchesAssessmentActivity(a Activity, digest string) bool {
	// Match pre-result records without storing a new fingerprint of their text.
	return assessmentActivityDigest(a) == digest || assessmentDigest(a.ActivityInput) == digest
}

var assessmentResultRef = regexp.MustCompile("^(?:[0-9]{1,19}|(?:asset|activity|catalog|revision|application|run|source|classification):[0-9]{1,19}(?:/(?:asset|activity|revision|source|run):[0-9]{1,19}){0,6})$")

// Never freeze a collector's free-form record names, field samples or business
// declarations. Presence of local evidence is distinct from a verified answer.
func resultFacts(facts []AssessmentFact) []AssessmentFact {
	out := make([]AssessmentFact, 0, len(facts))
	for _, f := range facts {
		if !knownAssessmentFactKey(f.Key) {
			continue
		}
		if !assessmentResultRef.MatchString(f.Record) {
			f.Record = ""
		}
		sources := "activity business_fact source postgresql catalog_declared discovery:postgresql discovery:mysql discovery:openmetadata application_api application_api_conflict manual_classification manual_classification_declared classification_record classification_snapshot classification_publication manual_legacy_declared recognition_candidate"
		if !slices.Contains(strings.Fields(sources), f.Source) {
			f.Source = "source"
		}
		if f.State != "known" {
			f.State = "unknown"
			f.Value = ""
		} else {
			switch f.Key {
			case "source_observed_types":
				codes := []string{}
				for _, code := range strings.Split(f.Value, ", ") {
					if slices.Contains(strings.Fields("email phone national_id id_card bank_card financial_account credential business address name passport other"), code) {
						codes = append(codes, code)
					} else if !slices.Contains(codes, "other") {
						codes = append(codes, "other")
					}
				}
				f.Value = strings.Join(codes, ", ")
			case "activity_kind", "assessment_scope":
				if !validActivityKind(f.Value) {
					f.Value = "recorded"
				}
			case "asset_category", "asset_business_level", "asset_statutory_category":
				if !slices.Contains(strings.Fields("personal sensitive_personal business public internal confidential restricted general important core normal unknown"), f.Value) {
					f.Value = "recorded"
				}
			default:
				// Canonical application results can be compared across refreshes
				// without copying historical configuration text into a snapshot.
				if f.Source != "application_api" || !applicationresult.Valid(f.Key, f.Value) {
					f.Value = "recorded"
				}
			}
		}
		out = append(out, f)
	}
	return out
}

func knownAssessmentFactKey(key string) bool {
	switch key {
	case "activity_kind", "assessment_scope", "activity_purpose", "activity_recipient", "activity_region", "activity_retention",
		"activity_transfer", "activity_safeguards", "deduplicated_subject_count", "cii_status", "cross_border_exception", "public_ai_service",
		"automated_decision", "processing_start_time", "lawful_basis", "notice_consent", "catalog_business_metadata", "source_metadata",
		"application_configuration", "source_permissions", "source_coverage", "source_observed_types", "asset_category", "asset_business_level", "asset_statutory_category",
		"classification_record", "classification_context", "classification_standard", "classification_taxonomy", "classification_publication",
		"classification_legacy_record", "classification_candidates":
		return true
	}
	return applicationresult.KnownKey(key)
}

func assessmentTitle(t AssessmentTemplate) string {
	if t.BuiltIn {
		return t.Title
	}
	return fmt.Sprintf("专项评估模板 #%d", t.ID)
}

// Published custom choices are workspace configuration. Only their immutable
// question and option positions are needed to retain a decision.
func assessmentPosition(key, prefix string, length int) int {
	n, err := strconv.Atoi(strings.TrimPrefix(key, prefix))
	if err != nil || n < 1 || n > length || prefix+strconv.Itoa(n) != key {
		return -1
	}
	return n - 1
}

func assessmentOption(q AssessmentQuestion, value string, encode bool) string {
	if value == "" || (q.Kind != "single" && q.Kind != "multi") {
		return value
	}
	if encode {
		return fmt.Sprintf("option:%d", slices.Index(q.Options, value)+1)
	}
	if i := assessmentPosition(value, "option:", len(q.Options)); i >= 0 {
		return q.Options[i]
	}
	return ""
}

func assessmentChoiceValues(q AssessmentQuestion, a AssessmentAnswer, encode bool) AssessmentAnswer {
	a.Value = assessmentOption(q, a.Value, encode)
	a.Values = slices.Clone(a.Values)
	for i, v := range a.Values {
		a.Values[i] = assessmentOption(q, v, encode)
	}
	return a
}

func storedAssessmentAnswers(t AssessmentTemplate, answers []AssessmentAnswer) []AssessmentAnswer {
	out := resultAnswers(t, answers)
	if !t.BuiltIn {
		for i, a := range out {
			for n, q := range t.Questions {
				if q.Key == a.Key {
					a.Key = fmt.Sprintf("question:%d", n+1)
					out[i] = assessmentChoiceValues(q, a, true)
					break
				}
			}
		}
	}
	return out
}

func assessmentTemplateReferences(t AssessmentTemplate) AssessmentTemplate {
	if t.BuiltIn {
		return t
	}
	out := AssessmentTemplate{ID: t.ID, RevisionID: t.RevisionID, Title: assessmentTitle(t), Kind: t.Kind, State: t.State, Revision: t.Revision, Questions: []AssessmentQuestion{}}
	for n, q := range t.Questions {
		item := AssessmentQuestion{Key: fmt.Sprintf("question:%d", n+1), Title: fmt.Sprintf("题目 %d", n+1), Kind: resultEnum(q.Kind, "single", "multi", "text", "number", "evidence"), Required: q.Required, Obligation: resultEnum(q.Obligation, "recommended", "conditional_law")}
		for i := range q.Options {
			item.Options = append(item.Options, fmt.Sprintf("option:%d", i+1))
		}
		out.Questions = append(out.Questions, item)
	}
	return out
}

func assessmentNote(value string) bool {
	return slices.Contains([]string{"", "scope_verified", "scope_excluded", "activity_scope", "evidence_reviewed", "missing_evidence", "scope_changed", "remediation_required"}, value)
}

func resultAnswers(t AssessmentTemplate, answers []AssessmentAnswer) []AssessmentAnswer {
	out := make([]AssessmentAnswer, 0, len(answers))
	for _, a := range answers {
		if !t.BuiltIn {
			if n := assessmentPosition(a.Key, "question:", len(t.Questions)); n >= 0 {
				q := t.Questions[n]
				a.Key = q.Key
				a = assessmentChoiceValues(q, a, false)
			}
		}
		if !assessmentNote(a.Note) {
			a.Note = ""
		}
		if validateAssessmentAnswers(t, []AssessmentAnswer{a}) {
			out = append(out, a)
		}
	}
	return out
}
