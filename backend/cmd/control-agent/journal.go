package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

const journalCap = 4 << 20

// Includes the JSON map key, both 64-character references, a full RFC3339Nano
// timestamp and the largest allowed result. Writers check the bound as well.
const journalRecordCap = 512

// Every historical row is at least 128 bytes including its key and required
// JSON fields. Its intent may grow by one record and it may need one rollback.
// Only those exact continuations may consume this compatibility allowance.
const journalRecoveryCap = journalCap + (journalCap/128+1)*2*journalRecordCap

var invalidJournal = errors.New("invalid control journal or journal key")
var errJournalCapacity = errors.New("control journal capacity reached")

type journalEntry struct {
	State     string              `json:"state"`
	Result    store.ControlResult `json:"result"`
	ActionRef string              `json:"actionRef,omitempty"`
	TargetRef string              `json:"targetRef,omitempty"`
}
type journalFile struct {
	Version int                     `json:"version"`
	Entries map[string]journalEntry `json:"entries"`
}

func fixedHex(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func validEntry(e journalEntry) bool {
	r := e.Result
	if e.State != "intent" && e.State != "completed" || r.Phase != "apply" && r.Phase != "rollback" ||
		r.ObservedAt.IsZero() || e.TargetRef != "" && !fixedHex(e.TargetRef) || e.ActionRef != "" && !fixedHex(e.ActionRef) {
		return false
	}
	if e.State == "intent" {
		return !r.Success && r.Code == "execution_failed" && r.HadSelect != nil && r.HasSelect == nil
	}
	if r.Success {
		return r.HadSelect != nil && r.HasSelect != nil && (r.Phase == "apply" && r.Code == "select_revoked" && !*r.HasSelect || r.Phase == "rollback" && r.Code == "select_restored" && *r.HasSelect)
	}
	return slices.Contains([]string{"configuration_mismatch", "scope_changed", "permission_denied", "execution_failed", "expired", "database_unavailable"}, r.Code)
}

func (a *controlAgent) tag(domain string, value []byte) string {
	m := hmac.New(sha256.New, a.journalSecret)
	m.Write([]byte("scarlet/control-journal/v1\x00" + a.origin + "\x00" + domain + "\x00"))
	m.Write(value)
	return hex.EncodeToString(m.Sum(nil))
}

func (a *controlAgent) commandKey(c store.ControlCommand) string {
	// IDs were never stored separately in v0. Its exact command hash is a
	// common transient input to the new keyed index on upgrade and on claim.
	return a.tag("command", []byte(controlJournalKey(c)))
}

func (a *controlAgent) actionRef(id int64) string {
	return a.tag("action", []byte(strconv.FormatInt(id, 10)))
}
func (a *controlAgent) scopeConflict(c store.ControlCommand, key string) bool {
	ref := a.actionRef(c.ID)
	other := c
	if c.Phase == "apply" {
		other.Phase = "rollback"
	} else {
		other.Phase = "apply"
	}
	otherKey := a.commandKey(other)
	for k, e := range a.journal {
		if e.ActionRef == ref && k != key && k != otherKey {
			return true
		}
	}
	return false
}

// The legacy journal may have overly broad permissions. Read only a regular
// file and replace it with a new 0600 result file. A key or lock must already
// be private; silently accepting an exposed secret would weaken every ref.
func readPrivateFile(path string, max int64, secret bool) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() > max || secret && !privateControlPermissions(before) {
		return nil, invalidJournal
	}
	f, err := openControlFile(path, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || !info.Mode().IsRegular() || info.Size() > max || secret && !privateControlPermissions(info) {
		return nil, invalidJournal
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, invalidJournal
	}
	return data, nil
}

func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".control-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return publishControlFile(f.Name(), path, dir)
}

func decodeJournal(data []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return invalidJournal
	}
	return nil
}

func (a *controlAgent) openJournal() (func(), error) {
	if err := os.MkdirAll(filepath.Dir(a.path), 0700); err != nil {
		return nil, err
	}
	lock, err := openControlFile(a.path+".lock", true)
	if err != nil {
		return nil, err
	}
	if info, e := lock.Stat(); e != nil || !info.Mode().IsRegular() || !privateControlPermissions(info) {
		lock.Close()
		return nil, invalidJournal
	}
	if err = lockControlFile(lock); err != nil {
		lock.Close()
		return nil, err
	}
	closeLock := func() { lock.Close() }
	const marker = "scarlet-control-state-v1\n"
	saved, e := io.ReadAll(io.LimitReader(lock, int64(len(marker)+1)))
	if e != nil || len(saved) > 0 && string(saved) != marker {
		closeLock()
		return nil, invalidJournal
	}
	a.initialized = string(saved) == marker
	if err = a.loadJournal(); err != nil {
		closeLock()
		return nil, err
	}
	if !a.initialized {
		if _, err = lock.WriteAt([]byte(marker), 0); err == nil {
			err = lock.Sync()
		}
		if err != nil {
			closeLock()
			return nil, err
		}
		a.initialized = true
	}
	return closeLock, nil
}

func (a *controlAgent) loadJournal() error {
	data, err := readPrivateFile(a.path, journalRecoveryCap, false)
	absent := errors.Is(err, os.ErrNotExist)
	if err != nil && !absent {
		return err
	}
	var header struct {
		Version int `json:"version"`
	}
	if !absent && json.Unmarshal(data, &header) != nil {
		return invalidJournal
	}
	if header.Version != 0 && header.Version != 1 || header.Version == 0 && len(data) > journalCap {
		return invalidJournal
	}
	if a.initialized && (absent || header.Version != 1) {
		return invalidJournal
	}
	if header.Version == 1 {
		info, e := os.Lstat(a.path)
		if e != nil || !info.Mode().IsRegular() || !privateControlPermissions(info) {
			return invalidJournal
		}
	}
	keyBlob, err := readPrivateFile(a.path+".key", 512, true)
	if errors.Is(err, os.ErrNotExist) && header.Version == 0 {
		a.journalSecret = make([]byte, 32)
		if _, err = rand.Read(a.journalSecret); err != nil {
			return err
		}
		a.journalHead = a.tag("journal-head", data)
	} else {
		var k journalKeyFile
		if err != nil || decodeJournal(keyBlob, &k) != nil || len(k.Secret) != 32 || !fixedHex(k.Head) || (k.Pending != "" && !fixedHex(k.Pending)) {
			return invalidJournal
		}
		a.journalSecret = k.Secret
		a.journalHead = a.tag("journal-head", data)
		if a.journalHead != k.Head && a.journalHead != k.Pending {
			return invalidJournal
		}
		if k.Pending != "" {
			if err = a.saveKey(""); err != nil {
				return err
			}
		}
	}
	a.journal = make(map[string]journalEntry)
	if absent {
		return a.persist(true)
	}
	if header.Version == 1 {
		var j journalFile
		if decodeJournal(data, &j) != nil || j.Entries == nil {
			return invalidJournal
		}
		for k, e := range j.Entries {
			if !fixedHex(k) || !validEntry(e) {
				return invalidJournal
			}
		}
		a.journal = j.Entries
		return nil
	}
	// Verify every legacy entry before atomically replacing the old file. Do
	// not copy the private target, unkeyed index, or arbitrary text forward.
	type legacyEntry struct {
		Spec   store.ControlSpec   `json:"spec"`
		Phase  string              `json:"phase"`
		State  string              `json:"state"`
		Result store.ControlResult `json:"result"`
	}
	var old map[string]legacyEntry
	if decodeJournal(data, &old) != nil || old == nil {
		return invalidJournal
	}
	for k, v := range old {
		e := journalEntry{State: v.State, Result: v.Result}
		if !fixedHex(k) || v.Phase != v.Result.Phase || !validEntry(e) {
			return invalidJournal
		}
		a.journal[a.tag("command", []byte(k))] = e
	}
	return a.persist(true)
}

// Both sides of an interrupted atomic rename are recoverable. Once a write
// finishes the key sidecar accepts only the current file, including after a
// restart or restoration from an incomplete backup.
type journalKeyFile struct {
	Secret  []byte `json:"secret"`
	Head    string `json:"head"`
	Pending string `json:"pending,omitempty"`
}

func (a *controlAgent) saveKey(pending string) error {
	data, err := json.Marshal(journalKeyFile{a.journalSecret, a.journalHead, pending})
	if err != nil {
		return err
	}
	return writePrivateFile(a.path+".key", data)
}

func (a *controlAgent) persist(continuation bool) error {
	raw, err := json.Marshal(journalFile{Version: 1, Entries: a.journal})
	if err != nil {
		return err
	}
	if len(raw) > journalRecoveryCap || !continuation && a.admissionSize(len(raw)) > journalCap {
		return errJournalCapacity
	}
	next := a.tag("journal-head", raw)
	if err = a.saveKey(next); err != nil {
		return err
	}
	if err = writePrivateFile(a.path, raw); err != nil {
		return err
	}
	a.journalHead = next
	return a.saveKey("")
}

// A new command cannot consume space needed to finish an outstanding write or
// record the restoration of a permission that was revoked here.
func (a *controlAgent) admissionSize(used int) int {
	rollbacks := make(map[string]bool)
	for _, e := range a.journal {
		if e.State == "intent" {
			used += journalRecordCap
		}
		if e.Result.Phase == "rollback" && e.ActionRef != "" {
			rollbacks[e.ActionRef] = true
		}
	}
	for _, e := range a.journal {
		if e.Result.Phase == "apply" && (e.State == "intent" || confirmedOriginal(&e.Result)) && !rollbacks[e.ActionRef] {
			used += journalRecordCap
		}
	}
	return used
}

func (a *controlAgent) recordCommand(c store.ControlCommand, k string, e journalEntry) error {
	matched := false
	if c.Phase == "rollback" {
		apply := c
		apply.Phase = "apply"
		original, ok := a.journal[a.commandKey(apply)]
		matched = ok && original.State == "completed" && sameOriginal(original.Result, c.Original)
	}
	return a.writeEntry(k, e, matched)
}

func (a *controlAgent) writeEntry(k string, e journalEntry, matchedRollback bool) error {
	raw, err := json.Marshal(e)
	if !fixedHex(k) || !validEntry(e) || err != nil || len(raw)+len(k)+4 > journalRecordCap {
		return invalidJournal
	}
	old, existed := a.journal[k]
	a.journal[k] = e
	if err := a.persist(matchedRollback || existed && old.State == "intent"); err != nil {
		if existed {
			a.journal[k] = old
		} else {
			delete(a.journal, k)
		}
		a.reloadJournal = true
		return err
	}
	return nil
}
