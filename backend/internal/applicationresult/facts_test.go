package applicationresult

import "testing"

func TestOnlyCanonicalConfigurationResultsCanBeRetained(t *testing.T) {
	for _, tc := range []struct{ key, raw, want string }{
		{"application_name", "Synthetic Private Name", "configured"},
		{"application_vendor", "Synthetic Customer", "configured"},
		{"application_knowledge_bases", "Synthetic private document", "configured"},
		{"application_model", "unknown", "unknown"},
		{"application_tools", "Not Set", "not_configured"},
		{"application_training_use", "FALSE", "disabled"},
		{"application_service_audience", " INTERNAL ", "internal"},
		{"application_region", "cn", "CN"},
		{"application_region", "private-region-label", "configured"},
		{"application_retention", "0030 days configured", "30 days"},
		{"application_retention", "7 days after Synthetic Customer quits", "configured"},
		{"application_retention", "36501 days", "configured"},
	} {
		got, ok := Project(tc.key, tc.raw)
		if !ok || got != tc.want || !Valid(tc.key, got) || tc.raw != tc.want && Valid(tc.key, tc.raw) {
			t.Fatalf("projection of %s did not enforce the canonical result", tc.key)
		}
	}
	if _, ok := Project("private_field", "configured"); ok || Valid("private_field", "configured") || Valid("application_name", "") {
		t.Fatal("invalid result accepted")
	}
}
