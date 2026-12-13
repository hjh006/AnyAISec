// Package agentpoll runs bounded, read-only pulls inside a customer's approved
// environment. The platform never specifies the URL or the read credential.
package agentpoll

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Feed struct{ endpoint, token string }

func Client() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DisableCompression = true
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return &http.Client{Transport: t, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func FixedURL(raw string, local bool) (*url.URL, error) {
	u, e := url.Parse(raw)
	invalid := errors.New("请配置明确的 HTTPS 地址，不能包含账号、查询参数或片段")
	if e != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || strings.IndexFunc(u.Path, func(r rune) bool { return r < 32 || r == 127 || r == '\\' }) >= 0 || strings.Contains(u.Path+"/", "/../") || strings.Contains(u.Path+"/", "/./") {
		return nil, invalid
	}
	if strings.HasSuffix(u.Host, ":") || strings.Contains(u.Hostname(), "%") {
		return nil, invalid
	}
	if port := u.Port(); port != "" {
		v, err := strconv.Atoi(port)
		if err != nil || v < 1 || v > 65535 || strconv.Itoa(v) != port {
			return nil, invalid
		}
	}
	if u.Scheme != "https" && !(local && u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, invalid
	}
	return u, nil
}

// SameEndpoint also matches explicit default ports, a DNS root suffix and
// canonical IP forms. Source and reporting credentials are kept separate.
func SameEndpoint(u, p *url.URL) bool {
	address := func(v *url.URL) string {
		name := strings.ToLower(strings.TrimSuffix(v.Hostname(), "."))
		if ip := net.ParseIP(name); ip != nil {
			name = ip.String()
		}
		port := v.Port()
		if port == "" {
			if v.Scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		return net.JoinHostPort(name, port)
	}
	return address(u) == address(p)
}

func NewFeed(endpoint, token, origin, platformToken string, local bool) (Feed, error) {
	u, e := FixedURL(endpoint, local)
	if e != nil {
		return Feed{}, e
	}
	p, e := FixedURL(origin, local)
	if e != nil || p.Path != "" && p.Path != "/" || SameEndpoint(u, p) {
		return Feed{}, errors.New("请分别指定客户侧只读接口和平台地址")
	}
	if token == "" || platformToken == "" || token == platformToken || len(token) > 8192 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return Feed{}, errors.New("客户接口需要单独的只读令牌")
	}
	return Feed{u.String(), token}, nil
}

var ErrSource = errors.New("客户侧接口未返回符合约定的 JSON，未更新结果")

func (f Feed) Fetch(ctx context.Context, client *http.Client, limit int64) ([]byte, error) {
	if f.token == "" {
		return nil, ErrSource
	}
	return FetchJSON(ctx, client, f.endpoint, f.token, limit)
}

// FetchJSON accepts a validated, fixed customer endpoint. Some existing
// application metadata APIs rely on network-level access without a token.
func FetchJSON(ctx context.Context, client *http.Client, endpoint, token string, limit int64) ([]byte, error) {
	if limit < 1 || limit > 16<<20 {
		return nil, ErrSource
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if e != nil {
		return nil, ErrSource
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-cache, no-store")
	resp, e := client.Do(req)
	if e != nil {
		return nil, ErrSource
	}
	defer resp.Body.Close()
	if d := RetryAfter(resp); d > 0 {
		return nil, WaitError{ErrSource, d}
	}
	typ, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	age := resp.Header.Get("Age")
	if resp.StatusCode != 200 || e != nil || typ != "application/json" || resp.ContentLength > limit ||
		len(resp.Header.Values("Content-Type")) != 1 || len(resp.Header.Values("Content-Encoding")) != 0 || len(resp.Header.Values("Age")) > 1 || age != "" && age != "0" {
		return nil, ErrSource
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || int64(len(body)) > limit {
		return nil, ErrSource
	}
	return body, nil
}
