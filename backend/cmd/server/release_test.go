package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestReleaseGateBindsBackendAndCompleteWebTree(t *testing.T) {
	t.Setenv("SCARLET_SERVER_SHA256", "")
	t.Setenv("SCARLET_WEB_SHA256", "")
	meta, err := inspectRelease("")
	schema, latest, count, err2 := store.ReleaseSchema()
	if err != nil || err2 != nil || count < 143 || latest == "" || meta.Schema != schema || len(meta.Executable) != 64 {
		t.Fatal("binary identity unavailable", err)
	}
	dir := t.TempDir()
	if err = os.MkdirAll(filepath.Join(dir, "assets", "fonts"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reject := func() {
		t.Helper()
		if _, err := inspectRelease(dir); err == nil {
			t.Fatal("unbound artifact accepted")
		}
	}
	write("index.html", "fixture")
	write("assets/main.js", "fixture")
	write("assets/fonts/font", "fixture")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	sum, err := webDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	reject()
	manifest, _ := json.Marshal(webRelease{1, schema, sum})
	write("release.json", string(manifest))
	t.Setenv("SCARLET_SERVER_SHA256", meta.Executable)
	t.Setenv("SCARLET_WEB_SHA256", sum)
	if info, err := inspectRelease(dir); err != nil || info.Web != sum {
		t.Fatal("matching release rejected", err)
	}
	write("release.json", strings.Replace(string(manifest), schema, strings.Repeat("a", 64), 1))
	reject()
	write("release.json", strings.Replace(string(manifest), "{", `{"format":1,`, 1))
	reject()
	write("release.json", string(manifest))
	write("assets/fonts/font", "changed")
	reject()
	write("assets/fonts/font", "fixture")
	t.Setenv("SCARLET_WEB_SHA256", strings.Repeat("d", 64))
	reject()
	t.Setenv("SCARLET_WEB_SHA256", sum)
	t.Setenv("SCARLET_SERVER_SHA256", strings.Repeat("e", 64))
	reject()
}
