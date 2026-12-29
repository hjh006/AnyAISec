package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func testFile(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func putTestFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
}

func TestControlJournalLegacyReplayAndPairedRecovery(t *testing.T) {
	ctx, conn, fixture, c := controlPGFixture(t)
	yes, no := true, false
	result := store.ControlResult{Phase: "apply", Code: "select_revoked", Success: true, HadSelect: &yes, HasSelect: &no, ObservedAt: time.Now().UTC().Truncate(time.Microsecond)}
	receipts := 0
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/operations/control/claim":
			json.NewEncoder(w).Encode(map[string]any{"command": c})
		case "/api/v1/operations/control/receipts":
			var got store.ControlReceipt
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !sameOriginal(got.Result, &result) || got.Lease != c.Lease {
				t.Error("changed migrated result")
			}
			receipts++
			_ = json.NewEncoder(w).Encode(map[string]bool{"accepted": true})
		default:
			t.Error("unexpected path")
		}
	}))
	defer h.Close()
	path := filepath.Join(t.TempDir(), "legacy.json")
	oldKey := controlJournalKey(c)
	legacy, _ := json.Marshal(map[string]any{oldKey: map[string]any{"spec": c.Spec, "phase": c.Phase, "state": "completed", "result": result}})
	putTestFile(t, path, legacy)
	agent := func() *controlAgent {
		return &controlAgent{origin: h.URL, token: "rotatable-test-token", path: path, client: h.Client(), dbConfig: fixture.dbConfig}
	}
	a := agent()
	unlock, err := a.openJournal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = agent().openJournal(); err == nil {
		t.Fatal("second writer acquired journal")
	}
	initial := testFile(t, path)
	for _, v := range []string{c.Spec.Host, c.Spec.Database, c.Spec.Schema, c.Spec.Table, c.Spec.Role, oldKey, "spec"} {
		if bytes.Contains(initial, []byte(v)) {
			t.Fatal("migration retained a private field or original index")
		}
	}
	if err = a.runOne(ctx); err != nil {
		t.Fatal(err)
	}
	next := c
	next.ID++
	if err = a.setEntry(a.commandKey(next), journalEntry{State: "completed", Result: result, ActionRef: a.actionRef(next.ID)}); err != nil {
		t.Fatal(err)
	}
	latest, key := testFile(t, path), testFile(t, path+".key")
	unlock()
	for _, bad := range [][]byte{nil, legacy, initial} {
		if bad == nil {
			if err = os.Remove(path); err != nil {
				t.Fatal(err)
			}
		} else {
			putTestFile(t, path, bad)
		}
		if _, err = agent().openJournal(); err == nil {
			t.Fatal("incomplete/stale restore permitted a claim")
		}
	}
	putTestFile(t, path, latest)
	if err = os.Remove(path + ".key"); err != nil {
		t.Fatal(err)
	}
	if _, err = agent().openJournal(); err == nil {
		t.Fatal("lost key allowed reinitialization")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err = agent().openJournal(); err == nil {
		t.Fatal("existing lock marker allowed a fresh state after both data files disappeared")
	}
	putTestFile(t, path, latest)
	putTestFile(t, path+".key", key)
	wrong := agent()
	wrong.origin = "https://different.example.test"
	if _, err = wrong.openJournal(); err == nil {
		t.Fatal("journal silently switched issuer")
	}
	restored := agent()
	restored.token = "rotated-token"
	unlock, err = restored.openJournal()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	c.Lease = "renewed-test-lease"
	if err = restored.runOne(ctx); err != nil || receipts != 2 || !controlDirect(t, ctx, conn, c.Spec) {
		t.Fatal("restored result reexecuted SQL or lost receipt", err)
	}
}

func TestControlJournalInvalidLegacyIsUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal")
	b := []byte(`{"unrecognized-private-key":{"spec":{"host":"private-host"},"phase":"private-phase","state":"completed","result":{}}}`)
	putTestFile(t, path, b)
	a := controlAgent{path: path, origin: "https://control.example.test"}
	if _, e := a.openJournal(); e == nil {
		t.Fatal("invalid source accepted")
	}
	if !bytes.Equal(testFile(t, path), b) {
		t.Fatal("unrecoverable migration overwrote original")
	}
	if _, e := os.Stat(path + ".key"); !os.IsNotExist(e) {
		t.Fatal("invalid initial migration installed unusable key")
	}
}

func TestControlJournalCrashRecoveryAndObjectReplacement(t *testing.T) {
	ctx, conn, a, c := controlPGFixture(t)
	restart := func() *controlAgent {
		n := &controlAgent{path: a.path, origin: a.origin, dbConfig: a.dbConfig}
		if err := n.loadJournal(); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if r, err := a.execute(ctx, c, a.commandKey(c)); err != nil || !r.Success {
		t.Fatal("initial synthetic apply", err)
	}
	// A v0 crash persisted the original direct ACL before the SQL commit.
	// The same claim must still recover that true value after offline migration.
	key := a.commandKey(c)
	legacyIntent, _ := json.Marshal(map[string]any{controlJournalKey(c): map[string]any{"spec": c.Spec, "phase": "apply", "state": "intent", "result": a.journal[key].Result}})
	a.path = filepath.Join(t.TempDir(), "migrated-intent")
	putTestFile(t, a.path, legacyIntent)
	a = restart()
	// A transient outage must not turn an uncertain commit into a permanent
	// failed receipt, and an expired lease may only observe its prior change.
	unavailable := *a.dbConfig
	unavailable.DialFunc = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("synthetic transport offline")
	}
	offline := *a
	offline.dbConfig = &unavailable
	if _, err := offline.execute(ctx, c, offline.commandKey(c)); err == nil || offline.journal[offline.commandKey(c)].State != "intent" {
		t.Fatal("transient database outage discarded pending intent")
	}
	deadline := c.ExpiresAt
	c.ExpiresAt = time.Now().Add(-time.Minute)
	applied := executeControl(t, a, ctx, c)
	if !applied.Success || applied.HadSelect == nil || !*applied.HadSelect || *applied.HasSelect {
		t.Fatal("interrupted apply lost original grant")
	}
	back := c
	back.Phase = "rollback"
	back.Original = &applied
	if r, err := a.execute(ctx, back, a.commandKey(back)); err != nil || !r.Success {
		t.Fatal("initial rollback", err)
	}
	a = restart()
	r := executeControl(t, a, ctx, back)
	if !r.Success || r.HadSelect == nil || *r.HadSelect || r.HasSelect == nil || !*r.HasSelect {
		t.Fatal("interrupted rollback lost original direct state")
	}

	c.ID++
	c.ExpiresAt = deadline
	applied = executeControl(t, a, ctx, c)
	if !applied.Success {
		t.Fatal("second action failed")
	}
	back = c
	back.Phase = "rollback"
	back.Original = &applied
	changed := back
	changed.Spec.Role = "different-role"
	if !a.scopeConflict(changed, a.commandKey(changed)) {
		t.Fatal("same action silently changed scope")
	}
	target := pgx.Identifier{c.Spec.Schema, c.Spec.Table}.Sanitize()
	if _, err := conn.Exec(ctx, "ALTER TABLE "+target+" RENAME TO qa_archived_table"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE TABLE "+target+" (value text)"); err != nil {
		t.Fatal(err)
	}
	r = executeControl(t, a, ctx, back)
	if r.Success || r.Code != "scope_changed" || controlDirect(t, ctx, conn, c.Spec) {
		t.Fatal("rollback granted permission on a replacement table")
	}
}

func TestControlJournalInterruptedAtomicRename(t *testing.T) {
	a := controlAgent{path: filepath.Join(t.TempDir(), "state"), origin: "https://control.example.test"}
	if err := a.loadJournal(); err != nil {
		t.Fatal(err)
	}
	initial := testFile(t, a.path)
	yes, no := true, false
	entry := journalEntry{State: "completed", Result: store.ControlResult{Phase: "apply", Code: "select_revoked", Success: true, HadSelect: &yes, HasSelect: &no, ObservedAt: time.Now().UTC()}}
	if e := a.setEntry(a.tag("command", []byte("synthetic")), entry); e != nil {
		t.Fatal(e)
	}
	after := testFile(t, a.path)
	for _, snapshot := range [][]byte{initial, after} {
		a.journalHead = a.tag("journal-head", initial)
		if err := a.saveKey(a.tag("journal-head", after)); err != nil {
			t.Fatal(err)
		}
		putTestFile(t, a.path, snapshot)
		if err := a.loadJournal(); err != nil || !bytes.Equal(testFile(t, a.path), snapshot) {
			t.Fatal("failed to recover atomically installed version", err)
		}
	}
}

func (a *controlAgent) setEntry(k string, e journalEntry) error {
	return a.writeEntry(k, e, false)
}
