package aisecurity

import (
	"testing"
	"time"
)

func TestSourcePathsInheritConstraintsWithoutCrossingScopes(t *testing.T) {
	now := time.Now().UTC()
	future, past := now.Add(time.Hour), now.Add(-time.Hour)
	terms := &DataHandling{AuthorizationExpiresAt: future, EvidenceRef: "ref", TrainingUse: "prohibited", RetentionHours: 2}
	use := &DataUsePolicy{AllowedPurposes: []string{"support"}, MaxRetentionHours: 2}
	c := DefaultConfig()
	c.Policy.AllowedModelRegions = []string{"CN"}
	app := Application{Enabled: true, ID: "app", PrincipalIDs: []string{"user", "other"}, DocumentIDs: []string{"doc", "another"}, ModelIDs: []string{"model"}, ToolIDs: []string{"tool"}}
	c.Applications = []Application{app}
	c.Principals = []Principal{{ID: "user", Enabled: true, ApplicationIDs: []string{"app"}}, {ID: "other", Enabled: true, ApplicationIDs: []string{"app"}}}
	source := Document{ID: "doc", Enabled: true, AllowedPrincipalIDs: []string{"user"}, UsePolicy: use}
	c.Documents = []Document{source, {ID: "another", Enabled: true, AllowedPrincipalIDs: []string{"user"}, UsePolicy: &DataUsePolicy{AllowedPurposes: []string{"archive"}, MaxRetentionHours: 2}}}
	c.Models = []Model{{ID: "model", Enabled: true, Handling: terms, Region: "CN", AllowedApplicationIDs: []string{"app"}}}
	c.Tools = []Tool{{ID: "tool", Enabled: true, Handling: terms, AllowedPrincipalIDs: []string{"other"}, AllowedApplicationIDs: []string{"app"}, Actions: []string{"read"}, Targets: []string{"approved"}}}
	check := func(model, tool string) {
		t.Helper()
		paths, cut := c.InspectDataPaths(app, source, now, 10)
		if cut || len(paths) != 2 || paths[0].Principal != "user" || paths[1].Principal != "user" || paths[0].Reason != model || paths[1].Reason != tool {
			t.Fatal(paths, cut)
		}
	}
	check("source_purpose_denied", "destination_scope")
	c.Documents[1].UsePolicy = use
	c.Tools[0].AllowedPrincipalIDs = []string{"user"}
	check("purpose_required", "purpose_required")
	terms.RetentionHours = 3
	check("source_retention_denied", "source_retention_denied")
	terms.RetentionHours = 0
	terms.TrainingUse = "permitted"
	check("source_training_use_denied", "source_training_use_denied")
	terms.TrainingUse = "prohibited"
	c.Documents[1].AuthorizationExpiresAt = &past
	check("document_expired", "purpose_required")
	c.Documents[1].AuthorizationExpiresAt = &future
	c.Documents[1].Categories = []string{"business"}
	check("destination_categories", "purpose_required")
	c.Principals[0].AuthorizationExpiresAt = &past
	check("principal_expired", "principal_expired")
	if got, limited := c.InspectDataPaths(app, source, now, 1); len(got) != 1 || !limited {
		t.Fatal("silent truncation")
	}
	source.AllowedPrincipalIDs = nil
	if got, _ := c.InspectDataPaths(app, source, now, 5); len(got) != 0 {
		t.Fatal("invented grant")
	}
}
