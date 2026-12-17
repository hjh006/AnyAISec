package aiendpointdiscovery

import "strings"

// An empty platform column excludes that ID from process reports on that OS.
// Entries separated by "|" are complete executable basenames. Only Windows
// omits .exe and folds ASCII case. Never infer an agent from a shared host
// such as node, python, Code or a browser, or from command-line arguments.
type toolDefinition struct {
	name, category         string
	windows, darwin, linux string
}

const (
	llamaBinaries   = "llama-server|llama-cli|llama-embedding"
	whisperBinaries = "whisper-cli|whisper-server"
)

var toolCatalog = map[string]toolDefinition{
	// ID             Display name, category, Windows, Darwin, Linux
	"codex":         {"Codex", "coding", "codex", "codex|Codex", "codex"},
	"claude":        {"Claude", "assistant", "claude", "claude|Claude", "claude"},
	"cursor":        {"Cursor", "coding", "cursor", "cursor|Cursor", "cursor"},
	"windsurf":      {"Windsurf", "coding", "windsurf", "windsurf|Windsurf", "windsurf"},
	"opencode":      {"OpenCode", "coding", "opencode", "opencode|OpenCode", "opencode"},
	"gemini":        {"Gemini CLI", "coding", "gemini", "gemini|Gemini", "gemini"},
	"openclaw":      {"OpenClaw", "agent", "openclaw", "openclaw|OpenClaw", "openclaw"},
	"antigravity":   {"Antigravity", "coding", "antigravity", "Antigravity", "antigravity"},
	"kiro":          {"Kiro", "coding", "kiro|kiro-cli", "Kiro|kiro-cli", "kiro|kiro-cli"},
	"qoder":         {"Qoder", "coding", "qoder|qoder ide|qodercli", "Qoder|qodercli", "qoder|qoder-ide|qodercli"},
	"qoder-cn":      {"Qoder CN", "coding", "qodercn|qoder cn ide", "Qoder CN", "qoder-cn|qoder-cn-ide"},
	"trae":          {"TRAE", "coding", "trae", "Trae|TRAE", "trae"},
	"trae-cn":       {"TRAE CN", "coding", "trae cn", "Trae CN|TRAE CN", "trae-cn"},
	"codebuddy":     {"腾讯 CodeBuddy", "coding", "codebuddy", "CodeBuddy", "codebuddy"},
	"tongyi-lingma": {"通义灵码", "coding", "lingma", "lingma", "lingma"},
	"aider-desk":    {"AiderDesk", "coding", "aider-desk", "aider-desk", "aider-desk"},
	"aider":         {"Aider", "coding", "aider", "", ""},
	"openhands":     {"OpenHands", "coding", "openhands", "openhands", "openhands"},
	"deepagents":    {"Deep Agents", "agent", "deepagents|deepagents-code", "", ""},
	"ui-tars":       {"UI-TARS", "agent", "ui-tars", "UI-TARS", "ui-tars-desktop"},
	// Lowercase goose also identifies an unrelated migration utility.
	"goose":      {"Goose", "agent", "", "Goose", ""},
	"chatgpt":    {"ChatGPT", "assistant", "chatgpt", "ChatGPT", ""},
	"perplexity": {"Perplexity", "assistant", "perplexity", "Perplexity", ""},
	"kimi":       {"Kimi", "assistant", "kimi", "Kimi|kimi", "kimi"},
	"doubao":     {"豆包", "assistant", "doubao", "Doubao", ""},
	"yuanbao":    {"腾讯元宝", "assistant", "yuanbao", "Yuanbao|元宝", ""},
	"qwen":       {"千问", "assistant", "qwen|qianwen", "Qianwen", ""},
	"workbuddy":  {"腾讯 WorkBuddy", "agent", "workbuddy", "WorkBuddy", ""},
	"qclaw":      {"腾讯 QClaw", "agent", "qclaw", "QClaw", ""},
	"chatglm":    {"智谱清言", "assistant", "智谱清言", "智谱清言", ""},
	"sparkdesk":  {"讯飞星火", "assistant", "sparkdesk", "", ""},
	"coze":       {"扣子", "agent", "coze", "", ""},
	// The macOS bundle name exceeds the short process-name limit.
	"deepseek-harness": {"DeepSeek Harness", "agent", "deepseek harness", "", ""},
	"cherry-studio":    {"Cherry Studio", "assistant", "cherry studio", "Cherry Studio", "CherryStudio"},
	"open-webui":       {"Open WebUI", "assistant", "open-webui", "Open WebUI", "open-webui"},
	"anythingllm":      {"AnythingLLM", "assistant", "anythingllm", "AnythingLLM", "anythingllm"},
	"ollama":           {"Ollama", "runtime", "ollama|ollama app", "Ollama|ollama", "ollama"},
	"lm-studio":        {"LM Studio", "runtime", "lm studio|llmster", "LM Studio|llmster", "lm-studio|llmster"},
	"llama-cpp":        {"llama.cpp", "runtime", llamaBinaries, llamaBinaries, llamaBinaries},
	"koboldcpp":        {"KoboldCpp", "runtime", "koboldcpp", "koboldcpp", "koboldcpp|koboldcpp-linux-x64"},
	"llamafile":        {"llamafile", "runtime", "llamafile", "llamafile", "llamafile"},
	"whisper-cpp":      {"whisper.cpp", "runtime", whisperBinaries, whisperBinaries, whisperBinaries},
	// GPT4All uses the generic "chat" executable outside macOS.
	"gpt4all":  {"GPT4All", "runtime", "", "gpt4all", ""},
	"comfyui":  {"ComfyUI", "workflow", "comfyui", "ComfyUI", ""},
	"langflow": {"Langflow", "workflow", "langflow", "Langflow", ""},

	// Profile and extension evidence only. These IDs never validate as
	// running processes, even when an executable happens to share the ID.
	"copilot":      {name: "GitHub Copilot", category: "coding"},
	"cline":        {name: "Cline", category: "coding"},
	"roo-code":     {name: "Roo Code", category: "coding"},
	"continue":     {name: "Continue", category: "coding"},
	"tabnine":      {name: "Tabnine", category: "coding"},
	"amazon-q":     {name: "Amazon Q", category: "coding"},
	"codeium":      {name: "Codeium", category: "coding"},
	"augment":      {name: "Augment", category: "coding"},
	"kilocode":     {name: "Kilo Code", category: "coding"},
	"baidu-comate": {name: "百度文心快码", category: "coding"},
	"codebuddy-cn": {name: "腾讯 CodeBuddy CN", category: "coding"},
	"agent-tars":   {name: "Agent TARS", category: "agent"},
	"qwenpaw":      {name: "千问 QwenPaw", category: "agent"},
	"iflow":        {name: "心流 iFlow", category: "coding"},
	"iflycode":     {name: "讯飞星火飞码", category: "coding"},
	"minimax":      {name: "MiniMax Code", category: "coding"},
	"zcode":        {name: "智谱 ZCode", category: "coding"},
	"codegeex":     {name: "CodeGeeX", category: "coding"},
	"cody":         {name: "Cody", category: "coding"},
	"blackbox":     {name: "Blackbox AI", category: "coding"},
	"marscode":     {name: "MarsCode", category: "coding"},
	"mistral-vibe": {name: "Mistral Vibe", category: "coding"},
	"hermes":       {name: "Hermes Agent", category: "agent"},
	"factory":      {name: "Factory Droid", category: "coding"},
	"vllm":         {name: "vLLM", category: "runtime"},
	"sglang":       {name: "SGLang", category: "runtime"},
	"jan":          {name: "Jan", category: "assistant"},
}

// ToolName returns a fixed product label, or the empty string for unknown IDs.
func ToolName(id string) string { return toolCatalog[id].name }

// ToolCategory gives a product's primary purpose, not the observed workload.
func ToolCategory(id string) string { return toolCatalog[id].category }

func (d toolDefinition) executables(platform string) string {
	switch platform {
	case "windows":
		return d.windows
	case "darwin":
		return d.darwin
	case "linux":
		return d.linux
	default:
		return ""
	}
}

var executableIDs = func() map[string]map[string]string {
	index := map[string]map[string]string{"windows": {}, "darwin": {}, "linux": {}}
	for platform, byName := range index {
		for id, tool := range toolCatalog {
			if names := tool.executables(platform); names != "" {
				for _, name := range strings.Split(names, "|") {
					byName[name] = id
				}
			}
		}
	}
	return index
}()
