// application-agent pulls a customer-approved metadata API in the customer's
// environment. Source credentials and unprojected configuration never leave it.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/applicationresult"
)

const (
	maxSnapshotBytes = 512 << 10
	observationPath  = "/api/v1/application-agent/results"
)

var (
	errSource          = agentpoll.ErrSource
	errDelivery        = errors.New("observation delivery failed")
	credentialValue    = regexp.MustCompile(`(?i)(?:\bbearer\s+\S{8,}|(?:api[_ -]?key|access[_ -]?token|refresh[_ -]?token|client[_ -]?secret|password|passwd|authorization|credential)["']?\s*[:=]\s*\S+|-----BEGIN[^\r\n]*PRIVATE KEY-----|\b(?:sk-(?:proj-|ant-)?|gh[opusr]_|github_pat_|xox[baprs]-|AIza)[A-Za-z0-9_-]{12,}|\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})`)
	cloudAccessKey     = regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)
	basicAuthorization = regexp.MustCompile(`(?i)\bbasic\s+([A-Za-z0-9+/]+={0,2})`)
	metadataURL        = regexp.MustCompile(`https?://[^\s<>"']+`)
)

type config struct {
	platform, sourceAPI     *url.URL
	platformToken, apiToken string
}

type applicationItem struct {
	AssetID int64             `json:"assetId"`
	Facts   map[string]string `json:"facts"`
}

type snapshot struct {
	Items []applicationItem `json:"items"`
}

type observation struct {
	BatchID    string            `json:"batchId"`
	ObservedAt time.Time         `json:"observedAt"`
	Status     string            `json:"status"`
	Items      []applicationItem `json:"items"`
}

func main() {
	interval := flag.Duration("interval", time.Minute, "collection interval, at least 30s")
	ready := flag.Bool("check-ready", false, "核对平台授权和资产绑定，不读客户接口")
	check := flag.Bool("check-config", false, "仅核对本地配置，不读取客户接口或发送结果")
	once := flag.Bool("once", false, "collect and deliver one observation")
	loopback := flag.Bool("allow-insecure-loopback", false, "allow explicit literal loopback HTTP for synthetic development fixtures")
	flag.Parse()
	if *ready && (*check || *once) || *check && *once {
		fmt.Fprintln(os.Stderr, "请分别执行离线检查、授权检查或单次采集")
		os.Exit(1)
	}
	if flag.NArg() != 0 || agentpoll.ValidateInterval(*interval) != nil {
		fmt.Fprintln(os.Stderr, "请使用 30 秒至 24 小时的间隔，不接受位置参数")
		os.Exit(1)
	}
	c, err := readConfig(os.Getenv, *loopback)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *check {
		fmt.Println(agentpoll.Checked)
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	client := newHTTPClient()
	defer client.CloseIdleConnections()
	if *ready {
		if err := c.preflight(ctx, client); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(agentpoll.Ready)
		return
	}
	if err := run(ctx, c, client, *once, *interval, os.Stderr); err != nil && !errors.Is(err, context.Canceled) {
		os.Exit(1)
	}
}

func readConfig(getenv func(string) string, loopback bool) (config, error) {
	var c config
	var err error
	if c.platform, err = approvedURL(getenv("SCARLET_URL"), true, loopback); err != nil {
		return c, errors.New("SCARLET_URL requires a fixed HTTPS origin; only explicit literal loopback HTTP is permitted for development")
	}
	if c.sourceAPI, err = approvedURL(getenv("SCARLET_APPLICATION_API_URL"), false, loopback); err != nil || agentpoll.SameEndpoint(c.sourceAPI, c.platform) {
		return c, errors.New("SCARLET_APPLICATION_API_URL requires a distinct fixed HTTPS URL without credentials, query or fragment")
	}
	c.platformToken, c.apiToken = getenv("SCARLET_APPLICATION_TOKEN"), getenv("SCARLET_APPLICATION_API_TOKEN")
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(c.platformToken)
	if len(c.platformToken) != 43 || err != nil || len(decoded) != 32 || !validAPIToken(c.apiToken) || c.apiToken == c.platformToken {
		return c, errors.New("configure valid application source credentials in the runtime environment")
	}
	return c, nil
}

func approvedURL(raw string, originOnly, loopback bool) (*url.URL, error) {
	u, err := agentpoll.FixedURL(raw, loopback)
	if err != nil || originOnly && u.Path != "" && u.Path != "/" {
		return nil, errors.New("invalid endpoint")
	}
	return u, nil
}

func validAPIToken(token string) bool {
	return len(token) <= 8192 && strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) < 0
}

func newHTTPClient() *http.Client {
	client := agentpoll.Client()
	client.Timeout = 10 * time.Second
	return client
}

func collect(ctx context.Context, c config, client *http.Client) ([]applicationItem, error) {
	raw, err := agentpoll.FetchJSON(ctx, client, c.sourceAPI.String(), c.apiToken, maxSnapshotBytes)
	if err != nil {
		return nil, err
	}
	return decodeSnapshot(raw)
}

func decodeSnapshot(raw []byte) ([]applicationItem, error) {
	if len(raw) > maxSnapshotBytes || !utf8.Valid(raw) || uniqueJSON(raw) != nil {
		return nil, errSource
	}
	var value snapshot
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || value.Items == nil || len(value.Items) > 50 {
		return nil, errSource
	}
	seen := map[int64]bool{}
	for _, item := range value.Items {
		// assetId is an explicit customer-approved platform mapping, never an
		// inference from a display name. The platform also enforces source scope.
		if item.AssetID <= 0 || seen[item.AssetID] || len(item.Facts) == 0 {
			return nil, errSource
		}
		seen[item.AssetID] = true
		for key, value := range item.Facts {
			projected, known := applicationresult.Project(key, value)
			if !known || !safeFact(value) {
				return nil, errSource
			}
			item.Facts[key] = projected
		}
	}
	return value.Items, nil
}

func safeFact(value string) bool {
	if strings.TrimSpace(value) == "" || utf8.RuneCountInString(value) > 1000 || strings.IndexFunc(value, unicode.IsControl) >= 0 || credentialValue.MatchString(value) || cloudAccessKey.MatchString(value) {
		return false
	}
	for _, match := range basicAuthorization.FindAllStringSubmatch(value, -1) {
		decoded, err := base64.StdEncoding.DecodeString(match[1])
		if err == nil && bytes.ContainsRune(decoded, ':') {
			return false
		}
	}
	for _, raw := range metadataURL.FindAllString(value, -1) {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
	}
	return true
}

// The schema has at most five nested levels. Reject duplicate keys before
// decoding so ambiguous asset mappings or fact values are never accepted.
func uniqueJSON(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var value func(int) error
	value = func(depth int) error {
		if depth > 6 {
			return errSource
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		delim, container := token.(json.Delim)
		if !container {
			return nil
		}
		if delim != '{' && delim != '[' {
			return errSource
		}
		seen := map[string]bool{}
		for decoder.More() {
			if delim == '{' {
				key, err := decoder.Token()
				name, ok := key.(string)
				if err != nil || !ok || seen[name] || depth == 0 && name != "items" || depth == 2 && name != "assetId" && name != "facts" || depth == 3 && !applicationresult.KnownKey(name) {
					return errSource
				}
				seen[name] = true
			}
			if err := value(depth + 1); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	}
	if err := value(0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errSource
	}
	return nil
}

func confirmsBatch(response *http.Response, batchID, expectedStatus string) bool {
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}
	const maxReceipt = 1024
	body, err := io.ReadAll(io.LimitReader(response.Body, maxReceipt+1))
	if err != nil || len(body) > maxReceipt {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		switch key {
		case "id":
			var id int64
			if d.Decode(&id) != nil || id <= 0 {
				return false
			}
		case "batchId", "status":
			var value string
			if d.Decode(&value) != nil || key == "batchId" && value != batchID || key == "status" && value != expectedStatus {
				return false
			}
		case "replayed":
			var replayed *bool
			if d.Decode(&replayed) != nil || replayed == nil {
				return false
			}
		default:
			return false
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') || len(seen) != 4 {
		return false
	}
	_, err = d.Token()
	return err == io.EOF
}

func deliver(ctx context.Context, c config, client *http.Client, body []byte, batchID, expectedStatus string) error {
	u := *c.platform
	u.Path = observationPath
	u.RawPath = ""
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
		if err != nil {
			return errDelivery
		}
		req.Header.Set("Authorization", "Bearer "+c.platformToken)
		req.Header.Set("Content-Type", "application/json")
		response, err := client.Do(req)
		status := 0
		if err == nil {
			status = response.StatusCode
			if status >= 200 && status < 300 {
				ok := status == http.StatusOK && confirmsBatch(response, batchID, expectedStatus)
				response.Body.Close()
				if ok {
					return nil
				}
				return errDelivery
			}
			_ = response.Body.Close()
			if d := agentpoll.RetryAfter(response); d > 0 {
				return agentpoll.WaitError{Err: errDelivery, After: d}
			}
			if response.Header.Get("Retry-After") != "" {
				return errDelivery
			}
		}
		if ctx.Err() != nil || status >= 300 && status < 500 && status != http.StatusTooManyRequests {
			return errDelivery
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return errDelivery
			case <-time.After(time.Duration(attempt+1) * 100 * time.Millisecond):
			}
		}
	}
	return errDelivery
}

func (c config) preflight(ctx context.Context, client *http.Client) error {
	return (agentpoll.Scope{Channel: "application"}).Preflight(ctx, client, c.platform.String(), c.platformToken)
}

func runOnce(ctx context.Context, c config, client *http.Client, out io.Writer) error {
	if err := c.preflight(ctx, client); err != nil {
		fmt.Fprintln(out, err)
		return err
	}
	items, sourceErr := collect(ctx, c, client)
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		fmt.Fprintln(out, "application-agent: unable to create an observation identifier")
		return errDelivery
	}
	// observedAt means when this API response was collected; it is not the
	// supplier's configuration-change time or an independent compliance result.
	observation := observation{BatchID: hex.EncodeToString(nonce), ObservedAt: time.Now().UTC(), Status: "success", Items: items}
	if sourceErr != nil {
		observation.Status, observation.Items = "error", []applicationItem{}
	}
	body, err := json.Marshal(observation)
	if err != nil || len(body) > maxSnapshotBytes {
		sourceErr = errSource
		observation.Status, observation.Items = "error", []applicationItem{}
		body, _ = json.Marshal(observation)
	}
	if err := deliver(ctx, c, client, body, observation.BatchID, observation.Status); err != nil {
		fmt.Fprintln(out, "application-agent: observation delivery failed; source state is unconfirmed")
		return err
	}
	if sourceErr != nil {
		fmt.Fprintln(out, "application-agent: source unavailable or invalid; failure observation delivered")
		return sourceErr
	}
	fmt.Fprintln(out, "application-agent: configuration observation delivered")
	return nil
}

func run(ctx context.Context, c config, client *http.Client, once bool, interval time.Duration, out io.Writer) error {
	failures := 0
	for {
		err := runOnce(ctx, c, client, out)
		if err != nil {
			failures = min(failures+1, 7)
		} else {
			failures = 0
		}
		if once {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(agentpoll.Delay(interval, failures, err)):
		}
	}
}
