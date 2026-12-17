package aiobserve

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

// A capture represents exactly one server-sent response. Only retain the
// inspected prefix of each candidate / block. Never join different choices
// or copy hidden reasoning, tool schemas or provider error messages.
type streamPiece struct {
	text                   strings.Builder
	runes                  int
	started, done, visible bool
}
type capturedStream struct {
	inspect, limited, done                     bool
	format, id, provider, framework, operation string
	at                                         int64
	input, output                              int64
	parts                                      map[int]*streamPiece
}

func (s *capturedStream) part(index string) *streamPiece {
	if index == "" {
		index = "0"
	}
	i, err := strconv.Atoi(index)
	if err != nil || i < 0 || i >= 12 || strconv.Itoa(i) != index {
		return nil
	}
	if s.parts[i] == nil {
		s.parts[i] = &streamPiece{}
	}
	return s.parts[i]
}
func (s *capturedStream) add(p *streamPiece, text string) {
	if !s.inspect {
		return
	}
	for _, r := range text {
		if p.runes == 257 {
			s.limited = true
			break
		}
		p.text.WriteRune(r)
		p.runes++
	}
}
func (s *capturedStream) bind(id string, ms int64) bool {
	if id != "" {
		if len(id) > 1024 || s.id != "" && s.id != id {
			return false
		}
		s.id = id
	}
	if ms > 0 && s.at == 0 {
		s.at = ms
	}
	return true
}
func (s *capturedStream) choose(format, op, provider string) bool {
	if s.format != "" {
		return s.format == format
	}
	s.format, s.provider, s.operation = format, provider, op
	return true
}
func (s *capturedStream) usage(m doc) {
	if v := field(m, "prompt_tokens", "input_tokens", "promptTokenCount"); v != "" {
		s.input = count(v)
	}
	if v := field(m, "completion_tokens", "output_tokens", "candidatesTokenCount"); v != "" {
		s.output = count(v)
	}
}
func (s *capturedStream) complete() bool {
	if len(s.parts) == 0 {
		return false
	}
	for _, p := range s.parts {
		if !p.done {
			return false
		}
	}
	return true
}
func (s *capturedStream) chunk(m doc) bool {
	if !s.choose("openai_chat_sse", "chat", "other") || field(m, "id") == "" || !s.bind(field(m, "id"), timeMS(field(m, "created"))) {
		return false
	}
	a, ok := m["choices"].([]any)
	if !ok || len(a) > 12 {
		return false
	}
	for _, item := range a {
		c, ok := item.(doc)
		if !ok {
			return false
		}
		p := s.part(field(c, "index"))
		if p == nil || p.done {
			return false
		}
		delta := obj(c, "delta")
		if delta == nil && c["finish_reason"] == nil {
			return false
		}
		if text, ok := delta["content"].(string); ok {
			s.add(p, text)
		} else if delta["content"] != nil {
			s.limited = true
		}
		if delta["tool_calls"] != nil || delta["function_call"] != nil || delta["audio"] != nil {
			s.limited = true
		}
		p.started = true
		p.done = field(c, "finish_reason") != ""
	}
	s.usage(obj(m, "usage"))
	return true
}
func (s *capturedStream) responses(m doc) bool {
	if !s.choose("openai_responses_sse", "generation", "other") {
		return false
	}
	kind := field(m, "type")
	response := obj(m, "response")
	if !s.bind(field(response, "id"), timeMS(field(response, "created_at"))) {
		return false
	}
	switch kind {
	case "response.failed", "response.incomplete", "response.cancelled":
		return false
	case "response.completed":
		// Use the terminal snapshot once. Replaying every text delta as well
		// would duplicate output and report false matches at the join.
		if field(response, "id") == "" || field(response, "status") != "completed" {
			return false
		}
		a, ok := response["output"].([]any)
		if !ok {
			return false
		}
		n := 0
		for _, item := range a {
			result, _ := item.(doc)
			if field(result, "type") != "message" {
				if field(result, "type") != "reasoning" {
					s.limited = true
				}
				continue
			}
			blocks, _ := result["content"].([]any)
			for _, v := range blocks {
				block, _ := v.(doc)
				if field(block, "type") != "output_text" {
					s.limited = true
					continue
				}
				p := s.part(strconv.Itoa(n))
				n++
				if p == nil {
					s.limited = true
					continue
				}
				s.add(p, field(block, "text"))
			}
		}
		s.usage(obj(response, "usage"))
		s.done = true
	}
	return true
}
func (s *capturedStream) claude(m doc) bool {
	if !s.choose("anthropic_sse", "chat", "anthropic") {
		return false
	}
	kind := field(m, "type")
	if kind == "message_start" {
		message := obj(m, "message")
		if s.id != "" || field(message, "id") == "" || field(message, "role") != "assistant" {
			return false
		}
		s.usage(obj(message, "usage"))
		return s.bind(field(message, "id"), timeMS(field(message, "created_at", "created")))
	}
	if s.id == "" {
		return false
	}
	switch kind {
	case "message_stop":
		s.done = s.complete()
		return s.done
	case "message_delta":
		s.usage(obj(m, "usage"))
		return true
	case "content_block_start", "content_block_delta", "content_block_stop":
		p := s.part(field(m, "index"))
		if p == nil || p.done {
			return false
		}
		if kind == "content_block_start" {
			if p.started {
				return false
			}
			block := obj(m, "content_block")
			p.started = true
			p.visible = field(block, "type") == "text"
			if p.visible {
				s.add(p, field(block, "text"))
			} else {
				s.limited = true
			}
			return true
		}
		if !p.started {
			return false
		}
		if kind == "content_block_stop" {
			p.done = true
			return true
		}
		delta := obj(m, "delta")
		if p.visible {
			if field(delta, "type") != "text_delta" {
				return false
			}
			s.add(p, field(delta, "text"))
		}
		return true
	}
	return false
}
func (s *capturedStream) gemini(m doc) bool {
	if !s.choose("gemini_sse", "generation", "google") || !s.bind(field(m, "responseId"), timeMS(field(m, "createTime"))) {
		return false
	}
	s.usage(obj(m, "usageMetadata"))
	a, ok := m["candidates"].([]any)
	if !ok || len(a) > 12 {
		return false
	}
	for _, v := range a {
		item, _ := v.(doc)
		if len(a) > 1 && field(item, "index") == "" {
			return false
		}
		p := s.part(field(item, "index"))
		if p == nil || p.done {
			return false
		}
		blocks, _ := obj(item, "content")["parts"].([]any)
		for _, b := range blocks {
			block, _ := b.(doc)
			if block["thought"] == true {
				continue
			}
			if text, ok := block["text"].(string); ok {
				s.add(p, text)
			} else {
				s.limited = true
			}
		}
		p.done = field(item, "finishReason") != ""
	}
	return true
}
func (s *capturedStream) dify(m doc) bool {
	if !s.choose("dify_sse", "chat", "other") || field(m, "message_id") == "" || !s.bind(field(m, "message_id"), timeMS(field(m, "created_at"))) {
		return false
	}
	s.framework = "dify"
	p := s.part("0")
	switch field(m, "event") {
	case "message", "agent_message":
		p.started = true
		s.add(p, field(m, "answer"))
	case "message_end":
		if !p.started {
			return false
		}
		s.usage(obj(obj(m, "metadata"), "usage"))
		s.done = true
	default:
		return false
	}
	return true
}
func (s *capturedStream) frame(name string, data []byte) bool {
	if s.done {
		return false
	}
	if bytes.Equal(data, []byte("[DONE]")) {
		s.done = s.format == "openai_chat_sse" && s.complete()
		return s.done
	}
	if !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(data))) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m doc
	if dec.Decode(&m) != nil || dec.Decode(new(any)) != io.EOF || m == nil {
		return false
	}
	kind := field(m, "type", "event")
	if name != "" && name != "message" && name != kind {
		return false
	}
	switch {
	case kind == "ping":
		return true
	case field(m, "object") == "chat.completion.chunk":
		return s.chunk(m)
	case strings.HasPrefix(kind, "response."):
		return s.responses(m)
	case m["event"] != nil:
		return s.dify(m)
	case m["candidates"] != nil:
		return s.gemini(m)
	default:
		return s.claude(m)
	}
}

// parseStream accepts an entire captured response, never an arbitrary byte
// range. Empty keepalives and SSE comments have no significance for evidence.
func (s *capturedStream) parse(raw []byte) error {
	if !utf8.Valid(raw) {
		return ErrFormat
	}
	lines := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
	lines.Buffer(nil, MaxBytes)
	var data bytes.Buffer
	name := ""
	frames := 0
	dispatch := func() error {
		defer func() { name = ""; data.Reset() }()
		if data.Len() == 0 {
			return nil
		}
		frames++
		if frames > 8192 {
			return ErrSize
		}
		if !s.frame(name, bytes.TrimSpace(data.Bytes())) {
			return ErrFormat
		}
		return nil
	}
	for lines.Scan() {
		line := lines.Text()
		if line == "" {
			if err := dispatch(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		key, v, ok := strings.Cut(line, ":")
		if !ok {
			return ErrFormat
		}
		v = strings.TrimPrefix(v, " ")
		switch key {
		case "event":
			if name != "" || len(v) > 128 {
				return ErrFormat
			}
			name = v
		case "data":
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(v)
		case "id", "retry":
		default:
			return ErrFormat
		}
	}
	if lines.Err() != nil {
		return ErrSize
	}
	if err := dispatch(); err != nil {
		return err
	}
	if s.format == "gemini_sse" {
		s.done = s.complete()
	}
	if !s.done {
		return ErrFormat
	}
	return nil
}
func (p *projection) stream(raw []byte, meta doc) error {
	s := capturedStream{parts: map[int]*streamPiece{}, inspect: p.InspectContent, framework: "other"}
	if err := s.parse(raw); err != nil {
		return err
	}
	if s.id == "" {
		s.id = field(meta, "id")
	}
	if s.at == 0 {
		s.at = timeMS(field(meta, "time", "timestamp"))
	}
	trace := field(meta, "trace_id", "traceId")
	if s.id == "" || len(s.id) > 1024 || s.at <= 0 || len(trace) > 1024 {
		return ErrFormat
	}
	e := start(s.format, s.at)
	e.ID = projectRef(p.Key, s.format, "", s.id)
	if trace != "" {
		e.Trace = projectRef(p.Key, "trace", trace)
	}
	e.Provider, e.Framework, e.Operation = s.provider, s.framework, s.operation
	if e.Provider == "other" {
		e.Provider = provider(field(meta, "provider"))
	}
	if e.Framework == "other" {
		e.Framework = framework(field(meta, "framework"))
	}
	e.InputTokens, e.OutputTokens = s.input, s.output
	if !e.Valid() {
		return ErrFormat
	}
	c := content{limited: s.limited}
	for i := range 12 {
		if piece := s.parts[i]; piece != nil {
			c.add(piece.text.String(), true)
		}
	}
	p.finish(e, &c)
	return nil
}
