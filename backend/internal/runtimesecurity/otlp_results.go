package runtimesecurity

import (
	"github.com/hjh006/scarlet-plume/backend/internal/telemetryref"

	"bytes"

	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"
)

// OTLPResult is the wire format from a customer-side trace receiver.
// Raw span names, SQL, URLs, subjects and arbitrary attributes have no field here.
type OTLPResult struct {
	DatabaseTargets    []DatabaseTarget `json:"databaseTargets,omitempty"`
	ServiceCalls       []ServiceCall    `json:"serviceCalls,omitempty"`
	RouteRef           string           `json:"routeRef"`
	Method             string           `json:"method"`
	Status             int              `json:"status"`
	ObservedAt         time.Time        `json:"observedAt"`
	TraceRef           string           `json:"traceRef"`
	SpanRef            string           `json:"spanRef"`
	ParentSpanRef      string           `json:"parentSpanRef,omitempty"`
	DatabaseSystems    []string         `json:"databaseSystems,omitempty"`
	SecuritySignals    []SecuritySignal `json:"securitySignals,omitempty"`
	InspectedLocations []string         `json:"inspectedLocations,omitempty"`
	DataFields         []DataField      `json:"dataFields,omitempty"`
	CaptureWarnings    []string         `json:"captureWarnings,omitempty"`
	AuthState          string           `json:"authState,omitempty"`
	AuthRequired       *bool            `json:"authRequired,omitempty"`
}

func ProjectOTLP(raw, key []byte) ([]byte, error) {
	return ProjectOTLPWithCatalog(raw, key, nil)
}

func ProjectOTLPWithCatalog(raw, key []byte, mapping *CatalogTraceMapping) ([]byte, error) {
	results, err := ProjectOTLPBatch(raw, key, mapping)
	if err != nil {
		return nil, err
	}
	return json.Marshal(results)
}

// ProjectOTLPBatch returns only the customer-side projections safe for transport.
func ProjectOTLPBatch(raw, key []byte, mapping *CatalogTraceMapping) ([]OTLPResult, error) {
	if len(key) < 32 {
		return nil, ErrInvalidObservation
	}
	observations, err := ParseOTLP(raw)
	if err != nil {
		return nil, err
	}
	results := make([]OTLPResult, 0, len(observations))
	for _, o := range observations {
		for i := range o.DataFields {
			o.DataFields[i].Name = "f_" + telemetryref.Alias(key, "field", o.DataFields[i].Name, 8)
		}
		for i := range o.DatabaseTargets {
			t := &o.DatabaseTargets[i]
			if mapped, ok := mapping.target(*t); ok {
				*t = mapped
				continue
			}
			if !slices.Contains(o.CaptureWarnings, "catalog_mapping_missing") {
				o.CaptureWarnings = append(o.CaptureWarnings, "catalog_mapping_missing")
			}
			t.Source = traceLabel(key, "source", t.Source)
			t.Database = traceLabel(key, "database", t.Database)
			t.Schema = traceLabel(key, "schema", t.Schema)
			t.Table = traceLabel(key, "table", t.Table)
		}
		for i := range o.ServiceCalls {
			c := &o.ServiceCalls[i]
			c.TargetService = traceLabel(key, "service", c.TargetService)
			c.SpanRef = telemetryref.Alias(key, "span", c.SpanRef, 8)
		}
		results = append(results, OTLPResult{DatabaseTargets: o.DatabaseTargets, ServiceCalls: o.ServiceCalls,
			RouteRef: telemetryref.Alias(key, "route", o.Route, 16), Method: o.Method, Status: o.Status, ObservedAt: o.ObservedAt,
			TraceRef: telemetryref.Alias(key, "trace", o.TraceRef, 16), SpanRef: telemetryref.Alias(key, "span", o.SpanRef, 8), ParentSpanRef: telemetryref.Alias(key, "span", o.ParentSpanRef, 8),
			DatabaseSystems: o.DatabaseSystems, DataFields: o.DataFields, SecuritySignals: o.SecuritySignals, InspectedLocations: o.InspectedLocations, CaptureWarnings: o.CaptureWarnings, AuthState: o.AuthState, AuthRequired: o.AuthRequired,
		})
	}
	return results, nil
}

func traceLabel(key []byte, domain, value string) string {
	if value == "" {
		return ""
	}
	return "ref_" + telemetryref.Alias(key, domain, value, 8)
}

func validTraceLabel(label string) bool {
	return strings.HasPrefix(label, "ref_") && spanReference.MatchString(label[4:])
}

func ParseOTLPResults(raw []byte) ([]Observation, error) {
	var results []OTLPResult
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&results); err != nil || results == nil || len(results) > MaxObservations || dec.Decode(new(any)) != io.EOF {
		return nil, ErrInvalidObservation
	}
	out := make([]Observation, 0, len(results))
	seen := make(map[[2]string]bool, len(results))
	for _, r := range results {
		if !traceReference.MatchString(r.RouteRef) || !traceReference.MatchString(r.TraceRef) || !spanReference.MatchString(r.SpanRef) {
			return nil, ErrInvalidObservation
		}
		id := [2]string{r.TraceRef, r.SpanRef}
		if seen[id] {
			return nil, ErrInvalidObservation
		}
		seen[id] = true
		for _, f := range r.DataFields {
			if len(f.Name) != 18 || f.Name[:2] != "f_" || !spanReference.MatchString(f.Name[2:]) {
				return nil, ErrInvalidObservation
			}
		}
		for _, t := range r.DatabaseTargets {
			if t.CatalogSourceID != 0 || t.CatalogRevision != 0 {
				if !t.validCatalogTarget() {
					return nil, ErrInvalidObservation
				}
				continue
			}
			if !validTraceLabel(t.Source) || !validTraceLabel(t.Database) || !validTraceLabel(t.Table) || t.Schema != "" && !validTraceLabel(t.Schema) {
				return nil, ErrInvalidObservation
			}
		}
		for _, c := range r.ServiceCalls {
			if !validTraceLabel(c.TargetService) {
				return nil, ErrInvalidObservation
			}
		}
		for _, system := range r.DatabaseSystems {
			if !validDatabaseSystem(system) {
				return nil, ErrInvalidObservation
			}
		}
		o, err := NormalizeObservation(Observation{DatabaseTargets: r.DatabaseTargets, ServiceCalls: r.ServiceCalls, Route: "/route-" + r.RouteRef, Method: r.Method, Status: r.Status, ObservedAt: r.ObservedAt, TraceRef: r.TraceRef, SpanRef: r.SpanRef, ParentSpanRef: r.ParentSpanRef, DatabaseSystems: r.DatabaseSystems, DataFields: r.DataFields, SecuritySignals: r.SecuritySignals, InspectedLocations: r.InspectedLocations, CaptureWarnings: r.CaptureWarnings, AuthState: r.AuthState, AuthRequired: r.AuthRequired})
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}
