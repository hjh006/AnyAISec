// Package aidrsignal defines the metadata-only AIDR ingestion contract.
package aidrsignal

import (
	"regexp"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

const Path = "/api/v1/aidr/signals"

type Report struct {
	EventRef   string    `json:"eventRef"`
	EntityRef  string    `json:"entityRef"`
	Source     string    `json:"source"`
	Kind       string    `json:"kind"`
	Severity   string    `json:"severity"`
	Product    string    `json:"product"`
	ObservedAt time.Time `json:"observedAt"`
}

type Receipt struct {
	ID         int64     `json:"id"`
	EventRef   string    `json:"eventRef"`
	ReceivedAt time.Time `json:"receivedAt"`
	Replayed   bool      `json:"replayed"`
}

var reference = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (r Report) Channel() string {
	switch r.Source {
	case "browser", "coding", "desktop":
		return "endpoint"
	default:
		return r.Source
	}
}

func (r Report) Valid() bool {
	if !reference.MatchString(r.EventRef) || !reference.MatchString(r.EntityRef) ||
		r.ObservedAt.IsZero() || r.Severity != "P1" && r.Severity != "P2" && r.Severity != "P3" {
		return false
	}
	switch r.Source {
	case "browser":
		return r.Product == "managed_form" && (r.Kind == "ai_usage" && r.Severity == "P3" || r.Kind == "policy_block" && r.Severity == "P2")
	case "coding", "desktop":
		return aiendpointdiscovery.ProcessSource(r.Product) == r.Source && (r.Kind == "process_start" || r.Kind == "process_stop") && r.Severity == "P3"
	case "edr":
		return r.Product == r.Source && r.Kind == "endpoint_alert"
	case "xdr", "siem":
		return r.Product == r.Source && r.Kind == "correlated_alert"
	case "identity":
		return r.Product == r.Source && r.Kind == "identity_risk"
	}
	return false
}
