package aiendpointdiscovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestChinaAgentExactProcesses(t *testing.T) {
	for _, tt := range []struct{ platform, name, id string }{
		{"windows", "智谱清言.ExE", "chatglm"},
		{"windows", "DeepSeek Harness.exe", "deepseek-harness"},
		{"windows", "Lingma.exe", "tongyi-lingma"},
		{"windows", "Coze.exe", "coze"},
		{"windows", "WorkBuddy.EXE", "workbuddy"},
		{"windows", "QClaw.exe", "qclaw"},
		{"windows", "SparkDesk.exe", "sparkdesk"},
		{"darwin", "智谱清言", "chatglm"},
		{"darwin", "元宝", "yuanbao"},
		{"darwin", "WorkBuddy", "workbuddy"},
		{"linux", "lingma", "tongyi-lingma"},
		{"linux", "kimi", "kimi"},
		{"windows", "智谱清言安装.exe", ""},
		{"windows", "智譜清言.exe", ""},
		{"windows", "智谱清言．exe", ""},
		{"windows", "智谱\u200d清言.exe", ""},
		{"windows", "WorKBuddy.exe", ""},
		{"windows", "WоrkBuddy.exe", ""}, // Cyrillic o
		{"windows", "DeepSeek Harness Setup.exe", ""},
		{"windows", "Dsh.exe", ""},
		{"windows", "QClaw-Windows-Setup.exe", ""},
		{"windows", "C:\\Users\\private\\智谱清言.exe", ""},
		{"darwin", "DeepSeek Harnes", ""},
		{"darwin", "元宝 Helper", ""},
		{"darwin", "Electron", ""},
		{"linux", "dsh", ""},
	} {
		if got := toolForExecutable(tt.platform, tt.name); got != tt.id {
			t.Errorf("%s/%q matched %q, want %q", tt.platform, tt.name, got, tt.id)
		}
	}
}

func TestChinaAgentProfileAndExtensionEvidence(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{
		".kimi", ".kimi-code", ".workbuddy", ".qclaw", ".lingma", ".qwen",
		".coze", ".codebuddycn", ".minimax", ".iflow", ".zcode", ".copaw", ".qwenpaw",
		".dsh", ".not-workbuddy", ".vscode/extensions/baiducomate.comate-5.0.0",
	} {
		fixtureFile(t, home, dir+"/private.txt", "fixture-private")
	}
	for _, dir := range []string{
		".trae-cn/extensions/Alibaba-Cloud.tongyi-lingma-2.3.0",
		".trae/extensions/alibaba-cloud.tongyi-lingma-2.3.4",
		".trae-cn/extensions/BaiduComate.comate-2.0.0",
		".cursor/extensions/AMiner.codegeex-2.0.0",
		".vscode/extensions/tencent-cloud.coding-copilot-3.1.0-win32-x64",
		".vscode/extensions/moonshot-ai.kimi-code-2.0.0",
		".vscode/extensions/qwenlm.qwen-code-vscode-ide-companion-1.1.0",
		".vscode/extensions/AnhuiZhuojianTechnology.iFlyCode-1.0.0",
		".vscode/extensions/marscode.marscode-extension-2.0.0",
		".cursor/extensions/fake.kimi-code-2.0.0",
		".cursor/extensions/moonshot-ai.Kimi-code-2.0.0",
	} {
		fixtureFile(t, home, dir+"/package.json", "fixture-private")
	}
	if Collect(home).Assets != nil {
		t.Fatal("basic enrollment accessed extended evidence")
	}
	a := CollectWithOptions(home, Options{Assets: true}).Assets
	if !a.valid(true) || assetStatus(a, "trae") != Complete {
		t.Fatal("China directory inventory did not pass report validation")
	}
	for _, id := range []string{"kimi", "workbuddy", "qclaw", "tongyi-lingma", "qwen", "coze", "codebuddy-cn", "minimax", "iflow", "zcode", "qwenpaw", "trae-cn"} {
		if !slices.Contains(a.Agents, Agent{id, "profile"}) {
			t.Errorf("missing profile %q", id)
		}
	}
	for _, item := range []Agent{
		{"tongyi-lingma", "trae"}, {"baidu-comate", "trae"}, {"codegeex", "cursor"},
		{"codebuddy", "vscode"}, {"kimi", "vscode"}, {"qwen", "vscode"},
		{"iflycode", "vscode"}, {"marscode", "vscode"},
	} {
		if !slices.Contains(a.Agents, item) {
			t.Errorf("missing extension %+v", item)
		}
	}
	for _, item := range []Agent{{"kimi", "cursor"}, {"baidu-comate", "vscode"}, {"deepseek-harness", "profile"}} {
		if slices.Contains(a.Agents, item) {
			t.Errorf("ambiguous directory incorrectly matched %+v", item)
		}
	}
	encoded, err := json.Marshal(a)
	if err != nil || strings.Contains(string(encoded), home) || strings.Contains(string(encoded), "fixture-private") ||
		strings.Contains(string(encoded), "tencent-cloud.coding-copilot") || strings.Contains(string(encoded), ".kimi-code") {
		t.Fatal("directory data escaped the agent projection")
	}
}

func TestPlatformSpecificProfileRoots(t *testing.T) {
	for platform, entries := range map[string]map[string]string{
		"darwin":  {"yuanbao": "Library/Application Support/com.tencent.yuanbao", "chatglm": "Library/Application Support/chatglm", "agent-tars": "Library/Application Support/agent-tars"},
		"windows": {"qclaw": "AppData/Roaming/QClaw", "workbuddy": "AppData/Roaming/WorkBuddy"},
		"linux":   {"cursor": ".config/Cursor"},
	} {
		found := map[string]string{}
		scanDesktopProfiles(platform, func(id, path string) {
			if !knownProfile(id) || !filepath.IsLocal(path) {
				t.Errorf("invalid profile root %q", id)
			}
			found[id] = path
		})
		for id, path := range entries {
			if found[id] != path {
				t.Errorf("%s/%s profile root mismatch", platform, id)
			}
		}
		if platform != "darwin" && found["yuanbao"] != "" {
			t.Errorf("macOS profile queried on %s", platform)
		}
	}
}

func TestTraeProfilesDoNotFollowRedirects(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	fixtureFile(t, home, ".trae/extensions/Tencent-Cloud.coding-copilot-2.0.0/package.json", "x")
	fixtureFile(t, other, "extensions/baiducomate.comate-1.0.0/package.json", "x")
	if err := os.Symlink(other, filepath.Join(home, ".trae-cn")); err != nil {
		t.Skip("symlink creation unavailable")
	}
	a := CollectWithOptions(home, Options{Assets: true}).Assets
	if assetStatus(a, "trae") != Partial || slices.Contains(a.Agents, Agent{"baidu-comate", "trae"}) ||
		!slices.Contains(a.Agents, Agent{"codebuddy", "trae"}) || slices.Contains(a.Agents, Agent{"trae-cn", "profile"}) {
		t.Fatal("redirected TRAE directory changed evidence")
	}
}
