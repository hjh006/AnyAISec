package aisecurity

import (
	"slices"
	"time"
)

// DataPath describes a static candidate from a reviewed source, never an allow
// decision. Tools assume inherited task provenance. Actual approvals, arguments,
// connector ACLs and dynamic content checks are still required at execution.
type DataPath struct {
	Principal string
	Kind      string
	Target    string
	Reason    string
}

func (c Config) InspectDataPaths(app Application, source Document, now time.Time, limit int) ([]DataPath, bool) {
	paths := []DataPath{}
	if !app.Enabled || !source.Enabled || !slices.Contains(app.DocumentIDs, source.ID) {
		return paths, false
	}
	docs := make(map[string]Document, len(c.Documents))
	for _, d := range c.Documents {
		docs[d.ID] = d
	}
	principals := map[string]Principal{}
	for _, p := range c.Principals {
		principals[p.ID] = p
	}
	models := map[string]Model{}
	for _, m := range c.Models {
		models[m.ID] = m
	}
	tools := map[string]Tool{}
	for _, t := range c.Tools {
		tools[t.ID] = t
	}
	for _, pid := range app.PrincipalIDs {
		p := principals[pid]
		if !slices.Contains(p.ApplicationIDs, app.ID) || !slices.Contains(source.AllowedPrincipalIDs, pid) {
			continue
		}
		base := ""
		switch {
		case !p.Enabled || !authorizationCurrent(p.AuthorizationExpiresAt, c.Policy.RequireAuthorizationLeases, now):
			base = "principal_expired"
		case !authorizationCurrent(source.AuthorizationExpiresAt, c.Policy.RequireAuthorizationLeases, now):
			base = "document_expired"
		case !allowedCategories(source.Categories, c.Policy.AllowedOutputCategories, nil, false):
			base = "document_categories"
		}
		if len(app.ModelIDs) > 0 {
			var inherited []Document
			var input []string
			for _, id := range app.DocumentIDs {
				d := docs[id]
				if d.Enabled && slices.Contains(d.AllowedPrincipalIDs, pid) {
					inherited = append(inherited, d)
					input = append(input, d.Categories...)
				}
			}
			input = unique(input)
			for _, id := range app.ModelIDs {
				if len(paths) >= limit {
					return paths, true
				}
				m := models[id]
				reason := base
				if reason == "" {
					switch {
					case !m.Enabled || !slices.Contains(m.AllowedApplicationIDs, app.ID):
						reason = "destination_scope"
					case !slices.Contains(c.Policy.AllowedModelRegions, m.Region):
						reason = "model_region"
					case !modelScanAdmission(c.Policy.ArtifactProvenance, m, now).allowed():
						reason = "model_evidence"
					case !allowedCategories(input, c.Policy.AllowedInputCategories, m.AllowedInputCategories, true) ||
						!allowedCategories(input, c.Policy.AllowedOutputCategories, m.AllowedOutputCategories, true):
						reason = "destination_categories"
					default:
						reason = c.pathTerms(inherited, m.Handling, now)
					}
				}
				paths = append(paths, DataPath{pid, "model", id, reason})
			}
		}
		for _, id := range app.ToolIDs {
			if len(paths) >= limit {
				return paths, true
			}
			t := tools[id]
			reason := base
			if reason == "" {
				switch {
				case !t.Enabled || !slices.Contains(t.AllowedApplicationIDs, app.ID) || !slices.Contains(t.AllowedPrincipalIDs, pid) || len(t.Actions) == 0 || len(t.Targets) == 0:
					reason = "destination_scope"
				case !allowedCategories(source.Categories, c.Policy.AllowedInputCategories, t.AllowedInputCategories, true):
					reason = "destination_categories"
				default:
					reason = c.pathTerms([]Document{source}, t.Handling, now)
					if statement, required := requiredMCPArtifact(c.Policy.ArtifactProvenance, t); required && statement.Digest == "" {
						reason = "tool_evidence"
					}
					if reason == "" && t.HighImpact {
						reason = "approval_required"
					}
				}
			}
			paths = append(paths, DataPath{pid, "tool", id, reason})
		}
	}
	return paths, false
}

// A purpose must satisfy every inherited document. Do not infer the purpose
// of a future request from a free-text processing activity.
func (c Config) pathTerms(sources []Document, h *DataHandling, now time.Time) string {
	if code := c.Policy.destinationDenial(h, now); code != "" {
		return code
	}
	var purposes []string
	for _, d := range sources {
		if !authorizationCurrent(d.AuthorizationExpiresAt, c.Policy.RequireAuthorizationLeases, now) {
			return "document_expired"
		}
		if d.UsePolicy == nil {
			continue
		}
		allowed := d.UsePolicy.AllowedPurposes
		if len(allowed) == 0 {
			return "source_purpose_denied"
		}
		if purposes == nil {
			purposes = slices.Clone(allowed)
		} else {
			purposes = slices.DeleteFunc(purposes, func(p string) bool { return !slices.Contains(allowed, p) })
		}
		if len(purposes) == 0 {
			return "source_purpose_denied"
		}
		if reason := sourceUseAllowed(d, purposes[0], h, true, now); reason != "" {
			return reason
		}
	}
	if len(purposes) > 0 {
		return "purpose_required"
	}
	return ""
}
