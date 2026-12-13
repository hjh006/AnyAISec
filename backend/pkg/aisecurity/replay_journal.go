package aisecurity

import (
	"bufio"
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
	"time"

	bolt "go.etcd.io/bbolt"
)

var ErrReplay = errors.New("request nonce already consumed")
var errInvalidJournal = errors.New("invalid or incomplete replay journal")
var errReplayKey = errors.New("private replay key unavailable")

var replayKeys = []byte("nonce-index-v2")
var replayMeta = []byte("journal-v2")
var replayLock = []byte("scarlet-replay-migration-v2\n")

type ReplayJournal struct {
	path       string
	db         *bolt.DB
	privateKey []byte
}

type replayMarker struct {
	Version int    `json:"v"`
	Store   string `json:"store"`
}

func privateReplayFile(path string) (os.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return nil, errInvalidJournal
	}
	return st, nil
}

// The marker and key must always travel with the DB. The DB takes a native
// exclusive lock which is released by the OS if the process exits uncleanly.
func OpenReplayJournal(path string) (*ReplayJournal, error) {
	marker, err := readReplayMarker(path)
	if err != nil {
		return nil, err
	}
	dbPath := path + ".db"
	st, err := privateReplayFile(dbPath)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, err
	}
	if missing {
		_, sourceErr := os.Lstat(path)
		if errors.Is(sourceErr, os.ErrNotExist) {
			_, keyErr := os.Lstat(path + ".key")
			if !errors.Is(keyErr, os.ErrNotExist) {
				return nil, errInvalidJournal
			}
		}
	}
	if marker.Store != "" && (missing || st.Size() == 0) {
		return nil, errInvalidJournal
	}
	db, err := bolt.Open(dbPath, 0600, &bolt.Options{Timeout: 100 * time.Millisecond})
	if err != nil {
		return nil, err
	}
	j := &ReplayJournal{path: path, db: db}
	// Re-read under the exclusive lock; another process may have completed
	// migration between the initial existence check and lock acquisition.
	marker, err = readReplayMarker(path)
	if err == nil {
		err = j.open(marker)
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return j, nil
}

func readReplayMarker(path string) (replayMarker, error) {
	var marker replayMarker
	st, err := privateReplayFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return marker, nil
	}
	if err != nil {
		return marker, err
	}
	// Old JSONL records can never be valid store markers.
	if st.Size() > 128 || st.Size() == 0 {
		return marker, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return marker, err
	}
	if json.Unmarshal(data, &marker) != nil || marker.Version != 2 {
		return replayMarker{}, nil
	}
	id, e := hex.DecodeString(marker.Store)
	if e != nil || len(id) != 16 {
		return replayMarker{}, errInvalidJournal
	}
	return marker, nil
}

func (j *ReplayJournal) open(marker replayMarker) error {
	var installed string
	var staged bool
	err := j.db.View(func(tx *bolt.Tx) error {
		if meta := tx.Bucket(replayMeta); meta != nil {
			installed = string(meta.Get([]byte("store")))
			staged = meta.Get([]byte("staging")) != nil
		}
		return nil
	})
	if err != nil {
		return err
	}
	if marker.Store != "" && marker.Store != installed {
		return errInvalidJournal
	}
	keyPath := j.path + ".key"
	st, keyErr := privateReplayFile(keyPath)
	keyMissing := errors.Is(keyErr, os.ErrNotExist)
	if !keyMissing {
		if keyErr != nil || st.Size() != 32 {
			return errReplayKey
		}
		j.privateKey, keyErr = os.ReadFile(keyPath)
		if keyErr != nil || len(j.privateKey) != 32 {
			return errReplayKey
		}
	} else if staged || installed != "" || marker.Store != "" {
		return errReplayKey
	}
	if marker.Store == "" {
		// Installing the legacy .lock exclusively keeps older JSONL writers out.
		// Its known marker can be recovered under the native DB lock after a crash.
		if err = j.takeMigrationLock(); err != nil {
			return err
		}
	}
	if installed == "" {
		if _, err := os.Lstat(j.path); errors.Is(err, os.ErrNotExist) {
			if !keyMissing {
				return errInvalidJournal
			}
			// Give a genuinely new journal a source before writing a key or
			// staging index. A missing source on a later import is an error.
			if err = installReplayFile(j.path, nil, false); err != nil {
				return err
			}
		}
		if keyMissing {
			j.privateKey = make([]byte, 32)
			if _, err = rand.Read(j.privateKey); err != nil {
				return err
			}
		}
		installed, err = j.importLegacy(keyMissing)
		if err != nil {
			return err
		}
	}
	err = j.db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket(replayMeta)
		if meta == nil || tx.Bucket(replayKeys) == nil || !hmac.Equal(meta.Get([]byte("key-check")), j.mac("journal-key-v2", installed)) {
			return errReplayKey
		}
		return nil
	})
	if err != nil {
		return err
	}
	if marker.Store == "" {
		// A crash after the import committed but before the marker was installed
		// must resume only from the unchanged legacy file.
		if err = j.verifyImportedSource(); err != nil {
			return err
		}
		data, _ := json.Marshal(replayMarker{Version: 2, Store: installed})
		if err = installReplayFile(j.path, append(data, '\n'), true); err != nil {
			return err
		}
		// V0/V1 now reject the marker; no old process can have held our lock.
		if err = os.Remove(j.path + ".lock"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (j *ReplayJournal) takeMigrationLock() error {
	path := j.path + ".lock"
	err := installReplayFile(path, replayLock, false)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	st, err := privateReplayFile(path)
	if err != nil || st.Size() != int64(len(replayLock)) {
		return errors.New("legacy replay journal is locked")
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, replayLock) {
		return errors.New("legacy replay journal is locked")
	}
	return nil
}

func installReplayFile(path string, data []byte, replace bool) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".scarlet-replay-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return publishReplayFile(tmp.Name(), path, replace)

}

func (j *ReplayJournal) mac(domain, value string) []byte {
	h := hmac.New(sha256.New, j.privateKey)
	io.WriteString(h, domain)
	io.WriteString(h, value)
	return h.Sum(nil)
}

func (j *ReplayJournal) Reserve(app, principal, requestID, _ string) error {
	legacy := hash([]string{app, principal, requestID})
	v1 := hex.EncodeToString(j.mac("replay-v1:", legacy))
	// Older journals tested both possible keys without trusting the record
	// version. Preserve that exact equivalence without storing either old key.
	prior := j.mac("replay-index-v2:", legacy)
	key := j.mac("replay-index-v2:", v1)
	return j.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(replayKeys)
		if b.Get(prior) != nil || b.Get(key) != nil {
			return ErrReplay
		}
		return b.Put(key, []byte{1})
	})
}

func (j *ReplayJournal) Close() error { return j.db.Close() }

func (j *ReplayJournal) legacyReader() (io.ReadCloser, error) {
	st, err := privateReplayFile(j.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errInvalidJournal
	}
	if err != nil {
		return nil, err
	}
	// V0/V1 rejected journals above 32 MiB. The guard applies only to their
	// one-time import; native indexed journals have no lifetime count limit.
	if st.Size() > 32<<20 {
		return nil, errInvalidJournal
	}
	return os.Open(j.path)
}

func legacyReplayKey(line []byte, keyMissing bool) (string, error) {
	var r struct {
		Version int    `json:"v"`
		Key     string `json:"key"`
		Digest  string `json:"digest"`
	}
	if json.Unmarshal(line, &r) != nil || r.Version < 0 || r.Version > 1 || !digest.MatchString(r.Key) || r.Digest != "" && !digest.MatchString(r.Digest) {
		return "", errInvalidJournal
	}
	if r.Version == 1 && keyMissing {
		return "", errReplayKey
	}
	return r.Key, nil
}

func (j *ReplayJournal) legacyImportCheck(keyMissing bool) ([]byte, error) {
	f, err := j.legacyReader()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	check := hmac.New(sha256.New, j.privateKey)
	scan := bufio.NewScanner(io.TeeReader(f, check))
	scan.Buffer(make([]byte, 4096), 4096)
	for scan.Scan() {
		if _, err = legacyReplayKey(scan.Bytes(), keyMissing); err != nil {
			return nil, err
		}
	}
	if err = scan.Err(); err != nil {
		return nil, err
	}
	return check.Sum(nil), nil
}

func (j *ReplayJournal) importLegacy(keyMissing bool) (string, error) {
	expected, err := j.legacyImportCheck(keyMissing)
	if err != nil {
		return "", err
	}
	if keyMissing {
		// A valid v0-only source can adopt a new key. Persist it before the
		// staging commitment so a power loss can verify the same source again.
		if err = installReplayFile(j.path+".key", j.privateKey, false); err != nil {
			return "", err
		}
	}
	source, err := j.legacyReader()
	if err != nil {
		return "", err
	}
	defer source.Close()
	// Only the unfinished staging bucket may be rebuilt. Requests cannot be
	// admitted until the installed marker matches a committed store identity.
	err = j.db.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket(replayMeta)
		if meta == nil {
			k, _ := tx.Cursor().First()
			if k != nil {
				return errInvalidJournal
			}
			var e error
			if meta, e = tx.CreateBucket(replayMeta); e != nil {
				return e
			}
			if e = meta.Put([]byte("staging"), expected); e != nil {
				return e
			}
		}
		if !hmac.Equal(meta.Get([]byte("staging")), expected) || meta.Get([]byte("store")) != nil {
			return errInvalidJournal
		}
		if tx.Bucket(replayKeys) != nil {
			if e := tx.DeleteBucket(replayKeys); e != nil {
				return e
			}
		}
		_, e := tx.CreateBucket(replayKeys)
		return e
	})
	if err != nil {
		return "", err
	}
	check := hmac.New(sha256.New, j.privateKey)
	scan := bufio.NewScanner(io.TeeReader(source, check))
	scan.Buffer(make([]byte, 4096), 4096)
	var count int
	for scan.Scan() {
		err = j.db.Update(func(tx *bolt.Tx) error {
			b := tx.Bucket(replayKeys)
			for i := 0; ; i++ {
				raw, e := legacyReplayKey(scan.Bytes(), keyMissing)
				if e != nil {
					return e
				}
				key := j.mac("replay-index-v2:", raw)
				if b.Get(key) != nil {
					return errInvalidJournal
				}
				if e := b.Put(key, []byte{1}); e != nil {
					return e
				}
				count++
				if i == 1023 || !scan.Scan() {
					return scan.Err()
				}
			}
		})
		if err != nil {
			return "", err
		}
	}
	if err = scan.Err(); err != nil {
		return "", err
	}
	if !hmac.Equal(expected, check.Sum(nil)) {
		return "", errInvalidJournal
	}
	// Reopen the tree in a distinct read transaction and validate the actual
	// imported count and B+tree before replacing any source bytes.
	err = j.db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(replayKeys).Stats().KeyN != count {
			return errInvalidJournal
		}
		var first error
		for e := range tx.Check() {
			if first == nil {
				first = e
			}
		}
		return first
	})
	if err != nil {
		return "", err
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return "", err
	}
	store := hex.EncodeToString(id[:])
	err = j.db.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket(replayMeta)
		if e := meta.Put([]byte("key-check"), j.mac("journal-key-v2", store)); e != nil {
			return e
		}
		if e := meta.Put([]byte("import-check"), check.Sum(nil)); e != nil {
			return e
		}
		if e := meta.Delete([]byte("staging")); e != nil {
			return e
		}
		return meta.Put([]byte("store"), []byte(store))
	})
	return store, err
}

func (j *ReplayJournal) verifyImportedSource() error {
	source, err := j.legacyReader()
	if err != nil {
		return err
	}
	defer source.Close()
	check := hmac.New(sha256.New, j.privateKey)
	if _, err = io.Copy(check, source); err != nil {
		return err
	}
	return j.db.View(func(tx *bolt.Tx) error {
		if !hmac.Equal(check.Sum(nil), tx.Bucket(replayMeta).Get([]byte("import-check"))) {
			return errInvalidJournal
		}
		return nil
	})
}
