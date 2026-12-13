//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestControlJournalRejectsUnsafePrivateFiles(t *testing.T) {
	dir := t.TempDir()
	a := controlAgent{path: filepath.Join(dir, "state"), origin: "https://platform.example.test"}
	if err := a.loadJournal(); err != nil {
		t.Fatal(err)
	}
	key := a.path + ".key"
	original := testFile(t, key)
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if err := a.loadJournal(); err == nil {
		t.Fatal("group-readable key accepted")
	}
	if err := os.Chmod(key, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(a.path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := a.loadJournal(); err == nil {
		t.Fatal("group-readable v1 journal accepted")
	}
	if err := os.Chmod(a.path, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{key, a.path} {
		original := testFile(t, path)
		target := path + "-original"
		if err := os.Rename(path, target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if err := a.loadJournal(); err == nil {
			t.Fatal("symbolic link accepted")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(path, 0600); err != nil {
			t.Fatal(err)
		}
		if err := a.loadJournal(); err == nil {
			t.Fatal("named pipe accepted")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		putTestFile(t, path, original)
	}
	putTestFile(t, key, original)
	if err := a.loadJournal(); err != nil {
		t.Fatal(err)
	}
}

func TestControlJournalUpgradesBroadLegacyMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "legacy")
	putTestFile(t, p, []byte("{}"))
	if e := os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	a := controlAgent{path: p, origin: "https://control.example.test"}
	if err := a.loadJournal(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("legacy journal permissions were retained")
	}
}
