package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestOfflineSkillBaselineMatchesIndependentDiscovery(t *testing.T) {
	const marker = "synthetic private trusted Skill marker"
	const alias = "customer-private-installation"
	const registry = "codex:registered-fixture"
	const device = "synthetic-private-device"
	t.Setenv("SCARLET_ENDPOINT_KEY_HEX", strings.Repeat("ab", 32))
	t.Setenv("SCARLET_ENDPOINT_SCOPE", "synthetic-scope")
	t.Setenv("SCARLET_ENDPOINT_DEVICE_ID", device)
	t.Setenv("SCARLET_OPERATIONS_TOKEN", "")
	var zipData bytes.Buffer
	z := zip.NewWriter(&zipData)
	f, err := z.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(marker)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	raw := zipData.Bytes()
	pack, err := aisecurity.InspectArtifactPackage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog := aisecurity.DefaultConfig()
	catalog.Applications = []aisecurity.Application{{ID: "app", Name: "Synthetic", Enabled: true}, {ID: "other-app", Name: "Other", Enabled: true}}
	sum := sha256.Sum256([]byte(marker))
	digest := hex.EncodeToString(sum[:])
	st := aisecurity.ArtifactStatement{Kind: "skill", AssetID: registry, PublisherID: "fixture-publisher", Version: "v1", SourceRef: "fixture-registry", Digest: digest, SkillPackage: &aisecurity.SignedSkillPackage{ArchiveSHA256: pack.PackageSHA256, ManifestSHA256: pack.ManifestSHA256, ExpiresAt: time.Now().UTC().Add(time.Hour)}}
	sign := func(s *aisecurity.ArtifactStatement) {
		s.Signature = hex.EncodeToString(ed25519.Sign(private, aisecurity.ArtifactSignatureMessage(*s)))
	}
	sign(&st)
	catalog.Policy.ArtifactProvenance = &aisecurity.ArtifactProvenancePolicy{
		Publishers: []aisecurity.ArtifactPublisher{{ID: st.PublisherID, PublicKey: hex.EncodeToString(public)}},
		Statements: []aisecurity.ArtifactStatement{st}, SkillApplications: map[string][]string{registry: {"app"}},
	}
	dir := t.TempDir()
	opts := skillBaselineOptions{catalog: filepath.Join(dir, "private-catalog.json"), archive: filepath.Join(dir, "private-package.zip"), aliasStdin: true, request: aisecurity.ManagedSkillRequest{ApplicationID: "app", SkillID: registry, Version: "v1", CatalogDigest: aisecurity.ConfigDigest(catalog)}}
	save := func(cfg aisecurity.Config) {
		t.Helper()
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(opts.catalog, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save(catalog)
	if err := os.WriteFile(opts.archive, raw, 0600); err != nil {
		t.Fatal(err)
	}
	project := func(o skillBaselineOptions, input string, success bool) aiendpointdiscovery.SkillBaseline {
		t.Helper()
		var out bytes.Buffer
		err := writeSkillBaseline(o, strings.NewReader(input), &out)
		if (err == nil) != success {
			t.Fatalf("valid=%t, error=%v", success, err)
		}
		for _, private := range []string{marker, alias, dir, device, registry, digest, st.Signature, pack.PackageSHA256} {
			if strings.Contains(out.String(), private) || err != nil && strings.Contains(err.Error(), private) {
				t.Fatal("offline command exposed local inputs")
			}
		}
		var got aiendpointdiscovery.SkillBaseline
		if !success {
			if out.Len() != 0 {
				t.Fatal("invalid package produced output")
			}
			return got
		}
		var fields map[string]any
		if json.Unmarshal(out.Bytes(), &got) != nil || json.Unmarshal(out.Bytes(), &fields) != nil || len(fields) != 6 || got.Validate() != nil {
			t.Fatal("invalid output contract")
		}
		return got
	}
	baseline := project(opts, alias+"\r\n", true)
	// Only the approved archive exists at baseline creation. Compare a separate
	// installation afterwards so the trust anchor cannot come from observation.
	home := t.TempDir()
	markerPath := filepath.Join(home, ".codex", "skills", alias, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(markerPath), 0700); err != nil {
		t.Fatal(err)
	}
	client, err := newEndpointIdentity(os.Getenv("SCARLET_ENDPOINT_KEY_HEX"), os.Getenv("SCARLET_ENDPOINT_SCOPE"), device)
	if err != nil {
		t.Fatal(err)
	}
	observe := func(content string) aiendpointdiscovery.Skill {
		t.Helper()
		if err := os.WriteFile(markerPath, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		r, err := client.discoveryResult(aiendpointdiscovery.CollectWithSkillFingerprints(home))
		if err != nil || len(r.Skills) != 1 {
			t.Fatal("fixture not observed")
		}
		return r.Skills[0]
	}
	original := observe(marker)
	changed := observe("different private marker content")
	if baseline.DeviceRef != client.device || baseline.Runtime != "codex" || baseline.SkillRef != original.Name || baseline.ExpectedMarkerRef != original.MarkerDigest || baseline.SkillRef != changed.Name || baseline.ExpectedMarkerRef == changed.MarkerDigest || baseline.CatalogDigest != opts.request.CatalogDigest {
		t.Fatal("baseline does not correspond to independent device observation")
	}
	if repeated := project(opts, alias, true); repeated != baseline {
		t.Fatal("observed marker changed baseline")
	}
	withoutAlias := opts
	withoutAlias.aliasStdin = false
	if registered := project(withoutAlias, "", true); registered.SkillRef == baseline.SkillRef || registered.StatementRef != baseline.StatementRef {
		t.Fatal("registered default and private alias incorrectly correlated")
	}
	unbound := opts
	unbound.request.ApplicationID = "other-app"
	project(unbound, alias, false)
	wrong := opts
	wrong.request.CatalogDigest = strings.Repeat("c", 64)
	project(wrong, alias, false)
	project(opts, alias+"\nextra", false)
	wrong = opts
	wrong.archive = filepath.Join(dir, "private-missing")
	project(wrong, alias, false)
	if err := os.WriteFile(opts.archive, []byte("changed archive"), 0600); err != nil {
		t.Fatal(err)
	}
	project(opts, alias, false)
	if err := os.WriteFile(opts.archive, raw, 0600); err != nil {
		t.Fatal(err)
	}
	validateRef := func(cfg aisecurity.Config, moment time.Time, want bool) {
		t.Helper()
		ref, ok := aisecurity.SkillBaselineStatementRef(cfg, registry, moment)
		refs := aisecurity.SkillBaselineStatementRefs(cfg, moment)
		if ok != want || refs[registry] != ref || want && ref != baseline.StatementRef || !want && len(refs) != 0 {
			t.Fatal("single and aggregate trust checks differ")
		}
	}
	validateRef(catalog, time.Now(), true)
	validateRef(catalog, st.SkillPackage.ExpiresAt, false)
	for _, mode := range []string{"signature", "publisher", "disabled", "no binding", "expired", "missing signed package", "bad catalog"} {
		t.Run(mode, func(t *testing.T) {
			data, _ := json.Marshal(catalog)
			var cfg aisecurity.Config
			if err := json.Unmarshal(data, &cfg); err != nil {
				t.Fatal(err)
			}
			p := cfg.Policy.ArtifactProvenance
			switch mode {
			case "signature":
				p.Statements[0].SourceRef = "changed"
			case "publisher":
				p.Publishers[0].PublicKey = strings.Repeat("0", 64)
			case "disabled":
				cfg.Applications[0].Enabled = false
			case "no binding":
				delete(p.SkillApplications, registry)
			case "expired":
				p.Statements[0].SkillPackage.ExpiresAt = time.Now().Add(-time.Minute)
				sign(&p.Statements[0])
			case "missing signed package":
				p.Statements[0].SkillPackage = nil
				sign(&p.Statements[0])
			case "bad catalog":
				cfg.Policy.Version = ""
			}
			validateRef(cfg, time.Now(), false)
			save(cfg)
			updated := opts
			updated.request.CatalogDigest = aisecurity.ConfigDigest(cfg)
			project(updated, alias, false)
		})
	}
}
