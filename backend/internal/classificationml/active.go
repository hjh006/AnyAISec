package classificationml

import (
	"crypto/hmac"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/privatefile"
)

const ActiveFile = "active-model.json"
const pendingFile = ".pending-model.json"

func pointerFile(pending bool) string {
	if pending {
		return pendingFile
	}
	return ActiveFile
}

// Withdraw removes both the live authorization and any interrupted staging
// operation. A file absent because a previous cleanup ran is already withdrawn.
func Withdraw(folder string) error {
	for _, name := range []string{ActiveFile, pendingFile} {
		if e := os.Remove(filepath.Join(folder, name)); e != nil && !os.IsNotExist(e) {
			return ErrInactive
		}
	}
	return nil
}

const AdoptionTTL = 2 * time.Minute

var ErrInactive = errors.New("no authorized local model")

type ActiveModel struct {
	NodeRef    string    `json:"nodeRef"`
	Digest     string    `json:"digest"`
	Assignment int64     `json:"assignment"`
	Generation int64     `json:"generation"`
	CheckedAt  time.Time `json:"checkedAt"`
	Pending    bool      `json:"pending,omitempty"`
	MAC        string    `json:"mac"`
}

func readPrivateModel(folder, name string, limit int64, dst any) error {
	root, e := os.OpenRoot(folder)
	if e != nil {
		return ErrInactive
	}
	defer root.Close()
	info, e := root.Lstat(name)
	if e != nil || !info.Mode().IsRegular() || info.Size() > limit || !privatefile.OwnerOnly(filepath.Join(folder, name), info) {
		return ErrInactive
	}
	file, e := root.Open(name)
	if e != nil {
		return ErrInactive
	}
	defer file.Close()
	current, e := file.Stat()
	if e != nil || !os.SameFile(info, current) || !privatefile.OwnerOnly(file.Name(), current) {
		return ErrInactive
	}
	raw, e := io.ReadAll(io.LimitReader(file, limit+1))
	if e != nil || int64(len(raw)) > limit {
		return ErrInactive
	}
	if jsonv2.Unmarshal(raw, dst, jsonv2.RejectUnknownMembers(true)) != nil {
		return ErrInactive
	}
	return nil
}

func HasArtifact(folder string, key []byte, digest string) bool {
	_, err := readArtifact(folder, key, digest)
	return err == nil
}

func readArtifact(folder string, key []byte, digest string) (Model, error) {
	var m Model
	if len(key) != 32 || !IsRef(digest) || readPrivateModel(folder, digest+".json", 4<<20, &m) != nil || !m.validArtifact() ||
		!hmac.Equal([]byte(ModelRef(key, m)), []byte(digest)) {
		return Model{}, ErrInactive
	}
	return m, nil
}

// LoadActive revalidates the exact local model and the bounded lifetime of the
// most recent positive authorization. Call for each prediction, never cache.
func LoadActive(folder string, key []byte, node string, now time.Time) (Model, ActiveModel, error) {
	return readPointer(folder, key, node, now, false)
}

func readPointer(folder string, key []byte, node string, now time.Time, pending bool) (Model, ActiveModel, error) {
	var a ActiveModel
	if !IsRef(node) || readPrivateModel(folder, pointerFile(pending), 2048, &a) != nil || a.NodeRef != node || a.Pending != pending ||
		a.Generation < 1 || a.Assignment < 1 || a.CheckedAt.After(now) || !now.Before(a.CheckedAt.Add(AdoptionTTL)) {
		return Model{}, ActiveModel{}, ErrInactive
	}
	mac := a.MAC
	a.MAC = ""
	if mac == "" || !hmac.Equal([]byte(mac), []byte(projectionDigest(key, "active", a))) {
		return Model{}, ActiveModel{}, ErrInactive
	}
	a.MAC = mac
	m, e := readArtifact(folder, key, a.Digest)
	return m, a, e
}

// StageActive verifies a pre-positioned artifact and writes a signed, disabled
// pointer. A crash or a lost receipt must never make this assignment usable.
// The caller holds the writer lock from the desired-state read to confirmation.
func StageActive(folder string, key []byte, a ActiveModel) error {
	if a.Pending || !PrivateDirectory(folder) {
		return ErrInactive
	}
	// Renew an unchanged version without interrupting authorized reads.
	// On a switch, retire the old generation before staging its replacement.
	_, current, e := LoadActive(folder, key, a.NodeRef, time.Now())
	if e == nil && current.Generation > a.Generation {
		return ErrInactive
	}
	if e == nil && current.Generation == a.Generation && !sameAssignment(current, a) {
		return ErrInactive
	}
	if e != nil || !sameAssignment(a, current) {
		if err := os.Remove(filepath.Join(folder, ActiveFile)); err != nil && !os.IsNotExist(err) {
			return ErrInactive
		}
	}
	a.Pending = true
	return writePointer(folder, key, a)
}

func sameAssignment(a, b ActiveModel) bool {
	return a.NodeRef == b.NodeRef && a.Digest == b.Digest && a.Generation == b.Generation && a.Assignment == b.Assignment
}

// ConfirmActive only makes the exact staged version available after the
// platform has accepted its fresh challenge, generation and target binding.
func ConfirmActive(folder string, key []byte, a ActiveModel) error {
	_, pending, e := readPointer(folder, key, a.NodeRef, time.Now(), true)
	if e != nil || a.Pending || a.MAC != "" || !sameAssignment(a, pending) || !a.CheckedAt.Equal(pending.CheckedAt) {
		return ErrInactive
	}
	if writePointer(folder, key, a) != nil {
		return ErrInactive
	}
	_ = os.Remove(filepath.Join(folder, pendingFile))
	return nil
}

func writePointer(folder string, key []byte, a ActiveModel) error {
	if a.Generation < 1 || a.Assignment < 1 || !IsRef(a.NodeRef) || a.MAC != "" || a.CheckedAt.After(time.Now()) || time.Since(a.CheckedAt) >= AdoptionTTL {
		return ErrInactive
	}
	if _, e := readArtifact(folder, key, a.Digest); e != nil {
		return e
	}
	for _, pending := range []bool{false, true} {
		_, prev, e := readPointer(folder, key, a.NodeRef, time.Now(), pending)
		if e != nil {
			continue
		}
		if prev.Generation > a.Generation || prev.Generation == a.Generation && (prev.Digest != a.Digest || prev.Assignment != a.Assignment) {
			return ErrInactive
		}
	}
	a.MAC = projectionDigest(key, "active", a)
	f, e := os.CreateTemp(folder, ".adoption-*")
	if e != nil {
		return ErrInactive
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(a)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e != nil || closeErr != nil {
		return ErrInactive
	}
	if publishPointer(f.Name(), folder, pointerFile(a.Pending)) != nil {
		return ErrInactive
	}
	_, verified, e := readPointer(folder, key, a.NodeRef, time.Now(), a.Pending)
	if e != nil || verified.MAC != a.MAC {
		return ErrInactive
	}
	return nil
}

func (m Model) validArtifact() bool {
	if m.Algorithm != ReleaseAlgorithm || !(m.MinScore >= .5 && m.MinScore <= .99) ||
		m.TrainCount < 6 || m.TrainCount > 498 || len(m.Classes) < 2 || len(m.Classes) > len(Categories) ||
		len(m.Vocabulary) == 0 || len(m.Vocabulary) > 8192 {
		return false
	}
	docs := 0
	classes, used := map[string]bool{}, map[string]bool{}
	for _, class := range m.Classes {
		if !known(class.Category) || classes[class.Category] || class.Documents < 2 || class.Documents > m.TrainCount ||
			class.Total < class.Documents || class.Total > 256*class.Documents {
			return false
		}
		classes[class.Category] = true
		docs += class.Documents
		total := 0
		for token, n := range class.Counts {
			if token == "" || !m.Vocabulary[token] || n < 1 || n > class.Documents || utf8.RuneCountInString(token) > 1000 {
				return false
			}
			used[token] = true
			total += n
		}
		if total != class.Total {
			return false
		}
	}
	return docs == m.TrainCount && len(used) == len(m.Vocabulary)
}

// LockDirectory uses a stable inode and an OS-owned exclusive lock. The OS
// releases the lock on exit, including if the node is killed mid-sync.
func LockDirectory(folder string) (*os.File, error) {
	if !PrivateDirectory(folder) {
		return nil, ErrInactive
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, ErrInactive
	}
	defer root.Close()
	const name = ".model-sync-v2.lock"
	if st, e := root.Lstat(name); e == nil && !st.Mode().IsRegular() || e != nil && !os.IsNotExist(e) {
		return nil, ErrInactive
	}
	f, e := root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0600)
	if e != nil {
		return nil, ErrInactive
	}
	stat, statErr := f.Stat()
	st, linkErr := root.Lstat(name)
	if statErr != nil || linkErr != nil || !stat.Mode().IsRegular() || !os.SameFile(stat, st) || !privatefile.OwnerOnly(filepath.Join(folder, name), stat) || privatefile.LockExclusive(f) != nil {
		f.Close()
		return nil, ErrInactive
	}
	return f, nil
}

func PrivateDirectory(folder string) bool {
	st, e := os.Lstat(filepath.Clean(folder))
	return folder != "" && e == nil && st.IsDir() && privatefile.OwnerOnly(folder, st)
}

// BatchPrediction contains only class references in the same order as the
// local input. An abstention is "unknown", never a default business label.
type BatchPrediction struct {
	ModelDigest string   `json:"modelDigest"`
	Generation  int64    `json:"generation"`
	Assignment  int64    `json:"assignment"`
	Categories  []string `json:"categories"`
}

func PredictActive(folder string, key []byte, node string, texts []string) (BatchPrediction, error) {
	if len(texts) == 0 || len(texts) > 128 || !PrivateDirectory(folder) {
		return BatchPrediction{}, ErrInactive
	}
	m, a, e := LoadActive(folder, key, node, time.Now())
	if e != nil {
		return BatchPrediction{}, ErrInactive
	}
	b := BatchPrediction{ModelDigest: a.Digest, Generation: a.Generation, Assignment: a.Assignment, Categories: make([]string, len(texts))}
	for i, text := range texts {
		if !utf8.ValidString(text) || utf8.RuneCountInString(text) > 1000 || strings.TrimSpace(text) == "" {
			return BatchPrediction{}, ErrDataset
		}
		b.Categories[i] = m.Predict(text).Category
	}
	// Discard the whole batch on expiry, rotation, withdrawal, or replacement.
	_, after, e := LoadActive(folder, key, node, time.Now())
	if e != nil || !sameAssignment(after, a) || after.CheckedAt.Before(a.CheckedAt) {
		return BatchPrediction{}, ErrInactive
	}
	return b, nil
}
