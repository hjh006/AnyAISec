package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ci "github.com/hjh006/scarlet-plume/backend/internal/componentinventory"
)

func TestComponentProjectionLocalOnly(t *testing.T) {
	pub, key, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	seed := filepath.Join(t.TempDir(), "publisher")
	if e = os.WriteFile(seed, []byte(hex.EncodeToString(key.Seed())), 0600); e != nil {
		t.Fatal(e)
	}
	raw := strings.NewReplacer("DIGEST", strings.Repeat("a", 64), "TARGET", "~"+strings.Repeat("b", 38)).Replace(`{
 "subject":{"kind":"skill","expectedDigest":"DIGEST","catalogDigest":"DIGEST","targetRef":"TARGET"},
 "observedDigest":"DIGEST","observedAt":"2026-12-18T09:21:00+08:00","coverage":"inventory_only",
 "bom":{"bomFormat":"CycloneDX","specVersion":"1.5","metadata":{"note":"sensitive-note"},
 "components":[{"type":"library","bom-ref":"original","name":"private-name","version":"internal-release","hashes":[{"alg":"SHA-256","content":"DIGEST"}]}]}}`)
	project := func(text string) (ci.Inventory, error) {
		return projectComponents(strings.NewReader(text), seed, strings.Repeat("2", 64))
	}
	i, e := project(raw)
	if e != nil || !i.Verify(pub) || i.Summary().Unassessed != 1 || i.Summary().Unpinned != 0 {
		t.Fatal(e)
	}
	b, _ := json.Marshal(i)
	for _, s := range []string{"sensitive-note", "original", "private-name", "internal-release", hex.EncodeToString(key.Seed())} {
		if bytes.Contains(b, []byte(s)) {
			t.Fatal("customer text or signing key disclosed")
		}
	}
	j, e := project(strings.Replace(raw, "private-name", "changed", 1))
	if e != nil || len(j.Compare(3, i).Changes) != 2 {
		t.Fatal(e)
	}
	other, e := projectComponents(strings.NewReader(raw), seed, strings.Repeat("3", 64))
	if e != nil || other.Compare(3, i).Status != "incomparable" {
		t.Fatal(e)
	}
	for _, bad := range []string{
		strings.Replace(raw, "inventory_only", "reviewed", 1),
		strings.Replace(raw, `"kind":`, `"kind":"tool","kind":`, 1),
		strings.Replace(raw, `"name":`, `"components":[{}],"name":`, 1),
		strings.Replace(raw, `"bomFormat":`, `"dependencies":[{"ref":"original","dependsOn":["unknown"]}],"bomFormat":`, 1),
		strings.Replace(raw, `"bomFormat":`, `"dependencies":[{"ref":"original","dependsOn":["original"]}],"bomFormat":`, 1),
		strings.Replace(raw, `"inventory_only"`, `"clear"`, 1),
		raw + raw,
	} {
		if _, err := project(bad); err == nil {
			t.Fatal("accepted incomplete assessment")
		}
	}
	if e = os.Chmod(seed, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = project(raw); e == nil {
		t.Fatal("accepted public seed file")
	}
}
