package aiendpointdiscovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChinaCatalogIsConsistent(t *testing.T) {
	for id, label := range chinaTools {
		if ToolName(id) == "" || label.CNName == "" {
			t.Errorf("unknown product %s", id)
		}
	}
	for id, label := range chinaModels {
		if !familyLabels[id] || label.CNName == "" {
			t.Errorf("unknown model family %s", id)
		}
	}
	for id, label := range chinaProviders {
		if !providerLabels[id] || label == "" {
			t.Errorf("unknown provider %s", id)
		}
	}
	if ChinaModel("Llama").CNName != "" || ChinaTool("claude").CNName != "" || ChinaProvider("unknown") != "" {
		t.Fatal("unexpected classification")
	}
	t.Logf("%d China products, %d families, %d providers; %d worldwide products, %d families, %d providers", len(chinaTools), len(chinaModels), len(chinaProviders), len(toolCatalog), len(familyLabels)-1, len(providerLabels)-1)
}

func TestChineseModelNames(t *testing.T) {
	for _, tc := range []struct{ hint, family, variant, kind string }{
		{"通义千问3-8B-指令", "Qwen", "Qwen 3", "text"},
		{"千问2.5-编程-Q4_K_M", "Qwen", "Qwen 2.5", "code"},
		{"Qwen3-Embedding-0.6B", "Qwen", "Qwen 3", "embedding"},
		{"Qwen3-Reranker-8B", "Qwen", "Qwen 3", "rerank"},
		{"深度求索-R1-Distill-Qwen-7B", "DeepSeek", "DeepSeek R1", "reasoning"},
		{"deepseek-reasoner", "DeepSeek", "DeepSeek Reasoner", "reasoning"},
		{"deepseek-chat", "DeepSeek", "DeepSeek Chat", "text"},
		{"DeepSeek-V4-Pro", "DeepSeek", "DeepSeek V4 Pro", unknown},
		{"智谱清言-4.5V", "GLM", "GLM 4.5V", "multimodal"},
		{"ChatGLM3-6B", "ChatGLM", "ChatGLM 3", "text"},
		{"文心一言-4.5-VL", "ERNIE", "ERNIE 4.5", "multimodal"},
		{"讯飞星火-X1-推理", "Spark", "Spark X1", "reasoning"},
		{"腾讯混元-TurboS", "Hunyuan", "Hunyuan TurboS", unknown},
		{"Kimi-K2.5-Thinking", "Kimi", "Kimi K2.5", "reasoning"},
		{"MiniMax-M2.5", "MiniMax", "MiniMax M2.5", unknown},
		{"小米MiMo-V2.5", "MiMo", "MiMo V2.5", unknown},
		{"豆包-Seed-1.6-多模态", "Doubao", "Doubao Seed 1.6", "multimodal"},
		{"doubao-seedance-2-5-260628", "Seedance", "Seedance 2.5", "video"},
		{"智谱GLM-4.5V", "GLM", "GLM 4.5V", "multimodal"},
		{"深度求索DeepSeek-R1", "DeepSeek", "DeepSeek R1", "reasoning"},
		{"通义千问3编程", "Qwen", "Qwen 3", "code"},
		{"doubao-seedream-4.5", "Seedream", "Seedream 4.5", "image"},
		{"通义万相2.1-T2V", "Wan", "Wan 2.1", "video"},
		{"MiniMax-Hailuo-02", "Hailuo", "", "video"},
		{"阶跃星辰-3.5-推理", "Step", "Step 3.5", "reasoning"},
		{"书生浦语2.5-20B-对话", "InternLM", "InternLM 2.5", "text"},
		{"零一万物-1.5-9B-Chat", "Yi", "Yi 1.5", "text"},
		{"快手可灵-视频", "Kling", "", "video"},
		{"bge-m3", "BGE", "BGE M3", "embedding"},
		{"bge-reranker-v2-m3", "BGE", "BGE Reranker", "rerank"},
		{"CosyVoice2-0.5B", "CosyVoice", "", "audio"},
		{"FunASR", "FunASR", "", "audio"},
		{"PaddleOCR", "PaddleOCR", "", "vision"},
		{"project-step-1", "unknown", "", "unknown"},
		{"内部千问业务组", "unknown", "", "unknown"},
		{"我的豆包项目", "unknown", "", "unknown"},
	} {
		m := classifyModel(tc.hint)
		if m.Family != tc.family || m.Variant != tc.variant || m.Kind != tc.kind || !validClassification(m) {
			t.Errorf("%s => %+v", tc.hint, m)
		}
	}
}

func TestChinaSettingsRequireConsentAndResolveKimi(t *testing.T) {
	home := t.TempDir()
	fixtureFile(t, home, ".qwen/settings.json", `{"model":{"name":"通义千问3-编程"},"security":{"apiKey":"private-secret"}}`)
	fixtureFile(t, home, ".kimi/config.toml", `default_model="personal"
[models.personal]
provider="moonshot-cn"
model="kimi-k2-thinking-turbo"
[models.unused]
provider="deepseek"
model="deepseek-chat"
[providers.moonshot-cn]
api_key="private-secret"
`)
	fixtureFile(t, home, ".openclaw/openclaw.json", `{"agents":{"defaults":{"model":{"primary":"火山方舟/doubao-seedream-4.5"}}}}`)
	fixtureFile(t, home, ".config/opencode/opencode.json", `{"model":"siliconflow-cn/meta-llama/Llama-3.3-70B"}`)
	if basic := CollectWithOptions(home, Options{}); basic.Assets != nil {
		t.Fatal("basic read settings")
	}
	if only := CollectWithOptions(home, Options{Assets: true}); assetStatus(only.Assets, "settings") != "" || len(only.Assets.Models) != 0 {
		t.Fatal("implicit settings access")
	}
	collect := func() *Assets { return CollectWithOptions(home, Options{Assets: true, ModelSettings: true}).Assets }
	a := collect()
	expected := map[string]string{"qwen": "Qwen/code/unknown", "kimi": "Kimi/reasoning/Moonshot", "openclaw": "Seedream/image/Volcengine", "opencode": "Llama/unknown/SiliconFlow"}
	if !a.valid(false) || len(a.Models) != len(expected) || assetStatus(a, "settings") != Complete {
		t.Fatal(a)
	}
	for _, m := range a.Models {
		if expected[m.Agent] != strings.Join([]string{m.Family, m.Kind, m.Provider}, "/") {
			t.Error("incorrect family/provider", m)
		}
		delete(expected, m.Agent)
	}
	if len(expected) > 0 {
		t.Fatal(expected)
	}
	assertNoPrivateData(t, a, home, "private-secret", "personal", "unused", "api_key", "通义千问", "火山方舟", "meta-llama", "moonshot-cn", "DeepSeek", "config.toml")
	fixtureFile(t, home, ".kimi-code/config.toml", `default_model="kimi-code/k3"
[models."kimi-code/k3"]
provider="managed:kimi-code"
model="k3"
`)
	a = collect()
	if !a.valid(false) || len(a.Models) != 4 {
		t.Fatal("duplicate old Kimi selectors", a)
	}
	for _, m := range a.Models {
		if m.Agent == "kimi" && (m.Variant != "Kimi K3" || m.Provider != "Moonshot") {
			t.Fatal("unexpected new Kimi selector", m)
		}
	}
	for _, bad := range []string{`default_model="missing"`, `default_model="test"
[models.test]
model="sk-kimi-secret"
provider="moonshot-cn"`, `default_model="test"
[models.test]
model="kimi"
provider="https://private.example"`} {
		fixtureFile(t, home, ".kimi-code/config.toml", bad)
		a = collect()
		if len(a.Models) != 3 || assetStatus(a, "settings") != Partial {
			t.Fatal("unsafe current config fell back to legacy", a)
		}
	}
}

func assertNoPrivateData(t *testing.T, a *Assets, private ...string) {
	t.Helper()
	raw, err := json.Marshal(a.Project(func(digest string) string { return digest[:32] }))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range private {
		if strings.Contains(string(raw), s) {
			t.Error("private metadata leaked")
		}
	}
}

func TestModelScopeCacheBoundaries(t *testing.T) {
	home := t.TempDir()
	for _, p := range []string{
		".cache/modelscope/models/acme-private--DeepSeek-R1-7B/snapshots/rev-private/config.json",
		".cache/modelscope/hub/models/acme-private/Qwen2___5-Coder-7B/configuration.json",
		".cache/modelscope/hub/models/acme-private/Qwen2___5-Coder-7B/a.safetensors",
		".cache/modelscope/models/acme-private/private-unknown/model.gguf",
		".cache/modelscope/models/acme-private/ChatGLM3/README.md",
		".cache/modelscope/models/acme-private--MiniMax-M2/blobs/unused",
		".cache/modelscope/datasets/acme-private--Qwen3/snapshots/rev/config.json",
		".cache/modelscope/hub/datasets/acme-private/GLM4/config.json",
	} {
		fixtureFile(t, home, p, "private-content")
	}
	collect := func() *Assets { return CollectWithOptions(home, Options{Assets: true}).Assets }
	a := collect()
	if len(a.Models) != 3 || assetStatus(a, "modelscope") != Complete || !a.valid(false) {
		t.Fatal("cache coverage", a)
	}
	found := map[string]bool{}
	for _, m := range a.Models {
		if m.Source != "modelscope" || m.Format != "cache" || m.Provider != "" {
			t.Error("misleading model source", m)
		}
		found[m.Family+"/"+m.Variant] = true
	}
	if !found["Qwen/Qwen 2.5"] || !found["DeepSeek/DeepSeek R1"] || !found["unknown/"] {
		t.Fatal(found)
	}
	assertNoPrivateData(t, a, home, "acme-private", "private-content", "private-unknown", "rev-private", "Qwen2___5", "snapshots", "model.gguf")
	outside := t.TempDir()
	fixtureFile(t, outside, "Kimi/config.json", "private")
	if err := os.Symlink(outside, filepath.Join(home, ".cache/modelscope/models/link")); err != nil {
		t.Skip(err)
	}
	a = collect()
	if len(a.Models) != 3 || assetStatus(a, "modelscope") != Partial {
		t.Fatal("symlinked repo followed", a)
	}
}
