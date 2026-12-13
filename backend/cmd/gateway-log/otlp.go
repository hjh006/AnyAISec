package main

import (
	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"

	"bytes"
	"compress/gzip"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

// Run inside the customer's network. Only the projected JSON reaches the fixed platform URL.
func serveTraceReceiver(ctx context.Context, address, origin, token string, key []byte, client *http.Client) error {
	if len(key) < 32 || len(token) < 32 {
		return errors.New("客户侧链路标识密钥和来源令牌必须配置")
	}
	var mapping *runtimesecurity.CatalogTraceMapping
	if configured := os.Getenv("SCARLET_OTLP_CATALOG_SCOPES"); configured != "" {
		catalogKey, err := collector.CatalogReferenceKey(os.Getenv("SCARLET_CATALOG_KEY_HEX"))
		if err != nil {
			return err
		}
		mapping, err = runtimesecurity.NewCatalogTraceMapping([]byte(configured), catalogKey)
		if err != nil {
			return errors.New("客户侧 OTLP 目录范围映射无效")
		}
	}
	endpoint := strings.TrimSuffix(origin, runtimesecurity.GatewayResultsPath) + "/api/v1/runtime/otlp/results"
	var listener agentpoll.Listener
	server := &http.Server{Addr: address, Handler: traceHandler(endpoint, token, key, mapping, client, &listener), ErrorLog: log.New(io.Discard, "", 0), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10}
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()
	if err := listener.Serve(ctx, server, client, endpoint, token, "otlp"); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("客户侧链路接收器启动失败")
	}
	return nil
}

func newTraceHandler(endpoint, token string, key []byte, mapping *runtimesecurity.CatalogTraceMapping, client *http.Client) http.Handler {
	return traceHandler(endpoint, token, key, mapping, client, &agentpoll.Listener{})
}
func traceHandler(endpoint, token string, key []byte, mapping *runtimesecurity.CatalogTraceMapping, client *http.Client, listener *agentpoll.Listener) http.Handler {
	mux := http.NewServeMux()
	slots := make(chan struct{}, 8)
	mux.HandleFunc("POST /v1/traces", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(401)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(429)
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/x-protobuf" {
			w.WriteHeader(415)
			return
		}
		var input io.Reader = http.MaxBytesReader(w, r.Body, runtimesecurity.MaxOTLPBytes)
		switch r.Header.Get("Content-Encoding") {
		case "", "identity":
		case "gzip":
			decoder, err := gzip.NewReader(input)
			if err != nil {
				w.WriteHeader(400)
				return
			}
			defer decoder.Close()
			input = decoder
		default:
			w.WriteHeader(415)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(input, runtimesecurity.MaxOTLPBytes+1))
		var tooLarge *http.MaxBytesError
		if len(raw) > runtimesecurity.MaxOTLPBytes || errors.As(err, &tooLarge) {
			w.WriteHeader(413)
			return
		}
		if err != nil {
			w.WriteHeader(400)
			return
		}
		results, err := runtimesecurity.ProjectOTLPBatch(raw, key, mapping)
		if errors.Is(err, runtimesecurity.ErrOTLPTooLarge) {
			w.WriteHeader(413)
			return
		}
		if err != nil {
			w.WriteHeader(400)
			return
		}
		body, err := json.Marshal(results)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(500)
			return
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		delivered := false
		defer func() {
			if delivered {
				listener.Delivered()
			} else {
				listener.DeliveryFailed()
			}
		}()
		resp, err := client.Do(req)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			if resp.StatusCode < 400 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			if resp.StatusCode == 429 || resp.StatusCode == 503 {
				delay := resp.Header.Get("Retry-After")
				if n, e := strconv.ParseUint(delay, 10, 32); e == nil {
					w.Header().Set("Retry-After", strconv.FormatUint(n, 10))
				} else if t, e := http.ParseTime(delay); e == nil {
					w.Header().Set("Retry-After", t.UTC().Format(http.TimeFormat))
				}
			}
			w.WriteHeader(resp.StatusCode)
			return
		}
		if !receipt.ConfirmsRuntimeBatch(resp, len(results)) {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		delivered = true
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(200)
	})
	return mux
}
