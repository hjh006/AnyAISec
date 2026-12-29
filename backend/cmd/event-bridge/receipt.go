package main

import (
	"bytes"
	"encoding/json"
	"github.com/hjh006/scarlet-plume/backend/internal/eventack"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func confirmsDelivery(response *http.Response, body []byte, hostFleet bool) eventack.Status {
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return eventack.Unconfirmed
	}
	const limit = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(raw) > limit || !uniqueObjectKeys(json.NewDecoder(bytes.NewReader(raw)), 16) {
		return eventack.Unconfirmed
	}
	if hostFleet {
		var sent store.HostProtectionSnapshot
		var saved struct {
			ReceivedAt  time.Time `json:"receivedAt"`
			Replayed    *bool     `json:"replayed"`
			NodeRef     string    `json:"nodeRef"`
			ObservedAt  time.Time `json:"observedAt"`
			FleetStatus string    `json:"fleetStatus"`
		}
		if json.Unmarshal(body, &sent) == nil && json.Unmarshal(raw, &saved) == nil &&
			saved.Replayed != nil && !saved.ReceivedAt.IsZero() && sent.NodeRef != "" && saved.NodeRef == sent.NodeRef &&
			!sent.ObservedAt.IsZero() && saved.ObservedAt.Equal(sent.ObservedAt.Truncate(time.Microsecond)) &&
			sent.Fleet.Status != "" && saved.FleetStatus == sent.Fleet.Status {
			return eventack.Confirmed
		}
		return eventack.Unconfirmed
	}
	var sent store.SecurityEventInput
	if json.Unmarshal(body, &sent) != nil {
		return eventack.Unconfirmed
	}
	return eventack.Verify(sent, raw)
}
