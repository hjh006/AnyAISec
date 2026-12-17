package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

var errDiscoveryReceipt = errors.New("invalid AI discovery acknowledgement")

// The desktop UI receives only a closed set of codes. Never pass response
// bodies, credentials, host names or transport diagnostics to its status log.
func discoveryErrorCode(err error) string {
	var rejected endpointHTTPError
	switch {
	case errors.Is(err, errEndpointUnavailable):
		return "unreachable"
	case errors.Is(err, errDiscoveryReceipt):
		return "receipt"
	case errors.As(err, &rejected):
		switch rejected.status {
		case http.StatusUnauthorized:
			return "credentials"
		case http.StatusForbidden:
			return "forbidden"
		case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusGone, http.StatusUnsupportedMediaType, http.StatusUpgradeRequired:
			return "incompatible"
		case http.StatusBadRequest:
			return "invalid"
		case http.StatusConflict:
			return "conflict"
		case http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
			return "limit"
		case http.StatusRequestTimeout, http.StatusTooManyRequests:
			return "service"
		}
		if rejected.status >= 500 && rejected.status < 600 {
			return "service"
		}
		return "unknown"
	default:
		return "setup"
	}
}

func previewDiscovery(w io.Writer, local aiendpointdiscovery.Report) error {
	// Never load enrollment credentials or instantiate a network client.
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return errors.New("preview identity unavailable")
	}
	c := &endpointClient{key: key[:], scope: "offline-preview"}
	c.device = c.ref("device", "preview")
	report, err := c.discoveryResult(local)
	if err != nil {
		return err
	}
	return writeDiscoverySummary(w, report, true)
}

func writeDiscoverySummary(w io.Writer, report aiendpointdiscovery.Report, preview bool) error {
	version := 1
	if preview {
		version = 0
	} // Cannot become a desktop success receipt.
	return json.NewEncoder(w).Encode(struct {
		Version     int                             `json:"version"`
		Preview     bool                            `json:"preview,omitempty"`
		Tools       []string                        `json:"tools"`
		Skills      []aiendpointdiscovery.Skill     `json:"skills"`
		ProcessScan string                          `json:"processScan"`
		SkillScans  []aiendpointdiscovery.SkillScan `json:"skillScans"`
		Assets      *aiendpointdiscovery.Assets     `json:"assets,omitempty"`
	}{version, preview, report.Tools, report.Skills, report.ProcessScan, report.SkillScans, report.Assets})
}

func (c *endpointClient) discoveryResult(local aiendpointdiscovery.Report) (aiendpointdiscovery.Report, error) {
	local.DeviceRef, local.ObservedAt = c.device, c.now().UTC().Truncate(time.Microsecond)
	if err := local.Validate(); err != nil {
		return aiendpointdiscovery.Report{}, err
	}
	result := local
	result.Assets = local.Assets.Project(func(digest string) string {
		return c.ref("ai-discovery-model-v1", c.device+"\x00"+digest)[:32]
	})
	result.Skills = make([]aiendpointdiscovery.Skill, 0, len(local.Skills))
	for _, skill := range local.Skills {
		result.Skills = append(result.Skills, c.privateSkill(skill))
	}
	// Collection order comes from the local directory names.
	slices.SortFunc(result.Skills, func(a, b aiendpointdiscovery.Skill) int {
		if order := strings.Compare(a.Runtime, b.Runtime); order != 0 {
			return order
		}
		return strings.Compare(a.Name, b.Name)
	})
	return result, result.ValidateResult()
}

func (c *endpointClient) privateSkill(skill aiendpointdiscovery.Skill) aiendpointdiscovery.Skill {
	identity := strings.Join([]string{c.device, skill.Runtime, skill.Name}, "\x00")
	skill.Name = "skill-" + c.ref("ai-discovery-skill-v1", identity)[:32]
	if skill.MarkerDigest != "" {
		skill.MarkerDigest = c.ref("ai-discovery-marker-v1", identity+"\x00"+skill.MarkerDigest)
	}
	return skill
}

func (c *endpointClient) reportDiscovery(ctx context.Context, report aiendpointdiscovery.Report) error {
	return c.deliverDiscovery(ctx, report, time.Second)
}

// Retain a single immutable observation across transient failures. Each
// attempt challenges the server independently, including a replay receipt.
func (c *endpointClient) deliverDiscovery(ctx context.Context, report aiendpointdiscovery.Report, base time.Duration) error {
	if err := report.ValidateResult(); err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := c.sendDiscovery(ctx, report)
		var rejected endpointHTTPError
		retry := errors.Is(err, errEndpointUnavailable)
		if errors.As(err, &rejected) {
			switch rejected.status {
			case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				retry = true
			}
		}
		if !retry || attempt >= 2 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(base << attempt):
		}
	}
}

func (c *endpointClient) sendDiscovery(ctx context.Context, report aiendpointdiscovery.Report) error {
	var challenge [16]byte
	if _, err := rand.Read(challenge[:]); err != nil {
		return errors.New("discovery receipt challenge unavailable")
	}
	nonce := hex.EncodeToString(challenge[:])
	response, err := c.send(ctx, http.MethodPost, "/api/v1/endpoint/ai-discovery/results", report, nonce)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return endpointHTTPError{status: response.StatusCode}
	}
	bad := errDiscoveryReceipt
	contentType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || len(response.Header.Values("Content-Type")) != 1 || contentType != "application/json" ||
		response.Header.Get("Content-Encoding") != "" || len(response.Header.Values(receipt.GatewayBindingHeader)) != 1 ||
		response.Header.Get(receipt.GatewayBindingHeader) != receipt.GatewayBinding(nonce, report.DeviceRef) {
		return bad
	}
	const limit = 1024
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(body) > limit || !confirmsDiscovery(body, report) {
		return bad
	}
	return nil
}

func confirmsDiscovery(body []byte, report aiendpointdiscovery.Report) bool {
	var got aiendpointdiscovery.ResultReceipt
	fields := map[string]any{
		"version": &got.Version, "deviceRef": &got.DeviceRef, "observedAt": &got.ObservedAt,
		"receivedAt": &got.ReceivedAt, "replayed": &got.Replayed,
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		dst := fields[name]
		var value json.RawMessage
		if err != nil || !ok || dst == nil || d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, dst) != nil {
			return false
		}
		delete(fields, name)
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') || len(fields) != 0 {
		return false
	}
	_, err := d.Token()
	return err == io.EOF && got.Version == 1 && got.DeviceRef == report.DeviceRef &&
		got.ObservedAt.Equal(report.ObservedAt) && !got.ReceivedAt.IsZero()
}
