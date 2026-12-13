package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func validatePlatform(endpoint string, allowLoopback, localDocker bool) error {
	u, e := url.Parse(endpoint)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" {
		return errors.New("SCARLET_URL无效")
	}
	if localDocker {
		if u.Scheme != "http" || u.Host != "app:8080" || (u.Path != "" && u.Path != "/") {
			return errors.New("本地Docker模式的平台仅允许http://app:8080")
		}
		return nil
	}
	if u.Scheme == "https" {
		return nil
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "http" || !allowLoopback || ip == nil || !ip.IsLoopback() {
		return errors.New("平台连接要求HTTPS；本地开发须显式允许字面回环地址")
	}
	return nil
}

type platformClient struct {
	client          *http.Client
	endpoint, token string
}

const discoveryResultsPath = "/api/v1/discovery-agent/results"

var errPlatformUnavailable = errors.New("平台暂时不可用")
var errInvalidPlatformResponse = errors.New("平台响应无效")

func (p platformClient) post(ctx context.Context, path string, body []byte, output any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.endpoint, "/")+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("平台请求无效")
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return errPlatformUnavailable
	}
	defer resp.Body.Close()
	if d := agentpoll.RetryAfter(resp); d > 0 {
		return agentpoll.WaitError{Err: errors.New("平台忙，将按响应延迟轮询"), After: d}
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusRequestTimeout, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		if resp.Header.Get("Retry-After") == "" {
			return fmt.Errorf("%w (%d)", errPlatformUnavailable, resp.StatusCode)
		}
		fallthrough
	default:
		return fmt.Errorf("平台拒绝任务请求(%d)", resp.StatusCode)
	}
	const maxSize = 4 << 20
	response, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return errPlatformUnavailable
	}
	if len(response) > maxSize || !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(response))) || json.Unmarshal(response, output) != nil {
		return errInvalidPlatformResponse
	}
	return nil
}

func (p platformClient) claim(ctx context.Context) (*store.DiscoveryClaim, error) {
	var envelope struct {
		Claim json.RawMessage `json:"claim"`
	}
	if err := p.post(ctx, discoveryResultsPath+"/claim", []byte("{}"), &envelope); err != nil {
		return nil, err
	}
	var claim *store.DiscoveryClaim
	if json.Unmarshal(envelope.Claim, &claim) != nil {
		return nil, errInvalidPlatformResponse
	}
	if claim != nil {
		if claim.SourceID < 1 || claim.Revision < 1 || len(claim.RunRef) != 32 {
			return nil, errInvalidPlatformResponse
		}
		if _, err := hex.DecodeString(claim.RunRef); err != nil {
			return nil, errInvalidPlatformResponse
		}
	}
	return claim, nil
}

func (p platformClient) submit(ctx context.Context, submission store.DiscoverySubmission) error {
	body, err := json.Marshal(submission)
	if err != nil {
		return errors.New("结果编码失败")
	}
	// Keep one in-memory payload and reserve time for the claim and the
	// bounded customer-side scan within the two-minute lease.
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var receipt store.DiscoveryRun
	for _, delay := range [...]time.Duration{0, 250 * time.Millisecond, time.Second} {
		if delay != 0 {
			select {
			case <-ctx.Done():
				return errPlatformUnavailable
			case <-time.After(delay):
			}
		}
		err = p.post(ctx, discoveryResultsPath, body, &receipt)
		if !errors.Is(err, errPlatformUnavailable) {
			break
		}
	}
	if err != nil {
		return err
	}
	if receipt.ID < 1 || receipt.SourceID != submission.SourceID || receipt.Revision != submission.Revision ||
		receipt.RunRef != submission.RunRef || receipt.Status != submission.Status {
		return errInvalidPlatformResponse
	}
	return nil
}

func (p platformClient) preflight(ctx context.Context, a *localDiscovery) (int, error) {
	var out store.DiscoveryRequirements
	if err := p.post(ctx, discoveryResultsPath+"/preflight", []byte("{}"), &out); err != nil {
		return 0, err
	}
	if out.Revision < 1 || out.Config.Provider == "" || out.Config.Database == "" || len(out.Config.Rules) == 0 || len(out.Config.Rules) > 100+len(collector.BuiltinDiscoveryRules()) {
		return 0, errInvalidPlatformResponse
	}
	for _, r := range out.Config.Rules {
		if r.Expression != "" || r.Dictionary != nil || r.Name != "" {
			return 0, errInvalidPlatformResponse
		}
	}
	c, ok := a.bind(out.Config)
	if !ok {
		return 0, errors.New("任务与本地授权不一致，请核对接入类型、目录密钥、来源与范围")
	}
	if _, err := localRules(c.Rules); err != nil {
		return 0, errors.New("请在客户侧补齐已发布的规则版本，核对 SCARLET_DISCOVERY_RULES 或 SCARLET_DISCOVERY_RULES_FILE")
	}
	return len(c.Rules), nil
}
