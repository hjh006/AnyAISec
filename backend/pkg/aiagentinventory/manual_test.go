package aiagentinventory

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestManualInventoryProjectsOnlyCatalogLinksAndClasses(t *testing.T) {
	const raw = `{"sourceId":"private-source","observedAt":"2026-12-01T00:00:00Z","assets":[{"id":"private-id","name":"private-display","owner":"private-owner","platform":"private-platform","environment":"private-stage","applicationId":"private-app"}]}`
	key := []byte(strings.Repeat("m", 32))
	project := func(input string, key []byte, apps []string) ManualManifest {
		t.Helper()
		result, err := ProjectManualInventory(strings.NewReader(input), key, apps)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := project(raw, key, nil)
	encoded, err := json.Marshal(first)
	if err != nil || strings.Contains(string(encoded), "private-") || first.Assets[0].Platform != "other" ||
		first.Assets[0].Owner != "configured" || first.Assets[0].Environment != "other" {
		t.Fatal("private input escaped projection")
	}
	approved := project(strings.Replace(raw, "private-app", "catalog-one", 1), key, []string{"catalog-one"})
	otherKey := project(raw, []byte(strings.Repeat("n", 32)), nil)
	otherSource := project(strings.Replace(raw, "private-source", "other-source", 1), key, nil)
	if approved.SourceID != first.SourceID || approved.Assets[0].ID != first.Assets[0].ID || approved.Assets[0].ApplicationID != "catalog-one" ||
		otherKey.SourceID == first.SourceID || otherKey.Assets[0].ID == first.Assets[0].ID || otherSource.Assets[0].ID == first.Assets[0].ID {
		t.Fatal("catalog link, source, or key binding failed")
	}
	for _, invalid := range []string{string(encoded), raw + raw, strings.Replace(raw, `"assets":`, `"unknown":"private-value","assets":`, 1)} {
		if _, err := ProjectManualInventory(strings.NewReader(invalid), key, nil); err == nil || strings.Contains(err.Error(), "private-") {
			t.Fatal("invalid input must fail without echoing content")
		}
	}
}
