package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

// Only bounded status codes, counts, timestamps and the platform asset ID.
func deliverArtifactCheck(ctx context.Context, client *http.Client, endpoint, token string, v store.ArtifactCheck) error {
	failed := errors.New("制品检查回执未确认，请核对授权、平台版本和时钟")
	u, e := url.Parse(endpoint)
	if e != nil {
		return failed
	}
	u.Path, u.RawPath = store.ArtifactCheckPath, ""
	body, e := json.Marshal(v)
	if e != nil {
		return failed
	}
	for i := range 3 {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(i) * 250 * time.Millisecond):
			}
		}
		r, e := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
		if e != nil {
			return failed
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		resp, e := client.Do(r)
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusNoContent && len(resp.Header.Values(store.ArtifactReceiptHeader)) == 1 && resp.Header.Get(store.ArtifactReceiptHeader) == v.Receipt() {
			return nil
		}
		if d := agentpoll.RetryAfter(resp); d > 0 {
			return agentpoll.WaitError{Err: failed, After: d}
		}
		if resp.StatusCode < 500 && resp.StatusCode != 429 && resp.StatusCode != 408 {
			return failed
		}
	}
	return failed
}

func (p *artifactPull) report(ctx context.Context, at time.Time, findings int, sourceErr error) error {
	v := store.ArtifactCheck{Method: "scanner_report", Kind: p.pin.Kind, AssetID: p.assetID, IntervalSeconds: int(p.interval / time.Second),
		CheckedAt: time.Now().UTC().Truncate(time.Microsecond), Status: "error"}
	if sourceErr == nil {
		v.ScannedAt = &at
		v.Status = "no_findings"
		if findings > 0 {
			v.Status = "findings"
			v.Findings = findings
		}
	}
	if e := deliverArtifactCheck(ctx, p.client, p.endpoint, p.token, v); e != nil {
		var wait agentpoll.WaitError
		if errors.As(sourceErr, &wait) {
			return agentpoll.WaitError{Err: e, After: max(wait.After, agentpoll.Delay(p.interval, 1, e))}
		}
		return e
	}
	return sourceErr
}
