package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	bolt "go.etcd.io/bbolt"
	logsvc "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	tracesvc "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	lg "go.opentelemetry.io/proto/otlp/logs/v1"
	tr "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type fakePlatform struct {
	reject               atomic.Bool
	code                 atomic.Int32
	preflights, attempts atomic.Int32
	last                 atomic.Pointer[aiobserve.Batch]
}

const canary = "dev-canary@example.test"

func setup(t *testing.T) (*observer, *fakePlatform) {
	t.Helper()
	f := &fakePlatform{}
	o := &observer{token: "spr_" + strings.Repeat("k", 43), ingress: strings.Repeat("x", 40), client: agentpoll.Client(), inspect: true, slots: make(chan struct{}, 1)}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+o.token {
			t.Error("auth")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case agentpoll.PreflightPath:
			f.preflights.Add(1)
			var p agentpoll.PreflightRequest
			if json.NewDecoder(r.Body).Decode(&p) != nil || p.Channel != channel || len(p.Nonce) != 32 || f.reject.Load() {
				w.WriteHeader(401)
				return
			}
			w.Header().Set(agentpoll.PreflightHeader, "v1."+p.Nonce)
			w.WriteHeader(204)
		case aiobserve.Path:
			f.attempts.Add(1)
			var b aiobserve.Batch
			raw, err := io.ReadAll(r.Body)
			if err != nil || json.Unmarshal(raw, &b) != nil || !b.Valid() || bytes.Contains(raw, []byte(canary)) || bytes.Contains(raw, []byte("private")) || bytes.Contains(raw, []byte(o.ingress)) {
				t.Error("unexpected result data")
				w.WriteHeader(400)
				return
			}
			f.last.Store(&b)
			if v := f.code.Load(); v > 0 {
				w.WriteHeader(int(v))
				return
			}
			w.Header().Set("X-Scarlet-Observation", "v1."+r.Header.Get("X-Scarlet-Observation"))
			_ = json.NewEncoder(w).Encode(aiobserve.Receipt{Version: 1, Received: len(b.Events), Digest: b.Digest()})
		default:
			w.WriteHeader(404)
		}
	}))
	o.origin = s.URL
	t.Cleanup(s.Close)
	return o, f
}
func gz(data []byte) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Bytes()
}
func ingress(o *observer, p, ct string, data []byte, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, p, bytes.NewReader(data))
	r.Header.Set("Content-Type", ct)
	r.Header.Set("Content-Encoding", "gzip")
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	o.ServeHTTP(w, r)
	return w
}
func sample() []byte {
	return []byte(fmt.Sprintf(`{"id":"private","time":%d,"operation":"chat","input":"%s"}`, time.Now().UnixMilli(), canary))
}
func TestHTTPBoundaries(t *testing.T) {
	o, f := setup(t)
	if _, err := tlsConfig("0.0.0.0:4318", "", "", ""); err == nil {
		t.Fatal("public without mTLS")
	}
	if c, err := tlsConfig("[::1]:4317", "", "", ""); err != nil || c != nil {
		t.Fatal("loopback")
	}
	valid := gz(sample())
	if ingress(o, "/v1/events", "application/json", valid, o.token).Code != 401 || f.preflights.Load() != 0 {
		t.Fatal("authorization")
	}
	f.reject.Store(true)
	if ingress(o, "/v1/events", "application/json", valid, o.ingress).Code != 503 || f.attempts.Load() != 0 {
		t.Fatal("revoked")
	}
	f.reject.Store(false)
	if ingress(o, "/v1/events", "application/json", valid, o.ingress).Code != 200 || f.last.Load().Events[0].Signal != "sensitive_input" {
		t.Fatal("delivery")
	}
	o.slots <- struct{}{}
	if ingress(o, "/v1/events", "application/json", valid, o.ingress).Code != 429 {
		t.Fatal("backpressure")
	}
	<-o.slots
	for _, c := range []struct {
		p, ct string
		data  []byte
		want  int
	}{
		{"/v1/events?key=value", "application/json", valid, 400},
		{"/v1/logs", "application/json", gz([]byte(`{"resourceLogs":[],"resourceLogs":[]}`)), 400},
		{"/v1/events", "application/json", gz(bytes.Replace(sample(), []byte(`{"id"`), []byte(`{"Id":1,"id"`), 1)), 400},
		{"/v1/events", "text/plain", valid, 415},
		{"/v1/events", "application/json", gz(make([]byte, aiobserve.MaxBytes+1)), 413},
		{"/v1/traces", "application/x-protobuf", gz(nil), 200},
		{"/v1/events", "application/json", sample(), 400},
	} {
		if r := ingress(o, c.p, c.ct, c.data, o.ingress); r.Code != c.want {
			t.Errorf("%s code %d", c.p, r.Code)
		}
	}
	f.code.Store(200)
	if ingress(o, "/v1/events", "application/json", valid, o.ingress).Code != 503 {
		t.Fatal("false success without receipt")
	}
	f.code.Store(409)
	if ingress(o, "/v1/events", "application/json", valid, o.ingress).Code != 400 {
		t.Fatal("id conflict is permanent")
	}
}
func TestGRPCOTLP(t *testing.T) {
	o, f := setup(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := o.grpcServer(nil)
	go func() { _ = s.Serve(ln) }()
	defer s.Stop()
	cc, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.UseCompressor("gzip")))
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	lc, tc := logsvc.NewLogsServiceClient(cc), tracesvc.NewTraceServiceClient(cc)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if _, err = lc.Export(ctx, &logsvc.ExportLogsServiceRequest{}); status.Code(err) != codes.Unauthenticated || f.preflights.Load() != 0 {
		t.Fatalf("anonymous %v", err)
	}
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+o.ingress)
	if _, err = tc.Export(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+o.ingress), &tracesvc.ExportTraceServiceRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("duplicate %v", err)
	}
	now := uint64(time.Now().UnixNano())
	id := bytes.Repeat([]byte{3}, 16)
	scalar := func(v string) *common.AnyValue {
		return &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: v}}
	}
	logRequest := &logsvc.ExportLogsServiceRequest{ResourceLogs: []*lg.ResourceLogs{{ScopeLogs: []*lg.ScopeLogs{{LogRecords: []*lg.LogRecord{
		{EventName: "gen_ai.user.message", TimeUnixNano: now, Body: scalar(canary), TraceId: id},
		{EventName: "gen_ai.user.message", TimeUnixNano: 1e9, Body: scalar(canary)},
		{EventName: "http", TimeUnixNano: now, Body: scalar(canary)},
	}}}}}}
	resp, err := lc.Export(ctx, logRequest)
	if err != nil || resp.GetPartialSuccess().GetRejectedLogRecords() != 1 || !strings.Contains(resp.GetPartialSuccess().GetErrorMessage(), "skipped: 1") {
		t.Fatalf("partial %v %v", resp, err)
	}
	v := f.last.Load().Events[0]
	if len(f.last.Load().Events) != 1 || v.Format != "otlp_log" || v.Signal != "sensitive_input" || v.Trace == "" {
		t.Fatal(v)
	}
	req := &tracesvc.ExportTraceServiceRequest{ResourceSpans: []*tr.ResourceSpans{{ScopeSpans: []*tr.ScopeSpans{{Spans: []*tr.Span{
		{Name: "private", EndTimeUnixNano: now, TraceId: id, SpanId: id[:8], Attributes: []*common.KeyValue{{Key: "mcp.method.name", Value: scalar("tools/call")}}},
		{Name: "gen_ai.call", EndTimeUnixNano: now},
	}}}}}}
	result, err := tc.Export(ctx, req)
	if err != nil || result.GetPartialSuccess().GetRejectedSpans() != 1 || f.last.Load().Events[0].Operation != "tool" || f.last.Load().Events[0].Trace != v.Trace {
		t.Fatalf("trace %v %v", result, err)
	}
	f.reject.Store(true)
	if _, err = tc.Export(ctx, req); status.Code(err) != codes.Unavailable || f.attempts.Load() != 2 {
		t.Fatal("preflight", err)
	}
}
func TestJournalRestartBindingAndTamper(t *testing.T) {
	o, f := setup(t)
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	path := filepath.Join(dir, "retry.db")
	j, err := openJournal(path, o.origin, o.token)
	if err != nil {
		t.Fatal(err)
	}
	o.pending = j
	f.code.Store(503)
	payload := sample()
	for range 2 {
		if _, err = o.project(t.Context(), payload, "events"); err != nil || !j.any() {
			t.Fatal(err)
		}
	}
	items, err := j.read()
	if err != nil || len(items) != 1 {
		t.Fatal("queue dedup", err)
	}
	if j.db.Close() != nil {
		t.Fatal("close")
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte(items[0].b.Events[0].ID)) || bytes.Contains(raw, []byte(canary)) || bytes.Contains(raw, []byte(o.token)) {
		t.Fatal("plaintext data")
	}
	if _, err = openJournal(path, o.origin+"/other", o.token); err == nil {
		t.Fatal("different origin")
	}
	if _, err = openJournal(path, o.origin, "different-token"); err == nil {
		t.Fatal("different key")
	}
	o.pending, err = openJournal(path, o.origin, o.token)
	if err != nil {
		t.Fatal(err)
	}
	defer o.pending.db.Close()
	f.reject.Store(true)
	if o.drain(t.Context()) == nil || f.attempts.Load() != 2 || !o.pending.any() {
		t.Fatal("replay without authorization")
	}
	f.reject.Store(false)
	f.code.Store(0)
	if o.drain(t.Context()) != nil || f.attempts.Load() != 3 || o.pending.any() {
		t.Fatal("replay")
	}
	if o.pending.put(items[0].b) != nil {
		t.Fatal("put")
	}
	err = o.pending.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(queueBucket).Put(items[0].key, []byte("bad")) })
	if err != nil || o.drain(t.Context()) == nil || f.attempts.Load() != 3 {
		t.Fatal("tamper", err)
	}
}
func TestSSEIngressRequiresOneCompleteResponse(t *testing.T) {
	o, f := setup(t)
	frame := fmt.Sprintf("data: {\"object\":\"chat.completion.chunk\",\"id\":\"stream-secret\",\"created\":%d,\"choices\":[{\"index\":0,\"delta\":{\"content\":\"stream@example.test\"},\"finish_reason\":\"stop\"}]}\n\n", time.Now().Unix())
	if w := ingress(o, "/v1/events", "text/event-stream", gz([]byte(frame)), o.ingress); w.Code != 400 || f.attempts.Load() != 0 {
		t.Fatal("partial capture accepted")
	}
	w := ingress(o, "/v1/events", "text/event-stream; charset=utf-8", gz([]byte(frame+"data: [DONE]\n\n")), o.ingress)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"received":1`) || f.last.Load() == nil || len(f.last.Load().Events) != 1 || f.last.Load().Events[0].Signal != "sensitive_output" {
		t.Fatal("complete capture", w.Code, w.Body.String())
	}
}
