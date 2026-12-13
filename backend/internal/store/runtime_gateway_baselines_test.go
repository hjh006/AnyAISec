package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestGatewayBaselineCASAndObservedPosture(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	want := func(e, expected error) {
		t.Helper()
		if !errors.Is(e, expected) {
			t.Fatalf("got %v; want %v", e, expected)
		}
	}
	digest := func(s string) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d-%s", f.ws.ID, s))))
	}
	token := digest("source")
	source, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, "test gateway", "test service", "gateway", token)
	must(err)
	signerName := fmt.Sprintf("enroll-%d", f.ws.ID)
	must(f.repo.ProvisionReviewer(ctx, f.ws.Slug, signerName, "unused"))
	signer, err := f.repo.FindUser(ctx, signerName)
	must(err)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = f.pool.Exec(cleanup, `DELETE FROM plume.workspaces WHERE id=$1`, f.ws.ID)
		_, _ = f.pool.Exec(cleanup, `DELETE FROM plume.users WHERE id=$1`, signer.ID)
	})
	role := func(id int64, role string) {
		t.Helper()
		_, err := f.pool.Exec(ctx, `UPDATE plume.memberships SET role=$3 WHERE workspace_id=$1 AND user_id=$2`, f.ws.ID, id, role)
		must(err)
	}
	key := []byte(strings.Repeat("s", 32))
	const path = "/synthetic-private-team/{customer_id}"
	literal := runtimesecurity.GatewayRouteResult(key, path)
	epoch, canonical := runtimesecurity.GatewayContractRefs(key, "/synthetic-private-team/{id}")
	if _, other := runtimesecurity.GatewayContractRefs(key, path); other != canonical {
		t.Fatal("parameter spellings did not share a canonical ref")
	}
	contract := RuntimeRouteBaseline{KeyRef: epoch, Complete: true, Operations: []RuntimeBaselineOperation{
		{Method: "POST", RouteRef: canonical, Deprecated: true}, {Method: "GET", RouteRef: canonical}, {Method: "OPTIONS", RouteRef: canonical},
	}}
	save := func(rev int64, in RuntimeRouteBaseline) (RuntimeRouteBaselineRecord, error) {
		return f.repo.SaveRuntimeRouteBaseline(ctx, f.ws.ID, signer.ID, source.ID, rev, in)
	}
	_, err = save(0, contract)
	want(err, ErrForbidden)
	role(signer.ID, "owner")
	clock := func() time.Time {
		t.Helper()
		var at time.Time
		must(f.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at))
		return at
	}
	counter := 0
	event := func(method, keyRef, ref string, at time.Time) runtimesecurity.Observation {
		counter++
		return runtimesecurity.Observation{Method: method, Route: literal, GatewayRouteVerified: true, GatewayKeyRef: keyRef, GatewayContractRouteRef: ref, GatewayEventID: fmt.Sprintf("%032x", counter), Status: 200, ObservedAt: at}
	}
	send := func(batch string, o ...runtimesecurity.Observation) (RuntimeReceipt, error) {
		return f.repo.DeliverRuntimeBatch(ctx, "gateway", token, digest(batch), o)
	}
	posture := func(method string, status string, revision int64) {
		t.Helper()
		routes, e := f.repo.RuntimePosture(ctx, f.ws.ID)
		must(e)
		for _, r := range routes {
			if r.Method == method && r.SourceID == source.ID {
				if r.Posture != status || r.BaselineRevision != revision || (revision > 0) != (r.BaselineBasis == "source_reported_contract") {
					t.Fatalf("%s got %s basis=%q rev=%d, want %s rev=%d", method, r.Posture, r.BaselineBasis, r.BaselineRevision, status, revision)
				}
				return
			}
		}
		t.Fatalf("missing route: %s", method)
	}
	before := event("GET", epoch, canonical, clock())
	_, err = send("before", before)
	must(err)
	enrolled, err := save(0, contract)
	must(err)
	if !enrolled.Active || enrolled.Revision != 1 || enrolled.Operations[0].Method != "GET" {
		t.Fatal("invalid first revision")
	}
	reordered := contract
	reordered.Operations = slices.Clone(contract.Operations)
	slices.Reverse(reordered.Operations)
	retry, err := save(0, reordered)
	must(err)
	if retry.Revision != 1 || !retry.UpdatedAt.Equal(enrolled.UpdatedAt) {
		t.Fatal("replay wrote new revision")
	}
	if receipt, e := send("before", before); e != nil || !receipt.Replayed {
		t.Fatalf("old replay %v %+v", e, receipt)
	}
	posture("GET", "no_baseline", 0)
	delayed := event("GET", epoch, canonical, enrolled.UpdatedAt.Add(-time.Microsecond))
	_, err = send("delayed", delayed)
	must(err)
	posture("GET", "no_baseline", 0)
	now := clock()
	known := event("GET", epoch, canonical, now)
	_, err = send("first", known, event("POST", epoch, canonical, now), event("DELETE", epoch, canonical, now), event("HEAD", epoch, canonical, now), event("OPTIONS", epoch, canonical, now))
	must(err)
	posture("GET", "documented", 1)
	posture("POST", "deprecated_active", 1)
	posture("DELETE", "observed_only", 1)
	posture("HEAD", "no_baseline", 0)
	posture("OPTIONS", "documented", 1)
	receiptEvent := event("GET", epoch, canonical, clock())
	_, err = send("single", receiptEvent)
	must(err)
	changed := receiptEvent
	changed.GatewayContractRouteRef = strings.Repeat("a", 32)
	_, err = send("single-mutated", changed)
	want(err, ErrConflict)
	changed = receiptEvent
	changed.GatewayKeyRef = strings.Repeat("b", 32)
	_, err = send("single-mutated", changed)
	want(err, ErrConflict)
	posture("GET", "documented", 1)

	foreignEpoch := strings.Repeat("c", 32)
	_, err = send("mixed", event("GET", epoch, canonical, clock()), event("POST", foreignEpoch, canonical, clock()))
	want(err, ErrInvalid)
	_, err = send("future", event("GET", foreignEpoch, canonical, clock().Add(time.Minute)))
	must(err)
	posture("GET", "documented", 1)
	barrier := clock()
	_, err = send("changed-key", event("POST", foreignEpoch, canonical, barrier))
	must(err)
	posture("GET", "no_baseline", 0)
	posture("POST", "no_baseline", 0)
	_, err = send("old-key", event("GET", epoch, canonical, barrier.Add(-time.Microsecond)))
	must(err)
	_, err = send("tie", event("GET", epoch, canonical, barrier))
	must(err)
	posture("GET", "no_baseline", 0)
	_, err = send("new", event("GET", epoch, canonical, clock()))
	must(err)
	posture("GET", "documented", 1)
	posture("POST", "no_baseline", 0)
	legacy := event("GET", "", "", clock())
	_, err = send("r16", legacy)
	must(err)
	posture("GET", "no_baseline", 0)
	upgraded := legacy
	upgraded.GatewayKeyRef, upgraded.GatewayContractRouteRef = epoch, canonical
	r, err := send("r16", upgraded)
	must(err)
	if !r.Replayed {
		t.Fatal("legacy duplicate was not replayed")
	}
	posture("GET", "no_baseline", 0)
	_, err = send("fresh", event("GET", epoch, canonical, clock()))
	must(err)
	role(signer.ID, "reviewer")
	posture("GET", "no_baseline", 0)
	role(signer.ID, "owner")
	posture("GET", "documented", 1)
	role(f.user.ID, "reviewer")
	posture("GET", "no_baseline", 0)
	_, err = save(1, contract)
	want(err, ErrEvidenceRequired)
	role(f.user.ID, "owner")
	// A fresh observation of a contradictory canonical operation under the
	// same literal HMAC cannot convert an unbound route into a managed route.
	_, err = send("ambiguous", event("GET", epoch, strings.Repeat("b", 32), clock()))
	must(err)
	posture("GET", "no_baseline", 0)
	histCount := func() int {
		var n int
		must(f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.runtime_gateway_route_baselines WHERE source_id=$1`, source.ID).Scan(&n))
		return n
	}
	if histCount() != 1 {
		t.Fatal("replays grew contract revision history")
	}
	retired, err := f.repo.RetireRuntimeRouteBaseline(ctx, f.ws.ID, signer.ID, source.ID, 1)
	must(err)
	if retired.Active || retired.Revision != 2 {
		t.Fatal("not retired")
	}
	_, err = f.repo.RetireRuntimeRouteBaseline(ctx, f.ws.ID, signer.ID, source.ID, 1)
	must(err)
	_, err = save(0, contract)
	want(err, ErrConflict)
	enrolled, err = save(2, contract)
	must(err)
	if enrolled.Revision != 3 {
		t.Fatal("re-registration did not advance")
	}
	posture("GET", "no_baseline", 0)
	_, err = send("after-reenroll", event("GET", epoch, canonical, clock()))
	must(err)
	posture("GET", "documented", 3)
	_, err = f.pool.Exec(ctx, `UPDATE plume.runtime_gateway_baseline_witnesses SET seen_at=now()-interval '25 hours' WHERE source_id=$1`, source.ID)
	must(err)
	posture("GET", "no_baseline", 0)
	var wg sync.WaitGroup
	writes := make(chan error, 2)
	for _, method := range []string{"PUT", "PATCH"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := contract
			c.Operations = []RuntimeBaselineOperation{{Method: method, RouteRef: canonical}}
			_, e := save(3, c)
			writes <- e
		}()
	}
	wg.Wait()
	close(writes)
	ok, conflicts := 0, 0
	for e := range writes {
		switch {
		case e == nil:
			ok++
		case errors.Is(e, ErrConflict):
			conflicts++
		default:
			t.Fatal(e)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatalf("concurrent writers: %d/%d", ok, conflicts)
	}
	for rev := int64(4); rev < 12; rev++ {
		c := contract
		c.Operations = []RuntimeBaselineOperation{{Method: "GET", RouteRef: fmt.Sprintf("%032x", rev)}}
		_, err = save(rev, c)
		must(err)
	}
	if histCount() != runtimeBaselineHistoryLimit {
		t.Fatal("history unbounded")
	}
	must(f.repo.RevokeRuntimeSource(ctx, f.ws.ID, f.user.ID, source.ID))
	_, err = save(12, contract)
	want(err, ErrEvidenceRequired)
	_, err = f.repo.RetireRuntimeRouteBaseline(ctx, f.ws.ID, signer.ID, source.ID, 12)
	must(err)
	out, e := f.repo.RuntimeRouteBaseline(ctx, f.ws.ID, signer.ID, source.ID)
	must(e)
	if out.Active || out.Revision != 13 {
		t.Fatal("revoked source could not retire")
	}
}

func TestGatewayBaselineAcceptsOnlyBoundedResults(t *testing.T) {
	valid := RuntimeRouteBaseline{Complete: true, KeyRef: strings.Repeat("a", 32), Operations: []RuntimeBaselineOperation{{Method: "GET", RouteRef: strings.Repeat("b", 32)}}}
	for _, alter := range []func(*RuntimeRouteBaseline){
		func(x *RuntimeRouteBaseline) { x.Complete = false }, func(x *RuntimeRouteBaseline) { x.Operations = nil }, func(x *RuntimeRouteBaseline) { x.KeyRef = "customer-secret" }, func(x *RuntimeRouteBaseline) { x.Operations[0].RouteRef = "/customer-private/{id}" }, func(x *RuntimeRouteBaseline) { x.Operations[0].Method = "PRIVATE" }, func(x *RuntimeRouteBaseline) { x.Operations = append(x.Operations, x.Operations[0]) }, func(x *RuntimeRouteBaseline) { x.Operations = make([]RuntimeBaselineOperation, maxRuntimeRoutes+1) },
	} {
		x := valid
		x.Operations = slices.Clone(x.Operations)
		alter(&x)
		if _, e := runtimeBaselineOperationMap(x); !errors.Is(e, ErrInvalid) {
			t.Fatal("invalid contract accepted")
		}
	}
}

func TestGatewayBaselineReapprovalRequiresCurrentCASAndNewEvidence(t *testing.T) {
	f := assessmentSourceTestStore(t)
	otherWS := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	secondName := fmt.Sprintf("next-owner-%d", f.ws.ID)
	must(f.repo.ProvisionReviewer(ctx, f.ws.Slug, secondName, "unused"))
	next, err := f.repo.FindUser(ctx, secondName)
	must(err)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = f.pool.Exec(cleanup, `DELETE FROM plume.workspaces WHERE id=$1`, f.ws.ID)
		_, _ = f.pool.Exec(cleanup, `DELETE FROM plume.users WHERE id=$1`, next.ID)
	})
	setRole := func(role string) {
		t.Helper()
		_, e := f.pool.Exec(ctx, `UPDATE plume.memberships SET role=$3 WHERE workspace_id=$1 AND user_id=$2`, f.ws.ID, next.ID, role)
		must(e)
	}
	setRole("owner")
	digest := func(id string) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%s", f.ws.ID, id))))
	}
	source, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, "one", "service", "gateway", digest("first"))
	must(err)
	other, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.user.ID, "two", "service", "gateway", digest("other"))
	must(err)
	epoch, ref := strings.Repeat("e", 32), strings.Repeat("b", 32)
	const raw = "/example/private"
	literal := runtimesecurity.GatewayRouteResult([]byte(strings.Repeat("w", 32)), raw)
	in := RuntimeRouteBaseline{KeyRef: epoch, Complete: true, Operations: []RuntimeBaselineOperation{{Method: "GET", RouteRef: ref}}}
	save := func(actor, rev int64) (RuntimeRouteBaselineRecord, error) {
		return f.repo.SaveRuntimeRouteBaseline(ctx, f.ws.ID, actor, source.ID, rev, in)
	}
	_, err = save(next.ID, 0)
	must(err)
	if _, e := f.repo.RuntimeRouteBaseline(ctx, otherWS.ws.ID, otherWS.user.ID, source.ID); !errors.Is(e, ErrNotFound) {
		t.Fatalf("foreign record read %v", e)
	}
	if _, e := f.repo.SaveRuntimeRouteBaseline(ctx, otherWS.ws.ID, otherWS.user.ID, source.ID, 1, in); !errors.Is(e, ErrNotFound) {
		t.Fatalf("foreign record enrolled %v", e)
	}
	if _, e := f.repo.RetireRuntimeRouteBaseline(ctx, otherWS.ws.ID, otherWS.user.ID, source.ID, 1); !errors.Is(e, ErrNotFound) {
		t.Fatalf("foreign retire %v", e)
	}
	send := func(which string, id int) {
		t.Helper()
		var at time.Time
		must(f.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at))
		o := runtimesecurity.Observation{Method: "GET", Route: literal, Status: 200, ObservedAt: at, GatewayEventID: fmt.Sprintf("%032x", id), GatewayRouteVerified: true, GatewayKeyRef: epoch, GatewayContractRouteRef: ref}
		_, e := f.repo.DeliverRuntimeBatch(ctx, "gateway", digest(which), digest(fmt.Sprint(id)), []runtimesecurity.Observation{o})
		must(e)
	}
	check := func(rev int64) {
		t.Helper()
		routes, e := f.repo.RuntimePosture(ctx, f.ws.ID)
		must(e)
		if len(routes) != 2 {
			t.Fatal("wrong fixture size")
		}
		for _, r := range routes {
			want := rev
			if r.SourceID == other.ID {
				want = 0
			}
			if r.BaselineRevision != want || (r.Posture == "documented") != (want > 0) {
				t.Fatalf("source %d at revision %d, want %d", r.SourceID, r.BaselineRevision, want)
			}
		}
	}
	send("first", 1)
	send("other", 2)
	check(1)
	setRole("reviewer")
	check(0)
	retry, err := save(f.user.ID, 0)
	must(err)
	if retry.Revision != 1 {
		t.Fatal("stale retry re-endorsed a baseline")
	}
	check(0)
	newRevision, err := save(f.user.ID, 1)
	must(err)
	if newRevision.Revision != 2 || newRevision.signerID != f.user.ID {
		t.Fatal("valid owner did not re-endorse the baseline")
	}
	check(0)
	send("first", 3)
	check(2)
	retry, err = save(f.user.ID, 1)
	must(err)
	if retry.Revision != 2 || !retry.UpdatedAt.Equal(newRevision.UpdatedAt) {
		t.Fatal("repeated request grew the baseline history")
	}
}
