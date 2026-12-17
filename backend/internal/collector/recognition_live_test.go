package collector

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// Run with docker/discovery-sample/verify-recognition.sh. These are separate
// fixtures from the long-standing two-row discovery integration tests.
func TestDiscoveryRecognitionLive(t *testing.T) {
	source := os.Getenv("SCARLET_RECOGNITION_TEST_SOURCE")
	if source == "" {
		t.Skip("requires the isolated five-row recognition fixture")
	}
	cfg := DiscoveryConfig{
		Provider: source, System: source, Database: "recognition_sample",
		Rules: BuiltinDiscoveryRules(),
	}
	semanticBasis := "comment"
	switch source {
	case "postgresql":
		cfg.Scopes = []string{"sample"}
	case "tidb":
		cfg.Provider, cfg.Scopes = "mysql", []string{"customers"}
	case "mysql", "mariadb":
	case "mongodb":
		semanticBasis = "name"
	default:
		t.Fatal("unsupported recognition test source")
	}
	raw, err := Discover(t.Context(), cfg, os.Getenv("SCARLET_RECOGNITION_TEST_DSN"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateDiscoveryResult(cfg, raw); err != nil {
		t.Fatal(err)
	}
	out, err := ProjectDiscovery(cfg, raw, bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateProjectedDiscovery(cfg, out); err != nil {
		t.Fatal(err)
	}
	if len(out.Tables) != 1 || out.Tables[0].ScannedRows != 5 {
		t.Fatal("expected the five-row fixture only")
	}
	payload, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{
		"DOB=", "2000-02-29", "qa-private", "example.invalid", "138000",
		"hidden_note", "opaque_copy", "诊断结果", "高血压", "胃炎", "肺炎",
	} {
		if bytes.Contains(payload, []byte(forbidden)) {
			t.Fatal("projected payload contained a source value, comment or field name")
		}
	}
	// The same distribution is present twice. Only the column carrying
	// its own semantic evidence may be automatically classified.
	seen := map[string]int{}
	for _, field := range out.Tables[0].Fields {
		paired := CorroboratedHits(field.Hits)
		for _, h := range field.Hits {
			check := func(label, basis string, matched, sampled int64) {
				t.Helper()
				if h.Basis != basis || h.MatchCount != matched || h.ScannedCount != sampled {
					t.Fatalf("%s: got %s %d/%d", label, h.Basis, h.MatchCount, h.ScannedCount)
				}
				seen[label]++
			}
			switch h.Category {
			case "phone":
				check("phone", "fragment", 1, 4)
			case "inline_birthdate":
				check("date", "fragment", 1, 4)
			case "email":
				check("email", "cell", 2, 3)
			case "masked_mail":
				check("mask", "cell", 1, 3)
			case "diagnosis":
				check("semantic", semanticBasis, 1, 1)
			case "diagnosis_values":
				p, ok := MatchBuiltinHit(h)
				if !ok {
					t.Fatal("unrecognized distribution policy")
				}
				if CanApplyHit(p, h, paired[h.RuleKey]) {
					check("paired", "distribution", 3, 4)
				} else {
					check("review", "distribution", 3, 4)
				}
			}
		}
	}
	for _, name := range []string{"phone", "date", "email", "mask", "semantic", "paired", "review"} {
		if seen[name] != 1 {
			t.Errorf("expected exactly one %s observation, got %d", name, seen[name])
		}
	}
}
