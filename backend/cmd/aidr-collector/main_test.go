package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

func TestProjectionPrivacyScopeAndFormats(t *testing.T) {
	p := projection{key: bytes.Repeat([]byte{42}, 32), scope: "company-1"}
	samples := []struct{ source, format, raw, kind string }{
		{"edr", "normalized", `{"id":"external-id","deviceId":"sample-host","severity":"P1","observedAt":"2026-12-22T12:30:05Z"}`, "endpoint_alert"},
		{"siem", "wazuh", `{"id":"external-id","timestamp":"2026-12-22T12:30:05.400+0000","rule":{"level":12},"agent":{"id":"sample-host"},"full_log":"sample-private"}`, "correlated_alert"},
		{"xdr", "defender", `{"id":"external-id","createdDateTime":"2026-12-22T12:30:05Z","severity":"high","description":"sample-private","evidence":[{"@odata.type":"#microsoft.graph.security.deviceEvidence","azureAdDeviceId":"sample-host","mdeDeviceId":"other"}]}`, "correlated_alert"},
		{"identity", "entra", `{"id":"external-id","createdDateTime":"2026-12-22T12:30:05Z","riskLevelDuringSignIn":"high","deviceDetail":{"deviceId":"sample-host"},"userPrincipalName":"sample-private"}`, "identity_risk"},
	}
	refs := map[string]bool{}
	for _, v := range samples {
		projected, e := p.project(v.source, v.format, []byte(v.raw))
		duplicate, e2 := p.project(v.source, v.format, []byte(v.raw))
		if e != nil || e2 != nil || projected != duplicate || !projected.Valid() || projected.Severity != "P1" || projected.Kind != v.kind ||
			projected.EntityRef != p.ref("device", "sample-host") || refs[projected.EventRef] {
			t.Fatalf("invalid %s projection", v.source)
		}
		refs[projected.EventRef] = true
		var preview bytes.Buffer
		out := sender{preview: &preview}
		if e = out.feed(t.Context(), p, v.source, v.format, strings.NewReader(v.raw)); e != nil || strings.Contains(preview.String(), "sample-") || strings.Contains(preview.String(), "external-id") {
			t.Fatal("projection included private data", e)
		}
	}
	q := projection{key: p.key, scope: "company-2"}
	if p.ref("device", "sample-host") == q.ref("device", "sample-host") {
		t.Fatal("scope did not isolate reference")
	}
	for _, v := range []struct {
		index int
		raw   string
	}{
		{0, `{"id":"conflict",` + samples[0].raw[1:]}, {0, `{"originalText":"secret",` + samples[0].raw[1:]}, {0, samples[0].raw + "{}"},
		{1, strings.Replace(samples[1].raw, "12}", "16}", 1)},
		{2, strings.Replace(samples[2].raw, `"evidence":[`, `"evidence":[{"@odata.type":"#microsoft.graph.security.deviceEvidence","mdeDeviceId":"wrong-host"},`, 1)},
		{3, strings.Replace(samples[3].raw, "high", "hidden", 1)},
	} {
		f := samples[v.index]
		if _, e := p.project(f.source, f.format, []byte(v.raw)); e == nil {
			t.Fatal("accepted ambiguous signal", f.format)
		}
	}
	if _, e := p.project("edr", "wazuh", []byte(samples[1].raw)); e == nil {
		t.Fatal("crossed adapter source")
	}
}

func TestObserveProcessPresence(t *testing.T) {
	known := processSet{}
	device := strings.Repeat("b", 64)
	now := time.Now()
	snap := aiendpointdiscovery.Report{ProcessScan: aiendpointdiscovery.Complete, Tools: []string{"cursor", "chatgpt"}}
	r := known.changes(snap, device, now)
	if len(r) != 2 || !r[0].Valid() || !r[1].Valid() || r[0].Source != "coding" || r[1].Source != "desktop" || r[0].EventRef == r[1].EventRef ||
		len(known.changes(snap, device, now)) != 0 {
		t.Fatal("presence detected incorrectly")
	}
	snap.Tools = snap.Tools[:1]
	snap.ProcessScan = aiendpointdiscovery.Partial
	if len(known.changes(snap, device, now)) != 0 {
		t.Fatal("partial snapshot inferred disappearance")
	}
	snap.ProcessScan = aiendpointdiscovery.Complete
	result := known.changes(snap, device, now)
	if len(result) != 1 || !result[0].Valid() || result[0].Kind != "process_stop" || result[0].Product != "chatgpt" {
		t.Fatal("missing desktop change")
	}
}

func TestBrowserNativeFrameAndBoundAcknowledgement(t *testing.T) {
	token := "spr_" + strings.Repeat("A", 43)
	device := strings.Repeat("f", 64)
	received := make(chan aidrsignal.Report, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input aidrsignal.Report
		if r.URL.Path != aidrsignal.Path || r.Header.Get("Authorization") != "Bearer "+token || json.NewDecoder(r.Body).Decode(&input) != nil || !input.Valid() {
			t.Error("invalid transport")
			w.WriteHeader(400)
			return
		}
		received <- input
		nonce := r.Header.Get(receipt.GatewayNonceHeader)
		if input.Kind == "ai_usage" {
			nonce = "mismatch"
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(receipt.GatewayBindingHeader, receipt.GatewayBinding(nonce, input.EventRef))
		json.NewEncoder(w).Encode(aidrsignal.Receipt{ID: 9, EventRef: input.EventRef, ReceivedAt: time.Now()})
	}))
	defer srv.Close()
	if _, e := newSender(srv.URL, token, false); e == nil {
		t.Fatal("plaintext by default")
	}
	out, e := newSender(srv.URL, token, true)
	if e != nil {
		t.Fatal(e)
	}
	frame := func(data string) *bytes.Buffer {
		var b bytes.Buffer
		if e := binary.Write(&b, binary.NativeEndian, uint32(len(data))); e != nil {
			t.Fatal(e)
		}
		b.WriteString(data)
		return &b
	}
	if e = out.native(t.Context(), device, frame(`{"kind":"policy_block"}`)); e != nil {
		t.Fatal(e)
	}
	if got := <-received; got.Kind != "policy_block" || got.Source != "browser" || got.EntityRef != device || got.Severity != "P2" {
		t.Fatal("incorrect policy event")
	}
	if e = out.native(t.Context(), device, frame(`{"kind":"ai_usage"}`)); e != unconfirmed {
		t.Fatal("mismatched nonce accepted")
	}
	<-received
	for _, raw := range []string{`{"kind":"ai_usage","email":"user@example.test"}`, `{"kind":"process_start"}`, `{"kind":"policy_block","KIND":"ai_usage"}`, strings.Repeat("x", 130)} {
		if e = out.native(t.Context(), device, frame(raw)); e == nil {
			t.Fatal("unsafe native event")
		}
	}
	if len(received) > 0 {
		t.Fatal("unexpected requests")
	}
}

func TestNativeConfigurationPermissionsAndExtensionIdentity(t *testing.T) {
	id := strings.Repeat("a", 32)
	origin := "chrome-extension://" + id + "/"
	var m bytes.Buffer
	if e := manifest(id, &m); e != nil || !strings.Contains(m.String(), origin) {
		t.Fatal("manifest registration", e)
	}
	if e := manifest("*", &m); e == nil {
		t.Fatal("accepted wildcard extension")
	}
	if runtime.GOOS == "windows" {
		return
	}
	path := filepath.Join(t.TempDir(), "host.json")
	body := fmt.Sprintf(`{"url":"https://example.invalid","deviceRef":"%s","token":"opaque","extensionId":"%s"}`, strings.Repeat("f", 64), id)
	if e := os.WriteFile(path, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := readHostConfig(path, origin); e != nil {
		t.Fatal(e)
	}
	if _, e := readHostConfig(path, strings.ReplaceAll(origin, "a", "c")); e == nil {
		t.Fatal("unauthorized extension")
	}
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := readHostConfig(path, origin); e == nil {
		t.Fatal("public configuration")
	}
}
