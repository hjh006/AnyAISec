package agentpoll

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

const (
	PreflightPath   = "/api/v1/automation/feeds/preflight"
	PreflightHeader = "X-Scarlet-Feed"
	Ready           = "平台来源授权核对通过，未读取客户接口或写入观测。"
)

type Scope struct {
	Channel      string `json:"channel"`
	NamespaceRef string `json:"namespaceRef,omitempty"`
	AssetID      int64  `json:"assetId,omitempty"`
}

type PreflightRequest struct {
	Scope
	Nonce string `json:"nonce"`
}

// Use only the already validated platform endpoint. A stale response cannot
// authorize a new cycle. A preflight is neither a heartbeat nor an observation.
func (s Scope) Preflight(ctx context.Context, client *http.Client, platform, token string) error {
	denied := errors.New("未确认平台授权，请核对平台版本、来源令牌与授权范围。本轮未读取客户接口")
	u, err := url.Parse(platform)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || token == "" {
		return denied
	}
	u.Path, u.RawPath = PreflightPath, ""
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return denied
	}
	input := PreflightRequest{s, hex.EncodeToString(nonce[:])}
	body, err := json.Marshal(input)
	if err != nil {
		return denied
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return denied
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cache-Control", "no-store")
	direct := *client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	direct.Jar = nil
	resp, err := direct.Do(r)
	if err != nil {
		return denied
	}
	defer resp.Body.Close()
	if d := RetryAfter(resp); d > 0 {
		return WaitError{Err: denied, After: d}
	}
	if resp.StatusCode != http.StatusNoContent || len(resp.Header.Values(PreflightHeader)) != 1 || resp.Header.Get(PreflightHeader) != "v1."+input.Nonce {
		return denied
	}
	return nil
}
