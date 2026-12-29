// Package spearedr implements the local, lease-only EDR boundary. The adapter
// must have native expiry and release only its own leases. It must reject
// superseded revisions durably, including after a restart.
package spearedr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

const (
	Protocol = "spear-edr-lease/v1"
	MaxLease = 15 * time.Second
	Isolate  = "isolate"
	Release  = "release"
)

var (
	digest        = regexp.MustCompile("^[a-f0-9]{64}$")
	errUnverified = errors.New("unconfirmed endpoint lease")
)

// An adapter must attest these properties before it sees any command.
// An EDR offering only a permanent host-wide toggle must not opt in.
type Capabilities struct {
	Protocol        string `json:"protocol"`
	NativeExpiry    bool   `json:"nativeExpiry"`
	OwnedRelease    bool   `json:"ownedRelease"`
	DurableOrdering bool   `json:"durableOrdering"`
}

func (v Capabilities) supported() bool {
	return v.Protocol == Protocol && v.NativeExpiry && v.OwnedRelease && v.DurableOrdering
}

// LeaseID, device and revision are the idempotency boundary. A renewal
// has a new revision and an absolute deadline, never a relative extension.
type Lease struct {
	LeaseID   string    `json:"leaseId"`
	Revision  int64     `json:"revision"`
	DeviceRef string    `json:"deviceRef"`
	Action    string    `json:"action"`
	IssuedAt  time.Time `json:"issuedAt"`
	Until     time.Time `json:"until"`
}

func (l Lease) valid(now time.Time) bool {
	return digest.MatchString(l.LeaseID) && digest.MatchString(l.DeviceRef) && l.Revision > 0 &&
		(l.Action == Isolate || l.Action == Release) &&
		!l.IssuedAt.After(now.Add(time.Second)) && l.IssuedAt.After(now.Add(-2*time.Second)) &&
		l.Until.After(now) && !l.Until.After(now.Add(MaxLease)) && l.Until.After(l.IssuedAt) && !l.Until.After(l.IssuedAt.Add(MaxLease))
}

type Receipt struct {
	Lease Lease  `json:"lease"`
	State string `json:"state"`
}

func (r Receipt) matches(l Lease) bool {
	a := r.Lease
	return a.LeaseID == l.LeaseID && a.DeviceRef == l.DeviceRef && a.Revision == l.Revision &&
		a.Action == l.Action && a.IssuedAt.Equal(l.IssuedAt) && a.Until.Equal(l.Until) &&
		((l.Action == Isolate && r.State == "isolated") || (l.Action == Release && r.State == "released"))
}

// Driver is implemented at the customer boundary. ApplyAndVerify may report
// success only after checking the effective device state. A release cancels
// exactly this lease, never other EDR controls on the same machine.
type Driver interface {
	Capabilities() Capabilities
	Dedicated(deviceRef string) bool
	ApplyAndVerify(context.Context, Lease) (Receipt, error)
}

// ServeLease handles a single connection accepted by a trusted local
// adapter on a private Unix socket. It cannot run a script or take an address.
func ServeLease(ctx context.Context, conn net.Conn, driver Driver) error {
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	caps := driver.Capabilities()
	if conn.LocalAddr().Network() != "unix" || !caps.supported() || conn.SetDeadline(deadline) != nil || json.NewEncoder(conn).Encode(caps) != nil {
		return errUnverified
	}
	var l Lease
	if !readFrame(bufio.NewReader(conn), &l) || !l.valid(time.Now()) || !driver.Dedicated(l.DeviceRef) || ctx.Err() != nil {
		return errUnverified
	}
	op, cancelOp := context.WithDeadline(ctx, l.Until)
	defer cancelOp()
	receipt, err := driver.ApplyAndVerify(op, l)
	if err != nil || op.Err() != nil || !receipt.matches(l) {
		return errUnverified
	}
	return json.NewEncoder(conn).Encode(receipt)
}

func readFrame(r *bufio.Reader, v any) bool {
	frame, err := r.ReadSlice('\n')
	return err == nil && strict(frame, v)
}

func strict(raw []byte, v any) bool {
	if !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v) == nil && dec.Decode(new(any)) == io.EOF
}
