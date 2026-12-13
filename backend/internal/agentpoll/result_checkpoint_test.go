package agentpoll

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResultCheckpointResumeAndRotation(t *testing.T) {
	dir := t.TempDir()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.Chmod(dir, 0700))
	p := filepath.Join(dir, "customer-file")
	const platform = "https://platform.invalid/reports"
	const token = "private-test-source"
	first := strings.Repeat("confirmed-only-", 2400) + "\n"
	second := strings.Repeat("different-only-", 2400) + "\n"
	const tail = "same-end\n"
	const next = "resend\n"
	write := func(raw string) { t.Helper(); must(os.WriteFile(p, []byte(raw), 0600)) }
	write(first + second + tail + next + "partial")
	var s ResultCursor
	poll := func(deliver func([]byte) error) error { return s.Poll(t.Context(), p, platform, token, deliver) }
	failed := errors.New("nack")
	if err := poll(func(line []byte) error {
		if string(line) == next {
			return failed
		}
		return nil
	}); !errors.Is(err, failed) || s.Offset() != int64(len(first+second+tail)) {
		t.Fatal("bad confirmed prefix", err, s.Offset())
	}
	files, err := filepath.Glob(filepath.Join(dir, ".scarlet-*.cursor"))
	must(err)
	if len(files) != 1 {
		t.Fatal("not exactly one checkpoint")
	}
	file := files[0]
	st, err := os.Stat(file)
	must(err)
	if st.Mode().Perm() != 0600 || st.Size() != 80 {
		t.Fatal("unexpected checkpoint format")
	}
	data, err := os.ReadFile(file)
	must(err)
	for _, value := range []string{"confirmed-only", "different-only", next, token, platform, p, "partial"} {
		if bytes.Contains(data, []byte(value)) {
			t.Fatal("private input persisted")
		}
	}
	var deliveries []string
	record := func(line []byte) error {
		deliveries = append(deliveries, string(line))
		return nil
	}
	// Restart, including an acknowledged prefix larger than one read buffer.
	s = ResultCursor{}
	must(poll(record))
	if len(deliveries) != 1 || deliveries[0] != next {
		t.Fatal("restart replayed or skipped a record")
	}
	// Even a matching last 64 KiB cannot hide a changed start after restart.
	write("X" + first[1:] + second + tail + next + "partial\n")
	s = ResultCursor{}
	deliveries = nil
	must(poll(record))
	if len(deliveries) != 5 || deliveries[0][0] != 'X' || deliveries[4] != "partial\n" {
		t.Fatal("wrong prefix accepted")
	}
	// A producer may truncate in place. Keep both length and last line.
	write("Y" + first[1:] + second + tail + next + "partial\n")
	now := time.Now().Add(time.Second)
	must(os.Chtimes(p, now, now))
	deliveries = nil
	must(poll(record))
	if len(deliveries) != 5 || deliveries[0][0] != 'Y' {
		t.Fatal("missed in-place replacement")
	}
	// Rotation while running may carry an exact acknowledged prefix forward.
	must(os.Rename(p, p+".old"))
	write("Y" + first[1:] + second + tail + next + "partial\nappended\n")
	deliveries = nil
	must(poll(record))
	if len(deliveries) != 1 || deliveries[0] != "appended\n" {
		t.Fatal("bad rotation")
	}
	must(os.Rename(p, p+".2"))
	write("short\n")
	deliveries = nil
	must(poll(record))
	if len(deliveries) != 1 || deliveries[0] != "short\n" {
		t.Fatal("missed shorter file")
	}
	// Changing the platform, credential or input file must not inherit the offset.
	other := p + ".other"
	must(os.WriteFile(other, []byte("short\n"), 0600))
	for _, v := range [][3]string{{p, platform + "2", token}, {p, platform, "another-source"}, {other, platform, token}} {
		deliveries = nil
		must(s.Poll(t.Context(), v[0], v[1], v[2], record))
		if len(deliveries) != 1 {
			t.Fatal("cursor crossed a binding")
		}
	}
}

func TestResultCheckpointRefusesDamagedOrSharedState(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := t.TempDir()
	must(os.Chmod(dir, 0700))
	input := filepath.Join(t.TempDir(), "events")
	must(os.WriteFile(input, []byte("verified\n"), 0600))
	var n int
	poll := func(dir string) error {
		s := ResultCursor{CheckpointDir: dir}
		return s.Poll(t.Context(), input, "platform", "token", func([]byte) error { n++; return nil })
	}
	must(poll(dir))
	files, err := filepath.Glob(filepath.Join(dir, ".scarlet-*.cursor"))
	must(err)
	if len(files) != 1 || n != 1 {
		t.Fatal("not saved")
	}
	must(poll(dir))
	file := files[0]
	raw, err := os.ReadFile(file)
	must(err)
	check := func() {
		t.Helper()
		if err := poll(dir); !errors.Is(err, errCheckpoint) || n != 1 {
			t.Fatal("invalid checkpoint accepted", err, n)
		}
	}
	must(os.Chmod(dir, 0755))
	check()
	must(os.Chmod(dir, 0700))
	must(os.Chmod(file, 0644))
	check()
	must(os.Chmod(file, 0600))
	must(os.Rename(file, file+".old"))
	must(os.Symlink(file+".old", file))
	check()
	must(os.Remove(file))
	for _, i := range []int{0, 16, 79} {
		raw[i] ^= 1
		must(os.WriteFile(file, raw, 0600))
		check()
		got, e := os.ReadFile(file)
		must(e)
		if !bytes.Equal(got, raw) {
			t.Fatal("corrupt progress overwritten")
		}
		raw[i] ^= 1
	}
	must(os.WriteFile(file, raw[:5], 0600))
	check()
	must(poll("-"))
	must(poll("-"))
	if n != 3 {
		t.Fatal("memory-only option did not isolate restarts")
	}
}
