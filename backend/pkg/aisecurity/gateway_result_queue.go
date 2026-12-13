package aisecurity

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const maxGatewayPendingResults = 10_000
const gatewayResultFileLimit = 8192

var errGatewayResultQueue = errors.New("pending gateway result unavailable")
var errGatewayResultCapacity = errors.New("pending gateway result capacity reached")

type gatewayPendingResult struct {
	callID string // A live reservation lookup key; never written to disk.
	due    time.Time
	info   os.FileInfo
	busy   bool
}

type gatewayResultQueue struct {
	mu      sync.Mutex
	root    *os.Root
	entries map[string]*gatewayPendingResult
}

// The caller owns the outer journal lock. The file name binds the event ID;
// the modification time persists the next retry independently of the report.
func openGatewayResultQueue(dir string) (*gatewayResultQueue, error) {
	dir = filepath.Clean(dir)
	if base := filepath.Base(dir); base == "." || base == ".." || base == string(filepath.Separator) {
		return nil, errGatewayResultQueue
	}
	if err := os.Mkdir(dir, 0700); err == nil {
		parent, e := os.Open(filepath.Dir(dir))
		if e != nil {
			return nil, errGatewayResultQueue
		}
		e = parent.Sync()
		ce := parent.Close()
		if e != nil || ce != nil {
			return nil, errGatewayResultQueue
		}
	} else if !errors.Is(err, os.ErrExist) {
		return nil, errGatewayResultQueue
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, errGatewayResultQueue
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errGatewayResultQueue
	}
	q := &gatewayResultQueue{root: root, entries: make(map[string]*gatewayPendingResult)}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errGatewayResultQueue
	}
	reader, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, errGatewayResultQueue
	}
	defer reader.Close()
	var staged []string
	for {
		files, e := reader.ReadDir(128)
		for _, file := range files {
			if id, ok := strings.CutPrefix(file.Name(), ".pending-"); ok && ValidResultID(id) {
				staged = append(staged, id)
				continue
			}
			id, ok := strings.CutSuffix(file.Name(), ".json")
			if !ok || !ValidResultID(id) {
				continue
			}
			st, e := root.Lstat(file.Name())
			if e != nil || !privateResultFile(st) {
				continue
			}
			if len(q.entries) >= maxGatewayPendingResults {
				root.Close()
				return nil, errGatewayResultCapacity
			}
			due := st.ModTime()
			if due.Equal(time.Unix(0, 0)) {
				due = time.Time{}
			}
			q.entries[id] = &gatewayPendingResult{due: due, info: st}
		}
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			root.Close()
			return nil, errGatewayResultQueue
		}
	}
	for _, id := range staged {
		q.recoverStaged(id)
	}
	if len(staged) > 0 && q.syncDir() != nil {
		root.Close()
		return nil, errGatewayResultQueue
	}
	return q, nil
}

// A crash can leave the staged inode, the published link, or both. A published
// record wins. Never remove a different inode just because its ID matches.
func (q *gatewayResultQueue) recoverStaged(id string) {
	name := ".pending-" + id
	st, err := q.root.Lstat(name)
	if err != nil || !privateResultFile(st) {
		return
	}
	final := id + ".json"
	if cur, e := q.root.Lstat(final); e == nil {
		if cur.Mode().IsRegular() && os.SameFile(st, cur) {
			_ = q.root.Remove(name)
		}
		return
	} else if !errors.Is(e, os.ErrNotExist) || len(q.entries) >= maxGatewayPendingResults {
		return
	}
	f, err := q.openFile(name, st)
	if err != nil {
		return
	}
	defer f.Close()
	if _, err := readQueuedResult(f, id); err != nil || f.Sync() != nil {
		return
	}
	if q.root.Link(name, final) != nil {
		return
	}
	_ = q.root.Remove(name)
	due := st.ModTime()
	if due.Equal(time.Unix(0, 0)) {
		due = time.Time{}
	}
	q.entries[id] = &gatewayPendingResult{due: due, info: st}
}

func privateResultFile(st os.FileInfo) bool {
	return st.Mode().IsRegular() && st.Mode().Perm() == 0600 && st.Size() > 0 && st.Size() <= gatewayResultFileLimit
}

func validQueuedGatewayReport(report ResultEnvelope) bool {
	r := report.Result
	return report.Version == 1 && ValidResultID(report.ReservationID) && digest.MatchString(report.Binding) &&
		r.Valid() && r.GatewayKind() && (r.Stage == "completed" || r.Stage == "decision" && (r.Decision == "deny" || r.Decision == "approval_required"))
}

func (q *gatewayResultQueue) close() error {
	if q.root.Close() != nil {
		return errGatewayResultQueue
	}
	return nil
}

func (q *gatewayResultQueue) size() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.entries)
}

func (q *gatewayResultQueue) full() bool { return q.size() >= maxGatewayPendingResults }

func (q *gatewayResultQueue) syncDir() error {
	dir, err := q.root.Open(".")
	if err != nil {
		return errGatewayResultQueue
	}
	defer dir.Close()
	if dir.Sync() != nil {
		return errGatewayResultQueue
	}
	return nil
}

func (q *gatewayResultQueue) put(report ResultEnvelope, callID string) error {
	if !validQueuedGatewayReport(report) {
		return errGatewayResultQueue
	}
	raw, err := json.Marshal(report)
	if err != nil || len(raw) > gatewayResultFileLimit {
		return errGatewayResultQueue
	}
	id := report.Result.EventID
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.entries[id]; ok {
		return errGatewayResultQueue
	}
	if len(q.entries) >= maxGatewayPendingResults {
		return errGatewayResultCapacity
	}
	tmp := ".pending-" + id
	f, err := q.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errGatewayResultQueue
	}
	n, err := f.Write(raw)
	if err == nil && n == len(raw) {
		err = f.Sync()
	}
	st, statErr := f.Stat()
	closeErr := f.Close()
	if n != len(raw) || err != nil || closeErr != nil || statErr != nil || !privateResultFile(st) {
		return errGatewayResultQueue
	}
	// Link publishes a complete inode without ever replacing an existing event.
	if err = q.root.Link(tmp, id+".json"); err != nil {
		return errGatewayResultQueue
	}
	item := &gatewayPendingResult{callID: callID, info: st, busy: true}
	q.entries[id] = item
	if q.root.Remove(tmp) != nil || q.syncDir() != nil {
		item.busy = false // Leave it paused until a restart can establish durability.
		return errGatewayResultQueue
	}
	return nil
}

func (q *gatewayResultQueue) next(now time.Time) (string, string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, item := range q.entries {
		if !item.busy && !item.due.IsZero() && !now.Before(item.due) {
			item.busy = true
			return id, item.callID, true
		}
	}
	return "", "", false
}

// Opening nonblocking also prevents a racing replacement with a FIFO from
// stalling the worker. Check the opened inode before reading a single byte.
func (q *gatewayResultQueue) openFile(name string, expected os.FileInfo) (*os.File, error) {
	st, err := q.root.Lstat(name)
	if err != nil || !privateResultFile(st) || !os.SameFile(st, expected) {
		return nil, errGatewayResultQueue
	}
	f, err := q.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errGatewayResultQueue
	}
	opened, err := f.Stat()
	current, nameErr := q.root.Lstat(name)
	if err != nil || nameErr != nil || !privateResultFile(opened) || !privateResultFile(current) ||
		!os.SameFile(st, opened) || !os.SameFile(opened, current) {
		f.Close()
		return nil, errGatewayResultQueue
	}
	return f, nil
}

func (q *gatewayResultQueue) read(id string) (ResultEnvelope, error) {
	if !ValidResultID(id) {
		return ResultEnvelope{}, errGatewayResultQueue
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	item := q.entries[id]
	if item == nil || !item.busy {
		return ResultEnvelope{}, errGatewayResultQueue
	}
	f, err := q.openFile(id+".json", item.info)
	if err != nil {
		return ResultEnvelope{}, errGatewayResultQueue
	}
	defer f.Close()
	return readQueuedResult(f, id)
}

func readQueuedResult(f *os.File, id string) (ResultEnvelope, error) {
	raw, err := io.ReadAll(io.LimitReader(f, gatewayResultFileLimit+1))
	var report ResultEnvelope
	if err != nil || DecodeResultEnvelope(raw, &report) != nil || !validQueuedGatewayReport(report) || report.Result.EventID != id {
		return ResultEnvelope{}, errGatewayResultQueue
	}
	return report, nil
}

func (q *gatewayResultQueue) finish(id string, remove bool, next time.Time) error {
	if !ValidResultID(id) {
		return errGatewayResultQueue
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	item := q.entries[id]
	if item == nil || !item.busy {
		return errGatewayResultQueue
	}
	item.busy = false
	item.due = time.Time{} // On filesystem failure do not spin on one broken item.
	f, err := q.openFile(id+".json", item.info)
	if err != nil {
		return errGatewayResultQueue
	}
	defer f.Close()
	name := id + ".json"
	if remove {
		tmp := ".pending-" + id
		if st, err := q.root.Lstat(tmp); err == nil {
			if !st.Mode().IsRegular() || !os.SameFile(st, item.info) || q.root.Remove(tmp) != nil || q.syncDir() != nil {
				return errGatewayResultQueue
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return errGatewayResultQueue
		}
		if q.root.Remove(name) != nil {
			return errGatewayResultQueue
		}
		delete(q.entries, id)
		return q.syncDir()
	}
	stamp := next
	if next.IsZero() {
		stamp = time.Unix(0, 0)
	}
	if q.root.Chtimes(name, stamp, stamp) != nil || f.Sync() != nil {
		return errGatewayResultQueue
	}
	item.due = next
	return nil
}
