package aiendpointdiscovery

import (
	"maps"
	"slices"
)

// ChinaLabel is display metadata derived from public product IDs on read.
// It does not describe the installation's location, hosting or data residency.
// Never accept these fields from a reporting device.
type ChinaLabel struct {
	CNName  string   `json:"cnName,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
}

func brand(name string, aliases ...string) ChinaLabel { return ChinaLabel{name, aliases} }
func ChinaTool(id string) ChinaLabel                  { return chinaTools[id] }
func ChinaModel(family string) ChinaLabel             { return chinaModels[family] }
func ChinaProvider(provider string) string            { return chinaProviders[provider] }

var chinaTools = map[string]ChinaLabel{
	"qwen":             brand("通义千问", "千问", "Qwen Code", "阿里云", "Qianwen"),
	"qoder":            brand("阿里 Qoder", "Qoder CLI"),
	"qoder-cn":         brand("阿里 Qoder 国内版", "Qoder CN"),
	"trae":             brand("字节跳动 TRAE", "Trae IDE"),
	"trae-cn":          brand("字节跳动 TRAE 国内版", "TRAE CN"),
	"tongyi-lingma":    brand("通义灵码", "Lingma", "Tongyi Lingma", "阿里云"),
	"baidu-comate":     brand("百度文心快码", "Baidu Comate", "文心快码"),
	"codegeex":         brand("智谱 CodeGeeX", "智谱代码助手"),
	"marscode":         brand("豆包 MarsCode", "字节跳动"),
	"codebuddy":        brand("腾讯云代码助手", "腾讯 CodeBuddy"),
	"codebuddy-cn":     brand("腾讯 CodeBuddy 国内版", "腾讯云代码助手"),
	"ui-tars":          brand("字节跳动 UI-TARS", "UI-TARS Desktop"),
	"agent-tars":       brand("字节跳动 Agent TARS", "Agent-TARS"),
	"kimi":             brand("月之暗面 Kimi", "Kimi Code CLI", "智能助手", "Moonshot"),
	"doubao":           brand("豆包", "Doubao", "字节跳动"),
	"yuanbao":          brand("腾讯元宝", "Yuanbao"),
	"workbuddy":        brand("腾讯 WorkBuddy", "腾讯云"),
	"qclaw":            brand("腾讯 QClaw", "腾讯电脑管家"),
	"deepseek-harness": brand("深度求索 DeepSeek Harness", "DeepSeek"),
	"chatglm":          brand("智谱清言", "ChatGLM", "Zhipu"),
	"sparkdesk":        brand("讯飞星火", "SparkDesk", "科大讯飞"),
	"coze":             brand("扣子", "Coze", "字节跳动"),
	"qwenpaw":          brand("千问 QwenPaw", "CoPaw", "阿里云"),
	"iflow":            brand("心流 iFlow", "iFlow CLI"),
	"iflycode":         brand("讯飞星火飞码", "iFlyCode", "科大讯飞"),
	"minimax":          brand("稀宇科技 MiniMax Code", "MiniMax"),
	"zcode":            brand("智谱 ZCode", "Z.ai"),
}

var chinaModels = map[string]ChinaLabel{
	"Qwen":        brand("通义千问", "千问", "阿里云", "Tongyi", "Qianwen"),
	"QwQ":         brand("通义千问 QwQ", "阿里云"),
	"QVQ":         brand("通义千问 QVQ", "阿里云"),
	"DeepSeek":    brand("深度求索", "深度求索大模型"),
	"Kimi":        brand("月之暗面 Kimi", "Moonshot AI"),
	"Moonshot":    brand("月之暗面", "Moonshot AI"),
	"GLM":         brand("智谱 GLM", "智谱清言", "Zhipu AI", "Z.ai"),
	"ChatGLM":     brand("智谱 ChatGLM", "智谱清言"),
	"MiniMax":     brand("稀宇科技 MiniMax", "abab"),
	"Baichuan":    brand("百川智能", "百川"),
	"ERNIE":       brand("百度文心", "文心一言", "文心大模型"),
	"Doubao":      brand("豆包", "字节跳动", "火山方舟"),
	"Hunyuan":     brand("腾讯混元", "混元"),
	"Spark":       brand("讯飞星火", "科大讯飞", "星火"),
	"InternLM":    brand("书生浦语", "上海人工智能实验室"),
	"InternVL":    brand("书生万象", "上海人工智能实验室"),
	"Yi":          brand("零一万物 Yi", "01.AI"),
	"MiniCPM":     brand("面壁智能 MiniCPM", "面壁端侧模型", "OpenBMB"),
	"Step":        brand("阶跃星辰", "StepFun"),
	"Ling":        brand("蚂蚁百灵", "百灵"),
	"MiMo":        brand("小米 MiMo", "Xiaomi"),
	"PanGu":       brand("华为盘古", "华为云", "盘古"),
	"LongCat":     brand("美团 LongCat", "Meituan"),
	"CodeGeeX":    brand("智谱 CodeGeeX"),
	"BGE":         brand("智源 BGE", "BAAI", "智源研究院"),
	"GTE":         brand("通义 GTE", "阿里云"),
	"Wan":         brand("通义万相", "万相", "Wanx"),
	"Kling":       brand("快手可灵", "可灵"),
	"SkyReels":    brand("昆仑万维 SkyReels"),
	"Seedance":    brand("豆包 Seedance", "字节跳动", "即梦视频"),
	"Seedream":    brand("豆包 Seedream", "字节跳动", "即梦图像"),
	"CogVideo":    brand("智谱 CogVideo", "CogVideoX"),
	"CogView":     brand("智谱 CogView"),
	"Hailuo":      brand("海螺 AI", "MiniMax"),
	"SenseChat":   brand("商汤日日新", "商量", "SenseTime"),
	"TeleChat":    brand("中国电信星辰", "星辰大模型"),
	"Skywork":     brand("昆仑万维天工", "天工"),
	"PaddleOCR":   brand("百度飞桨 OCR", "飞桨"),
	"CosyVoice":   brand("通义 CosyVoice", "阿里云"),
	"FunASR":      brand("通义 FunASR", "阿里云"),
	"SenseVoice":  brand("通义 SenseVoice", "阿里云"),
	"ERNIE-Image": brand("百度文心图像", "文心一格"),
}
var chinaProviders = map[string]string{
	"Alibaba Cloud": "阿里云", "DashScope": "阿里云百炼", "Qwen": "通义千问",
	"DeepSeek": "深度求索", "Moonshot": "月之暗面", "Z.ai": "智谱 Z.ai", "Zhipu AI": "智谱 AI",
	"MiniMax": "稀宇科技", "Volcengine": "火山引擎", "SiliconFlow": "硅基流动", "Tencent Cloud": "腾讯云",
	"Baidu Qianfan": "百度千帆", "ModelScope": "魔搭社区", "iFlytek": "科大讯飞",
	"StepFun": "阶跃星辰", "Baichuan": "百川智能", "Huawei Cloud": "华为云",
	"Xiaomi": "小米", "Meituan": "美团", "SenseTime": "商汤科技", "01.AI": "零一万物",
	"iFlow": "心流", "Kuaishou": "快手",
}

// DesktopLabels is the shared source for the two native clients' fixed labels.
type DesktopLabels struct {
	Tools, Runtimes, Families, Providers map[string]string
	WindowsTools, DarwinTools            []string
}

func DesktopCatalog() DesktopLabels {
	d := DesktopLabels{Tools: map[string]string{}, Runtimes: map[string]string{}, Families: map[string]string{}, Providers: maps.Clone(chinaProviders)}
	for id, t := range toolCatalog {
		d.Tools[id] = t.name
		if label := ChinaTool(id); label.CNName != "" {
			d.Tools[id] = label.CNName
		}
		if t.executables("windows") != "" {
			d.WindowsTools = append(d.WindowsTools, id)
		}
		if t.executables("darwin") != "" {
			d.DarwinTools = append(d.DarwinTools, id)
		}
	}
	slices.Sort(d.WindowsTools)
	slices.Sort(d.DarwinTools)
	for _, root := range skillRoots {
		d.Runtimes[root.runtime] = ToolName(root.runtime)
	}
	maps.Copy(d.Runtimes, map[string]string{"agents": "共享 Skills", "claude": "Claude Code", "qwen": "Qwen Code", "iflow": "iFlow CLI", "junie": "Junie", "minimax": "MiniMax Code"})
	for id, label := range chinaModels {
		d.Families[id] = label.CNName
	}
	return d
}
