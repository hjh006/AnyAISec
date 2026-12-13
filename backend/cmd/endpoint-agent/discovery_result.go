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

func (c *endpointClient) discoveryResult(local aiendpointdiscovery.Report) (aiendpointdiscovery.Report, error) {
	local.DeviceRef, local.ObservedAt = c.device, c.now().UTC().Truncate(time.Microsecond)
	if err := local.Validate(); err != nil {
		return aiendpointdiscovery.Report{}, err
	}
	result := local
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
	if err := report.ValidateResult(); err != nil {
		return err
	}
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
	bad := errors.New("invalid AI discovery acknowledgement")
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
