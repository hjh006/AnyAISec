// ai-security-receipts forwards content-free durable customer runtime audit
// records. It never invokes models or tools; replaying an audit file is safe.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

const receiptPath = "/api/v1/ai-security/runtime-events"

func receiptURL(value string, local bool) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("platform URL must be an origin without credentials, path, query or fragment")
	}
	if u.Scheme != "https" && !(local && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
		return "", errors.New("HTTPS is required; -local permits loopback HTTP only")
	}
	u.Path = receiptPath
	return u.String(), nil
}

func readReportLine(line []byte) (aisecurity.ResultEnvelope, error) {
	var in aisecurity.ResultEnvelope
	if aisecurity.DecodeResultEnvelope(line, &in) == nil {
		if in.Version != 1 || !in.Result.Valid() || in.ReservationID != "" || in.Binding != "" {
			return in, errors.New("invalid source result")
		}
		return in, nil
	}
	// Migrate existing files locally; the old record is never the HTTP body.
	// Disallow duplicate keys and case aliases before they can overwrite
	// the event binding or a nested decision during legacy conversion.
	var record aisecurity.AuditRecord
	if jsonv2.Unmarshal(line, &record, jsonv2.RejectUnknownMembers(true)) != nil {
		return in, errors.New("invalid legacy record")
	}
	r, err := aisecurity.ProjectResult(record)
	return aisecurity.ResultEnvelope{Version: 1, Result: r}, err
}

// postReceipt returns whether a transient failure permits one resend of the
// exact result. Neither a permanent rejection nor a malformed ack is success.
func postReceipt(ctx context.Context, client *http.Client, target, token string, body []byte) (bool, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, errors.New("could not build receipt request")
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(r)
	if err != nil {
		var networkErr *net.OpError
		transient := errors.As(err, &networkErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		return transient, errors.New("receipt delivery failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// A server-specified backoff also applies to a continuously followed file.
		if after := agentpoll.RetryAfter(response); after > 0 {
			return false, agentpoll.WaitError{Err: fmt.Errorf("receipt delivery returned HTTP %d", response.StatusCode), After: after}
		}
		transient := response.Header.Get("Retry-After") == "" && (response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusBadGateway ||
			response.StatusCode == http.StatusServiceUnavailable || response.StatusCode == http.StatusGatewayTimeout)
		return transient, fmt.Errorf("receipt delivery returned HTTP %d", response.StatusCode)
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false, errors.New("invalid receipt acknowledgement format")
	}
	result, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil {
		return true, errors.New("receipt acknowledgement interrupted")
	}
	if len(result) > 4096 || !receipt.ValidSource(result) {
		return false, errors.New("invalid receipt acknowledgement")
	}
	return false, nil
}

func deliverReceipt(ctx context.Context, client *http.Client, target, token string, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	retry, err := postReceipt(ctx, client, target, token, body)
	if !retry {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(250 * time.Millisecond):
	}
	_, err = postReceipt(ctx, client, target, token, body)
	return err
}

func forwardReceipts(ctx context.Context, input io.Reader, client *http.Client, target, token string, fromLine int) (int, error) {
	if fromLine < 1 {
		return 0, errors.New("from-line must be at least 1")
	}
	if err := checkReceiptToken(token); err != nil {
		return 0, err
	}
	return submitReceiptLines(ctx, input, client, target, token, fromLine)
}
func checkReceiptToken(token string) error {
	encoded, ok := strings.CutPrefix(token, "spai_")
	if !ok || len(encoded) != 43 {
		return errors.New("invalid source token")
	}
	if decoded, err := base64.RawURLEncoding.Strict().DecodeString(encoded); err != nil || len(decoded) != 32 {
		return errors.New("invalid source token")
	}
	return nil
}
func submitReceiptLines(ctx context.Context, input io.Reader, client *http.Client, target, token string, fromLine int) (int, error) {
	// The configured endpoint alone may receive the token and result, even
	// when a caller passes a client with the default redirect behavior.
	direct := *client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	direct.Jar = nil
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 64*1024)
	count, lineNumber := 0, 0
	for scanner.Scan() {
		lineNumber++
		if lineNumber < fromLine {
			continue
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		report, err := readReportLine(line)
		if err != nil {
			return count, fmt.Errorf("audit line %d is not a supported result", lineNumber)
		}
		body, err := json.Marshal(report)
		if err != nil {
			return count, errors.New("could not encode audit record")
		}
		if err := deliverReceipt(ctx, &direct, target, token, body); err != nil {
			return count, fmt.Errorf("audit line %d: %w; keep this and subsequent records for retry", lineNumber, err)
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		return count, fmt.Errorf("could not read audit line %d or record exceeds 64 KiB", lineNumber+1)
	}
	if fromLine > 1 && lineNumber < fromLine {
		return count, errors.New("from-line is past the end of the audit input")
	}
	return count, nil
}

func run() error {
	platform := flag.String("platform", "", "platform HTTPS origin")
	tokenFile := flag.String("token-file", "", "0600 file containing the independent runtime source token")
	auditFile := flag.String("audit-file", "", "durable audit JSONL; empty reads stdin")
	fromLine := flag.Int("from-line", 1, "start at this physical audit line (1-based), including blank lines in the numbering")
	caFile := flag.String("ca-file", "", "optional private CA PEM bundle")
	local := flag.Bool("local", false, "allow synthetic loopback HTTP")
	tokenDir := flag.String("token-dir", "", "批量登记专用的工作区私有目录，从标准输入读取接收缺项清单")
	reg := flag.Bool("registration", false, "创建客户侧令牌，仅输出应用绑定摘要")
	revision := flag.Int64("published-revision", 0, "登记使用的发布修订")
	slot := flag.Int("application", 0, "发布目录中的应用序号，起始为 1")
	ready := flag.Bool("check-ready", false, "只检查来源、容量和目录，不读取回执文件")
	checkpointDir := flag.String("checkpoint-dir", "", "持续投递进度目录，默认使用私有输入目录，- 为仅内存")
	follow := flag.Bool("follow", false, "持续投递客户侧追加的结构化回执")
	interval := flag.Duration("interval", 30*time.Second, "持续投递间隔")
	flag.Parse()
	if *checkpointDir != "" && !*follow {
		return errors.New("-checkpoint-dir 仅适用于持续投递")
	}
	if flag.NArg() != 0 {
		return errors.New("请用命名参数指定客户设置")
	}
	if *reg {
		if *ready || *follow || *auditFile != "" || *fromLine != 1 || *platform != "" {
			return errors.New("登记模式不接收平台地址或业务回执")
		}
		if *tokenDir != "" {
			if *tokenFile != "" || *slot != 0 || *revision != 0 {
				return errors.New("批量登记不接受单个令牌文件、修订或应用参数")
			}
			return registerIntakePlan(*tokenDir, os.Stdin, os.Stdout)
		}
		return registerReceiptToken(*tokenFile, *revision, *slot, os.Stdout)
	}
	if *tokenDir != "" || *revision != 0 || *slot != 0 || (*ready && *follow) || (*follow && (*fromLine != 1 || *auditFile == "")) {
		return errors.New("请分别执行登记、检查、单次投递或持续投递")
	}
	target, err := receiptURL(*platform, *local)
	if err != nil {
		return err
	}
	token, err := readReceiptToken(*tokenFile)
	if err != nil {
		return err
	}
	transport := &http.Transport{
		Proxy: nil, DisableCompression: true, MaxResponseHeaderBytes: 16384,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
	if *caFile != "" {
		pem, err := os.ReadFile(*caFile)
		if err != nil {
			return errors.New("could not read private CA")
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return errors.New("private CA file has no valid certificate")
		}
		transport.TLSClientConfig.RootCAs = roots
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if *follow {
		err = followReceipts(ctx, client, target, token, *auditFile, *checkpointDir, *interval)
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}
	if err = (agentpoll.Scope{Channel: "ai_receipts"}).Preflight(ctx, client, target, token); err != nil {
		return err
	}
	if *ready {
		fmt.Println("来源及当前目录已核对，尚未读取或投递回执。")
		return nil
	}
	input := io.Reader(os.Stdin)
	if *auditFile != "" {
		file, _, err := agentpoll.PrivateFile(*auditFile)
		if err != nil {
			return errors.New("could not open audit file")
		}
		defer file.Close()
		input = file
	}
	count, err := forwardReceipts(ctx, input, client, target, token, *fromLine)
	if err != nil {
		return fmt.Errorf("acknowledged %d records: %w", count, err)
	}
	fmt.Printf("acknowledged %d runtime audit records (including idempotent replays)\n", count)
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
