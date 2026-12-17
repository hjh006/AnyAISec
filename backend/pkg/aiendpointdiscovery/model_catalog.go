package aiendpointdiscovery

import (
	"regexp"
	"slices"
	"strings"
)

// The classifier only emits values from this catalog. Unknown/private names
// receive a device alias and never become display labels or provider names.
const unknown = "unknown"

var familyAliases = map[string]string{
	"gpt": "GPT", "chatgpt": "GPT", "o1": "OpenAI o-series", "o3": "OpenAI o-series", "o4": "OpenAI o-series",
	"claude": "Claude", "gemini": "Gemini", "gemma": "Gemma", "llama": "Llama", "codellama": "Code Llama",
	"llava": "LLaVA", "mllama": "Llama", "mistral": "Mistral", "mixtral": "Mixtral", "codestral": "Codestral",
	"devstral": "Devstral", "ministral": "Ministral", "pixtral": "Pixtral", "grok": "Grok", "phi": "Phi",
	"command": "Command", "aya": "Aya", "jamba": "Jamba", "falcon": "Falcon", "olmo": "OLMo", "granite": "Granite",
	"nemotron": "Nemotron", "nova": "Nova", "titan": "Titan", "palm": "PaLM", "reka": "Reka", "solar": "Solar",
	"smollm": "SmolLM", "starcoder": "StarCoder", "stablelm": "StableLM", "dbrx": "DBRX", "gptj": "GPT-J",
	"bloom": "BLOOM", "exaone": "EXAONE", "arctic": "Arctic", "jais": "Jais", "marin": "Marin",
	"qwen": "Qwen", "qwq": "QwQ", "qvq": "QVQ", "tongyi": "Qwen", "deepseek": "DeepSeek", "kimi": "Kimi",
	"moonshot": "Moonshot", "glm": "GLM", "chatglm": "ChatGLM", "zhipu": "GLM", "minimax": "MiniMax",
	"baichuan": "Baichuan", "ernie": "ERNIE", "doubao": "Doubao", "hunyuan": "Hunyuan", "spark": "Spark",
	"internlm": "InternLM", "internvl": "InternVL", "yi": "Yi", "minicpm": "MiniCPM", "step": "Step",
	"ling": "Ling", "mimo": "MiMo", "pangu": "PanGu", "longcat": "LongCat", "codegeex": "CodeGeeX",
	"bge": "BGE", "e5": "E5", "gte": "GTE", "jina": "Jina", "nomic": "Nomic", "minilm": "MiniLM",
	"mxbai": "Mixedbread", "voyage": "Voyage", "bert": "BERT", "roberta": "RoBERTa", "clip": "CLIP",
	"whisper": "Whisper", "parakeet": "Parakeet", "kokoro": "Kokoro", "bark": "Bark", "wav2vec": "Wav2Vec",
	"flux": "FLUX", "sdxl": "Stable Diffusion", "dalle": "DALL-E", "imagen": "Imagen", "ideogram": "Ideogram",
	"wan": "Wan", "sora": "Sora", "veo": "Veo", "kling": "Kling", "skyreels": "SkyReels", "mochi": "Mochi",
	"seedance": "Seedance", "seedream": "Seedream", "cogvideo": "CogVideo", "cogvideox": "CogVideo",
	"qianwen": "Qwen", "tongyiqianwen": "Qwen", "deepseekr1": "DeepSeek", "sparkdesk": "Spark",
	"zhipuai": "GLM", "stepfun": "Step", "abab": "MiniMax", "wanx": "Wan", "wanxiang": "Wan",
	"hunyuanvideo": "Hunyuan", "hunyuanimage": "Hunyuan", "cogview": "CogView", "hailuo": "Hailuo",
	"sensechat": "SenseChat", "telechat": "TeleChat", "skywork": "Skywork", "paddleocr": "PaddleOCR",
	"cosyvoice": "CosyVoice", "funasr": "FunASR", "sensevoice": "SenseVoice", "ernieimage": "ERNIE-Image",
	"moondream": "Moondream", "paligemma": "PaliGemma", "yolo": "YOLO", "siglip": "SigLIP",
}

// Specific public labels are an optional refinement of the family. Match
// the longest literal prefix only. Never forward a version or local suffix
// just because it resembles a version number.
var variants = map[string][]string{
	"GPT":             {"GPT-4o mini", "GPT-4o", "GPT-4.1", "GPT-4", "GPT-5", "GPT-5.1", "GPT-5.2", "GPT-5.3", "GPT-5.4", "GPT-5.5", "GPT-OSS"},
	"OpenAI o-series": {"o1", "o3", "o3-mini", "o4-mini"},
	"Claude":          {"Claude Sonnet 4", "Claude Sonnet 4.5", "Claude Sonnet 4.6", "Claude Opus 4", "Claude Opus 4.1", "Claude Opus 4.5", "Claude Opus 4.6", "Claude Haiku 4.5"},
	"Gemini":          {"Gemini 1.5", "Gemini 2.0", "Gemini 2.5", "Gemini 3", "Gemini 3.1"},
	"Gemma":           {"Gemma 2", "Gemma 3", "Gemma 4"},
	"DeepSeek":        {"DeepSeek R1", "DeepSeek V2", "DeepSeek V2.5", "DeepSeek V3", "DeepSeek V3.1", "DeepSeek V3.2", "DeepSeek V4", "DeepSeek V4 Pro", "DeepSeek V4 Flash", "DeepSeek Coder", "DeepSeek Chat", "DeepSeek Reasoner", "DeepSeek OCR"},
	"Qwen":            {"Qwen 1.5", "Qwen 2", "Qwen 2.5", "Qwen 3", "Qwen 3.5", "Qwen 3.6", "Qwen 3.7", "Qwen Plus", "Qwen Turbo", "Qwen Max", "Qwen Long", "Qwen Flash", "Qwen VL", "Qwen Image"},
	"Llama":           {"Llama 2", "Llama 3", "Llama 3.1", "Llama 3.2", "Llama 3.3", "Llama 4"},
	"GLM":             {"GLM 4", "GLM 4V", "GLM 4.5", "GLM 4.5V", "GLM 4.6", "GLM 4.6V", "GLM 4.7", "GLM 5", "GLM 5.1"},
	"ChatGLM":         {"ChatGLM 2", "ChatGLM 3"},
	"Kimi":            {"Kimi K2", "Kimi K2.5", "Kimi K2.6", "Kimi K3", "Kimi for Coding"},
	"MiniMax":         {"MiniMax M1", "MiniMax M2", "MiniMax M2.1", "MiniMax M2.5", "MiniMax M2.7"},
	"Doubao":          {"Doubao Seed", "Doubao Seed 1.6", "Doubao Seed 2.0", "Doubao Pro", "Doubao Lite"},
	"ERNIE":           {"ERNIE 4.0", "ERNIE 4.5", "ERNIE 5.0", "ERNIE X1"},
	"Hunyuan":         {"Hunyuan Turbo", "Hunyuan TurboS", "Hunyuan Lite", "Hunyuan Pro", "Hunyuan Video", "Hunyuan Image"},
	"Spark":           {"Spark Max", "Spark Lite", "Spark Pro", "Spark X1"},
	"InternLM":        {"InternLM 2", "InternLM 2.5", "InternLM 3"},
	"InternVL":        {"InternVL 2", "InternVL 2.5", "InternVL 3", "InternVL 3.5"},
	"MiMo":            {"MiMo V2", "MiMo V2.5", "MiMo V2.6"},
	"Yi":              {"Yi 1.5", "Yi Large"},
	"MiniCPM":         {"MiniCPM V", "MiniCPM o", "MiniCPM 3", "MiniCPM 4"},
	"Step":            {"Step 1", "Step 2", "Step 3", "Step 3.5"},
	"BGE":             {"BGE M3", "BGE Reranker", "BGE Large", "BGE Base", "BGE Small"},
	"Wan":             {"Wan 2.1", "Wan 2.2", "Wan 2.5", "Wan 2.6"},
	"Seedance":        {"Seedance 1.0", "Seedance 1.5", "Seedance 2.0", "Seedance 2.5"},
	"Seedream":        {"Seedream 3.0", "Seedream 4.0", "Seedream 4.5"},
	"Whisper":         {"Whisper large v2", "Whisper large v3"},
}

var variantSeparators = strings.NewReplacer("-", "", "_", "", " ", "")

func variantHint(family, lower string) string {
	if len(variants[family]) == 0 {
		return ""
	}
	var best string
	n := 0
	// Preserve token boundaries and decimal points so a private name
	// beginning with e.g. llama30 never matches Llama 3.
	parts := strings.FieldsFunc(lower, func(c rune) bool { return c == '-' || c == '_' || c == ' ' || c == ':' })
	for i := range parts {
		if i > 4 {
			break
		}
		candidate := ""
		for _, p := range parts[i:min(i+5, len(parts))] {
			candidate += p
			for _, label := range variants[family] {
				if len(candidate) > n && candidate == variantSeparators.Replace(strings.ToLower(label)) {
					best, n = label, len(candidate)
				}
			}
		}
	}
	return best
}

var providers = map[string]string{
	"openai": "OpenAI", "anthropic": "Anthropic", "azure": "Azure", "azure-openai": "Azure", "google": "Google",
	"google-vertex": "Vertex AI", "vertex": "Vertex AI", "amazon-bedrock": "Amazon Bedrock", "bedrock": "Amazon Bedrock",
	"openrouter": "OpenRouter", "github-copilot": "GitHub Copilot", "opencode": "OpenCode", "opencode-go": "OpenCode Go",
	"xai": "xAI", "mistral": "Mistral", "cohere": "Cohere", "deepseek": "DeepSeek", "moonshot": "Moonshot",
	"alibaba": "Alibaba Cloud", "dashscope": "DashScope", "qwen": "Qwen", "zai": "Z.ai", "zhipuai": "Zhipu AI",
	"minimax": "MiniMax", "volcengine": "Volcengine", "siliconflow": "SiliconFlow", "tencent": "Tencent Cloud",
	"alibaba-cn": "Alibaba Cloud", "aliyun": "Alibaba Cloud", "bailian": "DashScope", "alibaba-cloud": "Alibaba Cloud",
	"alibaba-coding-plan": "Alibaba Cloud", "qwen-portal": "Qwen", "qwen-token-plan": "Qwen", "qwen-cloud": "Qwen",
	"baidu": "Baidu Qianfan", "qianfan": "Baidu Qianfan", "baidu-qianfan": "Baidu Qianfan",
	"volcengine-plan": "Volcengine", "ark": "Volcengine", "doubao": "Volcengine", "volces": "Volcengine",
	"hunyuan": "Tencent Cloud", "tencentcloud": "Tencent Cloud", "tencent-cloud": "Tencent Cloud",
	"zhipu": "Zhipu AI", "zhipuai-coding-plan": "Zhipu AI", "bigmodel": "Zhipu AI", "z-ai": "Z.ai",
	"moonshot-cn": "Moonshot", "kimi": "Moonshot", "kimi-coding": "Moonshot", "kimi-code": "Moonshot",
	"managed:kimi-code": "Moonshot", "kimi-for-coding": "Moonshot", "moonshotai": "Moonshot",
	"minimax-cn": "MiniMax", "minimax-portal": "MiniMax", "minimax-coding-plan": "MiniMax",
	"siliconflow-cn": "SiliconFlow", "modelscope": "ModelScope", "xfyun": "iFlytek", "iflytek": "iFlytek",
	"stepfun": "StepFun", "baichuan": "Baichuan", "modelarts": "Huawei Cloud", "huaweicloud": "Huawei Cloud",
	"xiaomi": "Xiaomi", "mimo": "Xiaomi", "xiaomi-token-plan": "Xiaomi", "longcat": "Meituan",
	"lingyiwanwu": "01.AI", "sensetime": "SenseTime", "iflow": "iFlow", "kling": "Kuaishou",
	"阿里云": "Alibaba Cloud", "百炼": "DashScope", "阿里云百炼": "DashScope", "通义千问": "Qwen", "深度求索": "DeepSeek",
	"月之暗面": "Moonshot", "智谱": "Zhipu AI", "火山方舟": "Volcengine", "火山引擎": "Volcengine", "硅基流动": "SiliconFlow",
	"百度千帆": "Baidu Qianfan", "腾讯云": "Tencent Cloud", "魔搭": "ModelScope", "科大讯飞": "iFlytek", "阶跃星辰": "StepFun",
	"百川智能": "Baichuan", "华为云": "Huawei Cloud", "小米": "Xiaomi", "零一万物": "01.AI", "商汤": "SenseTime",
	"huggingface": "Hugging Face", "groq": "Groq", "togetherai": "Together AI", "fireworks-ai": "Fireworks AI",
	"cerebras": "Cerebras", "perplexity": "Perplexity", "ollama": "Ollama", "lmstudio": "LM Studio", "vllm": "vLLM",
}

func labelSet(aliases map[string]string) map[string]bool {
	set := map[string]bool{unknown: true}
	for _, label := range aliases {
		set[label] = true
	}
	return set
}

var providerLabels = labelSet(providers)
var familyLabels = labelSet(familyAliases)
var kinds = []string{"text", "code", "reasoning", "embedding", "rerank", "vision", "audio", "image", "video", "multimodal", unknown}

const parameterPattern = `(?:[1-9][0-9]{0,2}|0\.[1-9]|[1-9][0-9]?\.[0-9]{1,2})(?:B|M)`

var parameterLabel = regexp.MustCompile(`^` + parameterPattern + `$`)
var parameterHint = regexp.MustCompile(`(?:^|[^A-Z0-9])(` + parameterPattern + `)(?:[^A-Z0-9]|$)`)

const quantizationPattern = `(?:I?Q[1-8](?:_[0-9]|_K(?:_[SML])?|_XXS|_XS|_S|_M)?|BF16|F16|F32|FP8|FP16|FP32|INT4|INT8|AWQ|GPTQ|[248]BIT)`

var quantizationLabel = regexp.MustCompile(`^` + quantizationPattern + `$`)
var quantizationHint = regexp.MustCompile(`(?:^|[^A-Z0-9])(` + quantizationPattern + `)(?:[^A-Z0-9]|$)`)

func validClassification(m Model) bool {
	return familyLabels[m.Family] && (m.Variant == "" || slices.Contains(variants[m.Family], m.Variant)) && slices.Contains(kinds, m.Kind) &&
		(m.Parameters == unknown || parameterLabel.MatchString(m.Parameters)) &&
		(m.Quantization == unknown || quantizationLabel.MatchString(m.Quantization))
}

var versionDigits = regexp.MustCompile(`[0-9]+$`)
var modelTokens = regexp.MustCompile(`[a-z0-9]+`)

var modelPhrases = strings.NewReplacer(
	"stable-diffusion", "sdxl", "stable_diffusion", "sdxl", "dall-e", "dalle", "gpt-j", "gptj",
	"doubao-seedance", "seedance", "doubao-seedream", "seedream", "minimax-hailuo", "hailuo",
	"ernie-image", "ernieimage", "tongyi-wanxiang", "wan", "deep-seek", "deepseek",
)

// Match complete Han runs. In particular a company or project name that
// merely contains a known brand is not evidence for that model family.
var hanToken = regexp.MustCompile(`[\p{Han}]+`)
var seedVersion = regexp.MustCompile(`^(doubao-seed|seedance|seedream)-([1-4])-([0-9])(-|$)`)
var chineseModelTerms = map[string]string{
	"通义千问": "qwen", "千问": "qwen", "通义万相": "wan", "万相": "wan", "深度求索": "deepseek",
	"豆包": "doubao", "文心一言": "ernie", "文心": "ernie", "百度文心": "ernie", "文心大模型": "ernie",
	"混元": "hunyuan", "腾讯混元": "hunyuan", "讯飞星火": "spark", "星火": "spark", "智谱清言": "glm",
	"智谱": "glm", "月之暗面": "kimi", "百川智能": "baichuan", "百川": "baichuan", "零一万物": "yi",
	"阶跃星辰": "step", "海螺": "hailuo", "书生浦语": "internlm", "书生万象": "internvl",
	"华为盘古": "pangu", "盘古": "pangu", "面壁智能": "minicpm", "快手可灵": "kling", "可灵": "kling",
	"蚂蚁百灵": "ling", "百灵": "ling", "商汤日日新": "sensechat", "天工": "skywork", "昆仑天工": "skywork",
	"小米": "xiaomi", "美团": "meituan", "推理": "reasoning", "向量": "embedding", "向量嵌入": "embedding",
	"重排": "rerank", "重排序": "rerank", "多模态": "multimodal", "视觉": "vision", "语音": "audio",
	"图像": "image", "视频": "video", "编程": "coder", "代码": "coder", "指令": "instruct", "对话": "chat",
}

func normalizeModelHint(hint string) string {
	lower := strings.ToLower(hint)
	lower = strings.TrimSuffix(strings.TrimSuffix(lower, ".gguf"), ".safetensors")
	if hanToken.MatchString(lower) {
		// Preserve separators in bilingual names such as 智谱GLM-4.5V,
		// and keep attached version numbers in names like 通义千问3.
		var b strings.Builder
		last := 0
		for _, bounds := range hanToken.FindAllStringIndex(lower, -1) {
			start, end := bounds[0], bounds[1]
			b.WriteString(lower[last:start])
			term := lower[start:end]
			if id, ok := chineseModelTerms[term]; ok {
				if start > 0 && asciiAlnum(lower[start-1]) {
					b.WriteByte('-')
				}
				b.WriteString(id)
				if end < len(lower) && lower[end] >= 'a' && lower[end] <= 'z' {
					b.WriteByte('-')
				}
			} else {
				b.WriteString(term)
			}
			last = end
		}
		b.WriteString(lower[last:])
		lower = b.String()
	}
	// Some Ark selectors use two hyphenated digits for a dotted release.
	// The result must still match one of the public variants above.
	lower = modelPhrases.Replace(lower)
	return seedVersion.ReplaceAllString(lower, "$1-$2.$3$4")
}

func asciiAlnum(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

func classifyModel(hint string) Model {
	m := Model{Family: unknown, Kind: unknown, Parameters: unknown, Quantization: unknown}
	lower := normalizeModelHint(hint)
	tokens := modelTokens.FindAllString(lower, -1)
	for i, token := range tokens {
		family := familyAliases[token]
		if family == "" {
			family = familyAliases[versionDigits.ReplaceAllString(token, "")]
		}
		if i > 0 && slices.Contains([]string{"Step", "Yi", "Ling", "Wan", "Spark"}, family) {
			continue
		}
		if family != "" {
			m.Family = family
			break
		}
	}
	m.Variant = variantHint(m.Family, lower)
	upper := strings.ToUpper(strings.ReplaceAll(lower, "-bit", "bit"))
	if match := parameterHint.FindStringSubmatch(upper); match != nil {
		m.Parameters = match[1]
	}
	if match := quantizationHint.FindStringSubmatch(upper); match != nil {
		m.Quantization = match[1]
	}
	has := func(words ...string) bool {
		for _, word := range words {
			if slices.Contains(tokens, word) {
				return true
			}
		}
		return false
	}
	switch {
	case has("rerank", "reranker", "reranking"):
		m.Kind = "rerank"
	case has("embed", "embedding", "embeddings", "embedder", "vector") || slices.Contains([]string{"E5", "GTE", "MiniLM", "BGE"}, m.Family):
		m.Kind = "embedding"
	case has("video", "t2v", "i2v", "v2v", "hunyuanvideo") || slices.Contains([]string{"Sora", "Veo", "Kling", "SkyReels", "Seedance", "CogVideo", "Hailuo"}, m.Family):
		m.Kind = "video"
	case has("image", "t2i", "txt2img", "hunyuanimage") || slices.Contains([]string{"FLUX", "Stable Diffusion", "DALL-E", "Imagen", "Seedream", "Ideogram", "CogView", "ERNIE-Image"}, m.Family):
		m.Kind = "image"
	case has("audio", "speech", "asr", "tts", "transcribe") || slices.Contains([]string{"Whisper", "Parakeet", "Kokoro", "Wav2Vec", "Bark", "CosyVoice", "FunASR", "SenseVoice"}, m.Family):
		m.Kind = "audio"
	case has("omni", "multimodal", "vl") || slices.Contains([]string{"LLaVA", "InternVL", "Pixtral", "PaliGemma", "QVQ"}, m.Family) ||
		m.Family == "GLM" && strings.HasSuffix(m.Variant, "V") || m.Family == "MiniCPM" && has("v", "o"):
		m.Kind = "multimodal"
	case has("vision", "ocr") || slices.Contains([]string{"CLIP", "SigLIP", "YOLO", "Moondream", "PaddleOCR"}, m.Family):
		m.Kind = "vision"
	case has("coder", "coding", "code", "codex") || slices.Contains([]string{"Code Llama", "Codestral", "Devstral", "StarCoder", "CodeGeeX"}, m.Family):
		m.Kind = "code"
	case has("reasoner", "reasoning", "thinking", "r1") || m.Family == "OpenAI o-series" || m.Family == "QwQ":
		m.Kind = "reasoning"
	case has("instruct", "chat", "text", "llm") || m.Family == "ChatGLM":
		m.Kind = "text"
	}
	return m
}
