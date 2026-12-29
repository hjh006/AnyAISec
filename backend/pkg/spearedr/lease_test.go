package spearedr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testConfig(t *testing.T) (string, Route, []byte) {
	t.Helper()
	dir, e := os.MkdirTemp("", "spear-test-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	route := Route{WorkspaceID: 1, Workspace: "review", ApplicationID: "app", BindingID: 2, BindingRevision: 3, SourceID: 4,
		DeviceRef: strings.Repeat("b", 64), Dedicated: true, CertificateThumbprint: base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)), ValidUntil: time.Now().UTC().Add(time.Hour)}
	path := filepath.Join(dir, "routes.json")
	raw, e := json.Marshal(config{Protocol, []Route{route}})
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	return path, route, raw
}

func TestSpearEDRConfinesRoute(t *testing.T) {
	path, r, raw := testConfig(t)
	c, e := Load(path)
	if e != nil {
		t.Fatal(e)
	}
	clone := c.Routes()
	clone[0].SourceID = 9
	if c.Routes()[0] != r {
		t.Fatal("caller changed the approved route")
	}
	other := r
	other.DeviceRef = strings.Repeat("c", 64)
	other.SourceID = 5
	other.BindingID = 6
	duplicate, _ := json.Marshal(config{Protocol, []Route{r, r}})
	sameCertificate, _ := json.Marshal(config{Protocol, []Route{r, other}})
	for _, bad := range [][]byte{
		append([]byte("{}"), raw...), duplicate, sameCertificate,
		bytes.Replace(raw, []byte(`"protocol":`), []byte(`"url":"https://example.invalid","protocol":`), 1),
		bytes.Replace(raw, []byte(`"dedicated":true`), []byte(`"Dedicated":false,"dedicated":true`), 1),
		bytes.Replace(raw, []byte(`"dedicated":true`), []byte(`"dedicated":false`), 1),
		bytes.Replace(raw, []byte(r.CertificateThumbprint), []byte("invalid"), 1),
	} {
		if e := os.WriteFile(path, bad, 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := Load(path); e == nil {
			t.Fatal("invalid routing file accepted")
		}
	}
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := Load(path); e == nil {
		t.Fatal("public file accepted")
	}
	if e := os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(filepath.Dir(path), "alias")
	if e := os.Symlink(path, link); e != nil {
		t.Fatal(e)
	}
	if _, e := Load(link); e == nil {
		t.Fatal("symlink accepted")
	}
}

func testLease(r Route) Lease {
	now := time.Now().UTC()
	return Lease{LeaseID: strings.Repeat("a", 64), Revision: 1, DeviceRef: r.DeviceRef, Action: Isolate, IssuedAt: now, Until: now.Add(10 * time.Second)}
}

func TestSpearEDRRejectsWrongOrStaleReceipt(t *testing.T) {
	_, r, _ := testConfig(t)
	l := testLease(r)
	if !l.valid(l.IssuedAt) || !(Receipt{l, "isolated"}).matches(l) {
		t.Fatal("valid request failed")
	}
	for _, change := range []func(*Lease){
		func(m *Lease) { m.LeaseID = strings.Repeat("e", 64) },
		func(m *Lease) { m.Revision++ },
		func(m *Lease) { m.DeviceRef = strings.Repeat("d", 64) },
		func(m *Lease) { m.Action = Release },
		func(m *Lease) { m.IssuedAt = m.IssuedAt.Add(time.Millisecond) },
		func(m *Lease) { m.Until = m.Until.Add(time.Millisecond) },
	} {
		m := l
		change(&m)
		if (Receipt{m, "isolated"}).matches(l) {
			t.Fatal("receipt changed scope")
		}
	}
	if (Receipt{l, "released"}).matches(l) {
		t.Fatal("wrong state")
	}
	if l.valid(l.IssuedAt.Add(3 * time.Second)) {
		t.Fatal("late request")
	}
	l.Until = l.IssuedAt.Add(MaxLease + time.Microsecond)
	if l.valid(l.IssuedAt) {
		t.Fatal("overlong isolation")
	}
	l = testLease(r)
	l.Action = "other"
	if l.valid(l.IssuedAt) {
		t.Fatal("unsupported command")
	}
}

func TestSpearEDRRejectsUntrustedAdapter(t *testing.T) {
	for _, mode := range []string{"permanent", "wrong_device", "wrong_until", "truncated", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			path, r, _ := testConfig(t)
			c, e := Load(path)
			if e != nil {
				t.Fatal(e)
			}
			socket := filepath.Join(filepath.Dir(path), "edr.sock")
			server, e := net.Listen("unix", socket)
			if e != nil {
				t.Fatal(e)
			}
			defer server.Close()
			if e = os.Chmod(socket, 0600); e != nil {
				t.Fatal(e)
			}
			done := make(chan bool, 1)
			go func() {
				conn, e := server.Accept()
				if e != nil {
					done <- false
					return
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(time.Second))
				_ = json.NewEncoder(conn).Encode(Capabilities{Protocol, mode != "permanent", true, true})
				var l Lease
				received := readFrame(bufio.NewReader(conn), &l)
				done <- received
				if !received {
					return
				}
				switch mode {
				case "wrong_device":
					l.DeviceRef = strings.Repeat("1", 64)
				case "wrong_until":
					l.Until = l.Until.Add(time.Second)
				case "truncated":
					return
				case "duplicate":
					raw, _ := json.Marshal(Receipt{l, "isolated"})
					raw = bytes.Replace(raw, []byte(`"state":"isolated"`), []byte(`"state":"released","State":"isolated"`), 1)
					_, _ = conn.Write(append(raw, '\n'))
					return
				}
				_ = json.NewEncoder(conn).Encode(Receipt{l, "isolated"})
			}()
			if _, e := c.Apply(t.Context(), r, testLease(r)); e == nil {
				t.Fatal("unverified receipt accepted")
			}
			select {
			case received := <-done:
				if received != (mode != "permanent") {
					t.Fatal("adapter capability exclusion failed")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timeout")
			}
		})
	}
}

// The fake product maintains native deadline semantics independently of
// the service, the socket and the adapter.
type expiringDriver struct {
	device string
	done   chan struct{}
}

func (d expiringDriver) Capabilities() Capabilities { return Capabilities{Protocol, true, true, true} }
func (d expiringDriver) Dedicated(ref string) bool  { return ref == d.device }
func (d expiringDriver) ApplyAndVerify(_ context.Context, l Lease) (Receipt, error) {
	time.AfterFunc(time.Until(l.Until), func() { close(d.done) })
	return Receipt{l, "isolated"}, nil
}

func TestSpearEDRAutomaticExpiryAfterDisconnect(t *testing.T) {
	path, r, _ := testConfig(t)
	c, e := Load(path)
	if e != nil {
		t.Fatal(e)
	}
	socket := filepath.Join(filepath.Dir(path), "edr.sock")
	server, e := net.Listen("unix", socket)
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	if e = os.Chmod(socket, 0600); e != nil {
		t.Fatal(e)
	}
	d := expiringDriver{r.DeviceRef, make(chan struct{})}
	result := make(chan error, 1)
	go func() {
		conn, e := server.Accept()
		if e != nil {
			result <- e
			return
		}
		result <- ServeLease(t.Context(), conn, d)
	}()
	l := testLease(r)
	l.Until = l.IssuedAt.Add(800 * time.Millisecond)
	receipt, e := c.Apply(t.Context(), r, l)
	if e != nil || !receipt.matches(l) {
		t.Fatal("no isolation receipt", e)
	}
	if e = <-result; e != nil {
		t.Fatal(e)
	}
	if e = server.Close(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-d.done:
		if time.Now().Before(l.Until) {
			t.Fatal("early release")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no automatic expiry")
	}
}
