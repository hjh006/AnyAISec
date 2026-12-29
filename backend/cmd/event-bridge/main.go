package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/eventack"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func main() {
	origin := flag.String("url", "", "fixed Scarlet Plume HTTPS origin")
	format := flag.String("format", "normalized", "normalized, wazuh, wazuh_context, pgaudit, host_status, host_telemetry, host_fleet, ai_artifact_scan or ai_artifact_integrity")
	file := flag.String("file", "", "read a single input file instead of stdin")
	assetID := flag.Int64("asset-id", 0, "existing workspace asset for host protection or AI artifact scan")
	artifactKind := flag.String("artifact-kind", "", "independently selected AI artifact kind: model_weights or dataset")
	artifactSHA256 := flag.String("artifact-sha256", "", "independently recorded SHA-256 for the selected artifact")
	scannerID := flag.String("scanner-id", "", "independently approved scanner ID")
	projectOnly := flag.Bool("project-only", false, "emit projected AI artifact findings as JSON lines without sending them")
	local := flag.Bool("local", false, "allow local Docker app or loopback HTTP")
	interval := flag.Duration("interval", 15*time.Minute, "approved artifact report feed interval")
	ready := flag.Bool("check-ready", false, "核对事件来源授权及可选资产，不读取客户扫描报告")
	maxArtifactMiB := flag.Int64("max-artifact-mib", 8192, "客户侧完整性核验的单文件 MiB 上限")
	check := flag.Bool("check-config", false, "离线检查制品扫描报告自动采集参数")
	once := flag.Bool("once", false, "read one approved artifact report snapshot")
	checkpointDir := flag.String("checkpoint-dir", "", "持续投递进度目录，默认使用私有输入目录，- 为仅内存")
	follow := flag.Bool("follow", false, "持续读取已有的私有规范化结果 JSONL，仅限明确指定的本地文件")
	listener := flag.String("listener-state", "", "Report listening or blocked from a running event spool, without uploading an event")
	flag.Parse()
	if *checkpointDir != "" && !*follow {
		stop("-checkpoint-dir 仅适用于持续投递")
	}
	if flag.NArg() != 0 {
		stop("use -file to specify the input file")
	}
	if *ready && (*check || *once) || *check && *once {
		stop("请分别执行离线检查、授权检查或单次采集")
	}
	inputFormat := canonicalFormat(*format)
	if *follow && (inputFormat != "normalized" || *listener != "" || *ready || *check || *once || *file == "" || *projectOnly || *assetID != 0) {
		stop("持续模式需要指定规范化结果文件，不能混用其他来源或检查选项")
	}
	if *listener != "" && ((*listener != "listening" && *listener != "blocked") || *check || *ready || *once || *file != "" || *assetID != 0 || *projectOnly || inputFormat != "normalized") {
		stop("invalid event spool heartbeat options")
	}
	if inputFormat == "ai_artifact_integrity" {
		if *file != "" || *projectOnly || *scannerID != "" || *artifactSHA256 != "" || os.Getenv("SCARLET_ARTIFACT_SCAN_API_URL") != "" || os.Getenv("SCARLET_ARTIFACT_SCAN_API_TOKEN") != "" {
			stop("本地完整性核验需独立的文件路径和登记摘要，不能混用报告接口或离线投影参数")
		}
		if err := runIntegrity(*origin, *artifactKind, *assetID, *maxArtifactMiB, *interval, *local, *check, *ready, *once); err != nil && !errors.Is(err, context.Canceled) {
			stop(err.Error())
		}
		return
	}
	if *maxArtifactMiB != 8192 {
		stop("-max-artifact-mib 仅用于 ai_artifact_integrity")
	}
	artifactScan := inputFormat == artifactScanFormat
	pin := artifactScanPin{Kind: *artifactKind, SHA256: *artifactSHA256, ScannerID: *scannerID}
	if artifactScan && !pin.valid() {
		stop("provide an independent artifact kind, SHA-256 and approved scanner ID")
	}
	if !artifactScan && (*projectOnly || *artifactKind != "" || *artifactSHA256 != "" || *scannerID != "") {
		stop("artifact pins and offline projection require -format ai_artifact_scan")
	}
	if *assetID < 0 || *assetID > 0 && inputFormat != "host_status" && inputFormat != "host_telemetry" && !artifactScan {
		stop("provide a positive asset ID for host protection or AI artifact scan")
	}
	var u *url.URL
	var token string
	var err error
	if !*projectOnly {
		u, err = url.Parse(*origin)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || u.Scheme != "https" && (u.Scheme != "http" || !*local || !(u.Hostname() == "app" || u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())) {
			stop("provide a fixed HTTPS origin, or a local origin with -local")
		}
		token = os.Getenv("SCARLET_OPERATIONS_TOKEN")
		if !runtimesecurity.ValidSourceToken(token) {
			stop("set SCARLET_OPERATIONS_TOKEN in the integration environment")
		}
	}
	if *listener != "" {
		var l agentpoll.Listener
		if *listener == "blocked" {
			l.DeliveryFailed()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := l.Beat(ctx, agentpoll.Client(), *origin, token, "security_events"); err != nil {
			stop("event spool heartbeat unavailable")
		}
		return
	}
	if inputFormat == "normalized" && (*follow || *ready) {
		if *ready && (*file != "" || *listener != "") {
			stop("授权检查不使用本地文件或心跳")
		}
		u.Path = "/api/v1/operations/security-events"
		period := time.Minute
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "interval" {
				period = *interval
			}
		})
		if err = watchEvents(u.String(), token, *file, *checkpointDir, period, *ready); err != nil && !errors.Is(err, context.Canceled) {
			stop(err.Error())
		}
		return
	}
	if artifactScan && !*projectOnly && *file == "" {
		feedURL, credential := os.Getenv("SCARLET_ARTIFACT_SCAN_API_URL"), os.Getenv("SCARLET_ARTIFACT_SCAN_API_TOKEN")
		if feedURL != "" || credential != "" {
			feed, err := agentpoll.NewFeed(feedURL, credential, *origin, token, *local)
			if err != nil {
				stop(err.Error())
			}
			if err = agentpoll.ValidateInterval(*interval); err != nil {
				stop(err.Error())
			}
			if *check {
				fmt.Println(agentpoll.Checked)
				return
			}
			u.Path = "/api/v1/operations/security-events"
			client := agentpoll.Client()
			defer client.CloseIdleConnections()
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			pull := artifactPull{feed: feed, client: client, pin: pin, assetID: *assetID, endpoint: u.String(), token: token, interval: *interval}
			if *ready {
				if err = pull.preflight(ctx); err != nil {
					stop(err.Error())
				}
				fmt.Println(agentpoll.Ready)
				return
			}
			err = agentpoll.Run(ctx, *interval, *once, pull.collect, func(err error) { fmt.Fprintln(os.Stderr, "artifact report pull failed:", err) })
			if err != nil && !errors.Is(err, context.Canceled) {
				stop(err.Error())
			}
			return
		}
	}
	if *check || *ready || *once {
		stop("请配置已授权的制品报告接口后再使用 -check-config、-check-ready 或 -once")
	}
	var reader io.Reader = os.Stdin
	var opened *os.File
	if *file != "" {
		opened, err = os.Open(*file)
		if err != nil {
			stop("alert file is not readable")
		}
		defer opened.Close()
		reader = opened
	}
	maxBytes := 1 << 20
	if artifactScan {
		maxBytes = artifactScanMaxBytes
	}
	raw, err := io.ReadAll(io.LimitReader(reader, int64(maxBytes)+1))
	if err != nil || len(raw) > maxBytes {
		stop("alert exceeds source-side size limit")
	}
	var bodies [][]byte
	if artifactScan {
		bodies, _, err = projectFindings(raw, pin, *assetID)
	} else if inputFormat == "host_fleet" {
		u.Path = "/api/v1/operations/host-protection/node-snapshots"
		var body []byte
		body, err = projectHostFleet(raw)
		if err == nil {
			body, err = externalHostReport(body)
		}
		bodies = append(bodies, body)
	} else {
		var event store.SecurityEventInput
		event, err = projectEvent(inputFormat, raw)
		if errors.Is(err, errHostNoAlert) || errors.Is(err, errHostTelemetryNoSignal) {
			fmt.Println("host protection input contains no reportable security event")
			return
		}
		if err == nil {
			key, scope := eventPrivacyKey()
			event, err = store.ProjectExternalEvent(event, key, scope, time.Now())
		}
		if err == nil {
			if *assetID > 0 {
				event.AssetID = *assetID
			}
			var body []byte
			body, err = json.Marshal(event)
			bodies = append(bodies, body)
		}
	}
	if err != nil {
		stop("unsupported or incomplete source metadata")
	}
	if *projectOnly {
		for _, body := range bodies {
			if _, err := fmt.Fprintln(os.Stdout, string(body)); err != nil {
				stop("could not write projected findings")
			}
		}
		return
	}
	if len(bodies) == 0 {
		fmt.Println("report contains no positive findings")
		return
	}
	if inputFormat != "host_fleet" {
		u.Path = "/api/v1/operations/security-events"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, body := range bodies {
		if err := deliverSecurityEvent(&client, u.String(), token, body); err != nil {
			stop(err.Error())
		}
	}
	fmt.Println("source metadata accepted")
}

func deliverSecurityEvent(client *http.Client, endpoint, token string, body []byte) error {
	return deliverSecurityEventContext(context.Background(), client, endpoint, token, body)
}

func deliverSecurityEventContext(parent context.Context, client *http.Client, endpoint, token string, body []byte) error {
	for attempt := 0; attempt < 3; attempt++ {
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			cancel()
			return errors.New("integration endpoint is invalid")
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		hostFleet := r.URL.Path == "/api/v1/operations/host-protection/node-snapshots"
		if hostFleet {
			r.Header.Set("X-Scarlet-Receipt", "bound-v1")
		}
		response, err := client.Do(r)
		status := 0
		confirmed, retryLater := eventack.Unconfirmed, time.Duration(0)
		if err == nil {
			status = response.StatusCode
			if status == http.StatusOK {
				confirmed = confirmsDelivery(response, body, hostFleet)
			}
			retryLater = agentpoll.RetryAfter(response)
			_ = response.Body.Close()
		}
		cancel()
		if confirmed == eventack.Detached {
			return errors.New("event accepted without a transfer link; verify registration, source and time window before new transfers")
		}
		if confirmed == eventack.Confirmed {
			return nil
		}
		if status >= 200 && status < 300 {
			return errors.New("unconfirmed integration receipt; keep the projected event for replay")
		}
		if retryLater > 0 {
			return agentpoll.WaitError{Err: errors.New("integration source is busy; retry the projected event later"), After: retryLater}
		}
		if status >= 300 && status < 500 && status != 429 && status != 408 {
			return errors.New("integration source or metadata was rejected")
		}
		if attempt < 2 {
			select {
			case <-parent.Done():
				return parent.Err()
			case <-time.After(time.Duration(200*(1<<attempt)) * time.Millisecond):
			}
		}
	}
	return errors.New("event delivery unconfirmed; retry the same projected event")
}
func stop(message string) { fmt.Fprintln(os.Stderr, message); os.Exit(1) }

func canonicalFormat(format string) string {
	switch format {
	case "shirudo_status":
		return "host_status"
	case "shirudo_telemetry":
		return "host_telemetry"
	case "shirudo_fleet":
		return "host_fleet"
	default:
		return format
	}
}

func projectEvent(format string, raw []byte) (store.SecurityEventInput, error) {
	if format == "host_status" {
		return projectHostStatus(raw)
	}
	if format == "host_telemetry" {
		return projectHostTelemetry(raw)
	}
	if format == "wazuh_context" || format == "pgaudit" {
		return projectDataEvent(format, raw)
	}
	if format == "normalized" {
		var event store.SecurityEventInput
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&event) != nil {
			return event, errors.New("invalid normalized event")
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			return event, errors.New("multiple alerts")
		}
		return event, nil
	}
	if format != "wazuh" {
		return store.SecurityEventInput{}, errors.New("unsupported event format")
	}
	// Wazuh full_log, data, host/agent identity and free-text descriptions are
	// intentionally not projected into the platform's metadata-only contract.
	var alert struct {
		ID        string `json:"id"`
		Timestamp string `json:"timestamp"`
		Rule      struct {
			ID    json.RawMessage `json:"id"`
			Level int             `json:"level"`
		} `json:"rule"`
	}
	if json.Unmarshal(raw, &alert) != nil || alert.ID == "" || alert.Rule.Level < 0 || alert.Rule.Level > 16 {
		return store.SecurityEventInput{}, errors.New("invalid alert")
	}
	var rule string
	if json.Unmarshal(alert.Rule.ID, &rule) != nil {
		var number json.Number
		if json.Unmarshal(alert.Rule.ID, &number) != nil {
			return store.SecurityEventInput{}, errors.New("invalid rule")
		}
		if _, err := strconv.ParseInt(string(number), 10, 64); err != nil {
			return store.SecurityEventInput{}, err
		}
		rule = string(number)
	}
	var observed time.Time
	var err error
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999-0700"} {
		observed, err = time.Parse(layout, alert.Timestamp)
		if err == nil {
			break
		}
	}
	if err != nil || rule == "" {
		return store.SecurityEventInput{}, errors.New("invalid alert identity or timestamp")
	}
	severity := "low"
	switch {
	case alert.Rule.Level >= 13:
		severity = "critical"
	case alert.Rule.Level >= 10:
		severity = "high"
	case alert.Rule.Level >= 7:
		severity = "medium"
	}
	return store.SecurityEventInput{EventID: alert.ID, ObservedAt: observed.UTC(), Outcome: "observed", Category: "custom", Rule: "wazuh:" + rule, Severity: severity, Count: 1, WindowSeconds: 1}, nil
}

func eventPrivacyKey() ([]byte, string) {
	configured, scope := os.Getenv("SCARLET_EVENT_CONTEXT_KEY_HEX"), os.Getenv("SCARLET_EVENT_CONTEXT_SCOPE")
	if configured == "" && scope == "" {
		return store.EventCredentialKey(os.Getenv("SCARLET_OPERATIONS_TOKEN")), "source"
	}
	key, err := hex.DecodeString(configured)
	if err != nil {
		return nil, ""
	}
	return key, scope
}

func externalHostReport(body []byte) ([]byte, error) {
	var report store.HostProtectionSnapshot
	if err := json.Unmarshal(body, &report); err != nil {
		return nil, err
	}
	key, scope := eventPrivacyKey()
	for i := range report.Exposures {
		e := &report.Exposures[i]
		var err error
		e.Advisory, e.UpatchID, err = store.ProjectHostReferences(e.Advisory, e.UpatchID, key, scope)
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(report)
}
