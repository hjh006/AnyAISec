package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
)

func TestTransferProjectionLocalOnly(t *testing.T) {
	secret, attempt, hash := strings.Repeat("61", 32), strings.Repeat("35", 16), strings.Repeat("70", 32)
	reg, err := projectTransfer("transfer_domain", strings.NewReader(""), secret)
	if err != nil {
		t.Fatal(err)
	}
	ref := reg.(map[string]string)["keyRef"]
	if !strings.HasPrefix(ref, "td1_") || strings.Contains(ref, secret) {
		t.Fatal("registration must be opaque")
	}
	input := store.SecurityEventInput{EventID: "synthetic-transfer-private", DataContext: &datasafety.Context{Kind: "endpoint", Channel: "file_copy", Operation: "copy", FileDigest: hash, Categories: []string{"email"}, Capture: "complete", Enforcement: "blocked"}, Outcome: "observed", Category: "data_leak", Rule: "dlp:blocked", Count: 1, WindowSeconds: 1, Severity: "high", ObservedAt: time.Now().UTC()}
	body, _ := json.Marshal(map[string]any{"attempt": attempt, "sha256": hash, "event": input})
	project := func(raw, key string) store.SecurityEventInput {
		v, err := projectTransfer("transfer_observation", strings.NewReader(raw), key)
		if err != nil {
			t.Fatal(err)
		}
		return v.(store.SecurityEventInput)
	}
	ev := project(string(body), secret)
	raw, _ := json.Marshal(ev)
	for _, local := range []string{secret, attempt, hash, input.EventID} {
		if strings.Contains(string(raw), local) {
			t.Fatal("local evidence escaped")
		}
	}
	if ev.DataContext.FileDigest != "" || !ev.Transfer.Valid() || ev.Transfer.KeyRef != ref {
		t.Fatal("projection incomplete")
	}
	if _, err = store.ProjectExternalEvent(ev, nil, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	next := project(strings.Replace(string(body), attempt, strings.Repeat("36", 16), 1), secret)
	if next.Transfer.TraceRef == ev.Transfer.TraceRef || next.Transfer.ContentRef == ev.Transfer.ContentRef {
		t.Fatal("reusable content token")
	}
	for _, bad := range []string{strings.Replace(string(body), hash, strings.Repeat("81", 32), 1),
		strings.Replace(string(body), "attempt", "ATTEMPT", 1), `{"raw":"content",` + string(body[1:]), `{"sha256":"bad",` + string(body[1:]),
		strings.Replace(string(body), attempt, "invalid", 1), string(body) + strings.Repeat(" ", 65537)} {
		if _, err = projectTransfer("transfer_observation", strings.NewReader(bad), secret); err == nil {
			t.Error("accepted invalid transfer")
		}
	}
	if _, err = projectTransfer("transfer_domain", nil, "123"); err == nil {
		t.Fatal("short privacy key accepted")
	}
}
