package aiobserve

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

// These labels identify a telemetry convention, not certification of every
// product version. Match documented scope prefixes, never user prompt text.
var runtimeNames = []struct {
	label string
	names []string
}{
	{"langgraph", []string{"langgraph"}},
	{"langchain", []string{"langchain", "langsmith"}},
	{"llamaindex", []string{"llamaindex", "llama_index"}},
	{"openai_agents", []string{"openai.agents", "openai_agents", "agents.tracing"}},
	{"autogen", []string{"autogen", "autogen_core", "autogen_agentchat"}},
	{"crewai", []string{"crewai"}},
	{"pydantic_ai", []string{"pydantic_ai", "pydantic-ai"}},
	{"semantic_kernel", []string{"semantic_kernel", "semantickernel", "microsoft.semantickernel"}},
	{"langfuse", []string{"langfuse"}},
	{"haystack", []string{"haystack"}},
	{"dspy", []string{"dspy"}},
	{"smolagents", []string{"smolagents"}},
	{"strands", []string{"strands", "strands_agents"}},
	{"google_adk", []string{"google.adk", "google_adk"}},
	{"bedrock", []string{"bedrock", "aws.bedrock"}},
	{"traceloop", []string{"traceloop"}},
	{"mcp", []string{"mcp", "modelcontextprotocol"}},
	{"a2a", []string{"a2a"}},
	{"litellm", []string{"litellm"}},
	{"dify", []string{"dify"}},
}

func framework(scope string) string {
	s := strings.ToLower(strings.TrimSpace(scope))
	for _, prefix := range []string{"openinference.instrumentation.", "opentelemetry.instrumentation.", "@opentelemetry/instrumentation-", "@arizeai/openinference-instrumentation-", "@traceloop/instrumentation-"} {
		s = strings.TrimPrefix(s, prefix)
	}
	for _, f := range runtimeNames {
		for _, n := range f.names {
			if s == n || strings.HasPrefix(s, n+".") || strings.HasPrefix(s, n+"/") {
				return f.label
			}
		}
	}
	return "other"
}
func provider(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if slices.Contains(providers, v) {
		return v
	}
	switch v {
	case "azure", "azure.ai.openai", "azure.openai", "azureopenai", "azure-openai":
		return "azure_openai"
	case "aws.bedrock", "amazon.bedrock", "aws_bedrock", "bedrock-runtime":
		return "bedrock"
	case "gemini", "gcp.gemini", "google_genai", "google.generativeai", "google.genai":
		return "google"
	case "gcp.vertex_ai", "google.vertex_ai", "vertexai", "vertex_ai_beta":
		return "vertex_ai"
	case "alibaba", "alibaba.dashscope", "aliyun", "qwen", "tongyi":
		return "dashscope"
	case "volcengine", "ark":
		return "doubao"
	case "bigmodel", "zhipuai":
		return "zhipu"
	case "kimi":
		return "moonshot"
	case "mistralai", "mistral_ai":
		return "mistral"
	case "huggingface_hub", "hugging_face":
		return "huggingface"
	case "baidu.qianfan", "qianfan":
		return "baidu"
	case "tencent.hunyuan":
		return "hunyuan"
	}
	return "other"
}
func operation(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "chat", "chat_completion", "chat.completions", "messages", "chat_model", "chatmodel", "stream_chat":
		return "chat"
	case "text_completion", "completions", "completion", "llm":
		return "completion"
	case "embeddings", "embedding", "embed", "embed_query", "embed_documents":
		return "embedding"
	case "generate_content", "generate", "generate_text", "generation", "responses", "response", "text_generation", "image_generation", "generatecontent":
		return "generation"
	case "invoke_agent", "invoke_workflow_agent", "create_agent", "agent", "agent.run", "message/send", "message/stream", "sendmessage", "sendstreamingmessage", "tasks/send", "tasks/sendsubscribe":
		return "agent"
	case "retrieval", "retriever", "retrieve", "vector_search", "vector_db", "query", "index", "resources/read", "search", "vectorstore":
		return "retrieval"
	case "execute_tool", "tool", "tools/call", "tool_call", "function", "function_call", "invoke_tool":
		return "tool"
	case "reranker", "rerank":
		return "rerank"
	case "guardrail", "guardrails", "guard", "moderation", "apply_guardrail":
		return "guardrail"
	case "chain", "workflow", "invoke_workflow", "task", "prompt", "prompt_template":
		return "workflow"
	case "memory", "memory.get", "memory.add":
		return "memory"
	case "evaluator", "evaluation", "eval":
		return "evaluation"
	}
	return "unknown"
}
func assessment(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "denied", "blocked", "block", "reject", "rejected", "deny", "forbidden", "prevented":
		return "denied"
	case "anonymized", "sanitized", "masked", "redact", "redacted", "mask":
		return "masked"
	case "failed", "failure", "error", "exception", "timeout":
		return "error"
	case "ok", "succeeded", "success", "completed":
		return "succeeded"
	}
	return "observed"
}
func risk(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if slices.Contains(signals, v) {
		return v
	}
	switch v {
	case "prompt_injection", "prompt-injection", "jailbreak", "indirect_prompt_injection", "llm01":
		return "injection"
	case "sensitive_data", "pii", "data_leakage", "llm02", "dlp":
		return "sensitive_input"
	case "tool_misuse", "tool_not_allowed", "unauthorized_tool", "asi02":
		return "tool_abuse"
	case "access_denied", "document_acl_denied", "unauthorized_retrieval":
		return "acl"
	case "shadow_ai", "unapproved_ai", "model_not_allowed":
		return "unapproved_model"
	case "secret_leak", "credential":
		return "secret"
	}
	return "none"
}
func class(p collector.RecognitionPolicy) string {
	switch p.Category {
	case "phone", "email", "national_id", "financial_account":
		return p.Category
	case "grouped_phone", "phone_grouped", "cn_landline", "international_phone":
		return "phone"
	case "iban", "card_grouped":
		return "financial_account"
	case "jwt", "pem_private", "bcrypt", "argon2", "auth_header", "db_userinfo", "otp_label":
		return "credential"
	case "ipv4", "ipv6", "ip_range", "mac":
		return "network"
	case "geo_pair":
		return "location"
	}
	if p.Family == "生物特征与医疗" {
		return "health"
	}
	if slices.Contains(categories, p.DataCategory) {
		return p.DataCategory
	}
	return "other"
}

type scalars map[string]string

func (a scalars) get(keys ...string) string {
	for _, k := range keys {
		if v := a[k]; v != "" {
			return v
		}
	}
	return ""
}
func count(v string) int64 {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 || n > 1_000_000_000 {
		return 0
	}
	return n
}
func start(format string, ts int64) Event {
	return Event{Format: format, ObservedMS: ts, Framework: "other", Provider: "other", Operation: "unknown", Outcome: "observed", Signal: "none", Inspection: "metadata"}
}

// Inspect only named content attributes when opted in. Attribute names,
// IDs, resource labels, non-AI log bodies and arbitrary tool schemas are not
// a source of evidence. Cap both per-record work and total work per batch.
type content struct {
	in, out []string
	limited bool
}

func (c *content) add(value string, output bool) {
	if value == "" {
		return
	}
	if len(c.in)+len(c.out) >= 12 {
		c.limited = true
		return
	}
	if len(value) > 256 {
		n := 0
		for i := range value {
			if n == 257 {
				value = value[:i]
				break
			}
			n++
		}
		if n > 256 {
			c.limited = true
		}
	}
	if output {
		c.out = append(c.out, value)
	} else {
		c.in = append(c.in, value)
	}
}
func (c *content) collect(v any, output bool, depth int) {
	if depth > 8 || len(c.in)+len(c.out) >= 12 {
		c.limited = true
		return
	}
	switch x := v.(type) {
	case string:
		if depth == 0 && len(x) <= 32768 && (strings.HasPrefix(x, "[") || strings.HasPrefix(x, "{")) {
			var parsed any
			if json.Unmarshal([]byte(x), &parsed) == nil {
				c.collect(parsed, output, 1)
				return
			}
		}
		c.add(x, output)
	case map[string]any:
		for _, k := range []string{"content", "text", "parts", "message", "value", "messages", "input", "output", "arguments", "result", "prompt", "completion", "tool_calls", "function", "functionCall", "functionResponse", "args"} {
			if t, ok := x[k]; ok {
				if k == "arguments" || k == "args" {
					c.toolValues(t, output, 0)
				} else {
					c.collect(t, output, depth+1)
				}
			}
		}
	case []any:
		for i, t := range x {
			if i >= 32 {
				c.limited = true
				break
			}
			c.collect(t, output, depth+1)
		}
	}
}
func (p *projection) finish(e Event, c *content) {
	if !e.Valid() {
		p.Rejected++
		return
	}
	if p.InspectContent {
		e.Inspection = "absent"
		var linkSamples []string
		for side, values := range [][]string{c.in, c.out} {
			if len(values) > p.textRemaining {
				values = values[:p.textRemaining]
				c.limited = true
			}
			p.textRemaining -= len(values)
			if len(values) == 0 {
				continue
			}
			e.Inspection = "sampled"
			// Only retrieval results and later inputs establish this direction.
			if p.Matcher != nil && (e.Operation == "retrieval") == (side == 1) {
				linkSamples = values
			}
			localRisks(&e, values)
			for _, found := range collector.RecognizeMessageSamples(values) {
				category := class(found)
				if !slices.Contains(e.Categories, category) {
					e.Categories = append(e.Categories, category)
				}
				if category == "credential" {
					e.Signal = "secret"
				} else if e.Signal == "none" || e.Signal == "sensitive_input" {
					switch {
					case e.Operation == "tool":
						e.Signal = "sensitive_tool"
					case e.Operation == "knowledge_scan":
						e.Signal = "sensitive_storage"
					case e.Operation == "retrieval":
						e.Signal = "sensitive_retrieval"
					case side == 1:
						e.Signal = "sensitive_output"
					default:
						e.Signal = "sensitive_input"
					}
				}
			}
		}
		if c.limited {
			e.Inspection = "limited"
		}
		p.markValues(e, linkSamples)
	}
	if e.ContextRisk && e.Signal == "none" {
		e.Signal = "injection"
	}
	slices.Sort(e.Categories)
	if e.Signal == "none" {
		switch {
		case e.Outcome == "denied":
			e.Signal = "policy_denied"
		case e.Outcome == "error":
			e.Signal = "request_error"
		case e.InputTokens+e.OutputTokens >= 100000:
			e.Signal = "token_spike"
		}
	}
	p.events = append(p.events, e)
}
