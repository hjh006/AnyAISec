package aiendpointdiscovery

import (
	"cmp"
	"errors"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Only these fixed paths are consulted. A profile can survive an uninstall,
// and an extension can be disabled. Neither is a running process.
var profileRoots = map[string]string{
	"codex": ".codex", "claude": ".claude", "cursor": ".cursor", "windsurf": ".windsurf",
	"gemini": ".gemini/skills", "opencode": ".config/opencode", "openclaw": ".openclaw",
	"antigravity": ".gemini/antigravity", "kiro": ".kiro", "trae": ".trae", "trae-cn": ".trae-cn",
	"codebuddy": ".codebuddy", "qwen": ".qwen", "qoder": ".qoder", "qoder-cn": ".qoder-cn",
	"ollama": ".ollama", "lm-studio": ".lmstudio", "copilot": ".copilot", "continue": ".continue",
	"cline": ".cline", "roo-code": ".roo", "kilocode": ".kilocode", "augment": ".augment",
	"factory": ".factory", "goose": ".config/goose", "hermes": ".hermes", "openhands": ".openhands",
	"deepagents": ".deepagents", "mistral-vibe": ".vibe", "vllm": ".cache/vllm", "sglang": ".cache/sglang",
	"jan": ".jan", "gpt4all": ".cache/gpt4all",
	"workbuddy": ".workbuddy", "qclaw": ".qclaw", "codebuddy-cn": ".codebuddycn", "tongyi-lingma": ".lingma",
	// The bare .dsh directory is also used by distributed shell utilities.
	"deepseek-harness": ".dsh/dsh-runtimes", "kimi": ".kimi", "coze": ".coze", "qwenpaw": ".qwenpaw",
	"iflow": ".iflow", "minimax": ".minimax", "zcode": ".zcode",
}

// These are fixed per-user application data directories. Keep the catalog
// portable for validation on servers running a different OS from the client.
// Do not treat Electron, a system browser or an installer as process evidence.
var desktopProfilePaths = map[string]struct {
	darwin, windows, linux string
}{
	"claude":           {"Claude", "Claude", "Claude"},
	"cursor":           {"Cursor", "Cursor", "Cursor"},
	"windsurf":         {"Windsurf", "Windsurf", "Windsurf"},
	"opencode":         {"OpenCode", "OpenCode", "OpenCode"},
	"kiro":             {"Kiro", "Kiro", "Kiro"},
	"trae":             {"Trae", "Trae", "Trae"},
	"antigravity":      {"Antigravity", "Antigravity", "Antigravity"},
	"trae-cn":          {"Trae CN", "Trae CN", ""},
	"codebuddy":        {"CodeBuddy", "CodeBuddy", ""},
	"codebuddy-cn":     {"CodeBuddy CN", "", ""},
	"workbuddy":        {"WorkBuddy", "WorkBuddy", ""},
	"qclaw":            {"QClaw", "QClaw", ""},
	"chatglm":          {"chatglm", "chatglm", ""},
	"agent-tars":       {"agent-tars", "", ""},
	"ui-tars":          {"ui-tars-desktop", "", ""},
	"deepseek-harness": {"@deepseek-ai/dsh-desktop", "@deepseek-ai/dsh-desktop", ""},
	"doubao":           {"Doubao", "", ""},
	"kimi":             {"kimi-desktop", "", ""},
	"qwen":             {"Qianwen", "", ""},
	"yuanbao":          {"com.tencent.yuanbao", "", ""},
}

func knownProfile(id string) bool {
	_, ok := desktopProfilePaths[id]
	return ok || profileRoots[id] != ""
}

var extensionRoots = map[string]string{
	"vscode": ".vscode/extensions", "vscode-insiders": ".vscode-insiders/extensions",
	"cursor": ".cursor/extensions", "windsurf": ".windsurf/extensions", "trae": ".trae/extensions",
}

// Match publisher, extension and version, never a substring of a folder.
var extensionTools = map[string]string{
	"github.copilot": "copilot", "github.copilot-chat": "copilot",
	"saoudrizwan.claude-dev": "cline", "rooveterinaryinc.roo-cline": "roo-code",
	"continue.continue": "continue", "tabnine.tabnine-vscode": "tabnine",
	"amazonwebservices.amazon-q-vscode": "amazon-q", "codeium.codeium": "codeium",
	"augment.vscode-augment": "augment", "kilocode.kilo-code": "kilocode",
	"alibaba-cloud.tongyi-lingma": "tongyi-lingma", "baiducomate.comate": "baidu-comate",
	"aminer.codegeex": "codegeex", "sourcegraph.cody-ai": "cody",
	"blackboxapp.blackbox": "blackbox", "marscode.marscode-extension": "marscode",
	"anthropic.claude-code": "claude", "openai.chatgpt": "codex", "google.geminicodeassist": "gemini",
	"tencent-cloud.coding-copilot": "codebuddy", "anhuizhuojiantechnology.iflycode": "iflycode",
	"qwenlm.qwen-code-vscode-ide-companion": "qwen", "moonshot-ai.kimi-code": "kimi",
}

var extensionIDs = func() map[string]bool {
	ids := map[string]bool{}
	for _, id := range extensionTools {
		ids[id] = true
	}
	return ids
}()

var extensionFolder = regexp.MustCompile(`^([a-z0-9-]+\.[a-z0-9-]+)-[0-9]+\.[0-9]+\.[0-9]+(?:-(?:darwin|win32|linux|alpine)-(?:x64|arm64|armhf|ia32)|-universal)?$`)
var assetSources = []string{"profile", "vscode", "vscode-insiders", "cursor", "windsurf", "trae", "settings", "ollama", "lmstudio", "huggingface", "modelscope"}

func scanAssets(home *os.Root, settings bool) *Assets {
	a := &Assets{Scans: []AssetScan{}, Agents: []Agent{}, Models: []Model{}}
	for _, source := range assetSources {
		if source == "settings" && !settings {
			continue
		}
		status := Unavailable
		if home != nil {
			switch source {
			case "profile":
				status = a.scanProfiles(home)
			case "settings":
				status = a.scanSettings(home)
			case "ollama", "lmstudio", "huggingface", "modelscope":
				status = a.scanCache(home, source)
			default:
				status = a.scanExtensions(home, source)
			}
		}
		a.Scans = append(a.Scans, AssetScan{source, status})
	}
	return a
}

func (a *Assets) addAgent(source, id string) bool {
	item := Agent{ID: id, Source: source}
	if slices.Contains(a.Agents, item) {
		return true
	}
	if len(a.Agents) == MaxAgents {
		return false
	}
	a.Agents = append(a.Agents, item)
	return true
}

func (a *Assets) scanProfiles(home *os.Root) string {
	status := Complete
	check := func(id, path string) {
		dir, err := openDirectoryPath(home, strings.Split(path, "/"))
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			status = Partial
			return
		}
		dir.Close()
		if !a.addAgent("profile", id) {
			status = Partial
		}
	}
	for id, path := range profileRoots {
		check(id, path)
	}
	check("kilocode", ".kilo")
	check("windsurf", ".codeium/windsurf")
	check("antigravity", ".gemini/config/skills")
	check("kimi", ".kimi-code")
	check("kimi", ".kimi-work")
	check("minimax", ".minimax-code")
	check("qwenpaw", ".copaw")
	scanDesktopProfiles(runtime.GOOS, check)
	return status
}

func scanDesktopProfiles(platform string, check func(id, path string)) {
	for id, dirs := range desktopProfilePaths {
		var base, dir string
		switch platform {
		case "darwin":
			base, dir = "Library/Application Support/", dirs.darwin
		case "windows":
			base, dir = "AppData/Roaming/", dirs.windows
		case "linux":
			base, dir = ".config/", dirs.linux
		}
		if dir != "" {
			check(id, base+dir)
		}
	}
}

func (a *Assets) scanExtensions(home *os.Root, source string) string {
	remaining := 1024
	status := a.scanExtensionRoot(home, source, extensionRoots[source], &remaining)
	if source == "trae" {
		// The two TRAE editions share one source, one inspection budget
		// and one observation per extension ID.
		cn := a.scanExtensionRoot(home, source, ".trae-cn/extensions", &remaining)
		if cn != status {
			return Partial
		}
	}
	return status
}

func (a *Assets) scanExtensionRoot(home *os.Root, source, path string, remaining *int) string {
	dir, err := openDirectoryPath(home, strings.Split(path, "/"))
	if errors.Is(err, os.ErrNotExist) {
		return Complete
	}
	if err != nil {
		return Unavailable
	}
	defer dir.Close()
	entries, limited, err := directoryEntries(dir, *remaining)
	*remaining -= len(entries)
	if err != nil && len(entries) == 0 {
		return Unavailable
	}
	status := Complete
	if limited || err != nil {
		status = Partial
	}
	slices.SortFunc(entries, func(x, y os.DirEntry) int { return cmp.Compare(x.Name(), y.Name()) })
	for _, entry := range entries {
		if strings.IndexFunc(entry.Name(), func(c rune) bool { return c > 127 }) >= 0 {
			continue
		}
		m := extensionFolder.FindStringSubmatch(strings.ToLower(entry.Name()))
		if m == nil || extensionTools[m[1]] == "" {
			continue
		}
		extension, err := openPlainDirectory(dir, entry.Name())
		if err != nil {
			status = Partial
			continue
		}
		info, err := extension.Lstat("package.json")
		extension.Close()
		if err != nil || !info.Mode().IsRegular() || redirectedEntry(info) {
			status = Partial
			continue
		}
		if !a.addAgent(source, extensionTools[m[1]]) {
			return Partial
		}
	}
	return status
}
