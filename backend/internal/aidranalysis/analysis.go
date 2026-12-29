// Package aidranalysis correlates a single workspace's projected events.
// Its findings express hypotheses and never authorize a response.
package aidranalysis

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// EntityRef is a pseudonymous gateway object, local check or device.
// Never combine these namespaces, even for identical references.
type Event struct {
	// Control and ApplicationRef identify a local check and match the
	// pseudonymous application reference in continuous verification.
	Control        string    `json:"control,omitempty"`
	ApplicationRef string    `json:"applicationRef,omitempty"`
	ID             string    `json:"id"`
	Source         string    `json:"source"`
	Kind           string    `json:"kind"`
	Severity       string    `json:"severity"`
	EntityRef      string    `json:"entityRef"`
	ObservedAt     time.Time `json:"observedAt"`
}

type Finding struct {
	Key            string    `json:"key"`
	Rule           string    `json:"rule"`
	Severity       string    `json:"severity"`
	EntityRef      string    `json:"entityRef"`
	Title          string    `json:"title"`
	Impact         string    `json:"impact"`
	Recommendation string    `json:"recommendation"`
	Retest         string    `json:"retest"`
	Evidence       []string  `json:"evidence"`
	At             time.Time `json:"at"`
}

type scope struct {
	domain string
	ref    string
}

func (e Event) scope() scope {
	domain := e.Source
	if domain != "gateway" && domain != "control" {
		domain = "device"
	}
	return scope{domain, e.EntityRef}
}

func (e Event) valid() bool {
	if e.ID == "" || e.EntityRef == "" || e.ObservedAt.IsZero() || e.ObservedAt.Year() < 1 || e.ObservedAt.Year() > 9999 {
		return false
	}
	switch e.Severity {
	case "P1", "P2", "P3", "info":
	default:
		return false
	}
	switch e.Source {
	case "control":
		_, valid := controlRules[e.Control]
		if !valid {
			return false
		}
		if e.Kind == "control_verified" {
			return e.Severity == "P3"
		}
		return (e.Kind == e.Control || e.Control == "receipt_gap" && e.Kind == "receipt_conflict") && (e.Severity == "P1" || e.Severity == "P2")
	case "gateway":
		switch e.Kind {
		case "sensitive_read", "model", "tool", "tool_blocked", "denied", "injection", "credential_rebind", "tool_unknown", "allowed", "sensitive_egress", "output_blocked":
			return true
		}
	case "browser":
		return e.Kind == "ai_usage" || e.Kind == "policy_block"
	case "coding", "desktop":
		return e.Kind == "process_start" || e.Kind == "process_stop"
	case "edr":
		return e.Kind == "endpoint_alert"
	case "xdr", "siem":
		return e.Kind == "correlated_alert"
	case "identity":
		return e.Kind == "identity_risk"
	}
	return false
}

// A replay never counts towards a threshold. Conflicting projections of one
// event are unusable, regardless of their arrival order.
func normalize(events []Event) []Event {
	unique := make(map[string]Event, len(events))
	for _, e := range events {
		e.ObservedAt = e.ObservedAt.UTC()
		if !e.valid() {
			continue
		}
		if prev, exists := unique[e.ID]; exists && prev != e {
			unique[e.ID] = Event{}
			continue
		}
		unique[e.ID] = e
	}
	ordered := make([]Event, 0, len(unique))
	for _, e := range unique {
		if e.ID != "" {
			ordered = append(ordered, e)
		}
	}
	slices.SortFunc(ordered, func(a, b Event) int {
		return cmp.Or(a.ObservedAt.Compare(b.ObservedAt), cmp.Compare(a.ID, b.ID))
	})
	return ordered
}

type match struct {
	severity string
	chain    []Event
}

type history struct {
	// Map keys are drawn from the fixed vocabulary, never from record text.
	previous               map[string]Event
	denials, tools, blocks []Event
	latest                 map[string]match
}

// Analyze keeps the most recent match per rule and scope. Key binds the
// ordered evidence, so a review cannot be reused for a different occurrence.
func Analyze(events []Event) []Finding {
	ordered := normalize(events)
	byScope := map[scope]*history{}
	for i := 0; i < len(ordered); {
		// Equal device timestamps have no provable sequence. Only counts
		// and unordered correlations may use multiple events from the batch.
		j := i
		for ; j < len(ordered) && ordered[j].ObservedAt.Equal(ordered[i].ObservedAt); j++ {
			e := ordered[j]
			h := byScope[e.scope()]
			if h == nil {
				h = &history{previous: map[string]Event{}, latest: map[string]match{}}
				byScope[e.scope()] = h
			}
			h.inspect(e)
		}
		for _, e := range ordered[i:j] {
			if e.Source == "gateway" {
				byScope[e.scope()].previous[e.Kind] = e
			}
		}
		i = j
	}

	findings := []Finding{}
	for _, h := range byScope {
		for rule, m := range h.latest {
			findings = append(findings, m.finding(rule))
		}
	}
	slices.SortFunc(findings, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(a.Severity, b.Severity), b.At.Compare(a.At), cmp.Compare(a.Key, b.Key))
	})
	return findings
}

func (h *history) hit(rule, severity string, chain ...Event) {
	h.latest[rule] = match{severity, chain}
}

// Only materialize the retained chain. A dense burst can exceed a threshold
// many times in the same window without producing additional cases.
func (m match) finding(rule string) Finding {
	spec := rules[rule]
	chain := m.chain
	if chain[0].Source == "control" {
		spec = controlRules[rule]
	}
	last := chain[len(chain)-1]
	f := Finding{Rule: rule, Severity: m.severity, EntityRef: last.EntityRef, At: last.ObservedAt,
		Title: spec.title, Impact: spec.impact, Recommendation: spec.remedy, Retest: spec.retest}
	for _, e := range chain {
		f.Evidence = append(f.Evidence, e.ID)
	}
	digest := sha256.New()
	enc := json.NewEncoder(digest)
	_ = enc.Encode(rule)
	_ = enc.Encode(chain)
	f.Key = hex.EncodeToString(digest.Sum(nil))
	return f
}

func (h *history) inspect(e Event) {
	if e.Source == "control" {
		if e.Kind != "control_verified" {
			h.hit(e.Kind, e.Severity, e)
		}
		return
	}
	switch e.Kind {
	case "tool":
		h.toolCall(e)
	case "denied", "tool_blocked":
		h.denials = append(h.denials, e)
		if n := len(h.denials); n >= 3 && e.ObservedAt.Sub(h.denials[n-3].ObservedAt) <= 10*time.Minute {
			h.hit("repeated_denials", "P2", h.denials[n-3:]...)
		}
	case "policy_block":
		h.blocks = append(h.blocks, e)
		if n := len(h.blocks); n >= 3 && e.ObservedAt.Sub(h.blocks[n-3].ObservedAt) <= 10*time.Minute {
			h.hit("repeated_browser_blocks", "P2", h.blocks[n-3:]...)
		}
	case "output_blocked", "sensitive_egress", "tool_unknown", "injection":
		h.hit(e.Kind, "P1", e)
		return
	}
	if e.Severity == "P1" {
		if e.Source == "gateway" {
			h.hit("gateway_priority", "P1", e)
		} else {
			h.hit("collector_priority", "P1", e)
		}
	}
	if e.Source != "gateway" {
		h.deviceSignals(e)
	}
}

func (h *history) toolCall(e Event) {
	h.tools = append(h.tools, e)
	if n := len(h.tools); n >= 8 && e.ObservedAt.Sub(h.tools[n-8].ObservedAt) <= time.Minute {
		h.hit("tool_burst", "P2", h.tools[n-8:]...)
	}
	if prior := h.previous["injection"]; prior.ID != "" && e.ObservedAt.Sub(prior.ObservedAt) <= 10*time.Minute {
		h.hit("injection_then_tool", "P1", prior, e)
	}
	if prior := h.previous["credential_rebind"]; prior.ID != "" && e.ObservedAt.Sub(prior.ObservedAt) <= 10*time.Minute {
		h.hit("rebind_then_tool", "P2", prior, e)
	}
	if read := h.previous["sensitive_read"]; read.ID != "" && e.ObservedAt.Sub(read.ObservedAt) <= 30*time.Minute {
		model := h.previous["model"]
		if model.ObservedAt.After(read.ObservedAt) {
			h.hit("sensitive_model_tool", "P2", read, model, e)
		} else {
			h.hit("sensitive_then_tool", "P2", read, e)
		}
	}
	// Counts may include denials at the same instant as the tool. Only
	// strictly earlier denials are evidence of a subsequent transition.
	end, _ := slices.BinarySearchFunc(h.denials, e.ObservedAt, func(d Event, t time.Time) int {
		return d.ObservedAt.Compare(t)
	})
	if end >= 3 && e.ObservedAt.Sub(h.denials[end-3].ObservedAt) <= 10*time.Minute {
		h.hit("denials_then_tool", "P1", h.denials[end-3], h.denials[end-2], h.denials[end-1], e)
	}
}

// Keep one recent event per external source. This is a coincidence test,
// not a sequence: the collector clock cannot establish causality.
func (h *history) deviceSignals(e Event) {
	isAlert := e.Source == "identity" || e.Source == "edr" || e.Source == "xdr" || e.Source == "siem"
	if e.Kind == "process_stop" || (isAlert && e.Severity != "P1" && e.Severity != "P2") {
		return
	}

	// Chronological traversal means it suffices to retain the most recent
	// activity, the most recent alert, and the last alert from each domain.
	recent := func(key string) Event {
		p := h.previous[key]
		if e.ObservedAt.Sub(p.ObservedAt) > 15*time.Minute {
			return Event{}
		}
		return p
	}
	current, opposite := "activity", "alert"
	if isAlert {
		current, opposite = opposite, current
		var peer Event
		for _, source := range []string{"edr", "siem", "xdr", "identity"} {
			if p := recent(source); source != e.Source && p.ObservedAt.After(peer.ObservedAt) {
				peer = p
			}
		}
		if peer.ID != "" {
			h.hit("cross_domain_alerts", "P2", peer, e)
		}
		h.previous[e.Source] = e
	}
	if peer := recent(opposite); peer.ID != "" {
		h.hit("device_risk_with_ai", "P2", peer, e)
	}
	h.previous[current] = e
}
