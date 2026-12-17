package aiendpointdiscovery

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fixtureFile(t *testing.T, home, path, content string) {
	t.Helper()
	name := filepath.Join(home, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func assetStatus(a *Assets, source string) string {
	for _, s := range a.Scans {
		if s.Source == source {
			return s.Status
		}
	}
	return ""
}

func TestAssetScopesAndEvidence(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{
		".vscode/extensions/github.copilot-1.2.3-win32-arm64", ".vscode/extensions/github.copilot-chat-1.2.4",
		".cursor/extensions/saoudrizwan.claude-dev-3.2.1", ".cursor/extensions/fake.github.copilot-1.2.3",
		".vscode/extensions/continue.continue-1.0.0-untrusted", ".windsurf/extensions/unknown.private-1.2.3",
		".windsurf/extensions/gİthub.copilot-1.0.0",
	} {
		fixtureFile(t, home, dir+"/package.json", "do not read package")
	}
	for _, path := range []string{
		".ollama/models/manifests/registry.ollama.ai/library/deepseek-r1/8b",
		".ollama/models/manifests-v2/ollama.com/library/deepseek-r1/8b",
		".lmstudio/models/private-org/Qwen2.5-Coder-7B-Instruct/private-Q4_K_M-00001-of-00002.gguf",
		".lmstudio/models/private-org/Qwen2.5-Coder-7B-Instruct/private-Q4_K_M-00002-of-00002.gguf",
		".lmstudio/models/private-org/Qwen2.5-Coder-7B-Instruct/mmproj-F16.gguf",
		".lmstudio/models/private-org/Qwen2.5-Coder-7B-Instruct/unused.txt",
		".lmstudio/models/private-org/hidden-project/model.safetensors",
		".cache/huggingface/hub/models--private-org--whisper-large-v3/snapshots/something",
		".cache/huggingface/hub/datasets--private-org--something/snapshots/unused",
		".cache/huggingface/hub/models--private-org--missing/refs/main",
		".other/models/name.gguf",
	} {
		fixtureFile(t, home, path, "sensitive fixture")
	}
	for path, content := range map[string]string{
		".codex/config.toml":             "model = \"gpt-5-codex\"\nmodel_provider = \"private-provider\"\n[profiles.private]\nmodel=\"other\"\napi_key=\"fixture-private-key\"",
		".claude/settings.json":          `{"model":"sonnet","env":{"API_TOKEN":"fixture-private-key"}}`,
		".gemini/settings.json":          `{"model":{"name":"gemini-2.5-pro"},"messages":["private prompt"]}`,
		".config/opencode/opencode.json": `{"model":"openrouter/anthropic/claude-sonnet-4","secret":"private prompt"}`,
		".openclaw/openclaw.json":        `{"agents":{"defaults":{"model":{"primary":"ollama/llama3.2:1.5b"}}}}`,
	} {
		fixtureFile(t, home, path, content)
	}
	if basic := CollectWithOptions(home, Options{ModelSettings: true}); basic.Assets != nil {
		t.Fatal("config permission implies directory discovery")
	}
	without := CollectWithOptions(home, Options{Assets: true}).Assets
	if len(without.Models) != 4 || assetStatus(without, "settings") != "" {
		t.Fatal("model settings collected without separate authorization or wrong cache count", len(without.Models))
	}
	for _, want := range []Agent{{"copilot", "vscode"}, {"cline", "cursor"}, {"codex", "profile"}, {"ollama", "profile"}, {"lm-studio", "profile"}} {
		if !slices.Contains(without.Agents, want) {
			t.Errorf("missing %+v", want)
		}
	}
	extensions := 0
	for _, item := range without.Agents {
		if item.Source != "profile" {
			extensions++
		}
	}
	if extensions != 2 {
		t.Error("counted lookalike or duplicate extensions")
	}
	report := CollectWithOptions(home, Options{Assets: true, ModelSettings: true})
	report.DeviceRef, report.ObservedAt = strings.Repeat("1", 64), time.Now()
	if report.Validate() != nil || report.ValidateResult() == nil {
		t.Fatal("unkeyed model identity crossed API boundary")
	}
	for _, s := range report.Assets.Scans {
		if s.Status != Complete {
			t.Errorf("incomplete %+v", s)
		}
	}
	want := map[string]string{
		"ollama":               "DeepSeek/reasoning/manifest/8B/unknown/",
		"lmstudio/gguf":        "Qwen/code/gguf/7B/Q4_K_M/",
		"lmstudio/safetensors": "unknown/unknown/safetensors/unknown/unknown/",
		"huggingface":          "Whisper/audio/cache/unknown/unknown/",
		"codex":                "GPT/code/config/unknown/unknown/unknown",
		"claude":               "Claude/unknown/config/unknown/unknown/unknown",
		"gemini":               "Gemini/unknown/config/unknown/unknown/unknown",
		"opencode":             "Claude/unknown/config/unknown/unknown/OpenRouter",
		"openclaw":             "Llama/unknown/config/1.5B/unknown/Ollama",
	}
	for _, m := range report.Assets.Models {
		key := m.Source
		if m.Agent != "" {
			key = m.Agent
		}
		if m.Source == "lmstudio" {
			key += "/" + m.Format
		}
		if detail := strings.Join([]string{m.Family, m.Kind, m.Format, m.Parameters, m.Quantization, m.Provider}, "/"); detail != want[key] {
			t.Errorf("%s got %s want %s", key, detail, want[key])
		}
		delete(want, key)
	}
	if len(want) > 0 {
		t.Fatal("missing model evidence", want)
	}
	data, _ := json.Marshal(report.Assets)
	for _, private := range []string{home, "hidden-project", "private", "something", "sensitive", "config.toml", "sonnet", "Qwen2.5", "api_key", "prompt", report.Assets.Models[0].localDigest} {
		if strings.Contains(string(data), private) {
			t.Fatal("sensitive content in asset JSON")
		}
	}
}

func TestSettingsInvalidAndUnavailableAreVisible(t *testing.T) {
	home := t.TempDir()
	for _, raw := range []string{
		`{"model":"gpt","model":"other"}`, `{"model":"gpt","Model":"other"}`, `{"model":"https://example.invalid"}`,
		`{"model":"sk-secret-key"}`, `{"model":"../filename"}`, `{"model":"gpt"}{}`, `{"model":["gpt"]}`, strings.Repeat(" ", maxSettingBytes+1),
		`{"model":"provider/org/sk-gpt-7b"}`, `{"model":"provider/someone@example.com"}`,
	} {
		fixtureFile(t, home, ".claude/settings.json", raw)
		got := CollectWithOptions(home, Options{Assets: true, ModelSettings: true})
		if len(got.Assets.Models) != 0 || assetStatus(got.Assets, "settings") != Partial {
			t.Fatal("malformed settings not rejected")
		}
	}
	got := CollectWithOptions("relative", Options{Assets: true, ModelSettings: true})
	for _, s := range got.Assets.Scans {
		if s.Status != Unavailable {
			t.Errorf("unavailable home marked as covered: %+v", s)
		}
	}
}

func TestAssetRedirectsNeverRead(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	fixtureFile(t, outside, "settings.json", `{"model":"claude"}`)
	fixtureFile(t, outside, "package.json", "{}")
	fixtureFile(t, outside, "models/example/Qwen/weights.gguf", "x")
	for path, target := range map[string]string{
		".claude/settings.json": "settings.json", ".lmstudio/models": "models", ".cursor/extensions/github.copilot-1.0.0": "",
		".ollama/models/manifests/registry.ollama.ai/library/gpt/latest": "settings.json",
	} {
		link := filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, target), link); err != nil {
			t.Skip("symlink permission unavailable")
		}
	}
	a := CollectWithOptions(home, Options{Assets: true, ModelSettings: true}).Assets
	if len(a.Models) != 0 || slices.Contains(a.Agents, Agent{"copilot", "cursor"}) {
		t.Fatal("followed redirect")
	}
	for source, want := range map[string]string{"settings": Partial, "lmstudio": Unavailable, "cursor": Partial, "ollama": Partial} {
		if assetStatus(a, source) != want {
			t.Error("redirect coverage", source, assetStatus(a, source))
		}
	}
}

func TestModelCoverageLimit(t *testing.T) {
	home := t.TempDir()
	for i := range MaxModels + 1 {
		fixtureFile(t, home, fmt.Sprintf(".ollama/models/manifests/registry.ollama.ai/library/private/tag-%03d", i), "x")
	}
	a := CollectWithOptions(home, Options{Assets: true}).Assets
	if len(a.Models) != MaxModels || assetStatus(a, "ollama") != Partial {
		t.Fatal("model limit not reflected in coverage")
	}
}

func TestModelClassificationAcrossModalities(t *testing.T) {
	for _, tt := range []struct{ name, family, kind string }{
		{"Mistral-7B-Instruct-v0.3", "Mistral", "text"}, {"qwen3-vl-4b", "Qwen", "multimodal"},
		{"bge-reranker-v2-m3", "BGE", "rerank"}, {"nomic-embed-text", "Nomic", "embedding"},
		{"DeepSeek-R1-Distill-Qwen-7B", "DeepSeek", "reasoning"}, {"Llama-3.2-11B-Vision", "Llama", "vision"},
		{"FLUX.1-dev", "FLUX", "image"}, {"Wan2.1-T2V-14B", "Wan", "video"}, {"whisper-v3", "Whisper", "audio"},
		{"Codestral-22B", "Codestral", "code"}, {"mycustomllama", "unknown", "unknown"},
	} {
		got := classifyModel(tt.name)
		if got.Family != tt.family || got.Kind != tt.kind || !validClassification(got) {
			t.Errorf("%s got %+v", tt.name, got)
		}
	}
	t.Logf("%d model families and %d provider labels, excluding unknown", len(familyLabels)-1, len(providerLabels)-1)
}

func TestCacheLinksAndHardLinkedSettings(t *testing.T) {
	home := t.TempDir()
	blob := "sha256-" + strings.Repeat("f", 64)
	fixtureFile(t, home, ".ollama/models/blobs/"+blob, "synthetic")
	dir := filepath.Join(home, ".ollama", "models", "manifests-v2", "ollama.com", "library", "llama3")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.FromSlash("../../../../blobs/"+blob), filepath.Join(dir, "8b")); err != nil {
		t.Skip("symlinks unavailable")
	}
	root := openHome(home)
	if root == nil {
		t.Fatal("unavailable test home")
	}
	defer root.Close()
	a := scanAssets(root, true)
	if len(a.Models) != 1 || a.Models[0].Family != "Llama" || assetStatus(a, "ollama") != Complete {
		t.Fatal("valid Ollama v2 reference missing")
	}
	for tag, dest := range map[string]string{"q8": "../../../../blobs/" + strings.Repeat("a", 64), "q4": filepath.Join(home, ".ollama", "models", "blobs", blob), "bad": "../../../../blobs/sha256-" + strings.Repeat("1", 64)} {
		if err := os.Symlink(filepath.FromSlash(dest), filepath.Join(dir, tag)); err != nil {
			t.Fatal(err)
		}
	}
	fixtureFile(t, home, ".claude/settings.json", `{"model":"opus"}`)
	if err := os.Link(filepath.Join(home, ".claude", "settings.json"), filepath.Join(home, "unrelated")); err != nil {
		t.Skip("hard links unavailable")
	}
	a = scanAssets(root, true)
	if len(a.Models) != 1 || assetStatus(a, "ollama") != Partial || assetStatus(a, "settings") != Partial {
		t.Fatal("unapproved link not skipped")
	}
}

func TestClassificationOfDelimitedSpecifications(t *testing.T) {
	m := classifyModel("Qwen2.5_7B_Q4_K_M.gguf")
	if m.Parameters != "7B" || m.Quantization != "Q4_K_M" {
		t.Errorf("missing delimited specifications: %+v", m)
	}
	for _, name := range []string{"stable-diffusion-v1-5", "dall-e-3"} {
		if m := classifyModel(name); m.Family == unknown || m.Kind != "image" {
			t.Error("unrecognized image family", name)
		}
	}
}

func TestExpandedReportFitsUploadLimit(t *testing.T) {
	home := t.TempDir()
	report := CollectWithOptions(home, Options{Assets: true, ModelSettings: true})
	report.OS, report.ProcessScan, report.DeviceRef, report.ObservedAt = "windows", Complete, strings.Repeat("d", 64), time.Now()
	report.Tools = []string{}
	for id, tool := range toolCatalog {
		if tool.windows != "" {
			report.Tools = append(report.Tools, id)
		}
	}
	for i := range MaxSkills {
		report.Skills = append(report.Skills, Skill{Runtime: "tongyi-lingma", Name: fmt.Sprintf("skill-%032x", i), MarkerDigest: strings.Repeat("b", 64)})
	}
	for id := range profileRoots {
		report.Assets.addAgent("profile", id)
	}
	for source := range extensionRoots {
		for id := range extensionIDs {
			report.Assets.addAgent(source, id)
		}
	}
	for i := range MaxModels {
		report.Assets.Models = append(report.Assets.Models, Model{Ref: fmt.Sprintf("model-%032x", i), Source: "lmstudio", Format: "safetensors", Family: "Stable Diffusion", Kind: "multimodal", Parameters: "12.45B", Quantization: "IQ4_XXS"})
	}
	data, err := json.Marshal(report)
	if err != nil || report.ValidateResult() != nil || len(data) > MaxReportBytes || len(data) <= 64<<10 {
		t.Fatal("unexpected projection or report budget", err, len(data))
	}
	t.Logf("expanded payload %d bytes", len(data))
}

func TestKnownVariantBoundariesAndInternationalAliases(t *testing.T) {
	for name, expected := range map[string]string{
		"Qwen2.5-Coder-7B": "Qwen 2.5", "deepseek-r1:7b": "DeepSeek R1", "gpt-4o-mini": "GPT-4o mini",
		"claude-sonnet-4.5": "Claude Sonnet 4.5", "gpt-5.73-private": "", "llama30": "", "Llama-3.3-70B": "Llama 3.3",
	} {
		got := classifyModel(name)
		if got.Variant != expected || !validClassification(got) {
			t.Errorf("%s produced %s", name, got.Variant)
		}
		got.Variant = "private-variant"
		if validClassification(got) {
			t.Fatal("unrecognized variant accepted")
		}
	}
	home := t.TempDir()
	for _, name := range []string{"数据核对", "監査-例", "مراجعة", "피드백", "不可\u202e见"} {
		if ValidInstallationAlias(name) {
			makeMarker(t, filepath.Join(home, ".codex", "skills", name, "SKILL.md"))
		}
	}
	if len(Collect(home).Skills) != 0 || ValidInstallationAlias("不可\u202e见") || ValidInstallationAlias(".secret") {
		t.Fatal("unsafe or unapproved alias")
	}
	got := CollectWithOptions(home, Options{Assets: true})
	got.DeviceRef, got.ObservedAt = strings.Repeat("e", 64), time.Now()
	if len(got.Skills) != 4 || got.Validate() != nil || got.ValidateResult() == nil {
		t.Fatal("international aliases must stay local")
	}
}
