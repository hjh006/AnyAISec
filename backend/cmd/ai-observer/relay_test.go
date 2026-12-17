package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aialert"
)

func demoAlert() aialert.AlertCloudEvent {
	now := time.Now().UTC()
	return aialert.AlertCloudEvent{
		SpecVersion: aialert.Spec, Type: aialert.Type, ID: "12.5", Source: "urn:scarletplume:workspace:42", Time: now, DataContentType: "application/json",
		Data: aialert.AlertSnapshot{AlertVersion: aialert.AlertVersion{CaseID: 12, Revision: 5}, Lane: "data", Origin: "observer_chain", Operation: "tool", Signal: "retrieval_then_tool", Priority: 1, State: "open", Hits: 4, ReportedDenied: 3, LastSeen: now},
	}
}
func TestRelayReceipts(t *testing.T) {
	reader := aialert.Prefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{73}, 32))
	for _, c := range []struct{ format, path, ack string }{
		{"cloudevents", "/receive", ""},
		{"wecom", "/cgi-bin/webhook/send?key=private", `{"errcode":0}`},
		{"slack", "/services/abc/private/def", "ok"},
		{"feishu", "/open-apis/bot/v2/hook/private", `{"code":0}`},
		{"dingtalk", "/robot/send?access_token=private", `{"errcode":0}`},
	} {
		t.Run(c.format, func(t *testing.T) {
			t.Setenv("SCARLET_AI_ALERT_TOKEN", reader)
			t.Setenv("SCARLET_AI_ALERT_BEARER", "")
			t.Setenv("SCARLET_AI_ALERT_SECRET", "")
			var acked, redirected, delivered atomic.Int32
			var response atomic.Int32
			var malformed atomic.Bool
			sample := demoAlert()
			platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+reader {
					t.Error("platform key")
				}
				switch r.URL.Path {
				case aialert.Path:
					w.Header().Set("Content-Type", aialert.MediaType)
					if malformed.Load() {
						io.WriteString(w, `[{"bad":"extra content"}]`)
						return
					}
					json.NewEncoder(w).Encode([]aialert.AlertCloudEvent{sample})
				case aialert.Path + "/ack":
					raw, _ := io.ReadAll(r.Body)
					if r.Method != "POST" || string(raw) != `{"items":[{"caseId":12,"revision":5}]}` {
						t.Error("unexpected confirmation")
					}
					acked.Add(1)
					w.WriteHeader(204)
				default:
					t.Error("unexpected route")
					w.WriteHeader(400)
				}
			}))
			defer platform.Close()
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirect" {
					redirected.Add(1)
					return
				}
				delivered.Add(1)
				body, _ := io.ReadAll(r.Body)
				auth := r.Header.Get("Authorization")
				if strings.Contains(auth, reader) || bytes.Contains(body, []byte(reader)) || bytes.Contains(body, []byte("private")) {
					t.Error("crossed secret")
				}
				if c.format == "cloudevents" {
					if auth != "Bearer private-sink" || r.Header.Get("Content-Type") != aialert.MediaType || len(r.Header.Get("Idempotency-Key")) != 64 || !bytes.Contains(body, []byte(sample.Source)) {
						t.Error("CloudEvents contract")
					}
				} else {
					if auth != "" || !bytes.Contains(body, []byte("P1 · #12")) || bytes.Contains(body, []byte(sample.Source)) || bytes.Contains(body, []byte("网关阻断")) {
						t.Error("chat attributes")
					}
					if c.format == "dingtalk" && (!r.URL.Query().Has("sign") || !r.URL.Query().Has("timestamp")) {
						t.Error("DingTalk signature")
					}
					if c.format == "feishu" && !bytes.Contains(body, []byte(`"sign"`)) {
						t.Error("Feishu signature")
					}
				}
				switch response.Load() {
				case 0:
					w.WriteHeader(503)
				case 1:
					http.Redirect(w, r, "/redirect", 307)
				case 2:
					if c.format == "cloudevents" {
						w.WriteHeader(403)
					} else {
						io.WriteString(w, `{"errcode":1,"code":1,"StatusCode":0}`)
					}
				case 3:
					io.WriteString(w, "<html>sign in</html>")
				case 4:
					w.Header().Set("Content-Type", "text/plain")
					io.WriteString(w, "  <!doctype html>")
				case 5:
					if c.ack == "" {
						w.WriteHeader(204)
					} else {
						io.WriteString(w, c.ack)
					}
				}
			}))
			defer target.Close()
			t.Setenv("SCARLET_AI_ALERT_WEBHOOK", target.URL+c.path)
			if c.format == "cloudevents" {
				t.Setenv("SCARLET_AI_ALERT_BEARER", "private-sink")
			}
			if c.format == "feishu" || c.format == "dingtalk" {
				t.Setenv("SCARLET_AI_ALERT_SECRET", "private-secret")
			}
			r, err := newRelay(platform.URL, c.format, true)
			if err != nil {
				t.Fatal(err)
			}
			for i := range 5 {
				response.Store(int32(i))
				if e := r.sync(t.Context()); e == nil || strings.Contains(e.Error(), "private") || acked.Load() != 0 || redirected.Load() != 0 {
					t.Fatal("unexpected success or secret in error", i)
				}
			}
			response.Store(5)
			if e := r.sync(t.Context()); e != nil || acked.Load() != 1 {
				t.Fatal("confirm", e)
			}
			malformed.Store(true)
			if e := r.sync(t.Context()); e == nil || acked.Load() != 1 || delivered.Load() != 6 {
				t.Fatal("forwarded untrusted content")
			}
		})
	}
}
func TestRelayScope(t *testing.T) {
	t.Setenv("SCARLET_AI_ALERT_TOKEN", aialert.Prefix+base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{87}, 32)))
	t.Setenv("SCARLET_AI_ALERT_BEARER", "")
	t.Setenv("SCARLET_AI_ALERT_SECRET", "")
	for _, s := range []struct{ format, endpoint string }{
		{"slack", "https://hooks.slack.com.example.test/services/abc/abc/abc"},
		{"wecom", "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abcdef&redirect=elsewhere"},
		{"feishu", "https://user:passwd@open.feishu.cn/open-apis/bot/v2/hook/abcdef"},
		{"cloudevents", "http://remote.test/path"},
		{"dingtalk", "https://oapi.dingtalk.com/robot/send?access_token=x"},
		{"cloudevents", "https://sink.test/path#key"},
		{"slack", "http://127.0.0.1/services/ab/cd/ef"},
	} {
		t.Setenv("SCARLET_AI_ALERT_WEBHOOK", s.endpoint)
		if _, e := newRelay("https://platform.test", s.format, false); e == nil {
			t.Fatal("invalid target accepted")
		}
	}
}
