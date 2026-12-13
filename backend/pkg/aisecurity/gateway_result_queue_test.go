package aisecurity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func queuedGatewayFixture(id int) ResultEnvelope {
	return ResultEnvelope{Version: 1, ReservationID: strings.Repeat("a", 32), Binding: strings.Repeat("b", 64),
		Result: Result{EventID: fmt.Sprintf("%032x", id), ObservedAt: time.Now().UTC(), Stage: "completed",
			Kind: "model", Decision: "allow", Code: "allowed", Execution: Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}}}
}

func openTestGatewayQueue(t *testing.T, dir string) *gatewayResultQueue {
	t.Helper()
	q, e := openGatewayResultQueue(dir)
	if e != nil {
		t.Fatal(e)
	}
	return q
}

func TestGatewayPendingResultDurabilityAndConcurrentClaims(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pending")
	q := openTestGatewayQueue(t, dir)
	r := queuedGatewayFixture(1)
	id := r.Result.EventID
	const call = "synthetic-local-call-that-must-not-leave-memory"
	accepted := make(chan error, 12)
	for range 12 {
		go func() { accepted <- q.put(r, call) }()
	}
	success := 0
	for range 12 {
		if <-accepted == nil {
			success++
		}
	}
	if success != 1 || q.size() != 1 {
		t.Fatal("concurrent put must create one busy entry")
	}
	if _, _, ok := q.next(time.Now().Add(time.Hour)); ok {
		t.Fatal("entry is already in delivery")
	}
	changed := r
	changed.Binding = strings.Repeat("c", 64)
	if err := q.put(changed, call); err == nil {
		t.Fatal("same event was overwritten")
	}
	if read, err := q.read(id); err != nil || !reflect.DeepEqual(read, r) {
		t.Fatal("result changed before dispatch")
	}
	raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
	want, enc := json.Marshal(r)
	st, statErr := os.Stat(filepath.Join(dir, id+".json"))
	if err != nil || enc != nil || statErr != nil || !bytes.Equal(raw, want) || bytes.Contains(raw, []byte(call)) || st.Mode().Perm() != 0600 {
		t.Fatal("disk record contains non-projected data or wrong permissions")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("staging file survived successful put")
	}
	// A process may die after the durable put and before its first acknowledgement.
	if err := q.close(); err != nil {
		t.Fatal(err)
	}
	q = openTestGatewayQueue(t, dir)
	deadline := time.Now().Add(time.Hour).UTC()
	got, gotCall, ok := q.next(deadline)
	if !ok || got != id || gotCall != "" {
		t.Fatal("reopen did not recover only the durable identity")
	}
	if err := q.finish(id, false, deadline); err != nil {
		t.Fatal(err)
	}
	if err := q.close(); err != nil {
		t.Fatal(err)
	}
	q = openTestGatewayQueue(t, dir)
	if _, _, ok := q.next(deadline.Add(-time.Second)); ok {
		t.Fatal("restart discarded backoff")
	}
	claims := make(chan bool, 12)
	for range 12 {
		go func() { _, _, ok := q.next(deadline.Add(time.Second)); claims <- ok }()
	}
	success = 0
	for range 12 {
		if <-claims {
			success++
		}
	}
	if success != 1 {
		t.Fatal("concurrent worker double-claimed a due entry")
	}
	if err := q.finish(id, false, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := q.close(); err != nil {
		t.Fatal(err)
	}
	q = openTestGatewayQueue(t, dir)
	if _, _, ok := q.next(deadline.AddDate(1, 0, 0)); ok {
		t.Fatal("paused record retried after restart")
	}
	if err := q.close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, id+".json"), time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	q = openTestGatewayQueue(t, dir)
	if got, _, ok := q.next(deadline); !ok || got != id {
		t.Fatal("operator touch did not resume the paused record")
	}
	if err := q.finish(id, true, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := q.close(); err != nil {
		t.Fatal(err)
	}
	q = openTestGatewayQueue(t, dir)
	defer q.close()
	if q.size() != 0 {
		t.Fatal("acknowledged record reappeared after restart")
	}
}

func TestGatewayPendingResultStrictReadAndIsolation(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	good := queuedGatewayFixture(1)
	raw, err := json.Marshal(good)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(good.Result.EventID+".json", raw)
	bad := queuedGatewayFixture(2)
	body, _ := json.Marshal(bad)
	write(bad.Result.EventID+".json", bytes.Replace(body, []byte(`"version":1`), []byte(`"version":1,"raw":"synthetic-private-text"`), 1))
	other := queuedGatewayFixture(3)
	write(other.Result.EventID+".json", raw) // Content belongs to a different event.
	large := queuedGatewayFixture(4)
	write(large.Result.EventID+".json", bytes.Repeat([]byte("x"), gatewayResultFileLimit+1))
	link := queuedGatewayFixture(5)
	if err := os.Symlink(good.Result.EventID+".json", filepath.Join(dir, link.Result.EventID+".json")); err != nil {
		t.Fatal(err)
	}
	if fifo, err := exec.LookPath("mkfifo"); err == nil {
		if err := exec.Command(fifo, filepath.Join(dir, queuedGatewayFixture(6).Result.EventID+".json")).Run(); err != nil {
			t.Fatal("fixture FIFO creation failed")
		}
	}
	q := openTestGatewayQueue(t, dir)
	defer q.close()
	delivered, paused := 0, 0
	for {
		id, _, ok := q.next(time.Now().Add(time.Hour))
		if !ok {
			break
		}
		r, err := q.read(id)
		if err != nil {
			if strings.Contains(err.Error(), "synthetic-private-text") {
				t.Fatal("read error exposed source content")
			}
			paused++
		} else {
			if !reflect.DeepEqual(r, good) {
				t.Fatal("corrupt or aliased record was selected for submission")
			}
			delivered++
		}
		if err := q.finish(id, err == nil, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if delivered != 1 || paused != 2 {
		t.Fatalf("delivered %d paused %d", delivered, paused)
	}
	if _, err := q.read("../" + good.Result.EventID); err == nil {
		t.Fatal("accepted path traversal")
	}
}

func TestGatewayPendingResultRecoversStagingLinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	saveTmp := func(id int, link bool) (string, ResultEnvelope) {
		t.Helper()
		r := queuedGatewayFixture(id)
		tmp := filepath.Join(dir, ".pending-"+r.Result.EventID)
		raw, _ := json.Marshal(r)
		if err := os.WriteFile(tmp, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if link {
			if err := os.Link(tmp, filepath.Join(dir, r.Result.EventID+".json")); err != nil {
				t.Fatal(err)
			}
		}
		return tmp, r
	}
	a, first := saveTmp(4, false)
	b, second := saveTmp(5, true)
	partial := filepath.Join(dir, ".pending-"+queuedGatewayFixture(6).Result.EventID)
	if err := os.WriteFile(partial, []byte(`{"version":1`), 0600); err != nil {
		t.Fatal(err)
	}
	q := openTestGatewayQueue(t, dir)
	recovered := map[string]bool{}
	for {
		id, _, ok := q.next(time.Now().Add(time.Hour))
		if !ok {
			break
		}
		if _, err := q.read(id); err != nil {
			t.Fatal(err)
		}
		recovered[id] = true
		if err := q.finish(id, true, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(recovered) != 2 || !recovered[first.Result.EventID] || !recovered[second.Result.EventID] {
		t.Fatal("staged result was lost or partial result was dispatched")
	}
	for _, tmp := range []string{a, b} {
		if _, err := os.Lstat(tmp); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("acknowledged staging link retained")
		}
	}
	if err := q.close(); err != nil {
		t.Fatal(err)
	}
	q = openTestGatewayQueue(t, dir)
	defer q.close()
	if q.size() != 0 {
		t.Fatal("acknowledged staging links resurrected results")
	}
}

func TestGatewayPendingResultRejectsUnboundOrNonterminalReports(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "queue")
	q := openTestGatewayQueue(t, dir)
	defer q.close()
	for _, change := range []func(*ResultEnvelope){
		func(r *ResultEnvelope) { r.Version = 2 }, func(r *ResultEnvelope) { r.ReservationID = "" }, func(r *ResultEnvelope) { r.Binding = "synthetic-private-text" },
		func(r *ResultEnvelope) { r.Result.Stage = "prepared" }, func(r *ResultEnvelope) { r.Result.Kind = "discovery" },
		func(r *ResultEnvelope) { r.Result.Execution.Outcome = "synthetic-private-text" }, func(r *ResultEnvelope) { r.Result.EventID = "../private" },
	} {
		r := queuedGatewayFixture(11)
		change(&r)
		if err := q.put(r, "call"); err == nil || strings.Contains(err.Error(), "synthetic-private-text") {
			t.Fatal("invalid result admitted or content leaked")
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatal("invalid input reached disk")
	}
	for i := range maxGatewayPendingResults {
		q.entries[fmt.Sprintf("%032x", i)] = &gatewayPendingResult{}
	}
	if !q.full() || !errors.Is(q.put(queuedGatewayFixture(maxGatewayPendingResults+1), ""), errGatewayResultCapacity) {
		t.Fatal("queue exceeded capacity")
	}
}
