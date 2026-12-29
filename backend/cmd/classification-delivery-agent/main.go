// classification-delivery-agent runs beside a customer-approved webhook target.
// The platform never chooses an arbitrary outbound destination for this process.
package main

import (
	"bytes"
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
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/internal/telemetryref"
)

type configuration struct {
	Platform, Token, Endpoint, ReceiverToken, CAFile string
	Local                                            bool
	ReferenceKey                                     []byte
}

var errDeliveryTransport = errors.New("transport")

func (cfg *configuration) setReferenceKey(encoded string) error {
	if encoded == "" {
		cfg.ReferenceKey = nil
		return nil
	}
	key, err := collector.CatalogReferenceKey(encoded)
	if err != nil || strings.EqualFold(encoded, cfg.Token) || strings.EqualFold(encoded, cfg.ReceiverToken) ||
		string(key) == cfg.Token || string(key) == cfg.ReceiverToken {
		return errors.New("SCARLET_DELIVERY_REF_KEY_HEX must be a separate customer-only 32-byte hex key")
	}
	cfg.ReferenceKey = key
	return nil
}

func validURL(raw string, local bool) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "\r\n\x00") {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return local && u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback())
}
func newClient(cfg configuration) (*http.Client, error) {
	if !validURL(cfg.Platform, cfg.Local) || !validURL(cfg.Endpoint, cfg.Local) || cfg.Token == "" || strings.ContainsAny(cfg.Token+cfg.ReceiverToken, "\r\n") {
		return nil, errors.New("invalid approved endpoint or credentials")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		raw, e := os.ReadFile(cfg.CAFile)
		if e != nil {
			return nil, errors.New("cannot load approved CA")
		}
		roots, e := x509.SystemCertPool()
		if e != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(raw) {
			return nil, errors.New("invalid approved CA")
		}
		tlsConfig.RootCAs = roots
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.TLSClientConfig = tlsConfig
	return &http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}
func post(ctx context.Context, client *http.Client, url, token string, body []byte, key string) (int, []byte, error) {
	r, e := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if e != nil {
		return 0, nil, errors.New("invalid delivery request")
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	} else {
		r.Header.Set("X-Scarlet-Node-Protocol", "results-v2")
	}
	resp, e := client.Do(r)
	if e != nil {
		return 0, nil, errDeliveryTransport
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if e != nil {
		return resp.StatusCode, nil, errDeliveryTransport
	}
	if len(raw) > 2<<20 {
		return resp.StatusCode, nil, errors.New("response")
	}
	return resp.StatusCode, raw, nil
}
func postPlatform(ctx context.Context, client *http.Client, cfg configuration, path string, body []byte) (int, []byte, error) {
	url := strings.TrimRight(cfg.Platform, "/") + "/api/v1/classification-delivery-agent/" + path
	status, raw, err := post(ctx, client, url, cfg.Token, body, "")
	// The platform may have committed before its response was interrupted.
	if errors.Is(err, errDeliveryTransport) && ctx.Err() == nil {
		return post(ctx, client, url, cfg.Token, body, "")
	}
	return status, raw, err
}

func runOnce(ctx context.Context, cfg configuration, client *http.Client) (bool, error) {
	nonce := make([]byte, 32)
	if _, e := rand.Read(nonce); e != nil {
		return false, e
	}
	lease := hex.EncodeToString(nonce)
	body, _ := json.Marshal(map[string]string{"leaseId": lease})
	status, raw, e := postPlatform(ctx, client, cfg, "claim", body)
	if e != nil {
		return false, e
	}
	if status == 204 {
		return false, nil
	}
	if status != 200 {
		return false, fmt.Errorf("claim rejected (%d)", status)
	}
	var claim store.ClassificationDeliveryClaim
	if json.Unmarshal(raw, &claim) != nil || claim.ID < 1 || claim.LeaseID != lease || claim.LeaseUntil.Before(time.Now()) {
		return false, errors.New("invalid or expired claim")
	}
	receipt := store.ClassificationDeliveryReceipt{DeliveryID: claim.ID, LeaseID: lease, PayloadDigest: claim.PayloadDigest, Status: "failed", ErrorCode: "configuration"}
	canonical, hash, e := store.CanonicalClassificationDelivery(claim.Payload)
	if e == nil && hash == claim.PayloadDigest && claim.Endpoint == cfg.Endpoint &&
		store.MatchesClassificationDeliveryResult(canonical, claim.ClassificationDelivery) {
		status, ack, e := post(ctx, client, cfg.Endpoint, cfg.ReceiverToken, canonical, fmt.Sprintf("scarlet-delivery:%d", claim.ID))
		receipt.ErrorCode = "transport"
		if e == nil {
			receipt.ErrorCode = "response"
			if status >= 200 && status < 300 {
				var result struct {
					DeliveryID    int64  `json:"deliveryId"`
					PayloadDigest string `json:"payloadDigest"`
					Status        string `json:"status"`
					RemoteRef     string `json:"remoteRef"`
				}
				decoder := json.NewDecoder(bytes.NewReader(ack))
				decoder.DisallowUnknownFields()
				receipt.ErrorCode = "acknowledgement"
				if decoder.Decode(&result) == nil && decoder.Decode(new(any)) == io.EOF && result.DeliveryID == claim.ID && result.PayloadDigest == hash && result.Status == "accepted" && len(result.RemoteRef) <= 200 && !strings.ContainsAny(result.RemoteRef, "\r\n\x00") {
					receipt.Status = "accepted"
					receipt.ErrorCode = ""
					if result.RemoteRef != "" && len(cfg.ReferenceKey) == 32 {
						receipt.RemoteRef = "hmac-sha256:" + telemetryref.Alias(cfg.ReferenceKey, "classification-delivery-ref", result.RemoteRef, 32)
					}
				}
			}
		}
	}
	report, _ := json.Marshal(receipt)
	status, raw, e = postPlatform(ctx, client, cfg, "receipts", report)
	if e != nil {
		return true, e
	}
	if status != 200 {
		return true, fmt.Errorf("receipt rejected (%d); redelivery uses the same idempotency key", status)
	}
	var saved store.ClassificationDelivery
	if json.Unmarshal(raw, &saved) != nil || saved.ID != receipt.DeliveryID || saved.PayloadDigest != receipt.PayloadDigest ||
		saved.Status != receipt.Status || saved.RemoteRef != receipt.RemoteRef || saved.ErrorCode != receipt.ErrorCode {
		return true, errors.New("invalid platform receipt acknowledgement")
	}
	return true, nil
}
func main() {
	modelDir := flag.String("model-dir", "", "sync a local classification model directory instead of forwarding webhook deliveries")
	platform := flag.String("url", os.Getenv("SCARLET_URL"), "Approved Scarlet platform base URL")
	endpoint := flag.String("endpoint", os.Getenv("SCARLET_DELIVERY_ENDPOINT"), "Exact approved receiver URL")
	once := flag.Bool("once", false, "Process one eligible delivery")
	local := flag.Bool("allow-insecure-loopback", false, "Allow HTTP only for explicit loopback fixtures")
	ca := flag.String("ca", os.Getenv("SCARLET_DELIVERY_CA_FILE"), "Optional verified private CA PEM")
	interval := flag.Duration("interval", 10*time.Second, "Poll interval, at least 1s")
	flag.Parse()
	cfg := configuration{Platform: *platform, Endpoint: *endpoint, Token: os.Getenv("SCARLET_CLASSIFICATION_DELIVERY_TOKEN"), ReceiverToken: os.Getenv("SCARLET_DELIVERY_RECEIVER_TOKEN"), CAFile: *ca, Local: *local}
	if err := cfg.setReferenceKey(os.Getenv("SCARLET_DELIVERY_REF_KEY_HEX")); err != nil {
		log.Fatal(err)
	}
	var modelKey []byte
	node := os.Getenv("SCARLET_CLASSIFICATION_NODE_REF")
	if *modelDir != "" {
		var err error
		modelKey, err = collector.CatalogReferenceKey(os.Getenv("SCARLET_CLASSIFICATION_MODEL_KEY_HEX"))
		if err != nil || *interval > time.Minute || !classificationml.IsRef(node) || !classificationml.PrivateDirectory(*modelDir) || strings.EqualFold(node, hex.EncodeToString(modelKey)) || bytes.Equal(modelKey, cfg.ReferenceKey) {
			log.Fatal("model sync requires a separate key, private directory, node reference and at most 60s interval")
		}
		cfg.Endpoint = cfg.Platform
		cfg.ReceiverToken = ""
	}
	client, e := newClient(cfg)
	if e != nil {
		log.Fatal(e)
	}
	if *interval < time.Second {
		log.Fatal("interval must be at least 1s")
	}
	for {
		var worked bool
		if *modelDir != "" {
			worked, e = syncModel(context.Background(), cfg, client, *modelDir, node, modelKey)
		} else {
			worked, e = runOnce(context.Background(), cfg, client)
		}
		if e != nil {
			log.Print(e)
		} else if worked {
			log.Print("delivery receipt saved")
		}
		if *once {
			if e != nil {
				os.Exit(1)
			}
			return
		}
		time.Sleep(*interval)
	}
}
