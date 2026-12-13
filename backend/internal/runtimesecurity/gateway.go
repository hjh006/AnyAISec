package runtimesecurity

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/telemetryref"
)

var requestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type gatewayEntry struct {
	TransportHop       string             `json:"transportHop,omitempty"`
	ClientIP           string             `json:"clientIp,omitempty"`
	Transport          string             `json:"transport,omitempty"`
	Context            *RuntimeContext    `json:"context,omitempty"`
	ValueFingerprints  []ValueFingerprint `json:"valueFingerprints,omitempty"`
	Method             string             `json:"method"`
	Route              string             `json:"route"`
	Status             json.RawMessage    `json:"status"`
	ObservedAt         time.Time          `json:"observedAt"`
	EventID            string             `json:"eventId"`
	TraceRef           string             `json:"traceRef,omitempty"`
	SpanRef            string             `json:"spanRef,omitempty"`
	SubjectRef         string             `json:"subjectRef,omitempty"`
	DatabaseTargets    []DatabaseTarget   `json:"databaseTargets,omitempty"`
	DataFields         []DataField        `json:"dataFields,omitempty"`
	CaptureWarnings    []string           `json:"captureWarnings,omitempty"`
	AuthState          string             `json:"authState,omitempty"`
	AuthRequired       *bool              `json:"authRequired,omitempty"`
	SecuritySignals    []SecuritySignal   `json:"securitySignals,omitempty"`
	InspectedLocations []string           `json:"inspectedLocations,omitempty"`
}

// ParseGateway accepts a batch of sanitized, vendor-neutral edge observations.
func ParseGateway(raw []byte) ([]Observation, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var entries []gatewayEntry
	if err := dec.Decode(&entries); err != nil || len(entries) == 0 || len(entries) > MaxObservations {
		return nil, ErrInvalidObservation
	}
	var extra json.RawMessage
	if dec.Decode(&extra) != io.EOF {
		return nil, ErrInvalidObservation
	}
	seen := make(map[string]bool, len(entries))
	out := make([]Observation, 0, len(entries))
	for _, e := range entries {
		status, err := strconv.Atoi(strings.Trim(string(e.Status), `"`))
		if err != nil || !requestID.MatchString(e.EventID) || seen[e.EventID] {
			return nil, ErrInvalidObservation
		}
		seen[e.EventID] = true
		obs, err := NormalizeObservation(Observation{ClientIP: e.ClientIP, Transport: e.Transport, TransportHop: e.TransportHop, Context: e.Context, ValueFingerprints: e.ValueFingerprints, Method: e.Method, Route: e.Route, Status: status, ObservedAt: e.ObservedAt, TraceRef: e.TraceRef, SpanRef: e.SpanRef, SubjectRef: e.SubjectRef, DatabaseTargets: e.DatabaseTargets, DataFields: e.DataFields, CaptureWarnings: e.CaptureWarnings, AuthState: e.AuthState, AuthRequired: e.AuthRequired, SecuritySignals: e.SecuritySignals, InspectedLocations: e.InspectedLocations})
		if err != nil {
			return nil, err
		}
		obs.GatewayEventID = e.EventID
		out = append(out, obs)
	}
	return out, nil
}

// GatewayBatchDigests binds the ID set to each normalized event. Internal
// callers predating event IDs continue to use their supplied batch identity.
func GatewayBatchDigests(normalized []Observation) (string, string, error) {
	ids := make([]string, 0, len(normalized))
	events := make(map[string]Observation, len(normalized))
	for _, o := range normalized {
		id := o.GatewayEventID
		if id == "" {
			continue
		}
		if _, duplicate := events[id]; duplicate || !requestID.MatchString(id) {
			return "", "", ErrInvalidObservation
		}
		ids = append(ids, id)
		events[id] = o
	}
	if len(ids) == 0 {
		return "", "", nil
	}
	if len(ids) != len(normalized) {
		return "", "", ErrInvalidObservation
	}
	slices.Sort(ids)
	// IDs are fixed-width. encoding/json sorts the event map keys.
	set := sha256.Sum256([]byte(strings.Join(ids, "")))
	raw, err := json.Marshal(events)
	if err != nil {
		return "", "", err
	}
	payload := sha256.Sum256(raw)
	keyRef := normalized[0].GatewayKeyRef
	for _, o := range normalized {
		if o.GatewayKeyRef != keyRef || (keyRef == "") != (o.GatewayContractRouteRef == "") ||
			keyRef != "" && (!o.GatewayRouteVerified || !requestID.MatchString(keyRef) || !requestID.MatchString(o.GatewayContractRouteRef)) {
			return "", "", ErrInvalidObservation
		}
	}
	if keyRef != "" {
		// Fixed-width IDs and references in sorted event-ID order. Versioning
		// the outer digest preserves the exact historical payload for old senders.
		h := sha256.New()
		_, _ = io.WriteString(h, "scarlet-gateway-contract-receipt-v1\x00")
		_, _ = h.Write(payload[:])
		_, _ = io.WriteString(h, keyRef)
		for _, id := range ids {
			_, _ = io.WriteString(h, id+events[id].GatewayContractRouteRef)
		}
		return hex.EncodeToString(set[:]), hex.EncodeToString(h.Sum(nil)), nil
	}
	return hex.EncodeToString(set[:]), hex.EncodeToString(payload[:]), nil
}

// GatewayLegacyPayloadDigest is used only after GatewayBatchDigests validates
// the full batch. Matching an older receipt cannot attest a newly supplied key.
func GatewayLegacyPayloadDigest(normalized []Observation) string {
	events := make(map[string]Observation, len(normalized))
	for _, o := range normalized {
		events[o.GatewayEventID] = o
	}
	raw, err := json.Marshal(events)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

// TelemetryPrivacyKey stays with the customer. The receiver authenticates the
// source token, so that token cannot also protect identifiers from the receiver.
func TelemetryPrivacyKey(secret, token string) ([]byte, error) {
	if len(secret) < 32 || secret == token {
		return nil, errors.New("set SCARLET_OTLP_PRIVACY_KEY to a separate customer key of at least 32 bytes")
	}
	return []byte(secret), nil
}

const GatewayResultsPath = "/api/v1/runtime/gateway/results"
const gatewayRoutePrefix = "/route-"

// GatewayRouteResult uses the same customer key and literal route template as
// existing gateway-log and OTLP results, so previously accepted aliases still join.
func GatewayRouteResult(key []byte, template string) string {
	if len(key) < 32 || !validRoute(template) {
		return ""
	}
	return gatewayRoutePrefix + telemetryref.Alias(key, "route", template, 16)
}

// GatewayContractRefs binds contract comparisons to the local privacy key. The
// literal route used by previous controls remains independent of this identity.
func GatewayContractRefs(key []byte, template string) (string, string) {
	if len(key) < 32 || !validRoute(template) {
		return "", ""
	}
	return telemetryref.Alias(key, "runtime-contract-key-v1", "epoch", 16), telemetryref.Alias(key, "contract-route-v1", RouteKey(template), 16)
}

func ValidGatewayRouteResult(route string) bool {
	ref, ok := strings.CutPrefix(route, gatewayRoutePrefix)
	return ok && requestID.MatchString(ref)
}

// Only these fields exist on the wire. Source log entries and proxy templates
// are decoded locally; their private fields have no receiver-side JSON member.
type gatewayResult struct {
	KeyRef             string           `json:"keyRef,omitempty"`
	ContractRouteRef   string           `json:"contractRouteRef,omitempty"`
	EventRef           string           `json:"eventRef"`
	RouteRef           string           `json:"routeRef"`
	Method             string           `json:"method"`
	ObservedAt         time.Time        `json:"observedAt"`
	Status             int              `json:"status"`
	Transport          string           `json:"transport,omitempty"`
	TransportHop       string           `json:"transportHop,omitempty"`
	TraceRef           string           `json:"traceRef,omitempty"`
	SpanRef            string           `json:"spanRef,omitempty"`
	DataFields         []DataField      `json:"dataFields,omitempty"`
	CaptureWarnings    []string         `json:"captureWarnings,omitempty"`
	AuthState          string           `json:"authState,omitempty"`
	AuthRequired       *bool            `json:"authRequired,omitempty"`
	SecuritySignals    []SecuritySignal `json:"securitySignals,omitempty"`
	InspectedLocations []string         `json:"inspectedLocations,omitempty"`
}

func ProjectGateway(raw, key []byte) ([]byte, error) {
	if len(key) < 32 {
		return nil, ErrInvalidObservation
	}
	events, err := ParseGateway(raw)
	if err != nil {
		return nil, err
	}
	results := make([]gatewayResult, 0, len(events))
	for _, e := range events {
		for j := range e.DataFields {
			e.DataFields[j].Name = traceLabel(key, "field", e.DataFields[j].Name)
		}
		keyRef, contractRouteRef := GatewayContractRefs(key, e.Route)
		results = append(results, gatewayResult{KeyRef: keyRef, ContractRouteRef: contractRouteRef,
			EventRef: telemetryref.Alias(key, "event", e.GatewayEventID, 16),
			RouteRef: strings.TrimPrefix(GatewayRouteResult(key, e.Route), gatewayRoutePrefix),
			Method:   e.Method, ObservedAt: e.ObservedAt, Status: e.Status, Transport: e.Transport, TransportHop: e.TransportHop,
			TraceRef: telemetryref.Alias(key, "trace", e.TraceRef, 16), SpanRef: telemetryref.Alias(key, "span", e.SpanRef, 8),
			DataFields: e.DataFields, CaptureWarnings: e.CaptureWarnings, SecuritySignals: e.SecuritySignals,
			InspectedLocations: e.InspectedLocations, AuthState: e.AuthState, AuthRequired: e.AuthRequired,
		})
	}
	return json.Marshal(results)
}

// Reject duplicate or case-folded field names before the typed decoder. In
// particular a second reference must not silently override a private first value.
func gatewayResultShape(d *json.Decoder, depth int) bool {
	if depth > 4 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for d.More() {
			name, err := d.Token()
			if err != nil {
				return false
			}
			key, ok := name.(string)
			if !ok || seen[key] {
				return false
			}
			switch key {
			case "keyRef", "contractRouteRef":
				if depth != 1 {
					return false
				}
				value, err := d.Token()
				ref, ok := value.(string)
				if err != nil || !ok || !requestID.MatchString(ref) {
					return false
				}
				seen[key] = true
				continue
			case "eventRef", "routeRef", "method", "observedAt", "status", "transport", "transportHop", "traceRef", "spanRef",
				"dataFields", "captureWarnings", "authState", "authRequired", "securitySignals", "inspectedLocations",
				"name", "location", "category", "count", "observed", "kind":
			default:
				return false
			}
			seen[key] = true
			if !gatewayResultShape(d, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}')
	case json.Delim('['):
		for d.More() {
			if !gatewayResultShape(d, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	default:
		return true
	}
}

func ParseGatewayResults(raw []byte) ([]Observation, error) {
	if len(raw) > 512<<10 || !gatewayResultShape(json.NewDecoder(bytes.NewReader(raw)), 0) {
		return nil, ErrInvalidObservation
	}
	var results []gatewayResult
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&results); err != nil || len(results) == 0 || len(results) > MaxObservations || dec.Decode(new(json.RawMessage)) != io.EOF {
		return nil, ErrInvalidObservation
	}
	out := make([]Observation, 0, len(results))
	seen := make(map[string]bool, len(results))
	for _, r := range results {
		if (r.KeyRef == "") != (r.ContractRouteRef == "") || r.KeyRef != results[0].KeyRef {
			return nil, ErrInvalidObservation
		}
		if !requestID.MatchString(r.EventRef) || !requestID.MatchString(r.RouteRef) || seen[r.EventRef] {
			return nil, ErrInvalidObservation
		}
		seen[r.EventRef] = true
		for _, f := range r.DataFields {
			if !validTraceLabel(f.Name) {
				return nil, ErrInvalidObservation
			}
		}
		o, err := NormalizeObservation(Observation{
			GatewayKeyRef: r.KeyRef, GatewayContractRouteRef: r.ContractRouteRef, GatewayRouteVerified: true, GatewayEventID: r.EventRef, Route: gatewayRoutePrefix + r.RouteRef, Method: r.Method, Status: r.Status, ObservedAt: r.ObservedAt,
			Transport: r.Transport, TransportHop: r.TransportHop, TraceRef: r.TraceRef, SpanRef: r.SpanRef, DataFields: r.DataFields,
			CaptureWarnings: r.CaptureWarnings, SecuritySignals: r.SecuritySignals, InspectedLocations: r.InspectedLocations,
			AuthState: r.AuthState, AuthRequired: r.AuthRequired,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}
