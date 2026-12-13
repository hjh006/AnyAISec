package runtimesecurity

import (
	"bytes"
	"encoding/json"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
	"slices"
	"testing"
	"time"
)

func TestTraceResultOmitsOriginalAtSenderAndRejectsItAtReceiver(t *testing.T) {
	const marker = "SyntheticCanaryPrivacy"
	attr := func(k, v string) *commonpb.KeyValue {
		return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
	}
	now := uint64(time.Now().UnixNano())
	span := &tracepb.Span{Name: marker, TraceId: bytes.Repeat([]byte{1}, 16), SpanId: bytes.Repeat([]byte{2}, 8), Kind: tracepb.Span_SPAN_KIND_SERVER, StartTimeUnixNano: now - 1, EndTimeUnixNano: now, Attributes: []*commonpb.KeyValue{attr("http.route", "/"+marker), attr("http.request.method", "GET"), attr("db.statement", marker), attr("scarlet.client.ip", "192.0.2.3"), {Key: "http.response.status_code", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 200}}}}}
	raw, err := proto.Marshal(&tracepb.TracesData{ResourceSpans: []*tracepb.ResourceSpans{{ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{span}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	safe, err := ProjectOTLP(raw, bytes.Repeat([]byte{3}, 32))
	if err != nil || bytes.Contains(safe, []byte(marker)) || bytes.Contains(safe, []byte("192.0.2.3")) {
		t.Fatal("raw trace escaped the customer boundary")
	}
	rows, err := ParseOTLPResults(safe)
	if err != nil || len(rows) != 1 || rows[0].Status != 200 || rows[0].Method != "GET" {
		t.Fatal("projected observation lost its result", err)
	}
	bad := bytes.Replace(safe, []byte(`"method":`), []byte(`"body":"SyntheticCanaryPrivacy","method":`), 1)
	if _, err = ParseOTLPResults(bad); err == nil {
		t.Fatal("receiver accepted a content field")
	}
}

func TestOTLPCatalogRejectsRawOrUnapprovedMappings(t *testing.T) {
	raw := []byte(`[{"sourceId":3,"revision":2,"provider":"postgresql","system":"postgresql","source":"orders","database":"books","schema":"public"}]`)
	m, err := NewCatalogTraceMapping(raw, bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	scope := DatabaseTarget{System: "postgresql", Source: "orders", Database: "books", Schema: "public", Table: "customers", Operation: "SELECT"}
	mapped, ok := m.target(scope)
	if !ok || !mapped.validCatalogTarget() {
		t.Fatal("declared scope not matched")
	}
	for _, change := range []func(*DatabaseTarget){
		func(t *DatabaseTarget) { t.Source = "another" }, func(t *DatabaseTarget) { t.Schema = "private" }, func(t *DatabaseTarget) { t.Database = "other" },
	} {
		other := scope
		change(&other)
		if _, ok := m.target(other); ok {
			t.Fatal("unauthorized catalog scope was matched")
		}
	}
	mapped.Database = "injected"
	if _, e := NormalizeObservation(Observation{Method: "GET", Route: "/route", Status: 200, ObservedAt: time.Now(), DatabaseTargets: []DatabaseTarget{mapped}}); e == nil {
		t.Fatal("catalog target accepted a raw database name")
	}
	stamp := time.Now()
	server := otlpTestSpan(stamp, 1, 1, 0, tracepb.Span_SPAN_KIND_SERVER, otlpText("http.request.method", "GET"), otlpText("http.route", "/books"), otlpNumber("http.response.status_code", 200))
	db := otlpTestSpan(stamp, 1, 2, 1, tracepb.Span_SPAN_KIND_CLIENT, otlpText("db.system.name", "postgresql"), otlpText("scarlet.data.source", "unapproved"), otlpText("db.namespace", "books"), otlpText("scarlet.db.schema", "public"), otlpText("db.collection.name", "privateTable"), otlpText("db.operation.name", "SELECT"))
	projected, err := ProjectOTLPWithCatalog(otlpTestPayload(t, []*tracepb.Span{server, db}), bytes.Repeat([]byte{4}, 32), m)
	if err != nil || bytes.Contains(projected, []byte("privateTable")) {
		t.Fatal("unapproved original target escaped")
	}
	rows, err := ParseOTLPResults(projected)
	if err != nil || len(rows) != 1 || !slices.Contains(rows[0].CaptureWarnings, "catalog_mapping_missing") {
		t.Fatal("missing mapping not distinguished", err)
	}
}

func TestOTLPResultRejectsAmbiguousServerSpan(t *testing.T) {
	first := OTLPResult{RouteRef: "11111111111111111111111111111111", TraceRef: "22222222222222222222222222222222", SpanRef: "3333333333333333", Method: "GET", Status: 200, ObservedAt: time.Now().UTC()}
	for _, status := range []int{first.Status, 404} {
		duplicate := first
		duplicate.Status = status
		body, err := json.Marshal([]OTLPResult{first, duplicate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseOTLPResults(body); err == nil {
			t.Fatal("repeated trace/span accepted")
		}
	}
	other := first
	other.TraceRef = "44444444444444444444444444444444"
	body, err := json.Marshal([]OTLPResult{first, other})
	if err != nil {
		t.Fatal(err)
	}
	observed, err := ParseOTLPResults(body)
	if err != nil || len(observed) != 2 {
		t.Fatal("same span number in unrelated traces was rejected", err)
	}
}
