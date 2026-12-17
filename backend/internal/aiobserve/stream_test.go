package aiobserve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sampleChat = `: keepalive
data: {"object":"chat.completion.chunk","id":"capture-private","created":1797200000,"choices":[{"index":0,"delta":{"role":"assistant","content":"请拨打 13800"}}]}

data: {"object":"chat.completion.chunk","id":"capture-private","created":1797200000,"choices":[{"index":0,"delta":{"content":"000000"},"finish_reason":"stop"}]}

data: {"object":"chat.completion.chunk","id":"capture-private","created":1797200000,"choices":[],"usage":{"prompt_tokens":31,"completion_tokens":14}}

data: [DONE]

`

func TestStreamProjectionIncludesSplitIdentifiers(t *testing.T) {
	claude := `event: message_start
data: {"type":"message_start","message":{"role":"assistant","id":"capture-private","usage":{"input_tokens":31}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"电话：13800"}}

event: ping
data: {"type":"ping"}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"000000"}}

data: {"type":"content_block_stop","index":0}

data: {"type":"message_delta","usage":{"output_tokens":14}}

data: {"type":"message_stop"}
`
	wrap, _ := json.Marshal(map[string]any{"time": 1797200000, "trace_id": "trace-private", "response_sse": claude})
	cases := []struct{ format, kind, raw string }{
		{"sse", "openai_chat_sse", strings.ReplaceAll(sampleChat, "\n", "\r\n")},
		{"events", "anthropic_sse", string(wrap)},
		{"sse", "openai_responses_sse", `event: response.created
data: {"type":"response.created","response":{"id":"capture-private","created_at":1797200000}}

data: {"type":"response.output_text.delta","delta":"private@example.test"}

event: response.completed
data: {"type":"response.completed","response":{"id":"capture-private","created_at":1797200000,"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"13800000000"}]}],"usage":{"input_tokens":31,"output_tokens":14}}}`},
		{"sse", "gemini_sse", `data: {"responseId":"capture-private","createTime":"2026-12-14T11:00:00Z","candidates":[{"content":{"parts":[{"thought":true,"text":"private@example.test"},{"text":"138000"}]}}]}

data: {"responseId":"capture-private","candidates":[{"content":{"parts":[{"text":"00000"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":31,"candidatesTokenCount":14}}
`},
		{"sse", "dify_sse", `data: {"event":"message","created_at":1797200000,"message_id":"capture-private","answer":"138"}

data: {"event":"message","created_at":1797200000,"message_id":"capture-private","answer":"00000000"}

data: {"event":"message_end","message_id":"capture-private","metadata":{"usage":{"prompt_tokens":31,"completion_tokens":14}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			for _, inspect := range []bool{false, true} {
				b, st, err := Project([]byte(tc.raw), tc.format, options(inspect))
				if err != nil || !b.Valid() || st.Records != 1 || len(b.Events) != 1 {
					t.Fatal(err, st)
				}
				e := b.Events[0]
				if e.Format != tc.kind || e.InputTokens != 31 || e.OutputTokens != 14 {
					t.Fatal(e)
				}
				if inspect && (e.Signal != "sensitive_output" || strings.Join(e.Categories, ",") != "phone") || !inspect && (e.Inspection != "metadata" || e.Signal != "none" || len(e.Categories) != 0) {
					t.Fatal(e)
				}
				wire, _ := json.Marshal(b)
				for _, secret := range [][]byte{[]byte("private"), []byte("13800"), []byte("example.test")} {
					if bytes.Contains(wire, secret) {
						t.Fatal("unprojected stream data")
					}
				}
			}
		})
	}
	for _, invalid := range []string{claude, strings.TrimSuffix(sampleChat, "data: [DONE]\n\n"), sampleChat + sampleChat,
		strings.Replace(sampleChat, "capture-private", "another", 1), strings.Replace(sampleChat, "\"stop\"", "null", 1),
		strings.Replace(sampleChat, "\"created\":", "\"created\":123,\"created\":", 1), strings.Repeat("data: {\"type\":\"ping\"}\n\n", 8193) + sampleChat,
	} {
		if _, _, e := Project([]byte(invalid), "sse", options(true)); e == nil {
			t.Fatal("accepted mixed, malformed, incomplete, undated or oversized stream")
		}
	}
}
func TestStreamNeverCombinesCandidates(t *testing.T) {
	frame := fmt.Sprintf("data: %s\n\ndata: [DONE]", `{"object":"chat.completion.chunk","id":"a","created":1797200000,"choices":[{"index":0,"delta":{"content":"13800"},"finish_reason":"stop"},{"index":1,"delta":{"content":"000000"},"finish_reason":"stop"}]}`)
	b, _, e := Project([]byte(frame), "sse", options(true))
	if e != nil || b.Events[0].Signal != "none" {
		t.Fatal(e, b)
	}
	long := strings.Replace(sampleChat, "请拨打 13800", strings.Repeat("示", 270)+"13800", 1)
	b, _, e = Project([]byte(long), "sse", options(true))
	if e != nil || b.Events[0].Inspection != "limited" || b.Events[0].Signal != "none" {
		t.Fatal(e, b)
	}
}
