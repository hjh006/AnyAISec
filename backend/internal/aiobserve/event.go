// Package aiobserve defines the one-way, customer-side AI telemetry projection.
// It never transports a prompt, completion, tool name/argument, URI, model
// identifier, attribute map, resource identity or raw trace identifier.
package aiobserve

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	Version        = 1
	MaxBatch       = 512
	MaxBytes       = 4 << 20
	MaxResultBytes = 512 << 10
	Path           = "/api/v1/ai-observations"
)

var ErrFormat = errors.New("不支持的 AI 观测格式或数据超出限制")
var ErrSize = errors.New("AI 观测批次超出限制")

// No caller-supplied workspace, credential ID, incident priority, disposition
// or authority. The receiver derives these from the token and local policy.
type Event struct {
	ID           string   `json:"id"`
	Trace        string   `json:"trace,omitempty"`
	ObservedMS   int64    `json:"observedMs"`
	Format       string   `json:"format"`
	Framework    string   `json:"framework"`
	Provider     string   `json:"provider"`
	Operation    string   `json:"operation"`
	Outcome      string   `json:"outcome"`
	Signal       string   `json:"signal"`
	Inspection   string   `json:"inspection"`
	ContextRisk  bool     `json:"contextRisk,omitempty"`
	Categories   []string `json:"categories,omitempty"`
	InputTokens  int64    `json:"inputTokens,omitempty"`
	OutputTokens int64    `json:"outputTokens,omitempty"`
	DurationMS   int64    `json:"durationMs,omitempty"`
}
type Batch struct {
	Version    int         `json:"version"`
	Events     []Event     `json:"events"`
	ValueLinks []ValueLink `json:"valueLinks,omitempty"`
}
type Receipt struct {
	Version   int    `json:"version"`
	Received  int    `json:"received"`
	Duplicate int    `json:"duplicate"`
	Digest    string `json:"digest"`
}

func (b Batch) Digest() string {
	raw, _ := json.Marshal(b)
	v := sha256.Sum256(raw)
	return hex.EncodeToString(v[:])
}
func (b Batch) Verify(r Receipt) bool {
	return r.Version == Version && r.Received >= 0 && r.Duplicate >= 0 && r.Received <= len(b.Events) &&
		r.Duplicate == len(b.Events)-r.Received && hmac.Equal([]byte(r.Digest), []byte(b.Digest()))
}
func (b Batch) Valid() bool {
	if b.Version != Version || len(b.Events) == 0 || len(b.Events) > MaxBatch {
		return false
	}
	for _, e := range b.Events {
		if !e.Valid() {
			return false
		}
	}
	return b.validLinks()
}

var vectorFormats = []string{"qdrant", "milvus", "elasticsearch", "opensearch", "weaviate", "chroma"}
var formats = append([]string{"otlp_trace", "otlp_log", "cloudevents", "ocsf", "openai", "anthropic", "gemini", "bedrock", "litellm", "dify", "normalized", "openai_chat_sse", "openai_responses_sse", "anthropic_sse", "gemini_sse", "dify_sse"}, vectorFormats...)
var frameworks = []string{"otel", "openinference", "langchain", "langgraph", "llamaindex", "openai_agents", "autogen", "crewai", "pydantic_ai", "semantic_kernel", "traceloop", "langfuse", "haystack", "dspy", "smolagents", "strands", "google_adk", "mcp", "a2a", "bedrock", "litellm", "dify", "other"}
var providers = []string{"openai", "azure_openai", "anthropic", "google", "vertex_ai", "bedrock", "cohere", "mistral", "deepseek", "dashscope", "zhipu", "moonshot", "baidu", "doubao", "hunyuan", "ollama", "vllm", "huggingface", "other"}
var operations = []string{"knowledge_scan", "chat", "completion", "embedding", "generation", "retrieval", "tool", "agent", "rerank", "guardrail", "workflow", "memory", "evaluation", "unknown"}
var signals = []string{"none", "sensitive_storage", "sensitive_input", "sensitive_output", "sensitive_tool", "sensitive_retrieval", "secret", "injection", "tool_abuse", "acl", "unapproved_model", "policy_denied", "request_error", "security_finding", "token_spike"}
var categories = []string{"email", "phone", "national_id", "financial_account", "credential", "personal", "sensitive_personal", "business", "health", "location", "network", "other"}

func ref(s string) bool {
	if len(s) != 32 || s == strings.Repeat("0", 32) {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func (e Event) SupportedFormat() bool { return slices.Contains(formats, e.Format) }

func (e Event) Valid() bool {
	if !ref(e.ID) || e.Trace != "" && !ref(e.Trace) || e.ObservedMS <= 0 || e.ObservedMS > 253402300799999 ||
		!e.SupportedFormat() || !slices.Contains(frameworks, e.Framework) ||
		!slices.Contains(providers, e.Provider) || !slices.Contains(operations, e.Operation) ||
		!slices.Contains([]string{"observed", "succeeded", "error", "denied", "masked"}, e.Outcome) ||
		!slices.Contains(signals, e.Signal) || !slices.Contains([]string{"metadata", "absent", "sampled", "limited"}, e.Inspection) ||
		len(e.Categories) > len(categories) || e.InputTokens < 0 || e.OutputTokens < 0 || e.InputTokens > 1_000_000_000 || e.OutputTokens > 1_000_000_000 || e.DurationMS < 0 || e.DurationMS > 86_400_000 {
		return false
	}
	if e.ContextRisk && e.Inspection != "sampled" && e.Inspection != "limited" {
		return false
	}
	if slices.Contains(vectorFormats, e.Format) != (e.Operation == "knowledge_scan") || e.Signal == "sensitive_storage" && e.Operation != "knowledge_scan" {
		return false
	}
	for i, c := range e.Categories {
		if !slices.Contains(categories, c) || i > 0 && c <= e.Categories[i-1] {
			return false
		}
	}
	return true
}
func (e Event) ObservedAt() time.Time { return time.UnixMilli(e.ObservedMS).UTC() }

// The per-source HMAC is domain separated. A token rotation prevents linking
// old traces with a freshly provisioned source. Neither input reaches storage.
func projectRef(key []byte, domain string, parts ...string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("scarlet/ai-observer/v1/" + domain + "\x00"))
	b, _ := json.Marshal(parts)
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

type Options struct {
	Key            []byte
	InspectContent bool
	Matcher        *ValueMatcher
}
type Stats struct {
	Records  int
	Skipped  int
	Rejected int
}
type projection struct {
	Options
	Stats
	events        []Event
	marks         []observationMark
	textRemaining int
}

func Project(raw []byte, format string, opts Options) (Batch, Stats, error) {
	p := projection{Options: opts, textRemaining: 1024}
	if len(opts.Key) < 32 || len(raw) == 0 {
		return Batch{}, Stats{}, ErrFormat
	}
	if len(raw) > MaxBytes {
		return Batch{}, Stats{}, ErrSize
	}
	var err error
	switch format {
	case "traces", "traces-json", "logs", "logs-json":
		err = p.otlp(raw, format)
	case "events", "jsonl":
		err = p.documents(raw, format)
	case "sse":
		p.Records = 1
		err = p.stream(raw, nil)
	default:
		return Batch{}, Stats{}, ErrFormat
	}
	if err != nil {
		return Batch{}, Stats{}, err
	}
	return Batch{Version: Version, Events: p.events, ValueLinks: p.Matcher.correlate(p.marks)}, p.Stats, nil
}
