package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/privatefile"
)

type knowledgeProof struct {
	Records       uint64 `json:"records"`
	Authorized    uint64 `json:"authorized"`
	Denied        uint64 `json:"denied"`
	Unavailable   uint64 `json:"unavailable"`
	Tail          string `json:"tail"`
	AnchorChecked bool   `json:"anchorChecked"`
}

func (p *knowledgeProof) accept(item knowledgeReceipt) bool {
	if item.Sequence != p.Records+1 || item.Previous != p.Tail || item.Count < 1 || item.Count > maxDocuments || item.LatencyMicros < 0 || item.ObservedAt.IsZero() {
		return false
	}
	switch item.Decision {
	case "authorized":
		if len(item.Revisions) != item.Count {
			return false
		}
		p.Authorized++
	case "denied", "unavailable":
		if len(item.Revisions) != 0 {
			return false
		}
		if item.Decision == "denied" {
			p.Denied++
		} else {
			p.Unavailable++
		}
	default:
		return false
	}
	p.Records++
	p.Tail = item.Digest
	return true
}

var errKnowledgeProof = errors.New("knowledge receipt verification failed; check file access, writer, key, workspace, sequence and trusted tail")

// Bound one line independently of the journal size. Require the exact on-disk
// encoding, including its terminating newline, so torn final writes fail closed.
func (k *knowledgeSource) inspectJournal(r io.Reader) (knowledgeProof, error) {
	var proof knowledgeProof
	reader := bufio.NewReaderSize(r, 16<<10)
	tenant := k.ref("workspace", k.workspace)
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, io.EOF) && len(line) == 0 {
			return proof, nil
		}
		var item knowledgeReceipt
		if err != nil || jsonv2.Unmarshal(line, &item, jsonv2.RejectUnknownMembers(true)) != nil || item.Workspace != tenant {
			return knowledgeProof{}, errKnowledgeProof
		}
		canonical, e := json.Marshal(item)
		if e != nil || !bytes.Equal(canonical, line[:len(line)-1]) {
			return knowledgeProof{}, errKnowledgeProof
		}
		got := item.Digest
		item.Digest = ""
		want := k.ref("receipt", item)
		if !hmac.Equal([]byte(got), []byte(want)) {
			return knowledgeProof{}, errKnowledgeProof
		}
		item.Digest = got
		if !proof.accept(item) {
			return knowledgeProof{}, errKnowledgeProof
		}
	}
}

func matchesJournal(f *os.File, before os.FileInfo) bool {
	after, e := os.Lstat(f.Name())
	return e == nil && after.Mode().IsRegular() && privatefile.OwnerOnly(f.Name(), after) && unchangedFile(before, after)
}

func (k *knowledgeSource) openJournal(path string, write bool, credentials ...string) error {
	before, e := os.Lstat(path)
	flags := os.O_RDONLY
	if e != nil {
		if !write || !os.IsNotExist(e) {
			return errKnowledgeProof
		}
		flags |= os.O_CREATE | os.O_EXCL
	} else if !before.Mode().IsRegular() || !privatefile.OwnerOnly(path, before) {
		return errKnowledgeProof
	}
	if write {
		flags |= os.O_RDWR | os.O_APPEND
	}
	f, e := os.OpenFile(path, flags, 0600)
	if e != nil {
		return errKnowledgeProof
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
		}
	}()
	st, e := f.Stat()
	if e != nil || before != nil && !unchangedFile(before, st) || !matchesJournal(f, st) || privatefile.LockExclusive(f) != nil {
		return errKnowledgeProof
	}
	for _, name := range credentials {
		info, err := os.Stat(name)
		if err != nil || os.SameFile(info, st) {
			return errKnowledgeProof
		}
	}
	proof, e := k.inspectJournal(io.LimitReader(f, st.Size()))
	if e != nil || !matchesJournal(f, st) {
		return errKnowledgeProof
	}
	k.log, k.logStat, k.proof = f, st, proof
	ok = true
	return nil
}

func (k *knowledgeSource) journalReady() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.logStat != nil && matchesJournal(k.log, k.logStat)
}

func (k *knowledgeSource) appendJournal(item knowledgeReceipt) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.logStat == nil || !matchesJournal(k.log, k.logStat) {
		return errKBUnavailable
	}
	item.Sequence = k.proof.Records + 1
	item.Previous = k.proof.Tail
	item.Workspace = k.ref("workspace", k.workspace)
	item.Digest = k.ref("receipt", item)
	next := k.proof
	if !next.accept(item) {
		return errKBUnavailable
	}
	line, e := json.Marshal(item)
	if e != nil || len(line) >= 16<<10 {
		return errKBUnavailable
	}
	line = append(line, '\n')
	st := k.logStat
	k.logStat = nil // a failed or partial write blocks further use until explicit repair
	n, e := k.log.Write(line)
	if e != nil || n != len(line) || k.log.Sync() != nil {
		return errKBUnavailable
	}
	now, e := k.log.Stat()
	if e != nil || !os.SameFile(st, now) || now.Size() != st.Size()+int64(n) || !matchesJournal(k.log, now) {
		return errKBUnavailable
	}
	k.logStat, k.proof = now, next
	return nil
}

func verifyKnowledgeReceipts(workspace, keyPath, path, expectedTail string, out io.Writer) error {
	if !identifier.MatchString(workspace) {
		return errKnowledgeProof
	}
	encoded, _, e := readPrivate(keyPath, 256)
	if e != nil {
		return errKnowledgeProof
	}
	defer clear(encoded)
	key, e := hex.DecodeString(strings.TrimSpace(string(encoded)))
	if e != nil || len(key) != 32 {
		return errKnowledgeProof
	}
	defer clear(key)
	k := knowledgeSource{key: key, workspace: workspace}
	if e = k.openJournal(path, false, keyPath); e != nil {
		return errKnowledgeProof
	}
	defer k.log.Close()
	if k.proof.Records == 0 || expectedTail != "" && !hmac.Equal([]byte(expectedTail), []byte(k.proof.Tail)) {
		return errKnowledgeProof
	}
	k.proof.AnchorChecked = expectedTail != ""
	return json.NewEncoder(out).Encode(k.proof)
}
