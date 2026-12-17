package aiobserve

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// KnowledgeSample accepts only the operator-selected plain text columns.
// A run-specific random ID allows delivery retries without building a stable
// fingerprint of a document, collection, field or customer record.
func KnowledgeSample(format string, rows [][]string, opts Options) (Batch, error) {
	if !slices.Contains(vectorFormats, format) || !opts.InspectContent || len(opts.Key) < 32 || len(rows) > 50 {
		return Batch{}, ErrFormat
	}
	p := projection{Options: opts, textRemaining: 1024}
	var run [16]byte
	if _, err := rand.Read(run[:]); err != nil {
		return Batch{}, ErrFormat
	}
	now := time.Now().UnixMilli()
	bytesRead := 0
	for i, row := range rows {
		if len(row) > 4 {
			return Batch{}, ErrFormat
		}
		e := start(format, now)
		e.Operation = "knowledge_scan"
		e.ID = projectRef(opts.Key, "knowledge-sample", hex.EncodeToString(run[:]), strconv.Itoa(i))
		var c content
		for _, raw := range row {
			bytesRead += len(raw)
			if bytesRead > MaxBytes || !utf8.ValidString(raw) {
				return Batch{}, ErrSize
			}
			if strings.TrimSpace(raw) == "" {
				continue
			}
			// Deterministic, separated windows. Don't concatenate distant text
			// into a single sample or present a partial inspection as complete.
			runes := []rune(raw)
			if len(runes) <= 256 {
				c.add(raw, false)
				continue
			}
			c.limited = true
			c.add(string(runes[:257]), false)
			if len(runes) > 512 {
				off := (len(runes) - 256) / 2
				c.add(string(runes[off:off+257]), false)
			}
			c.add(string(runes[len(runes)-256:]), false)
		}
		p.finish(e, &c)
	}
	return Batch{Version: Version, Events: p.events}, nil
}
