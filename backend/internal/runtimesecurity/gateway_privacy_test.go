package runtimesecurity

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

func TestGatewayAndOTLPShareOnlyCustomerTraceAliases(t *testing.T) {
	now := time.Now().UTC()
	span := otlpTestSpan(now, 1, 3, 0, tracepb.Span_SPAN_KIND_SERVER, otlpText("http.request.method", "GET"), otlpText("http.route", "/orders"), otlpNumber("http.response.status_code", 200))
	traceID, spanID := hex.EncodeToString(span.TraceId), hex.EncodeToString(span.SpanId)
	eventID := "abcdabcdabcdabcdabcdabcdabcdabcd"
	raw, err := json.Marshal([]gatewayEntry{{ObservedAt: now, Method: "GET", Route: "/orders", Status: json.RawMessage("200"), EventID: eventID, TraceRef: traceID, SpanRef: spanID}})
	if err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte("a"), 32)
	projected, err := ProjectGateway(raw, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, original := range []string{traceID, spanID, eventID, "/orders"} {
		if bytes.Contains(projected, []byte(original)) {
			t.Fatal("customer identifier escaped in gateway results")
		}
	}
	rows, err := ParseGatewayResults(projected)
	if err != nil || len(rows) != 1 || !rows[0].GatewayRouteVerified {
		t.Fatal("bad gateway result", err)
	}
	otlp, err := ProjectOTLP(otlpTestPayload(t, []*tracepb.Span{span}), key)
	if err != nil {
		t.Fatal(err)
	}
	spans, err := ParseOTLPResults(otlp)
	if err != nil || len(spans) != 1 || rows[0].TraceRef != spans[0].TraceRef || rows[0].SpanRef != spans[0].SpanRef || rows[0].Route != spans[0].Route {
		t.Fatal("matching customer telemetry failed correlation", err)
	}
	other, err := ProjectGateway(raw, bytes.Repeat([]byte("b"), 32))
	if err != nil || bytes.Equal(other, projected) {
		t.Fatal("independent tenant keys must give different results")
	}
	retry, err := ProjectGateway(raw, key)
	if err != nil || !bytes.Equal(retry, projected) {
		t.Fatal("retry changed the result")
	}
	if _, err := ProjectGateway(raw, nil); err == nil {
		t.Fatal("accepted an empty alias key")
	}
}

func TestTelemetryPrivacyKeyRejectsMissingOrSharedCredentials(t *testing.T) {
	token := "synthetic-source-credential-for-test"
	for _, secret := range []string{"", "too-short", token} {
		if _, err := TelemetryPrivacyKey(secret, token); err == nil {
			t.Fatal("accepted missing or shared customer key")
		}
	}
	secret := "synthetic-independent-local-key-0001"
	for _, source := range []string{token, "renewed-source-credential"} {
		key, err := TelemetryPrivacyKey(secret, source)
		if err != nil || string(key) != secret {
			t.Fatal("rotating a source token changed the alias key")
		}
	}
}

func TestGatewayResultRequiresOneExplicitReference(t *testing.T) {
	const eventRef = "0123456789abcdef0123456789abcdef"
	const routeRef = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, invalid := range []string{
		`"route":"private-route"`, `"EventRef":"` + eventRef + `"`, `"eventRef":"` + eventRef + `"`,
		`"routeRef":"private-route"`, `"clientIp":"192.0.2.11"`,
		`"dataFields":[{"Name":"private-field","name":"ref_aaaaaaaaaaaaaaaa"}]`,
	} {
		raw := []byte(`[{"method":"GET","status":200,"observedAt":"2026-12-12T00:00:00Z","eventRef":"` + eventRef + `","routeRef":"` + routeRef + `",` + invalid + `}]`)
		if _, err := ParseGatewayResults(raw); err == nil {
			t.Fatal("noncanonical or duplicate field accepted")
		}
	}
}

func TestGatewayContractPairReceiptAndLegacyReplayIdentity(t *testing.T) {
	const key = "customer-only-privacy-key-00000000001"
	const local = `[{"eventId":"f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0","method":"GET","route":"/private-orders/{internal_id}","status":200,"observedAt":"2026-12-12T00:00:00Z"}]`
	raw, err := ProjectGateway([]byte(local), []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("private")) {
		t.Fatal("key epoch disclosed private template")
	}
	obs, err := ParseGatewayResults(raw)
	if err != nil || len(obs) != 1 {
		t.Fatal(err)
	}
	wantKey, wantRoute := GatewayContractRefs([]byte(key), "/private-orders/{id}")
	if obs[0].GatewayKeyRef != wantKey || obs[0].GatewayContractRouteRef != wantRoute || obs[0].Route != GatewayRouteResult([]byte(key), "/private-orders/{internal_id}") {
		t.Fatal("contract alias or pre-existing literal route identity changed")
	}
	var doc []map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		t.Fatal("invalid wire")
	}
	emit := func() []byte {
		wire, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}
	newSet, newPayload, err := GatewayBatchDigests(obs)
	if err != nil {
		t.Fatal(err)
	}
	doc[0]["keyRef"] = nil
	if _, err = ParseGatewayResults(emit()); err == nil {
		t.Fatal("admitted null key")
	}
	delete(doc[0], "keyRef")
	if _, err = ParseGatewayResults(emit()); err == nil {
		t.Fatal("partial epoch pair")
	}
	delete(doc[0], "contractRouteRef")
	old, err := ParseGatewayResults(emit())
	if err != nil || old[0].GatewayKeyRef != "" || old[0].GatewayContractRouteRef != "" {
		t.Fatal("legacy result lost", err)
	}
	oldSet, oldPayload, err := GatewayBatchDigests(old)
	if err != nil || oldSet != newSet || oldPayload == newPayload || GatewayLegacyPayloadDigest(obs) != oldPayload {
		t.Fatal("receipt could not distinguish new attestation from previously accepted evidence")
	}
	copyObs := slices.Clone(obs)
	copyObs[0].GatewayContractRouteRef = strings.Repeat("1", 32)
	set, changed, err := GatewayBatchDigests(copyObs)
	if err != nil || set != newSet || changed == newPayload {
		t.Fatal("contract reassignment under an existing event ID kept the same payload digest")
	}
	copyObs[0].GatewayContractRouteRef = wantRoute
	copyObs[0].GatewayKeyRef = strings.Repeat("1", 32)
	_, changed, err = GatewayBatchDigests(copyObs)
	if err != nil || changed == newPayload {
		t.Fatal("key epoch was not bound to the receipt")
	}
}
