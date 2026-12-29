// Package controltime anchors node evidence to the issuing database clock.
// The unauthenticated local wall clock must not extend an action's lifetime.
package controltime

import (
	jsonv2 "encoding/json/v2"
	"net/http"
	"time"
)

// Clock brackets the time the server sampled its database clock with the
// local monotonic timestamps for the authenticated request and response.
type Clock struct {
	issued, sent, received time.Time
}

func New(issued, sent, received time.Time) Clock {
	return Clock{issued: issued, sent: sent, received: received}
}

// Observed returns a lower bound on server time, never before issuance.
func (c Clock) Observed(now time.Time) time.Time {
	if !c.issued.IsZero() {
		now = c.issued.Add(max(time.Duration(0), now.Sub(c.received)))
	}
	return now.UTC().Truncate(time.Microsecond)
}

// Deadline charges the entire round trip against the allowed lifetime.
// A missing anchor is permitted only for legacy command envelopes.
func (c Clock) Deadline(expiry time.Time) time.Time {
	if c.issued.IsZero() {
		return expiry
	}
	return c.sent.Add(expiry.Sub(c.issued))
}

// Accepted checks the actual control-receipt protocol. An empty response or
// a generic 2xx must not turn an unconfirmed operation into a confirmed one.
func Accepted(status int, body []byte) bool {
	var ack struct {
		Accepted bool `json:"accepted"`
	}
	return status == http.StatusOK && len(body) <= 1024 && jsonv2.Unmarshal(body, &ack, jsonv2.RejectUnknownMembers(true)) == nil && ack.Accepted
}
