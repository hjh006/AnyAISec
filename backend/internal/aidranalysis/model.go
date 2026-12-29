package aidranalysis

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	loopbackURL = regexp.MustCompile(`^http://(127\.0\.0\.1|\[::1\]):([1-9][0-9]{0,4})/v1/chat/completions$`)
	modelName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:-]{0,127}$`)
	localSlots  = make(chan struct{}, 2)
	localClient = &http.Client{
		Timeout:       4 * time.Second,
		Transport:     &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 16384},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

// prioritize accepts one or two distinct in-range indices. The model cannot create
// instructions, set risk levels, reference evidence IDs, or request a tool.
func prioritize(ctx context.Context, b briefing) (string, []hypothesis) {
	endpoint, name := os.Getenv("PLUME_TRACEWING_LOCAL_MODEL_URL"), os.Getenv("PLUME_TRACEWING_LOCAL_MODEL_NAME")
	if endpoint == "" && name == "" {
		return byRule(b)
	}
	_, fallback := byRule(b)
	matches := loopbackURL.FindStringSubmatch(endpoint)
	if len(matches) != 3 || !modelName.MatchString(name) || ctx.Err() != nil {
		return "fallback", fallback
	}
	if _, err := strconv.ParseUint(matches[2], 10, 16); err != nil {
		return "fallback", fallback
	}
	select {
	case localSlots <- struct{}{}:
		defer func() { <-localSlots }()
	default:
		return "fallback", fallback
	}

	choices := make([]string, len(b.options))
	for i, h := range b.options {
		choices[i] = h.issue
	}
	input, _ := json.Marshal(struct {
		Facts   briefing `json:"facts"`
		Choices []string `json:"choices"`
	}{b, choices})
	body, _ := json.Marshal(map[string]any{
		"model": name, "temperature": 0, "max_tokens": 8, "stream": false,
		"messages": []map[string]string{
			{"role": "system", "content": "对照事件顺序、时间跨度和关联事件次数，选择一至两项最需要排查的假设并按优先级排序。只返回 choices 从 1 开始的编号，用英文逗号分隔，例如 2,1。"},
			{"role": "user", "content": string(input)},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "fallback", fallback
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := localClient.Do(req)
	if err != nil {
		return "fallback", fallback
	}
	defer resp.Body.Close()
	const limit = 16 << 10
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return "fallback", fallback
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var result struct {
		Choices []struct {
			Message struct {
				Content      string          `json:"content"`
				ToolCalls    json.RawMessage `json:"tool_calls"`
				FunctionCall json.RawMessage `json:"function_call"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &result) != nil || len(result.Choices) != 1 {
		return "fallback", fallback
	}
	choice := result.Choices[0]
	content := strings.TrimSpace(choice.Message.Content)
	if (choice.FinishReason != "" && choice.FinishReason != "stop") || hasCalls(choice.Message.ToolCalls) || hasCalls(choice.Message.FunctionCall) {
		return "fallback", fallback
	}
	if len(content) != 1 && (len(content) != 3 || content[1] != ',' || content[0] == content[2]) {
		return "fallback", fallback
	}
	var selected []hypothesis
	for i := 0; i < len(content); i += 2 {
		n := int(content[i]) - '1'
		if n < 0 || n >= len(b.options) {
			return "fallback", fallback
		}
		selected = append(selected, b.options[n])
	}
	return "local_model", selected
}

func hasCalls(data json.RawMessage) bool {
	return len(data) != 0 && string(data) != "null" && string(data) != "[]"
}
