package agentpoll

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
)

type WaitError struct {
	Err   error
	After time.Duration
}

func (e WaitError) Error() string { return e.Err.Error() }
func (e WaitError) Unwrap() error { return e.Err }

func RetryAfter(r *http.Response) time.Duration {
	d, ok := receipt.RetryDelay(r, 0, 24*time.Hour)
	if !ok {
		return 24 * time.Hour
	}
	return d
}

// The interval is the minimum time between cycles. Failed feeds back off,
// successful ones restore their configured cadence. No overlapping requests.
func Delay(interval time.Duration, failures int, err error) time.Duration {
	if err == nil {
		return interval
	}
	d := max(interval, 30*time.Second<<min(6, max(0, failures-1)))
	var retry WaitError
	if errors.As(err, &retry) {
		d = max(d, retry.After)
	}
	return d
}

func ValidateInterval(interval time.Duration) error {
	if interval < 30*time.Second || interval > 24*time.Hour {
		return errors.New("采集间隔须在 30 秒至 24 小时之间")
	}
	return nil
}

// An offline check never asserts network reachability or source privileges.
const Checked = "本地配置检查通过，未联网或验证来源权限。"

func Run(ctx context.Context, interval time.Duration, once bool, collect func(context.Context) error, onError func(error)) error {
	if err := ValidateInterval(interval); err != nil {
		return err
	}
	failures := 0
	for ctx.Err() == nil {
		err := collect(ctx)
		if once {
			return err
		}
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			failures = min(7, failures+1)
			if onError != nil {
				onError(err)
			}
		} else {
			failures = 0
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(Delay(interval, failures, err)):
		}
	}
	return ctx.Err()
}
