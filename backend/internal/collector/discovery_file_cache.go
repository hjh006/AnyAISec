package collector

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"io"
	"sync"
	"time"
)

// FileScanCache is private to the running customer agent. Only complete field
// counts and coverage are reusable. A hit still requires reading and hashing
// the current file, even when its size and modification time are unchanged.
type FileScanCache struct {
	mu      sync.Mutex
	entries map[[32]byte][]byte
	bytes   int
	expires time.Time
}

type cachedFileResult struct {
	Fields   []DiscoveryField
	Coverage FileCoverage
}

func fileDetectorDigest(options FileScanOptions, config DiscoveryConfig) []byte {
	if options.Cache == nil || options.FingerprintKey != "" {
		return nil
	}
	h := hmac.New(sha256.New, options.DigestKey)
	io.WriteString(h, "file-detectors-v2\x00"+RecognitionVersion+"\x00")
	// Includes resolved customer-side definitions, not just version numbers.
	json.NewEncoder(h).Encode(struct {
		Config    DiscoveryConfig
		Revision  int64
		PDF, OCR  bool
		Languages string
	}{config, options.Revision, options.PDF, options.OCR, options.OCRLanguages})
	return h.Sum(nil)
}

func (c *FileScanCache) reuse(detectors []byte, file *FileEvidence) ([32]byte, bool) {
	if len(detectors) == 0 {
		return [32]byte{}, false
	}
	h := sha256.New()
	h.Write(detectors)
	io.WriteString(h, file.Ref)
	io.WriteString(h, file.ContentDigest)
	key := [32]byte(h.Sum(nil))
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := time.Now(); !now.Before(c.expires) {
		c.entries = nil
		c.bytes = 0
		c.expires = now.Add(24 * time.Hour)
	}
	var previous cachedFileResult
	if raw := c.entries[key]; raw != nil && json.Unmarshal(raw, &previous) == nil {
		file.Fields, file.Coverage = previous.Fields, previous.Coverage
		return key, true
	}
	return key, false
}

func (c *FileScanCache) remember(key [32]byte, file FileEvidence) {
	if c == nil || key == [32]byte{} || file.Coverage.Status != "complete" {
		return
	}
	raw, err := json.Marshal(cachedFileResult{file.Fields, file.Coverage})
	if err != nil || len(raw) > 64<<10 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || c.bytes+len(raw) > 4<<20 || len(c.entries) >= 1024 {
		c.entries = make(map[[32]byte][]byte)
		c.bytes = 0
	}
	c.bytes += len(raw) - len(c.entries[key])
	c.entries[key] = raw
}
