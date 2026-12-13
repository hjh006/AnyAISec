package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

type runResult struct {
	Provider   string                          `json:"provider"`
	ObservedAt time.Time                       `json:"observedAt"`
	RunID      string                          `json:"runId"`
	ErrorCode  string                          `json:"errorCode,omitempty"`
	CMDB       *store.CMDBImport               `json:"cmdb,omitempty"`
	Assets     json.RawMessage                 `json:"assets,omitempty"`
	Feishu     *collector.FeishuACLObservation `json:"feishu,omitempty"`
}

type deliveryClient struct {
	http     *http.Client
	endpoint string
	token    string
}

type deliveryRejected struct{ status int }

func (err *deliveryRejected) Error() string {
	return fmt.Sprintf("平台拒绝采集请求（HTTP %d），请核对任务范围和采集凭据", err.status)
}

func directHTTPClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableCompression = true
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func newDelivery(client *http.Client, origin, token string, allowLoopback, localDocker bool) (deliveryClient, error) {
	invalidURL := errors.New("SCARLET_AGENT_URL 须为不含路径、参数或凭据的 HTTPS 地址")
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" ||
		u.ForceQuery || strings.Contains(origin, "#") || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return deliveryClient{}, invalidURL
	}
	if localDocker {
		if origin != "http://app:8080" || allowLoopback {
			return deliveryClient{}, errors.New("本地 Docker 平台地址仅允许 http://app:8080")
		}
	} else if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !allowLoopback || ip == nil || !ip.IsLoopback() {
			return deliveryClient{}, invalidURL
		}
	}
	if len(token) == 0 || len(token) > 1024 || strings.IndexFunc(token, func(r rune) bool {
		return r < 33 || r > 126
	}) >= 0 {
		return deliveryClient{}, errors.New("请通过 SCARLET_AGENT_TOKEN 设置任务令牌")
	}
	u.Path = "/api/v1/automation/runs"
	return deliveryClient{http: client, endpoint: u.String(), token: token}, nil
}

func confirmsRun(r *http.Response, expected runResult) bool {
	const limit = 8192
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || r.StatusCode != http.StatusOK || r.ContentLength > limit {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	var ack struct {
		ID         int64     `json:"id"`
		JobID      int64     `json:"jobId"`
		RunID      string    `json:"runId"`
		ObservedAt time.Time `json:"observedAt"`
		Status     string    `json:"status"`
		Code       string    `json:"code"`
	}
	if err != nil || len(body) > limit || !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(body))) || json.Unmarshal(body, &ack) != nil ||
		ack.ID <= 0 || ack.JobID <= 0 || ack.RunID != expected.RunID || ack.ObservedAt.IsZero() || !ack.ObservedAt.Equal(expected.ObservedAt.UTC().Truncate(time.Microsecond)) {
		return false
	}
	if expected.ErrorCode != "" {
		return ack.Status == "error" && ack.Code == expected.ErrorCode
	}
	if ack.Status == "skipped" && expected.Provider == "cmdb" {
		return ack.Code == "stale_observation"
	}
	if ack.Status == "skipped" && expected.Provider == "feishu" {
		switch ack.Code {
		case "stale_observation", "check_closed", "unchanged", "awaiting_remediation":
			return true
		}
	}
	return ack.Status == "success" && ack.Code == ""
}

func (c deliveryClient) submit(ctx context.Context, result runResult) error {
	body, err := json.Marshal(result)
	if err != nil {
		return errors.New("无法生成采集结果")
	}
	var failure error
	for attempt := range 3 {
		if attempt > 0 && !wait(ctx, time.Duration(attempt)*time.Second) {
			return ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
		if err != nil {
			return errors.New("无法构造采集提交请求")
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Content-Type", "application/json")
		response, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failure = errors.New("无法送达采集结果，请检查平台网络与 TLS")
			continue
		}
		status := response.StatusCode
		confirmed := confirmsRun(response, result)
		response.Body.Close()
		if confirmed {
			return nil
		}
		if delay := agentpoll.RetryAfter(response); delay > 0 {
			return agentpoll.WaitError{Err: errors.New("平台繁忙，已按响应延后采集"), After: delay}
		}
		switch {
		case status >= 200 && status < 300:
			return errors.New("回执与当前采集结果不匹配，未确认送达")
		case status == 408 || status == 425 || status == 429 || status >= 500:
			failure = fmt.Errorf("平台暂时未接收采集结果（HTTP %d）", status)
		default:
			return &deliveryRejected{status: status}
		}
	}
	return failure
}
