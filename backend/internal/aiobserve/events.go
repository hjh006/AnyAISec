package aiobserve

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

type doc = map[string]any

func obj(m doc, k string) doc { q, _ := m[k].(map[string]any); return q }
func field(m doc, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case json.Number:
			return string(v)
		}
	}
	return ""
}

func timeMS(v string) int64 {
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t.UnixMilli()
	}
	x, err := strconv.ParseInt(v, 10, 64)
	if err != nil || x <= 0 {
		return 0
	}
	switch len(v) {
	case 10:
		return x * 1000
	case 13:
		return x
	case 16:
		return x / 1000
	case 19:
		return x / 1e6
	}
	return 0
}
func (p *projection) documents(raw []byte, format string) error {
	if !utf8.Valid(raw) {
		return ErrFormat
	}
	decode := func(line []byte) error {
		if !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(line))) {
			return ErrFormat
		}
		var root any
		d := json.NewDecoder(bytes.NewReader(line))
		d.UseNumber()
		if d.Decode(&root) != nil || d.Decode(new(any)) != io.EOF {
			return ErrFormat
		}
		list, isList := root.([]any)
		if !isList {
			list = []any{root}
		}
		if len(list) == 0 {
			return ErrFormat
		}
		for _, item := range list {
			p.Records++
			if p.Records > MaxBatch {
				return ErrSize
			}
			m, ok := item.(doc)
			if capture, exists := m["response_sse"]; ok && exists {
				text, valid := capture.(string)
				if !valid {
					return ErrFormat
				}
				if err := p.stream([]byte(text), m); err != nil {
					return err
				}
				continue
			}
			if !ok || !p.document(m) {
				return ErrFormat
			}
		}
		return nil
	}
	if format == "jsonl" {
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(nil, MaxBytes)
		for scanner.Scan() {
			l := bytes.TrimSpace(scanner.Bytes())
			if len(l) > 0 {
				if err := decode(l); err != nil {
					return err
				}
			}
		}
		if scanner.Err() != nil || p.Records == 0 {
			return ErrFormat
		}
		return nil
	}
	return decode(raw)
}

// Native exported results and structured CloudEvents are accepted locally.
// Unknown schemas, undated inputs, missing IDs and unscoped generic events
// are not silently counted as AI coverage.
func (p *projection) document(m doc) bool {
	var scope, kind, traceID, id string
	var ms int64
	cloud := field(m, "specversion") != ""
	if cloud {
		id, kind, scope, ms = field(m, "id"), field(m, "type"), field(m, "source"), timeMS(field(m, "time"))
		if field(m, "specversion") != "1.0" || id == "" || scope == "" || kind == "" || obj(m, "data") == nil {
			return false
		}
		m = obj(m, "data")
	}
	if id == "" {
		id = field(m, "id", "event_id", "request_id", "responseId", "requestId", "message_id", "litellm_call_id")
	}
	if ms == 0 {
		ms = timeMS(field(m, "time", "timestamp", "created", "created_at", "createTime", "startTime", "start_time"))
	}
	// A long-lived conversation can span many unrelated runs.
	traceID = field(m, "trace_id", "traceId")
	e := start("normalized", ms)
	e.Outcome = assessment(field(m, "outcome", "action", "status"))
	e.Signal = risk(field(m, "signal", "risk", "violation"))
	e.Framework = framework(field(m, "framework", "instrumentation_scope"))
	e.Provider = provider(field(m, "provider", "system", "custom_llm_provider"))
	op := field(m, "operation", "operation_name", "call_type")
	e.Operation = operation(op)
	usage := obj(m, "usage")
	switch {
	case field(m, "class_uid") == "2004":
		e.Format = "ocsf"
		meta := obj(m, "metadata")
		if id == "" {
			id = field(meta, "uid")
		}
		if id == "" {
			id = field(obj(m, "finding_info"), "uid")
		}
		if scope == "" {
			scope = field(obj(meta, "product"), "name")
		}
		if e.Operation == "unknown" {
			e.Operation = "guardrail"
		}
		if e.Signal == "none" {
			e.Signal = "security_finding"
		}
		// OCSF action conveys the source's claim only. Never use it as an
		// enforcement receipt or as an authorization to quarantine credentials.
		if field(m, "action_id") == "2" || field(m, "disposition_id") == "2" {
			e.Outcome = "denied"
		}
	case field(m, "object") == "chat.completion.chunk":
		// Single deltas cannot establish either completeness or a stable event.
		return false
	case field(m, "object") == "chat.completion" || field(m, "object") == "response":
		e.Format = "openai"
		if e.Operation == "unknown" {
			e.Operation = "chat"
		}
		if e.Provider == "other" && field(m, "provider") == "openai" {
			e.Provider = "openai"
		}
	case field(m, "type") == "message" && field(m, "role") == "assistant" && usage != nil:
		e.Format, e.Provider, e.Operation = "anthropic", "anthropic", "chat"
	case obj(m, "usageMetadata") != nil && m["candidates"] != nil:
		e.Format, e.Provider, e.Operation = "gemini", "google", "generation"
		usage = obj(m, "usageMetadata")
	case usage != nil && m["stopReason"] != nil && obj(m, "output") != nil:
		e.Format, e.Provider, e.Operation = "bedrock", "bedrock", "chat"
		if field(m, "stopReason") == "guardrail_intervened" || field(m, "stopReason") == "content_filtered" {
			e.Outcome = "denied"
		}
	case m["litellm_call_id"] != nil || m["call_type"] != nil && m["custom_llm_provider"] != nil:
		e.Format, e.Framework = "litellm", "litellm"
		if usage == nil {
			usage = m
		}
	case m["conversation_id"] != nil && m["answer"] != nil && m["message_id"] != nil:
		e.Format, e.Framework, e.Operation = "dify", "dify", "chat"
		usage = obj(obj(m, "metadata"), "usage")
	case cloud || m["operation"] != nil:
		if e.Operation == "unknown" {
			e.Operation = operation(strings.TrimPrefix(kind, "gen_ai."))
		}
		if e.Operation == "unknown" && e.Signal == "none" {
			return false
		}
	default:
		return false
	}
	if cloud {
		e.Format = "cloudevents"
	}
	if ms <= 0 || id == "" || len(id) > 1024 || len(scope) > 1024 || len(traceID) > 1024 {
		return false
	}
	e.ID = projectRef(p.Key, e.Format, scope, id)
	if traceID != "" {
		e.Trace = projectRef(p.Key, "trace", traceID)
	}
	e.InputTokens = count(field(usage, "prompt_tokens", "input_tokens", "inputTokens", "promptTokenCount"))
	e.OutputTokens = count(field(usage, "completion_tokens", "output_tokens", "outputTokens", "candidatesTokenCount"))
	e.DurationMS = min(86_400_000, count(field(m, "duration_ms", "latency_ms")))
	if e.DurationMS == 0 {
		e.DurationMS = min(86_400_000, count(field(obj(m, "metrics"), "latencyMs")))
	}
	if m["error"] != nil || field(m, "status") == "failed" {
		e.Outcome = "error"
	}
	var c content
	if p.InspectContent {
		for _, k := range []string{"messages", "input", "prompt", "query", "arguments"} {
			if v, ok := m[k]; ok {
				if e.Operation == "tool" && k == "input" {
					c.toolValues(v, false, 0)
				} else {
					c.collectField(k, v, false)
				}
			}
		}
		for _, k := range []string{"choices", "output", "answer", "content", "candidates", "completion", "result"} {
			if v, ok := m[k]; ok {
				if e.Operation == "tool" && k == "result" {
					c.toolValues(v, true, 0)
				} else {
					c.collectField(k, v, true)
				}
			}
		}
	}
	if !e.Valid() {
		return false
	}
	p.finish(e, &c)
	return true
}
