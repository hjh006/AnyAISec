package collector

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestDiscoveryProjectsBeforeUploadAndRejectsUnprojectedInput(t *testing.T) {
	const marker = "local-only-free-text"
	key := bytes.Repeat([]byte{3}, 32)
	conf := DiscoveryConfig{Provider: "postgresql", Database: "registered", Rules: BuiltinDiscoveryRules()}
	raw := blankDiscoveryTable(conf.Database, marker+"-schema", marker+"-table")
	raw.Comment = marker
	raw.PermissionsStatus = "observed"
	raw.Permissions = []string{marker}
	raw.Constraints = []string{marker}
	raw.Lineage = []string{marker}
	raw.Warnings = []string{marker}
	raw.Fields = []DiscoveryField{{Name: marker + "-field", Type: marker, Comment: marker, Hits: []DiscoveryHit{{RuleKey: "builtin.email", RuleVersion: 1, Category: "email", Method: "source_aggregate", MatchCount: 2, ScannedCount: 3}}}}
	raw.ScannedRows = 3
	projected, err := ProjectDiscovery(conf, DiscoveryResult{Tables: []DiscoveryTable{raw}}, key)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(projected)
	if bytes.Contains(body, []byte(marker)) || len(projected.Tables) != 1 || projected.Tables[0].Fields[0].Hits[0].MatchCount != 2 || projected.Tables[0].PermissionCount != 1 {
		t.Fatal("projection lost counts or retained an original field")
	}
	for _, mutate := range []func(*DiscoveryTable){
		func(t *DiscoveryTable) { t.Comment = marker }, func(t *DiscoveryTable) { t.Permissions = []string{marker} },
		func(t *DiscoveryTable) { t.Name = marker }, func(t *DiscoveryTable) { t.CatalogRef = marker },
		func(t *DiscoveryTable) { t.Lineage = []string{marker} }, func(t *DiscoveryTable) { t.Warnings = []string{marker} },
	} {
		var bad DiscoveryResult
		if err := json.Unmarshal(body, &bad); err != nil {
			t.Fatal(err)
		}
		mutate(&bad.Tables[0])
		if ValidateProjectedDiscovery(conf, bad) == nil {
			t.Fatal("accepted unprojected table evidence")
		}
	}
	assets := []Asset{{Name: marker, SourceRef: marker + "-id"}}
	one, err := EncodeAssetResults("postgresql", marker, assets, key, false)
	if err != nil {
		t.Fatal(err)
	}
	retry, _ := EncodeAssetResults("postgresql", marker, assets, key, false)
	other, _ := EncodeAssetResults("postgresql", marker, assets, bytes.Repeat([]byte{5}, 32), false)
	if !bytes.Equal(one, retry) || bytes.Equal(one, other) || bytes.Contains(one, []byte(marker)) {
		t.Fatal("unstable or unscoped import handle")
	}
}

func TestLocalRuleReferenceResolvesOnlyApprovedVersion(t *testing.T) {
	ref := DiscoveryRule{Key: "customer.test", Version: 2, Kind: "dictionary", Target: "content", Category: "business", Name: "customer.test"}
	if _, err := ResolveLocalDiscoveryRules([]DiscoveryRule{ref}, `{"customer.test@1":{"dictionary":["local-only-marker"]}}`); err == nil {
		t.Fatal("stale definition accepted")
	}
	rules, err := ResolveLocalDiscoveryRules([]DiscoveryRule{ref}, `{"customer.test@2":{"dictionary":["local-only-marker"]}}`)
	if err != nil || !discoveryMatch(rules[0], "local-only-marker") || len(ref.Dictionary) != 0 {
		t.Fatal("local detector did not use the current definition")
	}
}
