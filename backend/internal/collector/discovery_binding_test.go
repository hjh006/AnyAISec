package collector

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestDiscoveryPrivateRegistrationAndResultAreOpaque(t *testing.T) {
	key := bytes.Repeat([]byte{14}, 32)
	other := bytes.Repeat([]byte{15}, 32)
	for _, tc := range []struct{ provider, system, service, schema, table, scope string }{
		{"postgresql", "postgresql", "", "private-schema", "private-table", "private-schema"},
		{"mysql", "mysql", "", "private-db", "private-table", "private-db"},
		{"mariadb", "mariadb", "", "private-db", "private-table", "private-db"},
		{"mysql", "tidb", "", "private-db", "private-table", "private-table"},
		{"openmetadata", "postgresql", "private-service", "private-schema", "private-table", "private-schema"},
		{"mongodb", "mongodb", "", "", "private-collection", "private-collection"},
	} {
		t.Run(tc.system, func(t *testing.T) {
			local := DiscoveryConfig{Provider: tc.provider, System: tc.system, Service: tc.service, Database: "private-db", Scopes: []string{tc.scope}}
			refs, e := PrivateDiscoveryConfig(local, key)
			if e != nil || !PrivateDiscoveryRequested(refs) || !ValidRegisteredScopes(refs) {
				t.Fatalf("cannot register: %v", e)
			}
			check := func(x any) {
				t.Helper()
				raw, _ := json.Marshal(x)
				if strings.Contains(string(raw), "private-") {
					t.Fatal("sensitive name in control or delivery payload")
				}
			}
			check(refs)
			again, e := PrivateDiscoveryConfig(local, key)
			if e != nil || refs.Database != again.Database || !slices.Equal(refs.Scopes, again.Scopes) {
				t.Fatal("unstable alias")
			}
			if _, ok := ResolvePrivateDiscovery(local, refs, other); ok {
				t.Fatal("foreign reference key accepted")
			}
			for _, scopes := range [][]string{nil, {tc.scope}, {"unknown"}, {refs.Scopes[0], refs.Scopes[0]}} {
				modified := refs
				modified.Scopes = scopes
				if _, ok := ResolvePrivateDiscovery(local, modified, key); ok || ValidRegisteredScopes(modified) {
					t.Fatal("invalid scope accepted")
				}
			}
			resolved, ok := ResolvePrivateDiscovery(local, refs, key)
			if !ok || resolved.Database != local.Database || !slices.Equal(local.Scopes, resolved.Scopes) {
				t.Fatal("scope mismatch")
			}
			table := blankDiscoveryTable(local.Database, tc.schema, tc.table)
			table.Fields = []DiscoveryField{{Name: "private-mail", Type: "varchar", Comment: "private-comment", Hits: []DiscoveryHit{}}}
			raw := DiscoveryResult{Tables: []DiscoveryTable{table}}
			dst, e := ProjectPrivateDiscovery(resolved, refs, raw, key)
			if e != nil || ValidateProjectedDiscovery(refs, dst) != nil || len(dst.Tables) != 1 || len(dst.Tables[0].Fields) != 1 {
				t.Fatalf("projection rejected: %v", e)
			}
			check(dst)
			old, e := ProjectDiscovery(local, raw, key)
			if e != nil || dst.Tables[0].CatalogRef != old.Tables[0].CatalogRef || dst.Tables[0].Fields[0].Name != old.Tables[0].Fields[0].Name {
				t.Fatal("unexpected change of object identity")
			}
			refs.Database = "wrong"
			if _, err := ProjectPrivateDiscovery(resolved, refs, raw, key); err == nil {
				t.Fatal("projected into another database")
			}
		})
	}
}

func TestPrivateBindingAllowsOnlyApprovedSubsets(t *testing.T) {
	key := bytes.Repeat([]byte{13}, 32)
	c := DiscoveryConfig{Provider: "postgresql", System: "postgresql", Database: "private-db", Scopes: []string{"one", "two", "three"}}
	task, e := PrivateDiscoveryConfig(c, key)
	if e != nil {
		t.Fatal(e)
	}
	task.Scopes = []string{task.Scopes[2], task.Scopes[0]}
	got, ok := ResolvePrivateDiscovery(c, task, key)
	if !ok || !slices.Equal(got.Scopes, []string{"three", "one"}) || len(c.Scopes) != 3 {
		t.Fatal("scope widening")
	}
	task.Scopes[0] = task.Scopes[1]
	if _, ok := ResolvePrivateDiscovery(c, task, key); ok {
		t.Fatal("repeated scope")
	}
	c.Scopes = []string{"two", "two"}
	if _, e := PrivateDiscoveryConfig(c, key); e == nil {
		t.Fatal("duplicate local approvals")
	}
	c.Provider, c.System, c.Scopes = "mysql", "mysql", []string{"table"}
	if validDiscoveryConfig(c) == nil || ValidRegisteredScopes(c) {
		t.Fatal("table list must not authorize full database")
	}
	c.System = "tidb"
	if validDiscoveryConfig(c) != nil || !ValidRegisteredScopes(c) {
		t.Fatal("table allowlist unavailable for TiDB")
	}
}

func TestRegisteredScopesRejectMixedNamesAndAliases(t *testing.T) {
	local := DiscoveryConfig{Provider: "openmetadata", System: "postgresql", Service: "local-service", Database: "local-db", Scopes: []string{"inventory"}}
	opaque, err := PrivateDiscoveryConfig(local, bytes.Repeat([]byte{19}, 32))
	if err != nil || !ValidRegisteredScopes(opaque) || !ValidRegisteredScopes(local) {
		t.Fatal("invalid fixture", err)
	}
	for mask := 1; mask < 7; mask++ {
		reg := local
		if mask&1 != 0 {
			reg.Service = opaque.Service
		}
		if mask&2 != 0 {
			reg.Database = opaque.Database
		}
		if mask&4 != 0 {
			reg.Scopes = opaque.Scopes
		}
		if ValidRegisteredScopes(reg) {
			t.Fatalf("mixed registration %d", mask)
		}
	}
	opaque.Database += "x"
	if ValidRegisteredScopes(opaque) {
		t.Fatal("malformed private identifier accepted")
	}
}
