package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestTraceReceiverRequiresConfirmedProjectedCount(t *testing.T) {
	const marker = "syntheticTraceCanary"
	field := func(name, value string) *commonpb.KeyValue {
		return &commonpb.KeyValue{Key: name, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}}
	}
	now := uint64(time.Now().UnixNano())
	span := &tracepb.Span{Name: marker, TraceId: bytes.Repeat([]byte{1}, 16), SpanId: bytes.Repeat([]byte{2}, 8), StartTimeUnixNano: now - 1, EndTimeUnixNano: now, Kind: tracepb.Span_SPAN_KIND_SERVER, Attributes: []*commonpb.KeyValue{field("http.route", "/"+marker), field("http.request.method", "GET"), {Key: "http.response.status_code", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 200}}}}}
	raw, err := proto.Marshal(&tracepb.TracesData{ResourceSpans: []*tracepb.ResourceSpans{{ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{span}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                 string
		downstream           int
		content, body, retry string
		want                 int
		wait                 string
	}{
		{"stored", 200, "application/json", `{"accepted":1}`, "", 200, ""},
		{"replay", 200, "application/json; charset=utf-8", `{"accepted":1,"replayed":true}`, "", 200, ""},
		{"missing", 200, "application/json", `{}`, "", 502, ""},
		{"partial", 200, "application/json", `{"accepted":0}`, "", 502, ""},
		{"ambiguous", 200, "application/json", `{"accepted":0,"accepted":1}`, "", 502, ""},
		{"oversized", 200, "application/json", `{"accepted":1}` + strings.Repeat(" ", 1024), "", 502, ""},
		{"truncated", 200, "application/json", `{"accepted":`, "", 502, ""},
		{"portal", 200, "text/html", marker, "", 502, ""},
		{"empty", 204, "", "", "", 502, ""},
		{"defer", 429, "text/plain", marker, "3", 429, "3"},
		{"untrusted-delay", 503, "text/plain", marker, marker, 503, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				projected, err := io.ReadAll(r.Body)
				if err != nil || bytes.Contains(projected, []byte(marker)) || !bytes.Contains(projected, []byte("routeRef")) {
					t.Error("expected only projected fields")
				}
				w.Header().Set("Content-Type", tc.content)
				w.Header().Set("Retry-After", tc.retry)
				w.WriteHeader(tc.downstream)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer up.Close()
			h := newTraceHandler(up.URL, "source-token", bytes.Repeat([]byte("k"), 32), nil, up.Client())
			req := httptest.NewRequest("POST", "/v1/traces", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/x-protobuf")
			req.Header.Set("Authorization", "Bearer source-token")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if calls.Load() != 1 || w.Code != tc.want || w.Header().Get("Retry-After") != tc.wait || w.Body.Len() != 0 {
				t.Fatalf("calls=%d status=%d delay=%q body bytes=%d", calls.Load(), w.Code, w.Header().Get("Retry-After"), w.Body.Len())
			}
		})
	}
}
