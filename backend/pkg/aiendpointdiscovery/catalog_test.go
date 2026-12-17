package aiendpointdiscovery

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestToolCatalogEvidenceAndAliasIntegrity(t *testing.T) {
	for id := range profileRoots {
		if ToolName(id) == "" {
			t.Errorf("profile %q is outside the catalog", id)
		}
	}
	for id := range desktopProfilePaths {
		if ToolName(id) == "" {
			t.Errorf("desktop profile %q is outside the catalog", id)
		}
	}
	for id := range extensionIDs {
		if ToolName(id) == "" {
			t.Errorf("extension %q is outside the catalog", id)
		}
	}
	for id, tool := range toolCatalog {
		if !ValidLocalSkillName(id) || ToolName(id) == "" {
			t.Errorf("malformed catalog entry %q", id)
		}
		switch ToolCategory(id) {
		case "coding", "assistant", "agent", "runtime", "workflow":
		default:
			t.Errorf("missing or unknown category for %q", id)
		}
		supported := false
		for _, platform := range []string{"darwin", "linux", "windows"} {
			names := tool.executables(platform)
			report := Report{
				DeviceRef: strings.Repeat("a", 64), ObservedAt: time.Now().UTC(),
				OS: platform, ProcessScan: Complete, Tools: []string{id},
			}
			if (report.ValidateResult() == nil) != (names != "") {
				t.Errorf("unexpected process report validity for %s/%s", platform, id)
			}
			if names == "" {
				continue
			}
			supported = true
			for _, name := range strings.Split(names, "|") {
				// Darwin's short process name may be truncated. An alias
				// occupying the entire buffer could match a longer name.
				if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "/\\") ||
					(platform == "darwin" && len(name) >= 16) {
					t.Errorf("unsafe alias %q for %s/%s", name, platform, id)
				}
				if platform == "windows" {
					name += ".exe"
				}
				if got := toolForExecutable(platform, name); got != id {
					t.Errorf("ambiguous or unreachable alias %s/%q gives %q, want %q", platform, name, got, id)
				}
			}
		}
		if !supported && !knownProfile(id) && !extensionIDs[id] {
			t.Errorf("%q has no discovery source", id)
		}
	}
	if ToolName("unlisted") != "" || ToolCategory("unlisted") != "" {
		t.Fatal("unknown tool gained a label or category")
	}
}

func TestProductProcessNamesExcludeSharedHostsAndLookalikes(t *testing.T) {
	for _, tt := range []struct{ platform, name, want string }{
		{"windows", "ChErRy Studio.ExE", "cherry-studio"},
		{"windows", "TRAE CN.exe", "trae-cn"},
		{"windows", "QoderCN.exe", "qoder-cn"},
		{"windows", "Qoder IDE.exe", "qoder"},
		{"windows", "Qoder CN IDE.exe", "qoder-cn"},
		{"windows", "qianwen.exe", "qwen"},
		{"windows", "UI-TARS.exe", "ui-tars"},
		{"windows", "Ollama App.exe", "ollama"},
		{"darwin", "LM Studio", "lm-studio"},
		{"darwin", "Open WebUI", "open-webui"},
		{"darwin", "Goose", "goose"},
		{"linux", "llama-server", "llama-cpp"},
		{"linux", "whisper-cli", "whisper-cpp"},
		{"linux", "kiro-cli", "kiro"},
		{"linux", "qoder-cn-ide", "qoder-cn"},
		{"linux", "llmster", "lm-studio"},
		{"windows", "Copilot.exe", ""},
		{"windows", "Cline.exe", ""},
		{"windows", "KℐRO.exe", ""},
		{"windows", "Kiro.exe", ""},
		{"windows", "ChatGPT.exe.exe", ""},
		{"windows", "ollama", ""},
		{"windows", "C:\\private\\Ollama.exe", ""},
		{"windows", "Goose.exe", ""},
		{"darwin", "goose", ""},
		{"darwin", "Kiro Helper", ""},
		{"darwin", "ChatGPT Helper", ""},
		{"darwin", "llama-embeddin", ""},
		{"linux", "/opt/ollama", ""},
		{"linux", "python -m vllm", ""},
		{"linux", "llama-server-2", ""},
		{"linux", "llama-cli ", ""},
		{"other", "ollama", ""},
	} {
		if got := toolForExecutable(tt.platform, tt.name); got != tt.want {
			t.Errorf("%s/%q = %q, want %q", tt.platform, tt.name, got, tt.want)
		}
	}
	for _, name := range []string{"node", "java", "electron", "code", "python", "python3", "chat", "goose", "hermes", "vibe", "jan", "droid", "lms", "server", "main", "ai"} {
		if toolForExecutable("windows", name+".exe") != "" || toolForExecutable("darwin", name) != "" ||
			toolForExecutable("linux", name) != "" {
			t.Errorf("generic executable %q would cause a false positive", name)
		}
	}
}

func TestExtendedSkillRootsRespectEnrollmentAndMarkerPermissions(t *testing.T) {
	home := t.TempDir()
	want := []Skill{}
	seen := map[string]bool{}
	paths := map[string]bool{}
	for _, root := range skillRoots {
		path := filepath.Join(root.components...)
		if !ValidSkillRuntime(root.runtime) || seen[root.runtime] || paths[path] ||
			!filepath.IsLocal(path) || filepath.Base(path) != "skills" {
			t.Fatalf("invalid or duplicate root %q", root.runtime)
		}
		for _, component := range root.components {
			if component == "." || component == ".." || component == "" || strings.ContainsAny(component, "/\\") {
				t.Fatalf("unsafe component for %q", root.runtime)
			}
		}
		seen[root.runtime], paths[path] = true, true
		makeMarker(t, filepath.Join(home, path, "private-demo", "SKILL.md"))
		want = append(want, Skill{Runtime: root.runtime, Name: "private-demo"})
	}
	original := []string{"agents", "claude", "codex", "cursor", "gemini", "opencode"}
	for _, collect := range []func(string) Report{Collect, CollectWithSkillFingerprints} {
		r := collect(home)
		if r.Assets != nil || len(r.SkillScans) != len(original) || len(r.Skills) != len(original) {
			t.Fatal("existing enrollment expanded without permission")
		}
		for i, id := range original {
			if r.SkillScans[i].Runtime != id || r.Skills[i].Runtime != id {
				t.Fatalf("original root %q was changed", id)
			}
		}
	}
	r := CollectWithOptions(home, Options{Assets: true})
	if len(r.SkillScans) != len(skillRoots) || !reflect.DeepEqual(r.Skills, want) {
		t.Fatalf("expanded directories missed markers or exposed a fingerprint: %+v", r.Skills)
	}
	for _, id := range []string{"openclaw", "copilot", "windsurf", "antigravity", "qwen", "trae-cn", "roo-code", "deepagents", "mistral-vibe"} {
		if scanStatus(r, id) != Complete || !ValidSkillBaselineKey(strings.Repeat("d", 64), id, "skill-"+strings.Repeat("c", 32)) {
			t.Errorf("missing coverage or baseline support for %q", id)
		}
	}
	withDigest := CollectWithOptions(home, Options{Assets: true, SkillFingerprints: true})
	if len(withDigest.Skills) != len(want) {
		t.Fatal("authorized markers missing")
	}
	for _, skill := range withDigest.Skills {
		if len(skill.MarkerDigest) != 64 {
			t.Errorf("authorized marker missing for %q", skill.Runtime)
		}
	}
	for _, id := range []string{"", "Qwen", "../codex", "codex/skills", "unlisted"} {
		if ValidSkillRuntime(id) {
			t.Errorf("unregistered root %q was accepted", id)
		}
	}
}
