package aisecurity

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestReplayJournalMigratesFullLegacyLifetime(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "journal")
	key := bytes.Repeat([]byte{0x69}, 32)
	if err := os.WriteFile(path+".key", key, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewWriter(file)
	app, principal := "synthetic-private-app", "synthetic-private-principal"
	legacyNonce, newNonce := "synthetic-private-v0-nonce", "synthetic-private-v1-nonce"
	oldKey := hash([]string{app, principal, legacyNonce})
	h := hmac.New(sha256.New, key)
	h.Write([]byte("replay-v1:" + hash([]string{app, principal, newNonce})))
	v1Key := hex.EncodeToString(h.Sum(nil))
	payloadHash := strings.Repeat("f", 64)
	fmt.Fprintf(out, "{\"key\":%q,\"digest\":%q}\n{\"v\":1,\"key\":%q}\n", oldKey, payloadHash, v1Key)
	for i := 2; i < 100000; i++ {
		fmt.Fprintf(out, "{\"key\":\"%x\"}\n", sha256.Sum256([]byte(fmt.Sprint(i))))
	}
	if err = out.Flush(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	j, err := OpenReplayJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, nonce := range []string{legacyNonce, newNonce} {
		if err = j.Reserve(app, principal, nonce, ""); !errors.Is(err, ErrReplay) {
			t.Fatal("imported nonce admitted", err)
		}
	}
	const next = "new-private-nonce-after-lifetime-cap"
	if err = j.Reserve(app, principal, next, "sensitive sample ignored"); err != nil {
		t.Fatal("full old journal refused new nonce", err)
	}
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	j, err = OpenReplayJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	for _, nonce := range []string{legacyNonce, newNonce, next} {
		if err = j.Reserve(app, principal, nonce, ""); !errors.Is(err, ErrReplay) {
			t.Fatal("restart forgot nonce", err)
		}
	}
	if err = j.db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(replayKeys).Stats().KeyN != 100001 {
			t.Fatal("wrong migrated count")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range files {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{app, principal, legacyNonce, newNonce, next, payloadHash, oldKey, v1Key, "sensitive sample ignored"} {
			if bytes.Contains(data, []byte(s)) {
				t.Fatalf("private source, payload digest or old key retained in %s", entry.Name())
			}
		}
	}
}

func TestReplayJournalMigrationFailuresPreserveSource(t *testing.T) {
	key := strings.Repeat("1", 64)
	rows := []struct {
		name, source string
		missing      bool
	}{
		{"truncated", fmt.Sprintf("{\"key\":%q}\n{\"v\":", key), false},
		{"duplicate", fmt.Sprintf("{\"key\":%q}\n{\"v\":1,\"key\":%q}\n", key, key), false},
		{"missing-key", fmt.Sprintf("{\"v\":1,\"key\":%q}\n", key), true},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "replay")
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			if !tc.missing {
				if err := os.WriteFile(path+".key", bytes.Repeat([]byte{7}, 32), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if j, err := OpenReplayJournal(path); err == nil {
				j.Close()
				t.Fatal("invalid import succeeded")
			}
			contents, err := os.ReadFile(path)
			if err != nil || string(contents) != tc.source {
				t.Fatal("failed migration damaged source", err)
			}
			if tc.missing {
				if _, err = os.Stat(path + ".key"); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("missing v1 key was regenerated")
				}
			}
		})
	}
}

func TestReplayJournalLockAndCrashRecovery(t *testing.T) {
	const env = "SCARLET_TEST_CRASH_REPLAY_PATH"
	if path := os.Getenv(env); path != "" {
		j, err := OpenReplayJournal(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = j.Reserve("app", "person", "before-crash", ""); err != nil {
			t.Fatal(err)
		}
		os.Exit(0) // No Close, as with process death immediately after Reserve.
	}
	path := filepath.Join(t.TempDir(), "replay")
	if err := os.WriteFile(path+".lock", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if j, err := OpenReplayJournal(path); err == nil {
		j.Close()
		t.Fatal("ignored live/unknown legacy lock")
	}
	if err := os.Remove(path + ".lock"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReplayJournalLockAndCrashRecovery$")
	cmd.Env = append(os.Environ(), env+"="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture process: %s %v", out, err)
	}
	j, err := OpenReplayJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := OpenReplayJournal(path); err == nil {
		other.Close()
		t.Fatal("concurrent process opened journal")
	}
	if err = j.Reserve("app", "person", "before-crash", ""); !errors.Is(err, ErrReplay) {
		t.Fatal("crash lost committed entry")
	}
	const workers = 20
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- j.Reserve("app", "person", "same-request", "") }()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrReplay) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatal("concurrent duplicate admitted", success)
	}
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	if err = j.Reserve("app", "person", "after-close", ""); err == nil {
		t.Fatal("closed handle admitted request")
	}
}

func TestReplayJournalFailsClosedOnMissingOrSwappedState(t *testing.T) {
	for _, mutation := range []string{"missing-db", "missing-key", "wrong-key", "wrong-marker", "missing-db-and-marker"} {
		t.Run(mutation, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "journal")
			j, err := OpenReplayJournal(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = j.Reserve("app", "person", "nonce", ""); err != nil {
				t.Fatal(err)
			}
			if err = j.Close(); err != nil {
				t.Fatal(err)
			}
			switch mutation {
			case "missing-db":
				err = os.Remove(path + ".db")
			case "missing-key":
				err = os.Remove(path + ".key")
			case "wrong-key":
				err = os.WriteFile(path+".key", bytes.Repeat([]byte{0x66}, 32), 0600)
			case "wrong-marker":
				raw, _ := json.Marshal(replayMarker{Version: 2, Store: strings.Repeat("a", 32)})
				err = os.WriteFile(path, raw, 0600)
			case "missing-db-and-marker":
				if err = os.Remove(path + ".db"); err == nil {
					err = os.Remove(path)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if j, err = OpenReplayJournal(path); err == nil {
				j.Close()
				t.Fatal("damaged journal silently reset")
			}
		})
	}
}

func TestReplayJournalResumesInterruptedImport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal")
	const nonce = "reserved-before-upgrade"
	line := fmt.Sprintf("{\"key\":%q}\n", hash([]string{"app", "member", nonce}))
	var source strings.Builder
	source.WriteString(line)
	for i := 0; i < 1100; i++ {
		fmt.Fprintf(&source, "{\"key\":\"%x\"}\n", sha256.Sum256([]byte(fmt.Sprint(i))))
	}
	full := source.String()
	if err := os.WriteFile(path, []byte(full+"{\"key\":"), 0600); err != nil {
		t.Fatal(err)
	}
	if j, err := OpenReplayJournal(path); err == nil {
		j.Close()
		t.Fatal("incomplete final record accepted")
	}
	// Correcting the truncated input before its first valid import must work.
	if err := os.WriteFile(path, []byte(full), 0600); err != nil {
		t.Fatal(err)
	}
	j, err := OpenReplayJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = j.Reserve("app", "member", nonce, ""); !errors.Is(err, ErrReplay) {
		t.Fatal("lost staged nonce")
	}
	if err = j.Reserve("app", "member", "after-upgrade", ""); err != nil {
		t.Fatal(err)
	}
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	// Simulate termination after the final DB commit but before replacing
	// the legacy JSONL and removing this version's migration lock.
	if err = os.WriteFile(path, []byte(full), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path+".lock", replayLock, 0600); err != nil {
		t.Fatal(err)
	}
	j, err = OpenReplayJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	for _, request := range []string{nonce, "after-upgrade"} {
		if err = j.Reserve("app", "member", request, ""); !errors.Is(err, ErrReplay) {
			t.Fatal("resumed import discarded committed keys")
		}
	}
}

func TestReplayJournalPartialStagePinsWholeLegacyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal")
	key := bytes.Repeat([]byte{0x77}, 32)
	first := hash([]string{"app", "member", "first"})
	second := hash([]string{"app", "member", "second"})
	prefix := fmt.Sprintf("{\"key\":%q}\n", first)
	full := prefix + fmt.Sprintf("{\"key\":%q}\n", second)
	if err := os.WriteFile(path, []byte(full), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".key", key, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := bolt.Open(path+".db", 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	stage := ReplayJournal{path: path, privateKey: key, db: db}
	sum, err := stage.legacyImportCheck(false)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		meta, e := tx.CreateBucket(replayMeta)
		if e != nil {
			return e
		}
		if e = meta.Put([]byte("staging"), sum); e != nil {
			return e
		}
		b, e := tx.CreateBucket(replayKeys)
		if e != nil {
			return e
		}
		return b.Put(stage.mac("replay-index-v2:", first), []byte{1})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(prefix), 0600); err != nil {
		t.Fatal(err)
	}
	if j, e := OpenReplayJournal(path); e == nil {
		j.Close()
		t.Fatal("truncated source replaced a pinned partial migration")
	}
	if err = os.WriteFile(path, []byte(full), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path + ".key"); err != nil {
		t.Fatal(err)
	}
	if j, e := OpenReplayJournal(path); e == nil {
		j.Close()
		t.Fatal("partial migration replaced its key")
	}
	if _, e := os.Stat(path + ".key"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("missing staging key was overwritten")
	}
	if err = os.WriteFile(path+".key", key, 0600); err != nil {
		t.Fatal(err)
	}
	j, err := OpenReplayJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	for _, nonce := range []string{"first", "second"} {
		if e := j.Reserve("app", "member", nonce, ""); !errors.Is(e, ErrReplay) {
			t.Fatal("partial import forgot a legacy key")
		}
	}
}
