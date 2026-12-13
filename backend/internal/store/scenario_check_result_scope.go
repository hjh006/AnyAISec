package store

import "strings"

// Legacy runtime finding IDs were derived from low-entropy route or policy
// names. Keep their relationships without exposing an unkeyed route digest.
func scenarioFindingRef(key flowResultKey, id string) string {
	for _, prefix := range []string{"runtime_budget_subjects_", "runtime_", "api_lifecycle_"} {
		suffix, found := strings.CutPrefix(id, prefix)
		if found && (prefix == "runtime_budget_subjects_" || securityHex(suffix, 32)) {
			return prefix + key.ref("scenario-finding", id)
		}
	}
	return id
}

// Apply once, after evaluating the raw registration and before freezing the
// new result. V3 records also use this on read and keep their original digest.
func projectScenarioRuntimeResult(key flowResultKey, run *ScenarioCheckRun) {
	if run.Scope != nil {
		projected := projectEvidenceScope(key, *run.Scope, false)
		run.Scope = &projected
	}
	findingIDs := make(map[string]string)
	evidenceIDs := make(map[string]string)
	for i := range run.Findings {
		f := &run.Findings[i]
		if t := f.Remediation.Target; t != nil && t.Kind == "block_api" {
			target := *t
			target.Route = key.runtimeRoute(target.Route)
			f.Remediation.Target = &target
		}
		id := scenarioFindingRef(key, f.ID)
		if id != f.ID {
			findingIDs[f.ID] = id
			for j, ref := range f.EvidenceRefs {
				if ref == f.ID+"_policy" || ref == f.ID+"_baseline" {
					evidenceIDs[ref] = id + strings.TrimPrefix(ref, f.ID)
					f.EvidenceRefs[j] = evidenceIDs[ref]
				}
			}
			f.ID = id
		}
	}
	for i, e := range run.Evidence {
		if id, found := evidenceIDs[e.ID]; found {
			run.Evidence[i].ID = id
		}
	}
	for i := range run.ReportRequirements {
		r := &run.ReportRequirements[i]
		for j, ref := range r.FindingIDs {
			if id, found := findingIDs[ref]; found {
				r.FindingIDs[j] = id
			}
		}
		for j, ref := range r.EvidenceRefs {
			if id, found := evidenceIDs[ref]; found {
				r.EvidenceRefs[j] = id
			}
		}
	}
	for i := range run.Actions {
		run.Actions[i].FindingID = scenarioFindingRef(key, run.Actions[i].FindingID)
	}
}
