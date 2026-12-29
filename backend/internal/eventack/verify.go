// Package eventack binds a projected event to its exact platform response.
package eventack

import (
	jsonv2 "encoding/json/v2"
	"reflect"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

type Status uint8

const (
	Unconfirmed Status = iota
	Confirmed
	// Detached means the event was accepted but transfer correlation was not.
	// Resending the same event cannot attach an unregistered source retroactively.
	Detached
)

func Verify(sent store.SecurityEventInput, raw []byte) Status {
	var saved struct {
		Event    store.OperationsSecurityEvent `json:"event"`
		Replayed *bool                         `json:"replayed"`
	}
	if jsonv2.Unmarshal(raw, &saved, jsonv2.RejectUnknownMembers(true)) != nil || saved.Replayed == nil ||
		saved.Event.ID < 1 || saved.Event.SourceID < 1 || saved.Event.AssetID < 1 || sent.EventID == "" || sent.ObservedAt.IsZero() {
		return Unconfirmed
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
		c := *sent.DataContext
		c.Categories = []string{}
		sent.DataContext = &c
	}
	sent.EndpointReplay = false
	if !reflect.DeepEqual(sent, saved.Event.SecurityEventInput) {
		return Unconfirmed
	}
	if sent.Transfer != nil && (saved.Event.TransferAttached == nil || !*saved.Event.TransferAttached) {
		return Detached
	}
	return Confirmed
}
