// ai-observer runs in the authorized customer environment. It never forwards
// request bodies to the platform. Only validated aiobserve.Batch is sent.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"google.golang.org/protobuf/encoding/protowire"
)

const channel = "ai_observer"

type observer struct {
	origin, token, ingress string
	client                 *http.Client
	inspect                bool
	matcher                *aiobserve.ValueMatcher
	slots                  chan struct{}
	listener               agentpoll.Listener
	pending                *journal
}

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
func run() error {
	var vector vectorConfig
	vector.flags()
	relayFormat := flag.String("relay", "", "仅转发预警到已授权的 cloudevents、feishu、wecom、dingtalk 或 slack 接收端")
	relayInterval := flag.Duration("relay-interval", 0, "预警转发间隔，例如 30s，默认只转发一批")
	origin := flag.String("url", "", "平台 HTTPS 地址")
	local := flag.Bool("allow-insecure-loopback", false, "允许本机开发平台 HTTP")
	listen := flag.String("listen", "127.0.0.1:4318", "客户侧 OTLP/HTTP 监听地址")
	rpcAddr := flag.String("grpc-listen", "", "同时启用 OTLP/gRPC，例如 127.0.0.1:4317")
	cert := flag.String("tls-cert", "", "服务端证书")
	key := flag.String("tls-key", "", "服务端私钥")
	ca := flag.String("client-ca", "", "采集客户端 CA，跨主机监听时须启用双向 TLS")
	ready := flag.Bool("check-ready", false, "仅核对平台授权")
	inspect := flag.Bool("inspect-content", false, "仅在本机对指定模型文本字段进行限量分类")
	matchValues := flag.Bool("match-values", false, "在本机比对同一链路检索结果与模型或工具输入的敏感值，须开启 -inspect-content")
	file := flag.String("file", "", "一次性读取指定的合成或授权文件，- 代表标准输入")
	format := flag.String("format", "jsonl", "文件格式 jsonl/events/sse/traces/traces-json/logs/logs-json")
	queue := flag.String("retry-queue", "", "可选，自动恢复已授权但投递中断的结果。指定私有目录内的本机队列文件")
	flag.Parse()
	if *matchValues && (!*inspect || *relayFormat != "" || vector.source != "") {
		return errors.New("原值比对仅支持开启文本抽检的事件文件和监听入口")
	}
	u, err := agentpoll.FixedURL(*origin, *local)
	if *relayFormat != "" {
		if err != nil || u.Path != "" && u.Path != "/" || flag.NArg() != 0 || *ready || *file != "" || *queue != "" || *inspect || *rpcAddr != "" || vector.source != "" || vector.origin != "" {
			return relayConfigError
		}
		client, e := newRelay(strings.TrimSuffix(u.String(), "/"), *relayFormat, *local)
		if e != nil {
			return e
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return client.run(ctx, *relayInterval)
	}
	if *relayInterval != 0 {
		return relayConfigError
	}
	token := os.Getenv("SCARLET_AI_OBSERVER_TOKEN")
	if err != nil || u.Path != "" && u.Path != "/" || !runtimesecurity.ValidSourceToken(token) || flag.NArg() != 0 {
		return errors.New("请核对平台地址和 SCARLET_AI_OBSERVER_TOKEN")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	o := &observer{origin: strings.TrimSuffix(u.String(), "/"), token: token, client: agentpoll.Client(), inspect: *inspect, slots: make(chan struct{}, 4)}
	o.ingress = os.Getenv("SCARLET_AI_INGRESS_TOKEN")
	if *matchValues && !*ready {
		o.matcher = aiobserve.NewValueMatcher()
		if *file == "" {
			go func() {
				ticker := time.NewTicker(time.Minute)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						o.matcher.Sweep()
					}
				}
			}()
		}
	}
	if vector.source != "" && !*ready {
		if *file != "" || *queue != "" || *rpcAddr != "" {
			return errors.New("请将知识库抽检与监听、文件导入分开运行")
		}
		return vector.run(ctx, o, *local)
	}
	if vector.source == "" && (vector.origin != "" || vector.collection != "" || vector.text != "" || vector.interval != 0) {
		return invalidVector
	}
	if err = o.preflight(ctx); err != nil {
		return err
	}
	if *ready {
		fmt.Println(agentpoll.Ready)
		return nil
	}
	if *file != "" {
		if *queue != "" {
			return errors.New("单次文件投递不使用自动重试队列")
		}
		f := os.Stdin
		if *file != "-" {
			info, e := os.Lstat(*file)
			if e != nil || !info.Mode().IsRegular() || info.Size() > aiobserve.MaxBytes {
				return errors.New("请指定限额内的普通文件")
			}
			f, e = os.Open(*file)
			if e != nil {
				return errors.New("无法读取指定文件")
			}
			defer f.Close()
		}
		raw, e := readLimited(f)
		if e != nil {
			return e
		}
		stats, e := o.project(ctx, raw, *format)
		if e != nil {
			return e
		}
		fmt.Printf("接收 %d，跳过非 AI 记录 %d，无效记录 %d\n", stats.Records-stats.Rejected-stats.Skipped, stats.Skipped, stats.Rejected)
		if stats.Rejected != 0 {
			return aiobserve.ErrFormat
		}
		return nil
	}
	if len(o.ingress) < 32 || len(o.ingress) > 512 || o.ingress == o.token || strings.IndexFunc(o.ingress, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return errors.New("请为本地采集入口配置独立的 SCARLET_AI_INGRESS_TOKEN，至少 32 个字符")
	}
	cfg, err := tlsConfig(*listen, *cert, *key, *ca)
	if err != nil {
		return err
	}
	var rpcListener net.Listener
	var rpcTLS *tls.Config
	if *rpcAddr != "" {
		rpcTLS, err = tlsConfig(*rpcAddr, *cert, *key, *ca)
		if err != nil {
			return err
		}
		rpcListener, err = net.Listen("tcp", *rpcAddr)
		if err != nil {
			return errors.New("OTLP/gRPC 监听不可用")
		}
		defer rpcListener.Close()
	}
	var finished chan struct{}
	if *queue != "" {
		o.pending, err = openJournal(*queue, o.origin, o.token)
		if err != nil {
			return err
		}
		defer o.pending.db.Close()
		finished = make(chan struct{})
		if o.pending.any() {
			o.listener.DeliveryFailed()
		}
		go func() { defer close(finished); o.recoverLoop(ctx) }()
	}
	server := &http.Server{Addr: *listen, TLSConfig: cfg, Handler: o, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 25 * time.Second, WriteTimeout: 75 * time.Second, IdleTimeout: 70 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	var rpcResult chan error
	if rpcListener != nil {
		g := o.grpcServer(rpcTLS)
		rpcResult = make(chan error, 1)
		go func() {
			if e := g.Serve(rpcListener); e != nil && ctx.Err() == nil {
				rpcResult <- errors.New("OTLP/gRPC 监听中断")
				cancel()
			}
			close(rpcResult)
		}()
		defer func() {
			timer := time.AfterFunc(30*time.Second, g.Stop)
			g.GracefulStop()
			timer.Stop()
		}()
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
	}()
	err = o.listener.Serve(ctx, server, o.client, o.origin, o.token, channel)
	cancel()
	<-drained
	if finished != nil {
		<-finished
	}
	if rpcResult != nil {
		select {
		case rpcErr := <-rpcResult:
			if rpcErr != nil {
				return rpcErr
			}
		default:
		}
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("AI 观测监听不可用")
	}
	return nil
}
func tlsConfig(addr, cert, key, ca string) (*tls.Config, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, errors.New("请指定监听地址和端口")
	}
	if cert == "" && key == "" && ca == "" && net.ParseIP(host).IsLoopback() {
		return nil, nil
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	data, e := os.ReadFile(ca)
	pool := x509.NewCertPool()
	if err != nil || e != nil || !pool.AppendCertsFromPEM(data) {
		return nil, errors.New("跨主机入口须配置可用的服务端证书、私钥及客户端 CA")
	}
	return &tls.Config{Certificates: []tls.Certificate{pair}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS12}, nil
}
func (o *observer) preflight(ctx context.Context) error {
	return (agentpoll.Scope{Channel: channel}).Preflight(ctx, o.client, o.origin, o.token)
}
func readLimited(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, aiobserve.MaxBytes+1))
	var tooLarge *http.MaxBytesError
	if len(raw) > aiobserve.MaxBytes || errors.As(err, &tooLarge) {
		return nil, aiobserve.ErrSize
	}
	if err != nil {
		return nil, aiobserve.ErrFormat
	}
	return raw, nil
}
func (o *observer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" || r.URL.RawQuery != "" || r.URL.RawPath != "" || len(r.Trailer) > 0 || len(r.Header.Values("Cookie")) > 0 || len(r.Header.Values("Origin")) > 0 || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) > 1 {
		w.WriteHeader(400)
		return
	}
	if !o.authentic(r.Header.Values("Authorization")) {
		w.WriteHeader(401)
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		w.WriteHeader(415)
		return
	}
	var format string
	switch r.URL.Path {
	case "/v1/traces", "/v1/logs":
		format = strings.TrimPrefix(r.URL.Path, "/v1/")
		switch mt {
		case "application/x-protobuf":
		case "application/json":
			format += "-json"
		default:
			w.WriteHeader(415)
			return
		}
	case "/v1/events":
		switch mt {
		case "application/json", "application/cloudevents+json", "application/cloudevents-batch+json":
			format = "events"
		case "text/event-stream":
			format = "sse"
		case "application/x-ndjson":
			format = "jsonl"
		default:
			w.WriteHeader(415)
			return
		}
	default:
		w.WriteHeader(404)
		return
	}
	select {
	case o.slots <- struct{}{}:
		defer func() { <-o.slots }()
	default:
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(429)
		return
	}
	if err = o.preflight(r.Context()); err != nil {
		o.listener.DeliveryFailed()
		w.Header().Set("Retry-After", "10")
		w.WriteHeader(503)
		return
	}
	body := http.MaxBytesReader(w, r.Body, aiobserve.MaxBytes)
	var reader io.Reader = body
	switch r.Header.Get("Content-Encoding") {
	case "":
	case "gzip":
		gz, e := gzip.NewReader(body)
		if e != nil {
			w.WriteHeader(400)
			return
		}
		defer gz.Close()
		reader = gz
	default:
		w.WriteHeader(415)
		return
	}
	raw, err := readLimited(reader)
	if err == nil && len(raw) == 0 && mt == "application/x-protobuf" {
		reply(w, format, mt, aiobserve.Stats{})
		return
	}
	var st aiobserve.Stats
	if err == nil {
		st, err = o.project(r.Context(), raw, format)
	}
	switch {
	case errors.Is(err, aiobserve.ErrSize):
		w.WriteHeader(413)
	case errors.Is(err, aiobserve.ErrFormat):
		w.WriteHeader(400)
	case err != nil:
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(503)
	default:
		reply(w, format, mt, st)
	}
}
func reply(w http.ResponseWriter, format, mt string, s aiobserve.Stats) {
	if format == "events" || format == "jsonl" || format == "sse" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int{"received": s.Records - s.Rejected - s.Skipped, "rejected": s.Rejected})
		return
	}
	partial := s.Rejected > 0 || s.Skipped > 0
	reason := partialMessage(s)
	w.Header().Set("Content-Type", mt)
	if mt == "application/json" {
		result := map[string]any{}
		if partial {
			field := "rejectedSpans"
			if strings.HasPrefix(format, "logs") {
				field = "rejectedLogRecords"
			}
			result["partialSuccess"] = map[string]any{field: strconv.Itoa(s.Rejected), "errorMessage": reason}
		}
		_ = json.NewEncoder(w).Encode(result)
		return
	}
	if !partial {
		w.WriteHeader(200)
		return
	}
	// ExportTracePartialSuccess and ExportLogsPartialSuccess share the same wire fields.
	detail := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), uint64(s.Rejected))
	detail = protowire.AppendString(protowire.AppendTag(detail, 2, protowire.BytesType), reason)
	_, _ = w.Write(protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), detail))
}

var notDelivered = errors.New("未收到平台的有效结果回执")

func (o *observer) project(ctx context.Context, raw []byte, format string) (aiobserve.Stats, error) {
	b, stats, err := aiobserve.Project(raw, format, aiobserve.Options{Key: []byte(o.token), InspectContent: o.inspect, Matcher: o.matcher})
	if err != nil || len(b.Events) == 0 {
		return stats, err
	}
	// An old buffered span must not poison a batch of fresh observations.
	now := time.Now()
	valid := b.Events[:0]
	for _, e := range b.Events {
		if !e.ObservedAt().After(now.Add(-24*time.Hour)) || e.ObservedAt().After(now.Add(2*time.Minute)) {
			stats.Rejected++
			continue
		}
		valid = append(valid, e)
	}
	b.Events = valid
	if len(valid) == 0 {
		return stats, nil
	}
	if len(b.ValueLinks) > 0 {
		kept := make(map[string]bool, len(valid))
		for _, e := range valid {
			kept[e.ID] = true
		}
		links := b.ValueLinks[:0]
		for _, v := range b.ValueLinks {
			if kept[v.Event] {
				links = append(links, v)
			}
		}
		b.ValueLinks = links
	}
	return stats, o.submit(ctx, b)
}

func (o *observer) submit(ctx context.Context, b aiobserve.Batch) error {
	retry, err := o.deliver(ctx, b)
	if err != nil {
		o.listener.DeliveryFailed()
		if retry && o.pending != nil && o.pending.put(b) == nil {
			return nil
		}
		return err
	}
	if o.pending == nil || !o.pending.any() {
		o.listener.Delivered()
	}
	return nil
}
func (o *observer) deliver(ctx context.Context, b aiobserve.Batch) (bool, error) {
	if !b.Valid() {
		return false, aiobserve.ErrFormat
	}
	raw, _ := json.Marshal(b)
	if len(raw) > aiobserve.MaxResultBytes {
		return false, aiobserve.ErrSize
	}
	req, err := http.NewRequestWithContext(ctx, "POST", o.origin+aiobserve.Path, bytes.NewReader(raw))
	if err != nil {
		return false, notDelivered
	}
	var challenge [16]byte
	if _, err = rand.Read(challenge[:]); err != nil {
		return false, notDelivered
	}
	nonce := hex.EncodeToString(challenge[:])
	req.Header.Set("Authorization", "Bearer "+o.token)
	req.Header.Set("X-Scarlet-Observation", nonce)
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return true, notDelivered
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if resp.StatusCode == 400 || resp.StatusCode == 409 || resp.StatusCode == 422 {
			return false, aiobserve.ErrFormat
		}
		return resp.StatusCode == 429 || resp.StatusCode == 408 || resp.StatusCode >= 500, notDelivered
	}
	if len(resp.Header.Values("X-Scarlet-Observation")) != 1 || resp.Header.Get("X-Scarlet-Observation") != "v1."+nonce {
		return true, notDelivered
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	var ack aiobserve.Receipt
	if err != nil || len(body) > 1024 || json.Unmarshal(body, &ack) != nil || !b.Verify(ack) {
		return true, notDelivered
	}
	return false, nil
}
