package aiobserve

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logs "go.opentelemetry.io/proto/otlp/logs/v1"
	trace "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// OTLP/HTTP JSON uses hexadecimal IDs, whereas generic protobuf JSON uses
// base64. Convert only fields at the transport level, never user attributes.
func otlpJSON(raw []byte, dest proto.Message) error {
	if !utf8.Valid(raw) || !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))) {
		return ErrFormat
	}
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&root) != nil || root == nil {
		return ErrFormat
	}
	if dec.Decode(new(any)) != io.EOF {
		return ErrFormat
	}
	var walk func(any, int) bool
	walk = func(v any, n int) bool {
		if n > 14 {
			return false
		}
		switch x := v.(type) {
		case []any:
			for _, r := range x {
				if !walk(r, n+1) {
					return false
				}
			}
		case map[string]any:
			for k, s := range x {
				switch k {
				case "resourceSpans", "scopeSpans", "spans", "resourceLogs", "scopeLogs", "logRecords", "links":
					if !walk(s, n+1) {
						return false
					}
				case "traceId", "spanId", "parentSpanId":
					id, ok := s.(string)
					if !ok || len(id) > 32 {
						return false
					}
					b, err := hex.DecodeString(id)
					if err != nil {
						return false
					}
					x[k] = base64.StdEncoding.EncodeToString(b)
				}
			}
		}
		return true
	}
	if !walk(root, 0) {
		return ErrFormat
	}
	b, err := json.Marshal(root)
	if err != nil {
		return ErrFormat
	}
	return (protojson.UnmarshalOptions{DiscardUnknown: true, RecursionLimit: 40}).Unmarshal(b, dest)
}
func (p *projection) otlp(raw []byte, format string) error {
	var traces trace.TracesData
	var logData logs.LogsData
	// The resource arrays share the field-1 wire schema with the respective
	// ExportServiceRequest. No gRPC server or generated service is required.
	var dest proto.Message = &traces
	if strings.HasPrefix(format, "logs") {
		dest = &logData
	}
	var err error
	if strings.HasSuffix(format, "-json") {
		err = otlpJSON(raw, dest)
	} else {
		err = (proto.UnmarshalOptions{DiscardUnknown: true, RecursionLimit: 40}).Unmarshal(raw, dest)
	}
	if err != nil {
		return ErrFormat
	}
	for _, r := range traces.ResourceSpans {
		for _, s := range r.GetScopeSpans() {
			for _, v := range s.GetSpans() {
				if p.Records >= MaxBatch {
					return ErrSize
				}
				p.Records++
				if !idOK(v.GetTraceId(), 16) || !idOK(v.GetSpanId(), 8) || v.GetEndTimeUnixNano() == 0 || v.GetStartTimeUnixNano() > v.GetEndTimeUnixNano() {
					p.Rejected++
					continue
				}
				e := start("otlp_trace", int64(v.EndTimeUnixNano/1e6))
				e.Trace = projectRef(p.Key, "trace", stringHex(v.TraceId))
				e.ID = projectRef(p.Key, e.Format, e.Trace, stringHex(v.SpanId))
				if v.StartTimeUnixNano > 0 {
					e.DurationMS = min(86_400_000, int64((v.EndTimeUnixNano-v.StartTimeUnixNano)/1e6))
				}
				if v.GetStatus().GetCode() == trace.Status_STATUS_CODE_ERROR {
					e.Outcome = "error"
				} else if v.GetStatus().GetCode() == trace.Status_STATUS_CODE_OK {
					e.Outcome = "succeeded"
				}
				p.telemetry(e, s.GetScope().GetName(), v.Name, r.GetResource().GetAttributes(), v.Attributes, nil)
			}
		}
	}
	for _, r := range logData.ResourceLogs {
		for _, s := range r.GetScopeLogs() {
			for _, v := range s.GetLogRecords() {
				if p.Records >= MaxBatch {
					return ErrSize
				}
				p.Records++
				at := v.GetTimeUnixNano()
				if at == 0 {
					at = v.GetObservedTimeUnixNano()
				}
				if at == 0 || len(v.TraceId) > 0 && !idOK(v.TraceId, 16) || len(v.SpanId) > 0 && !idOK(v.SpanId, 8) {
					p.Rejected++
					continue
				}
				e := start("otlp_log", int64(at/1e6))
				if len(v.TraceId) > 0 {
					e.Trace = projectRef(p.Key, "trace", stringHex(v.TraceId))
				}
				// No globally unique log ID is required by OTLP. Identical normalized
				// records in the same instrumentation scope are considered a retry.
				data, err := (proto.MarshalOptions{Deterministic: true}).Marshal(v)
				if err != nil {
					return ErrFormat
				}
				sum := sha256.Sum256(data)
				e.ID = projectRef(p.Key, e.Format, s.GetScope().GetName(), stringHex(sum[:]))
				if v.SeverityNumber >= logs.SeverityNumber_SEVERITY_NUMBER_ERROR {
					e.Outcome = "error"
				}
				p.telemetry(e, s.GetScope().GetName(), v.GetEventName(), r.GetResource().GetAttributes(), v.GetAttributes(), v.GetBody())
			}
		}
	}
	if p.Records == 0 && len(bytes.TrimSpace(raw)) != 0 && strings.HasSuffix(format, "-json") {
		var keys map[string]json.RawMessage
		if json.Unmarshal(raw, &keys) != nil {
			return ErrFormat
		}
		if len(keys) > 0 && keys[map[bool]string{true: "resourceLogs", false: "resourceSpans"}[strings.HasPrefix(format, "logs")]] == nil {
			return ErrFormat
		}
	}
	return nil
}
func stringHex(b []byte) string { return hex.EncodeToString(b) }
func idOK(b []byte, n int) bool {
	if len(b) != n {
		return false
	}
	for _, v := range b {
		if v != 0 {
			return true
		}
	}
	return false
}
func asScalar(v *common.AnyValue) string {
	switch val := v.GetValue().(type) {
	case *common.AnyValue_StringValue:
		return val.StringValue
	case *common.AnyValue_IntValue:
		return strconv.FormatInt(val.IntValue, 10)
	case *common.AnyValue_BoolValue:
		return strconv.FormatBool(val.BoolValue)
	}
	return ""
}
func anyData(v *common.AnyValue, depth int) any {
	if depth > 8 {
		return nil
	}
	if list := v.GetArrayValue(); list != nil {
		items := []any{}
		for i, t := range list.Values {
			if i >= 32 {
				break
			}
			items = append(items, anyData(t, depth+1))
		}
		return items
	}
	if kv := v.GetKvlistValue(); kv != nil {
		fields := map[string]any{}
		for i, t := range kv.Values {
			if i >= 48 {
				break
			}
			fields[t.Key] = anyData(t.Value, depth+1)
		}
		return fields
	}
	return asScalar(v)
}
func textKey(k string) (bool, bool) {
	switch k {
	case "gen_ai.input.messages", "gen_ai.prompt", "gen_ai.system_instructions", "gen_ai.tool.call.arguments", "input.value", "llm.prompts", "traceloop.entity.input", "langfuse.observation.input", "tool.parameters":
		return true, false
	case "gen_ai.output.messages", "gen_ai.completion", "gen_ai.tool.call.result", "output.value", "traceloop.entity.output", "langfuse.observation.output":
		return true, true
	}
	if strings.HasSuffix(k, ".content") || strings.HasSuffix(k, ".text") {
		if strings.HasPrefix(k, "gen_ai.prompt.") || strings.HasPrefix(k, "llm.input_messages.") {
			return true, false
		}
		if strings.HasPrefix(k, "gen_ai.completion.") || strings.HasPrefix(k, "llm.output_messages.") || strings.HasPrefix(k, "retrieval.documents.") {
			return true, true
		}
	}
	return false, false
}
func (p *projection) telemetry(e Event, scope, name string, resource, attrs []*common.KeyValue, body *common.AnyValue) {
	a := scalars{}
	var c content
	if len(resource) > 256 || len(attrs) > 256 {
		p.Rejected++
		return
	}
	for i, fields := range [][]*common.KeyValue{resource, attrs} {
		for _, kv := range fields {
			key := kv.GetKey()
			if key == "" || len(key) > 160 {
				continue
			}
			if relevant, output := textKey(key); relevant {
				if i == 1 && p.InspectContent {
					c.collectField(key, anyData(kv.Value, 0), output)
				}
			} else if v := asScalar(kv.Value); len(v) > 0 && len(v) <= 256 {
				a[key] = v
			}
		}
	}
	e.Framework = framework(scope)
	if e.Framework == "other" {
		e.Framework = framework(a.get("gen_ai.framework.name", "ai.framework", "traceloop.sdk.name"))
	}
	open := a["openinference.span.kind"]
	op := a.get("gen_ai.operation.name", "mcp.method.name", "a2a.method", "openinference.span.kind", "traceloop.span.kind", "langfuse.observation.type", "llm.request.type")
	e.Operation = operation(op)
	e.Provider = provider(a.get("gen_ai.provider.name", "gen_ai.system", "llm.provider", "llm.system", "ai.provider"))
	if a["mcp.method.name"] != "" {
		e.Framework = "mcp"
	}
	if a["a2a.method"] != "" {
		e.Framework = "a2a"
	}
	if open != "" && e.Framework == "other" {
		e.Framework = "openinference"
	}
	if a["traceloop.span.kind"] != "" && e.Framework == "other" {
		e.Framework = "traceloop"
	}
	eventName := a.get("event.name", "gen_ai.event.name")
	if eventName == "" {
		eventName = name
	}
	aiEvent := strings.HasPrefix(eventName, "gen_ai.") || strings.HasPrefix(eventName, "mcp.") || strings.HasPrefix(eventName, "a2a.")
	// A framework alone (or an HTTP call to a known provider) doesn't imply
	// a model execution. Never ingest generic HTTP/DB spans by span name.
	if op == "" && !aiEvent && a.get("gen_ai.request.model", "gen_ai.response.model", "gen_ai.tool.name", "gen_ai.agent.id", "llm.model_name", "ai.security.signal") == "" {
		p.Skipped++
		return
	}
	if e.Framework == "other" {
		e.Framework = "otel"
	}
	if e.Operation == "unknown" {
		switch {
		case a["gen_ai.tool.name"] != "":
			e.Operation = "tool"
		case a["gen_ai.agent.id"] != "":
			e.Operation = "agent"
		case aiEvent && strings.Contains(eventName, "inference"):
			e.Operation = "generation"
		case aiEvent && strings.Contains(eventName, "message"):
			e.Operation = "chat"
		case a.get("gen_ai.request.model", "gen_ai.response.model", "llm.model_name") != "":
			e.Operation = "generation"
		}
	}
	if e.Outcome != "error" && a["error.type"] != "" {
		e.Outcome = "error"
	}
	if outcome := assessment(a.get("ai.security.action", "gen_ai.guardrail.action", "ai.guardrail.action", "ai.security.outcome")); outcome != "observed" {
		e.Outcome = outcome
	}
	e.Signal = risk(a.get("ai.security.signal", "gen_ai.guardrail.type", "ai.guardrail.violation"))
	e.InputTokens = count(a.get("gen_ai.usage.input_tokens", "gen_ai.usage.prompt_tokens", "llm.token_count.prompt", "llm.usage.prompt_tokens"))
	e.OutputTokens = count(a.get("gen_ai.usage.output_tokens", "gen_ai.usage.completion_tokens", "llm.token_count.completion", "llm.usage.completion_tokens"))
	if p.InspectContent && body != nil && aiEvent {
		switch eventName {
		case "gen_ai.user.message", "gen_ai.system.message", "gen_ai.tool.message":
			c.collect(anyData(body, 0), false, 0)
		case "gen_ai.choice", "gen_ai.assistant.message":
			c.collect(anyData(body, 0), true, 0)
		default:
			if kv := body.GetKvlistValue(); kv != nil {
				for _, k := range kv.Values {
					if ok, out := textKey(k.Key); ok {
						c.collectField(k.Key, anyData(k.Value, 0), out)
					}
				}
			}
		}
	}
	p.finish(e, &c)
}
