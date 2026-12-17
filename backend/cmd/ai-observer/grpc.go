package main

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	logsvc "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	tracesvc "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/tap"
	"google.golang.org/protobuf/proto"
)

type traceReceiver struct {
	tracesvc.UnimplementedTraceServiceServer
	o *observer
}
type logReceiver struct {
	logsvc.UnimplementedLogsServiceServer
	o *observer
}

func (o *observer) authentic(headers []string) bool {
	return o.ingress != "" && len(headers) == 1 && subtle.ConstantTimeCompare([]byte(headers[0]), []byte("Bearer "+o.ingress)) == 1
}

func (o *observer) grpcServer(cfg *tls.Config) *grpc.Server {
	opts := []grpc.ServerOption{
		grpc.MaxRecvMsgSize(aiobserve.MaxBytes),
		grpc.MaxConcurrentStreams(8),
		grpc.MaxHeaderListSize(16 << 10),
		grpc.ConnectionTimeout(8 * time.Second),
		grpc.KeepaliveParams(keepalive.ServerParameters{MaxConnectionIdle: 3 * time.Minute, MaxConnectionAge: 30 * time.Minute, MaxConnectionAgeGrace: time.Minute}),
		// Reject an unauthorized stream before gRPC decompresses its payload.
		grpc.InTapHandle(func(ctx context.Context, info *tap.Info) (context.Context, error) {
			md := info.Header
			if !o.authentic(md.Get("authorization")) || len(md.Get("cookie")) != 0 || len(md.Get("origin")) != 0 {
				return ctx, status.Error(codes.Unauthenticated, "invalid observer authorization")
			}
			return ctx, nil
		}),
	}
	if cfg != nil {
		opts = append(opts, grpc.Creds(credentials.NewTLS(cfg)))
	}
	s := grpc.NewServer(opts...)
	tracesvc.RegisterTraceServiceServer(s, &traceReceiver{o: o})
	logsvc.RegisterLogsServiceServer(s, &logReceiver{o: o})
	return s
}

func (o *observer) grpcExport(ctx context.Context, v proto.Message, format string) (aiobserve.Stats, error) {
	var empty aiobserve.Stats
	select {
	case o.slots <- struct{}{}:
		defer func() { <-o.slots }()
	default:
		return empty, status.Error(codes.Unavailable, "receiver busy")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if o.preflight(ctx) != nil {
		o.listener.DeliveryFailed()
		return empty, status.Error(codes.Unavailable, "source preflight failed")
	}
	// Reuse the exact projection, size bounds and receipts for HTTP & RPC.
	raw, err := proto.Marshal(v)
	if err != nil {
		return empty, status.Error(codes.InvalidArgument, "invalid OTLP message")
	}
	if len(raw) == 0 {
		return empty, nil
	}
	stats, err := o.project(ctx, raw, format)
	switch {
	case err == nil:
		return stats, nil
	case errors.Is(err, aiobserve.ErrSize), errors.Is(err, aiobserve.ErrFormat):
		return empty, status.Error(codes.InvalidArgument, "invalid or oversized OTLP batch")
	default:
		return empty, status.Error(codes.Unavailable, "delivery unconfirmed")
	}
}

func partialMessage(st aiobserve.Stats) string {
	return fmt.Sprintf("non-AI records skipped: %d, invalid records: %d", st.Skipped, st.Rejected)
}

func (r *traceReceiver) Export(ctx context.Context, v *tracesvc.ExportTraceServiceRequest) (*tracesvc.ExportTraceServiceResponse, error) {
	st, err := r.o.grpcExport(ctx, v, "traces")
	if err != nil {
		return nil, err
	}
	out := new(tracesvc.ExportTraceServiceResponse)
	if st.Rejected+st.Skipped > 0 {
		out.PartialSuccess = &tracesvc.ExportTracePartialSuccess{RejectedSpans: int64(st.Rejected), ErrorMessage: partialMessage(st)}
	}
	return out, nil
}
func (r *logReceiver) Export(ctx context.Context, v *logsvc.ExportLogsServiceRequest) (*logsvc.ExportLogsServiceResponse, error) {
	st, err := r.o.grpcExport(ctx, v, "logs")
	if err != nil {
		return nil, err
	}
	out := new(logsvc.ExportLogsServiceResponse)
	if st.Rejected+st.Skipped > 0 {
		out.PartialSuccess = &logsvc.ExportLogsPartialSuccess{RejectedLogRecords: int64(st.Rejected), ErrorMessage: partialMessage(st)}
	}
	return out, nil
}
