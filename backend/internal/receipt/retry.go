package receipt

import (
	"errors"
	"net/http"
	"strconv"
	"time"
)

// RetryDelay honors the receiver's earliest retry for backpressure. Stop the
// batch if the required wait exceeds the sender's bounded in-memory budget.
func RetryDelay(response *http.Response, fallback, budget time.Duration) (time.Duration, bool) {
	if response.StatusCode != http.StatusTooManyRequests && response.StatusCode != http.StatusServiceUnavailable {
		return fallback, true
	}
	value := response.Header.Get("Retry-After")
	var delay time.Duration
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		delay = time.Duration(seconds) * time.Second
	} else if errors.Is(err, strconv.ErrRange) {
		return 0, false
	} else if at, err := http.ParseTime(value); err == nil {
		delay = time.Until(at)
	}
	return max(fallback, delay), delay <= budget
}
