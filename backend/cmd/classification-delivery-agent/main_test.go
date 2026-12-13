package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeliveryUsesPinnedReceiverAndAcknowledgement(t *testing.T) {
	for _, mode := range []string{"accepted", "new_key", "no_key", "bad_ack", "wrong_endpoint", "legacy_payload", "unprojected_payload", "redirect", "bad_platform_ack", "empty_platform_ack", "interrupted_platform_responses"} {
		t.Run(mode, func(t *testing.T) {
			const platformToken = "synthetic-platform-token"
			const receiverToken = "synthetic-receiver-token"
			const receiverRef = "case for synthetic.person@example.invalid"
			snapshot := `{"id":2,"status":"published","items":[{"asset":{"id":9,"category":"business","businessLevel":"internal","statutoryCategory":"general"},"revision":1}]}`
			version := "scarlet-evidence-delivery-v2"
			if mode == "legacy_payload" {
				version = "scarlet-evidence-delivery-v1"
			}
			if mode == "unprojected_payload" {
				snapshot = strings.Replace(snapshot, `"id":9`, `"id":9,"name":"private-customer-label"`, 1)
			}
			projected, snapshotDigest, e := store.CanonicalClassificationDelivery([]byte(snapshot))
			if e != nil {
				t.Fatal(e)
			}
			envelope, e := json.Marshal(map[string]any{"schemaVersion": version, "resourceKind": "classification_publication", "resourceId": 2, "deliveryId": 7, "snapshotDigest": snapshotDigest, "snapshot": json.RawMessage(projected)})
			if e != nil {
				t.Fatal(e)
			}
			payload, hash, e := store.CanonicalClassificationDelivery(envelope)
			if e != nil {
				t.Fatal(e)
			}
			requests := 0
			redirected := 0
			var receipt store.ClassificationDeliveryReceipt
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected++; w.WriteHeader(204) }))
			defer other.Close()
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.Header.Get("X-Scarlet-Node-Protocol") != "" || r.Header.Get("Authorization") != "Bearer "+receiverToken || r.Header.Get("Idempotency-Key") != "scarlet-delivery:7" {
					t.Error("receiver credentials or idempotency key wrong")
				}
				body, _ := io.ReadAll(r.Body)
				if string(body) != string(payload) || strings.Contains(string(body), platformToken) {
					t.Error("payload or credential boundary wrong")
				}
				if mode == "redirect" {
					w.Header().Set("Location", other.URL)
					w.WriteHeader(302)
					return
				}
				digest := hash
				if mode == "bad_ack" {
					digest = strings.Repeat("0", 64)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"deliveryId": 7, "payloadDigest": digest, "status": "accepted", "remoteRef": receiverRef})
			}))
			defer receiver.Close()
			platformRequests := map[string]int{}
			firstBodies := map[string]string{}
			platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Scarlet-Node-Protocol") != "results-v2" || r.Header.Get("Authorization") != "Bearer "+platformToken {
					t.Error("platform credential not isolated")
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error("cannot read fixture request")
				}
				platformRequests[r.URL.Path]++
				if mode == "interrupted_platform_responses" {
					if platformRequests[r.URL.Path] == 1 {
						firstBodies[r.URL.Path] = string(body)
						// Simulate a committed request whose response was truncated in transit.
						w.Header().Set("Content-Length", "100")
						_, _ = w.Write([]byte("{"))
						return
					}
					if string(body) != firstBodies[r.URL.Path] {
						t.Error("interrupted request was replayed with a different lease or receipt")
					}
				}
				if strings.HasSuffix(r.URL.Path, "/claim") {
					var input struct{ LeaseID string }
					_ = json.Unmarshal(body, &input)
					lease, err := hex.DecodeString(input.LeaseID)
					if err != nil || len(lease) != 32 {
						t.Error("invalid opaque lease")
					}
					endpoint := receiver.URL
					if mode == "wrong_endpoint" {
						endpoint = other.URL
					}
					_ = json.NewEncoder(w).Encode(store.ClassificationDeliveryClaim{ClassificationDelivery: store.ClassificationDelivery{ID: 7, ResourceKind: "classification_publication", ResourceID: 2, PayloadDigest: hash}, LeaseID: input.LeaseID, LeaseUntil: time.Now().Add(time.Minute), Endpoint: endpoint, Payload: payload})
					return
				}
				if !strings.HasSuffix(r.URL.Path, "/receipts") {
					t.Error("unexpected platform path")
				}
				if json.Unmarshal(body, &receipt) != nil || strings.Contains(string(body), receiverRef) {
					t.Error("receipt must contain results only")
				}
				if mode == "no_key" && strings.Contains(string(body), `"remoteRef"`) {
					t.Error("unkeyed receipt should omit the receiver reference")
				}
				saved := store.ClassificationDelivery{ID: receipt.DeliveryID, PayloadDigest: receipt.PayloadDigest, Status: receipt.Status, RemoteRef: receipt.RemoteRef, ErrorCode: receipt.ErrorCode}
				switch mode {
				case "empty_platform_ack":
					w.WriteHeader(200)
				case "bad_platform_ack":
					saved.ID++
					_ = json.NewEncoder(w).Encode(saved)
				default:
					_ = json.NewEncoder(w).Encode(saved)
				}
			}))
			defer platform.Close()
			cfg := configuration{Platform: platform.URL, Token: platformToken, Endpoint: receiver.URL, ReceiverToken: receiverToken, Local: true}
			keyHex := strings.Repeat("a1", 32)
			switch mode {
			case "new_key":
				keyHex = strings.Repeat("b2", 32)
			case "no_key":
				keyHex = ""
			}
			if e := cfg.setReferenceKey(keyHex); e != nil {
				t.Fatal(e)
			}
			client, e := newClient(cfg)
			if e != nil {
				t.Fatal(e)
			}
			worked, e := runOnce(context.Background(), cfg, client)
			if mode == "empty_platform_ack" || mode == "bad_platform_ack" {
				if !worked || e == nil || strings.Contains(e.Error(), receiverRef) {
					t.Fatal("invalid platform acknowledgement should return a content-free error")
				}
				return
			}
			if e != nil || !worked {
				t.Fatal(worked, e)
			}
			want := "failed"
			if mode == "no_key" {
				want = "accepted"
				if receipt.RemoteRef != "" {
					t.Fatal("unexpected reference without a customer-only key")
				}
			}
			if mode == "accepted" || mode == "new_key" || mode == "interrupted_platform_responses" {
				want = "accepted"
				expectedKey, err := hex.DecodeString(keyHex)
				if err != nil {
					t.Fatal(err)
				}
				mac := hmac.New(sha256.New, expectedKey)
				mac.Write([]byte("classification-delivery-ref\x00" + receiverRef))
				if receipt.RemoteRef != "hmac-sha256:"+hex.EncodeToString(mac.Sum(nil)) {
					t.Fatal("receiver reference was not projected locally")
				}
			}
			if receipt.Status != want || receipt.PayloadDigest != hash || receipt.DeliveryID != 7 {
				t.Fatalf("invalid durable receipt: %+v", receipt)
			}
			wantRequests := 1
			if mode == "wrong_endpoint" || mode == "legacy_payload" || mode == "unprojected_payload" {
				wantRequests = 0
			}
			if requests != wantRequests {
				t.Fatalf("receiver called %d times, want %d", requests, wantRequests)
			}
			if mode == "interrupted_platform_responses" && (len(platformRequests) != 2 ||
				platformRequests["/api/v1/classification-delivery-agent/claim"] != 2 || platformRequests["/api/v1/classification-delivery-agent/receipts"] != 2) {
				t.Fatal("expected one replay each for the interrupted claim and receipt")
			}
			if redirected != 0 {
				t.Fatal("receiver redirect followed")
			}
		})
	}
}
func TestDeliveryRequiresVerifiedOrExplicitLoopbackURLs(t *testing.T) {
	for _, raw := range []string{"http://192.0.2.10/hook", "https://user:password@example.test/hook", "https://example.test/hook?token=private", "file:///tmp/target", "https://example.test/#fragment"} {
		if validURL(raw, true) {
			t.Fatal("unsafe approved URL accepted")
		}
	}
	if validURL("http://127.0.0.1/hook", false) || !validURL("http://LOCALHOST/hook", true) || !validURL("http://127.0.0.1/hook", true) || !validURL("https://receiver.example.test/hook", false) {
		t.Fatal("HTTPS/loopback policy incorrect")
	}
}

func TestReferenceKeyMustBeCustomerOnly(t *testing.T) {
	cfg := configuration{Token: strings.Repeat("ab", 32), ReceiverToken: strings.Repeat("R", 32)}
	for _, key := range []string{"too short", strings.Repeat("x", 64), strings.ToUpper(cfg.Token), hex.EncodeToString([]byte(cfg.ReceiverToken))} {
		if err := cfg.setReferenceKey(key); err == nil || strings.Contains(err.Error(), key) {
			t.Fatal("invalid or shared key should be rejected without disclosing it")
		}
	}
}
