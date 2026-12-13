package agentpoll

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestResultCursorRewriteDuringAck(t *testing.T) {
	p := filepath.Join(t.TempDir(), "result")
	write := func(b []byte) {
		t.Helper()
		if e := os.WriteFile(p, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write([]byte("one\n"))
	var c ResultCursor
	if err := c.Poll(t.Context(), p, "platform", "test-token", func([]byte) error { write([]byte("two\n")); return nil }); err == nil || c.Offset() != 0 {
		t.Fatal("ack incorrectly applied to changed file")
	}
	var got []byte
	if e := c.Poll(t.Context(), p, "platform", "test-token", func(b []byte) error { got = append(got, b...); return nil }); e != nil || string(got) != "two\n" {
		t.Fatal("replacement missed", e)
	}
	write(bytes.Repeat([]byte{'a'}, 65537))
	if e := c.Poll(t.Context(), p, "platform", "test-token", func([]byte) error { t.Fatal("oversized line delivered"); return nil }); e == nil {
		t.Fatal("overlong line was not reported")
	}
}
