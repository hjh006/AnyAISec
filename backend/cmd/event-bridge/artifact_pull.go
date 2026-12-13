package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
)

func projectFindings(raw []byte, pin artifactScanPin, assetID int64) ([][]byte, time.Time, error) {
	events, err := projectArtifactScan(raw, pin, assetID, time.Now())
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(events) == 0 {
		// The report passed the same pin, time and structure checks as a positive finding.
		var stamp artifactScanReport
		if err := json.Unmarshal(raw, &stamp); err != nil {
			return nil, time.Time{}, errors.New("invalid scan timestamp")
		}
		return nil, stamp.ObservedAt.UTC().Truncate(time.Microsecond), nil
	}
	bodies := make([][]byte, 0, len(events))
	for _, event := range events {
		body, err := json.Marshal(event)
		if err != nil {
			return nil, time.Time{}, errors.New("could not project AI artifact finding")
		}
		bodies = append(bodies, body)
	}
	return bodies, events[0].ObservedAt, nil
}

// The only in-memory retry state is one bounded batch of projected findings.
// The source must retain the latest report across restarts. Stable event IDs
// make re-delivery safe when a process stops before its receipt is observed.
type artifactPull struct {
	feed            agentpoll.Feed
	client          *http.Client
	pin             artifactScanPin
	assetID         int64
	endpoint, token string
	pending         [][]byte
	digest          [sha256.Size]byte
	expires         time.Time
	interval        time.Duration
}

func (p *artifactPull) flush(ctx context.Context) error {
	for len(p.pending) > 0 {
		if err := deliverSecurityEventContext(ctx, p.client, p.endpoint, p.token, p.pending[0]); err != nil {
			return err
		}
		p.pending[0] = nil
		p.pending = p.pending[1:]
	}
	return nil
}

func (p *artifactPull) preflight(ctx context.Context) error {
	return (agentpoll.Scope{Channel: "artifact", AssetID: p.assetID}).Preflight(ctx, p.client, p.endpoint, p.token)
}

func (p *artifactPull) collect(ctx context.Context) error {
	if len(p.pending) > 0 {
		if time.Now().After(p.expires) {
			p.pending = nil
			p.digest = [sha256.Size]byte{}
			return errors.New("unconfirmed artifact findings expired; check source receipts and re-scan")
		}
		if err := p.preflight(ctx); err != nil {
			return err
		}
		if err := p.flush(ctx); err != nil {
			return err
		}
	}
	if err := p.preflight(ctx); err != nil {
		return err
	}
	raw, err := p.feed.Fetch(ctx, p.client, artifactScanMaxBytes)
	if err != nil {
		return p.report(ctx, time.Time{}, 0, err)
	}
	bodies, observedAt, err := projectFindings(raw, p.pin, p.assetID)
	if err != nil || len(bodies) == 0 {
		return p.report(ctx, observedAt, 0, err)
	}
	h := sha256.New()
	for _, body := range bodies {
		h.Write(body)
	}
	digest := [sha256.Size]byte(h.Sum(nil))
	if digest != p.digest {
		p.expires = observedAt.Add(7 * 24 * time.Hour)
		p.digest, p.pending = digest, bodies
		if err := p.flush(ctx); err != nil {
			return err
		}
	}
	return p.report(ctx, observedAt, len(bodies), nil)
}
