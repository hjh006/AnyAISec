package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestKnowledgeJournalContinuity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "receipts")
	key := bytes.Repeat([]byte{0x5a}, 32)
	keyPath := filepath.Join(dir, "private")
	if e := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)), 0600); e != nil {
		t.Fatal(e)
	}
	open := func() *knowledgeSource {
		k := &knowledgeSource{workspace: "pilot", key: key}
		if e := k.openJournal(path, true, keyPath); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { _ = k.log.Close() })
		return k
	}
	k := open()
	input := resolveRequest{WorkspaceSlug: "pilot", DocumentIDs: []string{"confidential"}}
	if e := k.record(time.Now(), input, "denied", nil); e != nil {
		t.Fatal(e)
	}
	other := &knowledgeSource{workspace: "pilot", key: key}
	if e := other.openJournal(path, true, keyPath); e == nil {
		other.log.Close()
		t.Fatal("concurrent journal writer")
	}
	if e := verifyKnowledgeReceipts("pilot", keyPath, path, "", io.Discard); e == nil {
		t.Fatal("verified a journal still in use")
	}
	if e := k.log.Close(); e != nil {
		t.Fatal(e)
	}
	k = open()
	if k.proof.Records != 1 {
		t.Fatal("did not resume prior chain")
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Go(func() {
			decision := "unavailable"
			var evidence []kbFact
			if i%2 == 0 {
				decision = "authorized"
				evidence = []kbFact{{ID: "confidential", Version: "private"}}
			}
			if e := k.record(time.Now(), input, decision, evidence); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if e := k.log.Close(); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(raw, []byte("confidential")) || bytes.Contains(raw, []byte("pilot")) {
		t.Fatal("journal leaked local identity")
	}
	var summary bytes.Buffer
	if e = verifyKnowledgeReceipts("pilot", keyPath, path, k.proof.Tail, &summary); e != nil {
		t.Fatal(e)
	}
	var proof knowledgeProof
	if e = json.Unmarshal(summary.Bytes(), &proof); e != nil || !proof.AnchorChecked || proof.Records != 33 || proof.Authorized != 16 || proof.Unavailable != 16 || proof.Denied != 1 {
		t.Fatal("bad journal summary")
	}
	if e = verifyKnowledgeReceipts("different", keyPath, path, "", io.Discard); e == nil {
		t.Fatal("workspace mix-up")
	}
	lines := bytes.SplitAfter(raw, []byte{'\n'})
	for name, body := range map[string][]byte{
		"empty":     nil,
		"torn":      raw[:len(raw)-1],
		"edited":    bytes.Replace(raw, []byte("denied"), []byte("authorized"), 1),
		"duplicate": bytes.Join([][]byte{lines[0], raw}, nil),
		"removed":   bytes.Join(append([][]byte{lines[0]}, lines[2:]...), nil),
		"reordered": bytes.Join(append([][]byte{lines[1], lines[0]}, lines[2:]...), nil),
		"truncated": lines[0],
		"oversized": append(bytes.Repeat([]byte{' '}, 16<<10), raw...),
		"extra":     bytes.Replace(raw, []byte("{"), []byte(`{"unknown":"value",`), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, body, 0600); err != nil {
				t.Fatal(err)
			}
			var response bytes.Buffer
			if err := verifyKnowledgeReceipts("pilot", keyPath, path, proof.Tail, &response); !errors.Is(err, errKnowledgeProof) || response.Len() != 0 {
				t.Fatal("accepted invalid evidence")
			}
			if name == "truncated" {
				// An intact prefix cannot reveal missing final entries without a trusted anchor.
				if err := verifyKnowledgeReceipts("pilot", keyPath, path, "", &response); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestKnowledgeReceiptReplacementFailsClosed(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	path := filepath.Join(t.TempDir(), "receipts")
	k := &knowledgeSource{workspace: "boundary", key: key}
	if err := k.openJournal(path, true); err != nil {
		t.Fatal(err)
	}
	defer k.log.Close()
	if !k.journalReady() {
		t.Fatal("new log unavailable")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		// A platform may prohibit moving the open file entirely.
		if err = k.log.Close(); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := k.record(time.Now(), resolveRequest{DocumentIDs: []string{"doc"}}, "denied", nil); !errors.Is(err, errKBUnavailable) || k.journalReady() {
		t.Fatal("continued after losing the local audit sink")
	}
}
