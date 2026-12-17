package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/aialert"
	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

// The relay lives in the customer's network. The platform cannot provide a
// webhook, send arbitrary chat text, select a destination or request actions.
type relay struct {
	origin, format, reader, sinkToken, secret string
	endpoint                                  url.URL
	client                                    *http.Client
	limit                                     int
}

var (
	relayConfigError  = errors.New("请核对订阅密钥、通知类型、接收端地址和独立鉴权。密钥及回调地址只能通过环境变量提供")
	relayReadError    = errors.New("无法核实平台告警批次，请核对授权与版本")
	relaySendError    = errors.New("接收端未确认，已保留未确认预警")
	relayConfirmError = errors.New("接收端已接受，平台确认未完成，可能重复投递")
	hookPart          = regexp.MustCompile(`^[A-Za-z0-9_-]{6,256}$`)
	slackPath         = regexp.MustCompile(`^/services/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$`)
)

func newRelay(origin, format string, local bool) (*relay, error) {
	r := &relay{origin: origin, format: format, reader: os.Getenv("SCARLET_AI_ALERT_TOKEN"),
		sinkToken: os.Getenv("SCARLET_AI_ALERT_BEARER"), secret: os.Getenv("SCARLET_AI_ALERT_SECRET"), client: agentpoll.Client(), limit: 6}
	endpoint := os.Getenv("SCARLET_AI_ALERT_WEBHOOK")
	suffix, ok := strings.CutPrefix(r.reader, aialert.Prefix)
	key, err := base64.RawURLEncoding.Strict().DecodeString(suffix)
	if !ok || err != nil || len(key) != 32 || len(suffix) != 43 || len(endpoint) > 2048 || strings.ContainsAny(endpoint, "#\\\r\n\t ") || strings.Contains(endpoint, r.reader) {
		return nil, relayConfigError
	}
	for _, v := range []string{r.sinkToken, r.secret} {
		if len(v) > 2048 || v == r.reader || strings.IndexFunc(v, func(ch rune) bool { return ch < 33 || ch > 126 }) >= 0 {
			return nil, relayConfigError
		}
	}
	root, query, has := strings.Cut(endpoint, "?")
	u, err := agentpoll.FixedURL(root, local)
	if err != nil || u.Path == "" || u.Path == "/" || strings.HasPrefix(u.Path, "//") {
		return nil, relayConfigError
	}
	loop := local && net.ParseIP(u.Hostname()).IsLoopback()
	hasHost := func(host string) bool { return loop || strings.EqualFold(host, u.Host) }
	if format != "cloudevents" && r.sinkToken != "" || r.secret != "" && format != "feishu" && format != "dingtalk" {
		return nil, relayConfigError
	}
	switch format {
	case "cloudevents":
		if has {
			return nil, relayConfigError
		}
		r.limit = 50
	case "slack":
		if !hasHost("hooks.slack.com") || !slackPath.MatchString(u.Path) || has {
			return nil, relayConfigError
		}
	case "feishu":
		k, found := strings.CutPrefix(u.Path, "/open-apis/bot/v2/hook/")
		if !hasHost("open.feishu.cn") && !hasHost("open.larksuite.com") || !found || !hookPart.MatchString(k) || has {
			return nil, relayConfigError
		}
	case "wecom", "dingtalk":
		host, path, param := "qyapi.weixin.qq.com", "/cgi-bin/webhook/send", "key"
		if format == "dingtalk" {
			host, path, param = "oapi.dingtalk.com", "/robot/send", "access_token"
		}
		value, found := strings.CutPrefix(query, param+"=")
		if !hasHost(host) || u.Path != path || !found || !hookPart.MatchString(value) {
			return nil, relayConfigError
		}
		u.RawQuery = query
	default:
		return nil, relayConfigError
	}
	r.endpoint = *u
	return r, nil
}
func (r *relay) platform(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, r.origin+aialert.Path+path, bytes.NewReader(body))
	if err != nil {
		return nil, relayReadError
	}
	req.Header.Set("Authorization", "Bearer "+r.reader)
	req.Header.Set("Cache-Control", "no-store")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, relayReadError
	}
	return resp, nil
}
func (r *relay) pull(ctx context.Context) ([]aialert.AlertCloudEvent, error) {
	resp, err := r.platform(ctx, "GET", "?limit="+strconv.Itoa(r.limit), nil)
	if err != nil {
		return nil, relayReadError
	}
	defer resp.Body.Close()
	if delay := agentpoll.RetryAfter(resp); delay > 0 {
		return nil, agentpoll.WaitError{Err: relayReadError, After: delay}
	}
	ct, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != 200 || err != nil || ct != aialert.MediaType {
		return nil, relayReadError
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024+1))
	if err != nil || len(raw) > 128*1024 || !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))) {
		return nil, relayReadError
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var items []aialert.AlertCloudEvent
	if dec.Decode(&items) != nil || dec.Decode(new(any)) != io.EOF || items == nil || len(items) > r.limit {
		return nil, relayReadError
	}
	seen := map[int64]bool{}
	for _, item := range items {
		if !item.Valid() || item.Source != items[0].Source || seen[item.Data.CaseID] {
			return nil, relayReadError
		}
		seen[item.Data.CaseID] = true
	}
	return items, nil
}
func (r *relay) sync(ctx context.Context) error {
	items, err := r.pull(ctx)
	if err != nil || len(items) == 0 {
		return err
	}
	if err = r.send(ctx, items); err != nil {
		return err
	}
	confirmed := make([]aialert.AlertVersion, 0, len(items))
	for _, ev := range items {
		confirmed = append(confirmed, ev.Data.AlertVersion)
	}
	data, _ := json.Marshal(map[string]any{"items": confirmed})
	resp, err := r.platform(ctx, "POST", "/ack", data)
	if err != nil {
		return relayConfirmError
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		return relayConfirmError
	}
	fmt.Printf("通知已被接收端接受，平台确认 %d 条。\n", len(items))
	return nil
}
func (r *relay) run(ctx context.Context, every time.Duration) error {
	if every == 0 {
		return r.sync(ctx)
	}
	return agentpoll.Run(ctx, every, false, r.sync, func(err error) { log.Print(err) })
}

var signalNames = map[string]string{
	"retrieval_value_tool": "检索与工具入参出现同一敏感值", "retrieval_value_model": "检索与模型输入出现同一敏感值",
	"sensitive_input": "输入含敏感数据", "sensitive_output": "输出含敏感数据", "sensitive_retrieval": "敏感数据检索", "sensitive_tool": "工具涉及敏感数据", "sensitive_storage": "知识库存有敏感内容",
	"acl": "知识库越权", "secret": "疑似凭证泄露", "tool_abuse": "工具越权", "unapproved_model": "模型超出授权", "injection": "疑似提示注入",
	"retrieval_then_tool": "检索与工具命中同类数据", "retrieval_then_model": "检索与模型命中同类数据", "injection_then_tool": "注入信号后出现工具调用",
	"repair_failed": "文本复检失败", "collector_error": "数据源采集失败", "incomplete": "检查未完成", "feed_silent": "心跳中断", "feed_blocked": "投递受阻", "feed_stale": "缺少业务事件", "source_owner": "来源授权失效",
	"request_error": "调用异常", "policy_denied": "来源报告策略拒绝", "approval": "需要审批", "security_finding": "外部安全发现", "token_spike": "单次用量过高",
	"media_unchecked": "多媒体检查失败", "scan_required": "缺少模型扫描证据", "privacy": "缺少数据处理条款", "residency": "处理区域不符", "data_exposure": "数据暴露风险", "skill_changed": "端侧技能变更",
}

func notification(items []aialert.AlertCloudEvent) string {
	var b strings.Builder
	b.WriteString("赤翎 · AI 防护预警更新")
	for _, item := range items {
		d := item.Data
		name := signalNames[d.Signal]
		if name == "" {
			name = map[string]string{"ai": "AI 安全事件", "data": "数据风险", "coverage": "采集与防护缺口"}[d.Lane]
		}
		state := map[string]string{"open": "待处理", "acknowledged": "处理中", "resolved": "已结案"}[d.State]
		fmt.Fprintf(&b, "\nP%d · #%d · %s · %s · 累计 %d 次", d.Priority, d.CaseID, name, state, d.Hits)
		if d.Blocked > 0 {
			fmt.Fprintf(&b, " · 网关阻断 %d 次", d.Blocked)
		}
	}
	b.WriteString("\n请在防护中心核对预警编号和最新状态。")
	return b.String()
}

func signNotice(key, value string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(value))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
func (r *relay) send(ctx context.Context, items []aialert.AlertCloudEvent) error {
	u := r.endpoint
	var payload any = items
	contentType := "application/json"
	switch r.format {
	case "cloudevents":
		contentType = aialert.MediaType
	case "slack":
		payload = map[string]any{"text": notification(items)}
	case "feishu":
		data := map[string]any{"msg_type": "text", "content": map[string]string{"text": notification(items)}}
		if r.secret != "" {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			data["timestamp"], data["sign"] = ts, signNotice(ts+"\n"+r.secret, "")
		}
		payload = data
	case "dingtalk", "wecom":
		if r.secret != "" && r.format == "dingtalk" {
			ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
			q := u.Query()
			q.Set("timestamp", ts)
			q.Set("sign", signNotice(r.secret, ts+"\n"+r.secret))
			u.RawQuery = q.Encode()
		}
		payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": notification(items)}}
	default:
		return relayConfigError
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return relaySendError
	}
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(raw))
	if err != nil {
		return relaySendError
	}
	req.Header.Set("Content-Type", contentType)
	if r.format == "cloudevents" {
		// Stable on replay of the same offered batch. Consumers should still
		// deduplicate individual revisions, as a later batch may overlap.
		sum := sha256.Sum256(raw)
		req.Header.Set("Idempotency-Key", fmt.Sprintf("%x", sum))
		if r.sinkToken != "" {
			req.Header.Set("Authorization", "Bearer "+r.sinkToken)
		}
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return relaySendError
	}
	defer resp.Body.Close()
	if delay := agentpoll.RetryAfter(resp); delay > 0 {
		return agentpoll.WaitError{Err: relaySendError, After: delay}
	}
	if r.format == "cloudevents" {
		switch resp.StatusCode {
		case http.StatusNoContent:
			return nil
		case http.StatusOK, http.StatusCreated, http.StatusAccepted:
			// An SSO portal or a frontend fallback can return 200 to an
			// incorrect hook. Never advance that subscription's cursor.
			media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
			head, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
			if err != nil || media == "text/html" || media == "application/xhtml+xml" || bytes.HasPrefix(bytes.TrimSpace(head), []byte("<")) {
				return relaySendError
			}
			return nil
		default:
			return relaySendError
		}
	}
	if resp.StatusCode != 200 {
		return relaySendError
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	if err != nil || len(body) > 8192 {
		return relaySendError
	}
	if r.format == "slack" {
		if string(bytes.TrimSpace(body)) == "ok" {
			return nil
		}
		return relaySendError
	}
	if !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(body))) {
		return relaySendError
	}
	var result map[string]json.RawMessage
	if json.Unmarshal(body, &result) != nil {
		return relaySendError
	}
	field := "errcode"
	if r.format == "feishu" {
		field = "code"
	}
	if string(result[field]) != "0" {
		return relaySendError
	}
	return nil
}
