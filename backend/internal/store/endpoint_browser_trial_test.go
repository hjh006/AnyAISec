package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserAcceptanceSuiteMatchesSources(t *testing.T) {
	h := sha256.New()
	const base = "../../../extension/browser-ai-dlp"
	for _, name := range []string{"content.js", "aidr.js", "inspection.js", "manifest.json", "pack.py", "browser.test.mjs", "fixture/server.mjs", "fixture/managed-chat.html", "package-lock.json"} {
		data, err := os.ReadFile(filepath.Join(base, name))
		if err != nil {
			t.Fatal(err)
		}
		h.Write([]byte(name + "\x00"))
		h.Write(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
		h.Write([]byte{0})
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != ManagedBrowserSuiteDigest {
		t.Fatalf("review and exercise the changed browser suite before updating its fingerprint. actual %s", got)
	}
}
