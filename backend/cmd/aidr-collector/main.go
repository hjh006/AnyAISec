// Command aidr-collector projects a single approved feed, observes AI process
// presence, or serves a managed browser extension through native messaging.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

type sender struct {
	endpoint, token string
	client          *http.Client
	preview         io.Writer
}

var invalid = errors.New("来源、设备代号、级别或事件格式无效")
var unconfirmed = errors.New("未收到有效回执，请核对来源状态和网络，使用同一记录重投")

func newSender(origin, token string, local bool) (sender, error) {
	u, e := agentpoll.FixedURL(origin, local)
	if e != nil || u.Path != "" && u.Path != "/" || !runtimesecurity.ValidSourceToken(token) {
		return sender{}, errors.New("请配置固定 HTTPS 服务地址和专用来源令牌")
	}
	u.Path = aidrsignal.Path
	return sender{endpoint: u.String(), token: token, client: agentpoll.Client()}, nil
}

func randomRef(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func decodeJSON(b []byte, dest any, strict bool) bool {
	if !utf8.Valid(b) || !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(b))) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if strict {
		d.DisallowUnknownFields()
	}
	return d.Decode(dest) == nil && d.Decode(new(any)) == io.EOF
}

// Retry transient transport failures with the same event and a fresh challenge.
// Neither a server error body nor a local event is included in diagnostics.
func (s sender) send(ctx context.Context, r aidrsignal.Report) error {
	if !r.Valid() {
		return invalid
	}
	if s.preview != nil {
		return json.NewEncoder(s.preview).Encode(r)
	}
	b, e := json.Marshal(r)
	if e != nil {
		return invalid
	}
	for attempt := 0; attempt < 3; attempt++ {
		nonce := randomRef(16)
		request, e := http.NewRequestWithContext(ctx, "POST", s.endpoint, bytes.NewReader(b))
		if e != nil {
			return invalid
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+s.token)
		request.Header.Set(receipt.GatewayNonceHeader, nonce)
		response, e := s.client.Do(request)
		delay := time.Second << attempt
		if e == nil {
			if response.StatusCode == http.StatusOK {
				defer response.Body.Close()
				body, err := io.ReadAll(io.LimitReader(response.Body, 1025))
				var ack aidrsignal.Receipt
				media, _, parse := mime.ParseMediaType(response.Header.Get("Content-Type"))
				if parse != nil || media != "application/json" || err != nil || len(body) > 1024 ||
					len(response.Header.Values(receipt.GatewayBindingHeader)) != 1 ||
					response.Header.Get(receipt.GatewayBindingHeader) != receipt.GatewayBinding(nonce, r.EventRef) ||
					!decodeJSON(body, &ack, true) || ack.EventRef != r.EventRef || ack.ID < 1 || ack.ReceivedAt.IsZero() {
					return unconfirmed
				}
				return nil
			}
			response.Body.Close()
			if response.StatusCode != 429 && response.StatusCode < 500 {
				return fmt.Errorf("信号未接收，HTTP %d", response.StatusCode)
			}
			var ok bool
			if delay, ok = receipt.RetryDelay(response, delay, 5*time.Second); !ok {
				return unconfirmed
			}
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
	}
	return unconfirmed
}

type processSet map[string]bool

func (seen processSet) changes(snapshot aiendpointdiscovery.Report, device string, at time.Time) []aidrsignal.Report {
	var results []aidrsignal.Report
	add := func(product, kind string) {
		results = append(results, aidrsignal.Report{Source: aiendpointdiscovery.ProcessSource(product), Product: product, Kind: kind, Severity: "P3", EntityRef: device, ObservedAt: at, EventRef: randomRef(32)})
	}
	if snapshot.ProcessScan == aiendpointdiscovery.Unavailable {
		return nil
	}
	for _, product := range snapshot.Tools {
		if !seen[product] {
			seen[product] = true
			add(product, "process_start")
		}
	}
	// A partial snapshot can reveal a tool but cannot establish its disappearance.
	if snapshot.ProcessScan == aiendpointdiscovery.Complete {
		for product := range seen {
			if !slices.Contains(snapshot.Tools, product) {
				delete(seen, product)
				add(product, "process_stop")
			}
		}
	}
	return results
}

func (s sender) watch(ctx context.Context, device string, period time.Duration, once bool) error {
	if !validDevice(device) || period < time.Second || period > 5*time.Minute {
		return invalid
	}
	known := processSet{}
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	for {
		snap := aiendpointdiscovery.ProcessSnapshot()
		if snap.ProcessScan == aiendpointdiscovery.Unavailable {
			return errors.New("此设备未提供受支持的进程快照")
		}
		if snap.ProcessScan == aiendpointdiscovery.Partial {
			fmt.Fprintln(os.Stderr, "进程快照不完整，仅报告新增发现")
		}
		for _, r := range known.changes(snap, device, time.Now().UTC()) {
			if e := s.send(ctx, r); e != nil {
				return e
			}
		}
		if once {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s sender) feed(ctx context.Context, p projection, source, format string, stream io.Reader) error {
	if !slices.Contains([]string{"edr", "xdr", "siem", "identity"}, source) || !validFormat(source, format) {
		return invalid
	}
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(nil, 1<<20)
	count := 0
	for scanner.Scan() {
		count++
		r, e := p.project(source, format, scanner.Bytes())
		if e == nil {
			e = s.send(ctx, r)
		}
		if e != nil {
			return fmt.Errorf("第 %d 条记录未确认，%w", count, e)
		}
	}
	if scanner.Err() != nil || count == 0 {
		return fmt.Errorf("接收 %d 条后输入中断、为空或超过单行限制", count)
	}
	return nil
}

func run(ctx context.Context) error {
	mode := flag.String("mode", "", "watch / feed / device-ref / browser-manifest / browser-enroll")
	origin := flag.String("url", "", "赤翎的固定 HTTPS 地址")
	local := flag.Bool("local", false, "允许回环地址 HTTP，仅限本地验收")
	source := flag.String("source", "", "feed 输入来源 edr / xdr / siem / identity")
	format := flag.String("format", "normalized", "normalized / wazuh / defender / entra")
	preview := flag.Bool("preview", false, "仅在标准输出预览结构化结果，不连接平台")
	once := flag.Bool("once", false, "watch 仅检查一次")
	period := flag.Duration("interval", 5*time.Second, "watch 进程采样间隔 (1s–5m)")
	extensionID := flag.String("extension-id", "", "签发本机消息清单的受管扩展 ID")
	flag.Parse()
	if flag.NArg() != 0 {
		return invalid
	}
	switch *mode {
	case "browser-enroll":
		return enrollBrowser(*origin, *extensionID)
	case "browser-manifest":
		return manifest(*extensionID, os.Stdout)
	case "device-ref":
		p, e := localProjection()
		if e != nil {
			return e
		}
		device := os.Getenv("SCARLET_ENDPOINT_DEVICE_ID")
		if !validLocalID(device) {
			return invalid
		}
		_, e = fmt.Fprintln(os.Stdout, p.ref("device", device))
		return e
	case "watch", "feed":
	default:
		return errors.New("请选择采集模式，使用 -help 查看参数")
	}
	out := sender{preview: os.Stdout}
	if !*preview {
		var e error
		out, e = newSender(*origin, os.Getenv("SCARLET_AIDR_TOKEN"), *local)
		if e != nil {
			return e
		}
	} else if *origin != "" {
		return invalid
	}
	if *mode == "watch" {
		if *source != "" || *format != "normalized" {
			return invalid
		}
		return out.watch(ctx, os.Getenv("SCARLET_AIDR_DEVICE_REF"), *period, *once)
	}
	if *once {
		return invalid
	}
	p, e := localProjection()
	if e != nil {
		return e
	}
	return out.feed(ctx, p, *source, *format, os.Stdin)
}

func main() {
	if len(os.Args) > 1 && nativeOrigin.MatchString(os.Args[1]) {
		if !nativeHost(os.Args[1]) {
			os.Exit(1)
		}
		return
	}
	if e := run(context.Background()); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
