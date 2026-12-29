package controltime

import (
	"strings"
	"testing"
	"time"
)

func TestPlatformTimeClipsNetworkAndWallClockSkew(t *testing.T) {
	sent := time.Now()
	received := sent.Add(350 * time.Millisecond)
	for _, offset := range []time.Duration{-7 * time.Hour, 4 * time.Millisecond, 3 * time.Hour} {
		issued := sent.Add(offset).UTC().Truncate(time.Microsecond)
		c := New(issued, sent, received)
		if !c.Observed(received).Equal(issued) || !c.Observed(received.Add(time.Second)).Equal(issued.Add(time.Second)) || c.Observed(sent).Before(issued) {
			t.Fatal("action evidence lost the issue time")
		}
		if c.Deadline(issued.Add(time.Second)).Sub(received) != 650*time.Millisecond || c.Deadline(issued.Add(350*time.Millisecond)).After(received) {
			t.Fatal("network credit lengthened TTL")
		}
	}
	c := New(time.Time{}, sent, received)
	if c.Deadline(received) != received || !c.Observed(received).Equal(received.Truncate(time.Microsecond)) {
		t.Fatal("legacy time fallback")
	}
}
func TestReceiptAckRequiresPositiveProtocol(t *testing.T) {
	if !Accepted(200, []byte(`{"accepted":true}`)) {
		t.Fatal("missing acceptance")
	}
	for _, raw := range []string{"", "true", "null", "{}", `{"accepted":false}`, `{"accepted":false,"accepted":true}`, `{"accepted":true,"redirect":true}`, `{"Accepted":true}`, strings.Repeat(" ", 1025) + `{"accepted":true}`} {
		if Accepted(200, []byte(raw)) {
			t.Fatal("unconfirmed ack")
		}
	}
	for _, status := range []int{201, 202, 204, 409, 503} {
		if Accepted(status, []byte(`{"accepted":true}`)) {
			t.Fatal(status)
		}
	}
}
