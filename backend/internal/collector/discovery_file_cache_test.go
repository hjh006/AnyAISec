package collector

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestFileScanCacheRequiresCurrentContent(t *testing.T) {
	dir := t.TempDir()
	cfg := DiscoveryConfig{Provider: "local_files", System: "local_files", Database: "approved", Scopes: []string{"."}, Rules: BuiltinDiscoveryRules()}
	opt := FileScanOptions{DigestKey: bytes.Repeat([]byte{7}, 32), Revision: 1, Cache: &FileScanCache{}}
	name := filepath.Join(dir, "customer-canary.txt")
	contents := []byte("synthetic@example.invalid")
	stamp := time.Now().Add(-time.Hour)
	write := func(v []byte) {
		t.Helper()
		if e := os.WriteFile(name, v, 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.Chtimes(name, stamp, stamp); e != nil {
			t.Fatal(e)
		}
	}
	scan := func(reuse, hits int) {
		t.Helper()
		r, e := DiscoverLocalFiles(t.Context(), cfg, dir, opt)
		if e != nil || len(r.Files) != 1 || len(r.Files[0].Fields) != 1 || len(r.Files[0].Fields[0].Hits) != hits || r.ReusedFiles != reuse {
			t.Fatalf("scan hits/reuse mismatch, %v", e)
		}
		out, e := ProjectDiscovery(cfg, r, opt.DigestKey)
		if e != nil {
			t.Fatal(e)
		}
		serialized, _ := json.Marshal(out)
		if bytes.Contains(serialized, contents) || bytes.Contains(serialized, []byte("customer-canary")) || bytes.Contains(serialized, []byte(r.Files[0].ContentDigest)) {
			t.Fatal("projection retained local facts")
		}
		if opt.Cache != nil {
			for _, v := range opt.Cache.entries {
				if bytes.Contains(v, contents) || bytes.Contains(v, []byte("customer-canary")) || bytes.Contains(v, []byte(r.Files[0].ContentDigest)) {
					t.Fatal("cache retained input")
				}
			}
		}
		r.Files[0].Fields[0].Hits = nil // returned slices are not shared with cache
	}
	write(contents)
	scan(0, 1)
	scan(1, 1)
	opt.Revision++
	scan(0, 1)
	cfg.Rules = append(cfg.Rules, DiscoveryRule{Key: "synthetic", Name: "local", Version: 1, Kind: "keyword", Target: "content", Category: "test", Expression: "no-match"})
	scan(0, 1)
	scan(1, 1)
	cfg.Rules[len(cfg.Rules)-1].Expression = "synthetic"
	scan(0, 2)
	write(bytes.Repeat([]byte("x"), len(contents)))
	scan(0, 0)
	scan(1, 0)
	opt.Cache.expires = time.Now().Add(-time.Second)
	scan(0, 0)
	opt.Cache = nil
	scan(0, 0)
	scan(0, 0)
}

func TestFileDiscoveryAdvancesBoundedBatch(t *testing.T) {
	dir := t.TempDir()
	for i := range 103 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("entry%03d.txt", i)), []byte("ordinary"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := DiscoveryConfig{Provider: "local_files", System: "local_files", Database: "approved", Scopes: []string{"."}}
	scan := func(offset, n int) DiscoveryResult {
		t.Helper()
		o := FileScanOptions{DigestKey: make([]byte, 32), Offset: offset}
		r, e := DiscoverLocalFiles(t.Context(), c, dir, o)
		if e != nil || len(r.Files) != n {
			t.Fatalf("offset %d got %d files (%v)", offset, len(r.Files), e)
		}
		v, e := ProjectDiscovery(c, r, o.DigestKey)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	a, b := scan(0, 100), scan(100, 3)
	if !slices.Contains(a.Coverage.Warnings, "file_batch_continues") || !slices.Contains(b.Coverage.Warnings, "file_batch_resumed") || slices.Contains(b.Coverage.Warnings, "file_batch_continues") {
		t.Fatal("batch status lost")
	}
	for _, x := range a.Files {
		for _, y := range b.Files {
			if x.Ref == y.Ref {
				t.Fatal("repeated previous page")
			}
		}
	}
	if scan(200, 100).Files[0].Ref != a.Files[0].Ref {
		t.Fatal("stale offset was not reset")
	}
}
