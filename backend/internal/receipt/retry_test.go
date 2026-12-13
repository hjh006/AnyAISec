package receipt

import (
	"net/http"
	"testing"
	"time"
)

func TestRetryDelayBoundsCollectorBackoff(t *testing.T) {
	const fallback, budget = 200 * time.Millisecond, 4 * time.Second
	for _, test := range []struct {
		status int
		header string
		want   time.Duration
		ok     bool
	}{
		{429, "2", 2 * time.Second, true}, {503, "0", fallback, true},
		{503, "10", 0, false}, {429, "99999999999999", 0, false},
		{503, time.Now().Add(time.Hour).UTC().Format(http.TimeFormat), 0, false},
		{503, "invalid", fallback, true}, {400, "99", fallback, true},
	} {
		r := &http.Response{StatusCode: test.status, Header: http.Header{"Retry-After": []string{test.header}}}
		got, ok := RetryDelay(r, fallback, budget)
		if ok != test.ok || ok && got != test.want {
			t.Fatalf("status=%d header=%q got=(%s,%t)", test.status, test.header, got, ok)
		}
	}
}
