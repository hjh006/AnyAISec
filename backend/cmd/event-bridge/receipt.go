package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func confirmsDelivery(response *http.Response, body []byte, hostFleet bool) bool {
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}
	const limit = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(raw) > limit || !uniqueObjectKeys(json.NewDecoder(bytes.NewReader(raw)), 16) {
		return false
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
		return json.Unmarshal(body, &sent) == nil && json.Unmarshal(raw, &saved) == nil &&
			saved.Replayed != nil && !saved.ReceivedAt.IsZero() && sent.NodeRef != "" && saved.NodeRef == sent.NodeRef &&
			!sent.ObservedAt.IsZero() && saved.ObservedAt.Equal(sent.ObservedAt.Truncate(time.Microsecond)) &&
			sent.Fleet.Status != "" && saved.FleetStatus == sent.Fleet.Status
	}
	var sent store.SecurityEventInput
	var saved struct {
		Event    store.OperationsSecurityEvent `json:"event"`
		Replayed *bool                         `json:"replayed"`
	}
	if json.Unmarshal(body, &sent) != nil || json.Unmarshal(raw, &saved) != nil || saved.Replayed == nil ||
		saved.Event.ID < 1 || saved.Event.SourceID < 1 || saved.Event.AssetID < 1 || sent.EventID == "" || sent.ObservedAt.IsZero() {
		return false
	}
	// The server assigns the source asset when omitted, defaults the outcome,
	// and stores the measured time with PostgreSQL microsecond precision.
	if sent.AssetID == 0 {
		sent.AssetID = saved.Event.AssetID
	}
	if sent.Outcome == "" {
		sent.Outcome = "observed"
	}
	sent.Method = strings.ToUpper(sent.Method)
	sent.ObservedAt = sent.ObservedAt.UTC().Truncate(time.Microsecond)
	saved.Event.ObservedAt = saved.Event.ObservedAt.UTC()
	if sent.DataContext != nil && sent.DataContext.Categories == nil {
		sent.DataContext.Categories = []string{}
	}
	return reflect.DeepEqual(sent, saved.Event.SecurityEventInput)
}
