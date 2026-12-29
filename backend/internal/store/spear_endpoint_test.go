package store

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/spearedr"
)

// Fake the vendor, not the transport or the database. This device supports
// independently expiring, per-owner leases and no permanent isolation.
type testEDR struct {
	mu  sync.Mutex
	ref string
	log []spearedr.Lease
}

func (d *testEDR) Capabilities() spearedr.Capabilities {
	return spearedr.Capabilities{Protocol: spearedr.Protocol, NativeExpiry: true, OwnedRelease: true, DurableOrdering: true}
}
func (d *testEDR) Dedicated(ref string) bool { return ref == d.ref }
func (d *testEDR) ApplyAndVerify(_ context.Context, l spearedr.Lease) (spearedr.Receipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if n := len(d.log); n > 0 && (d.log[n-1].LeaseID != l.LeaseID || d.log[n-1].Revision >= l.Revision) {
		return spearedr.Receipt{}, ErrConflict
	}
	d.log = append(d.log, l)
	state := "isolated"
	if l.Action == spearedr.Release {
		state = "released"
	}
	return spearedr.Receipt{Lease: l, State: state}, nil
}
func (d *testEDR) verify(t *testing.T, count int, action string) spearedr.Lease {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.log) != count {
		t.Fatalf("got %d commands, want %d", len(d.log), count)
	}
	if count == 0 {
		return spearedr.Lease{}
	}
	last := d.log[count-1]
	if last.Action != action || last.DeviceRef != d.ref || last.Until.Sub(last.IssuedAt) > spearedr.MaxLease {
		t.Fatal("misbound command")
	}
	return last
}

func newEDRClient(t *testing.T, r spearedr.Route) (*spearedr.Client, *testEDR, net.Listener) {
	t.Helper()
	dir, err := os.MkdirTemp("", "spear-edr-")
	defenseOK(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "config.json")
	raw, err := json.Marshal(map[string]any{"protocol": spearedr.Protocol, "routes": []spearedr.Route{r}})
	defenseOK(t, err)
	defenseOK(t, os.WriteFile(path, raw, 0600))
	c, err := spearedr.Load(path)
	defenseOK(t, err)
	listener, err := net.Listen("unix", filepath.Join(dir, "edr.sock"))
	defenseOK(t, err)
	defenseOK(t, os.Chmod(filepath.Join(dir, "edr.sock"), 0600))
	vendor := &testEDR{ref: r.DeviceRef}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			_ = spearedr.ServeLease(t.Context(), conn, vendor)
		}
	}()
	t.Cleanup(func() { listener.Close(); <-done })
	return c, vendor, listener
}

// Simulate an enrolled certificate. Signed denials, scoring and response
// dispatch still travel through the production ingestion and worker paths.
func endpointFixture(t *testing.T, level int) (spearFixture, spearedr.Route) {
	t.Helper()
	f := newSpearFixture(t)
	sourceHash := gatewayDigest(f.ws.Slug + "edr")
	src, err := f.repo.CreateOperationsSource(t.Context(), f.ws.ID, f.user.ID, OperationsSourceInput{Name: "Local endpoint", Kind: "security_events", OwnerTeam: "Fixture"}, sourceHash)
	defenseOK(t, err)
	f.exec(t, `UPDATE plume.operations_sources SET created_at=created_at-interval '1 minute' WHERE workspace_id=$1`)
	sum := sha256.Sum256([]byte("cert" + f.ws.Slug))
	r := spearedr.Route{WorkspaceID: f.ws.ID, Workspace: f.ws.Slug, ApplicationID: f.binding.ApplicationID,
		BindingID: f.binding.ID, BindingRevision: f.binding.Revision, SourceID: src.ID, DeviceRef: gatewayDigest("device" + f.ws.Slug), Dedicated: true,
		CertificateThumbprint: base64.RawURLEncoding.EncodeToString(sum[:]), ValidUntil: f.dbNow(t).Add(time.Hour)}
	_, err = f.repo.EndpointHeartbeat(t.Context(), sourceHash, EndpointHeartbeatInput{
		DeviceRef: r.DeviceRef, OS: "linux", AgentVersion: "test", ObservedAt: f.dbNow(t).Add(-time.Second),
		Capabilities: []EndpointCapability{{Channel: "usb", Scope: "controlled_operations", Reason: "test lease only"}}})
	defenseOK(t, err)
	f.exec(t, `UPDATE plume.ai_gateway_workload_bindings SET spear_scope='dedicated',require_mtls=true WHERE workspace_id=$1`)
	f.exec(t, `UPDATE plume.ai_gateway_credentials SET mtls_thumbprint=$2 WHERE workspace_id=$1 AND workload_binding_id IS NOT NULL`, r.CertificateThumbprint)
	tx, err := f.pool.Begin(t.Context())
	defenseOK(t, err)
	access, e := spearForCredential(t.Context(), tx, f.ws.ID, f.identity.CredentialID)
	defenseOK(t, tx.Rollback(t.Context()))
	defenseOK(t, e)
	for i := range map[int]int{3: 10, 4: 12, 5: 16}[level] {
		id, rev := f.identity.CredentialID, f.identity.ConfigRevision
		env, _ := defenseDenial(f.in, id, rev, i+1, f.dbNow(t))
		if (i/2)%2 == 1 {
			env.Result.Kind, env.Result.Code = "tool", "tool_argument_denied"
		}
		proof := aisecurity.GatewayBindingDenialProof(f.in.TokenHash, f.ws.Slug, f.in.CatalogDigest, id, rev, env.Result, fmt.Sprintf("endpoint-request-%016d", i), access.key)
		_, e = f.repo.ReceiveGatewayResultWithProof(f.sources[i%2], f.ws.Slug, env, proof)
		defenseOK(t, e)
		if i == 3 {
			f.exec(t, `UPDATE plume.ai_defense_evidence SET observed_at=observed_at-interval '20 seconds',received_at=received_at-interval '20 seconds' WHERE workspace_id=$1`)
			f.exec(t, `UPDATE plume.spear_guards SET created_at=created_at-interval '20 seconds' WHERE workspace_id=$1`)
		}
	}
	f.run(t)
	actual := f.record(t, f.user.ID, "active")
	if actual.Level != level || !actual.MTLSBound {
		t.Fatal("missing committed certificate-bound response", actual)
	}
	return f, r
}

func (f spearFixture) endpointState(t *testing.T, want string) {
	t.Helper()
	var state string
	var until *time.Time
	defenseOK(t, f.pool.QueryRow(t.Context(), `SELECT `+spearEndpointProjection+` FROM plume.spear_guards s WHERE workspace_id=$1`, f.ws.ID).Scan(&state, &until))
	if state != want || (state == "none") != (until == nil) {
		t.Fatalf("want %s, got %s", want, state)
	}
}

func TestSpearEndpointBoundedLease(t *testing.T) {
	f, r := endpointFixture(t, 4)
	c, vendor, _ := newEDRClient(t, r)
	run := func() error { return f.repo.SyncSpearEndpoint(t.Context(), c, r) }
	f.endpointState(t, "none")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := run(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	first := vendor.verify(t, 1, spearedr.Isolate)
	f.endpointState(t, "isolated")
	// A naturally expired token must not truncate the active binding response.
	f.exec(t, `UPDATE plume.ai_defense_holds SET released_at=until_at WHERE workspace_id=$1`)
	f.exec(t, `UPDATE plume.spear_endpoint_receipts SET lease_until=claimed_at+interval '3 seconds' WHERE workspace_id=$1`)
	defenseOK(t, run())
	next := vendor.verify(t, 2, spearedr.Isolate)
	if next.Revision != first.Revision+1 || next.LeaseID != first.LeaseID {
		t.Fatal("renewal lost lease ownership")
	}
	f.exec(t, `UPDATE plume.spear_guards SET ended_at=clock_timestamp() WHERE workspace_id=$1`)
	defenseOK(t, run())
	vendor.verify(t, 3, spearedr.Release)
	f.endpointState(t, "released")
	defenseOK(t, run())
	vendor.verify(t, 3, spearedr.Release)
}

func TestSpearEndpointIndependentVetoes(t *testing.T) {
	for _, reason := range []string{"level3", "unknown_gate", "shared", "mtls", "certificate", "stale", "device", "binding", "source", "tenant", "late_registration", "no_proof", "unknown_device", "duplicate_device", "dual_cert", "ended", "emergency", "expired_route"} {
		t.Run(reason, func(t *testing.T) {
			level := 5
			if reason == "level3" {
				level = 3
			}
			f, r := endpointFixture(t, level)
			switch reason {
			case "unknown_gate":
				f.exec(t, `UPDATE plume.spear_guards SET snapshot=jsonb_set(snapshot,'{gates,9,key}','"identity"') WHERE workspace_id=$1`)
			case "shared":
				f.exec(t, `UPDATE plume.ai_gateway_workload_bindings SET spear_scope='shared' WHERE workspace_id=$1`)
			case "mtls":
				f.exec(t, `UPDATE plume.ai_gateway_workload_bindings SET require_mtls=false WHERE workspace_id=$1`)
			case "certificate":
				f.exec(t, `UPDATE plume.ai_gateway_credentials SET mtls_thumbprint=NULL WHERE workspace_id=$1`)
			case "stale":
				f.exec(t, `UPDATE plume.endpoint_devices SET observed_at=observed_at-interval '10 minutes' WHERE workspace_id=$1`)
			case "device":
				r.DeviceRef = gatewayDigest("elsewhere")
			case "binding":
				r.BindingRevision++
			case "source":
				f.exec(t, `UPDATE plume.operations_sources SET revoked_at=clock_timestamp() WHERE workspace_id=$1`)
			case "tenant":
				r.WorkspaceID++
			case "late_registration":
				f.exec(t, `UPDATE plume.operations_sources SET created_at=clock_timestamp() WHERE workspace_id=$1`)
			case "no_proof":
				f.exec(t, `UPDATE plume.spear_guards SET snapshot=jsonb_set(snapshot,'{mtlsBound}','false') WHERE workspace_id=$1`)
			case "unknown_device":
				f.exec(t, `DELETE FROM plume.endpoint_devices WHERE workspace_id=$1`)
			case "duplicate_device":
				digest := gatewayDigest("duplicate-" + f.ws.Slug)
				_, err := f.repo.CreateOperationsSource(t.Context(), f.ws.ID, f.user.ID, OperationsSourceInput{Name: "Additional endpoint", Kind: "security_events", OwnerTeam: "Fixture"}, digest)
				defenseOK(t, err)
				_, err = f.repo.EndpointHeartbeat(t.Context(), digest, EndpointHeartbeatInput{
					DeviceRef: r.DeviceRef, OS: "linux", AgentVersion: "test", ObservedAt: f.dbNow(t).Add(-time.Second),
					Capabilities: []EndpointCapability{{Channel: "usb", Scope: "controlled_operations", Reason: "duplicate"}}})
				defenseOK(t, err)
			case "dual_cert":
				f.exec(t, `INSERT INTO plume.ai_gateway_credentials(workspace_id,application_id,name,prefix,token_hash,expires_at,workload_binding_id,workload_binding_revision,mtls_thumbprint)
   SELECT workspace_id,application_id,'','',$2,expires_at,workload_binding_id,workload_binding_revision,$3 FROM plume.ai_gateway_credentials WHERE workspace_id=$1 AND workload_binding_id IS NOT NULL`, gatewayDigest(f.ws.Slug), base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
			case "ended":
				f.exec(t, `UPDATE plume.spear_guards SET ended_at=clock_timestamp() WHERE workspace_id=$1`)
			case "emergency":
				f.exec(t, `UPDATE plume.ai_defense_holds SET released_at=clock_timestamp() WHERE workspace_id=$1`)
			case "expired_route":
				r.ValidUntil = f.dbNow(t).Add(-time.Second)
			}
			c, vendor, _ := newEDRClient(t, r)
			defenseOK(t, f.repo.SyncSpearEndpoint(t.Context(), c, r))
			vendor.verify(t, 0, "")
			f.endpointState(t, "none")
		})
	}
}

func TestSpearEndpointOfflineExpires(t *testing.T) {
	f, r := endpointFixture(t, 5)
	c, vendor, listener := newEDRClient(t, r)
	defenseOK(t, f.repo.SyncSpearEndpoint(t.Context(), c, r))
	vendor.verify(t, 1, spearedr.Isolate)
	f.endpointState(t, "isolated")
	defenseOK(t, listener.Close())
	f.exec(t, `UPDATE plume.operations_sources SET revoked_at=clock_timestamp() WHERE workspace_id=$1`)
	if err := f.repo.SyncSpearEndpoint(t.Context(), c, r); err == nil {
		t.Fatal("offline adapter acknowledged a release")
	}
	vendor.verify(t, 1, spearedr.Isolate)
	f.endpointState(t, "unconfirmed")
	f.exec(t, `UPDATE plume.spear_endpoint_receipts SET lease_until=clock_timestamp()-interval '1 second' WHERE workspace_id=$1`)
	f.endpointState(t, "expired")
}

// Losing an acknowledgement while the response is active may shorten the
// boundary's lease but can never authorize repeated isolation.
func TestSpearEndpointLostReceiptNeverRenews(t *testing.T) {
	f, r := endpointFixture(t, 4)
	c, vendor, _ := newEDRClient(t, r)
	syncLease := func() { t.Helper(); defenseOK(t, f.repo.SyncSpearEndpoint(t.Context(), c, r)) }
	syncLease()
	vendor.verify(t, 1, spearedr.Isolate)
	f.exec(t, `UPDATE plume.spear_endpoint_receipts SET status='pending',received_at=NULL,
   claimed_at=claimed_at-interval '3 seconds',lease_until=lease_until-interval '3 seconds' WHERE workspace_id=$1`)
	f.endpointState(t, "unconfirmed")
	syncLease()
	vendor.verify(t, 2, spearedr.Release)
	f.endpointState(t, "released")
	syncLease()
	vendor.verify(t, 2, spearedr.Release)
}
