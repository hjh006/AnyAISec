package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func tenantFixturePlan(t *testing.T, f assessmentSourceFixture) TenantPlan {
	t.Helper()
	plan := TenantPlan{Plan: "custom", Region: "cn-test", WorkspaceLimit: 2, NodeLimit: 1,
		ModelLimit: 2, ObservationLimit: 4, GatewayLimit: 1}
	if e := f.repo.ConfigureTenantPlan(t.Context(), f.ws.Slug, 1, plan); e != nil {
		t.Fatal(e)
	}
	if e := f.repo.ConfigureTenantPlan(t.Context(), f.ws.Slug, 1, plan); !errors.Is(e, ErrConflict) {
		t.Fatal("stale plan update", e)
	}
	return plan
}

func tenantFixtureChild(t *testing.T, f assessmentSourceFixture) Workspace {
	t.Helper()
	child, e := f.repo.CreateTenantWorkspace(t.Context(), f.ws.ID, f.user.ID, 2, f.ws.Slug+"-child", "Branch")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, e := f.pool.Exec(ctx, `DELETE FROM plume.workspaces WHERE id=$1`, child.ID); e != nil {
			t.Error(e)
		}
	})
	return child
}

func TestTenantCapsAcrossReplicasAndWorkspaces(t *testing.T) {
	ctx := t.Context()
	f, other := assessmentSourceTestStore(t), assessmentSourceTestStore(t)
	plan := tenantFixturePlan(t, f)
	child := tenantFixtureChild(t, f)
	if _, e := f.repo.CreateTenantWorkspace(ctx, f.ws.ID, f.user.ID, 3, f.ws.Slug+"-full", "Full"); !errors.Is(e, ErrTenantCapacity) {
		t.Fatal("workspace limit", e)
	}
	replica, e := pgxpool.NewWithConfig(ctx, f.pool.Config())
	if e != nil {
		t.Fatal(e)
	}
	defer replica.Close()
	services := []*Store{f.repo, New(replica)}
	spaces := []int64{f.ws.ID, child.ID}
	type result struct {
		id, ws int64
		err    error
	}
	start, responses := make(chan struct{}), make(chan result, 24)
	for i := range cap(responses) {
		go func() {
			<-start
			ws := spaces[i%2]
			id, err := services[(i/2)%2].AcquireTenantModel(ctx, ws, f.user.ID)
			responses <- result{id, ws, err}
		}()
	}
	close(start)
	var held []result
	for range cap(responses) {
		r := <-responses
		if r.err == nil {
			held = append(held, r)
		} else if !errors.Is(r.err, ErrTenantCapacity) {
			t.Error(r.err)
		}
	}
	if len(held) != plan.ModelLimit {
		t.Fatalf("got %d grants, want %d", len(held), plan.ModelLimit)
	}
	if _, e = other.repo.AcquireTenantModel(ctx, other.ws.ID, other.user.ID); e != nil {
		t.Fatal("another tenant starved", e)
	}
	if e = f.repo.ReleaseTenantModel(ctx, other.ws.ID, held[0].id); e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.AcquireTenantModel(ctx, child.ID, f.user.ID); !errors.Is(e, ErrTenantCapacity) {
		t.Fatal("foreign release", e)
	}
	if _, e = f.pool.Exec(ctx, `UPDATE plume.tenant_model_leases SET until_at=now()-interval '1 second' WHERE id=$1`, held[0].id); e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.AcquireTenantModel(ctx, child.ID, f.user.ID); e != nil {
		t.Fatal("expired grant not reclaimed", e)
	}
	if e = f.repo.ReleaseTenantModel(ctx, held[1].ws, held[1].id); e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.AcquireTenantModel(ctx, child.ID, other.user.ID); e == nil {
		t.Fatal("nonmember acquired capacity")
	}
	if _, e = f.repo.IssueNodeKey(ctx, child.ID, f.user.ID, 0, 0, "first", "audit", fmt.Sprintf("%064x", child.ID), 30, 0); e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.IssueNodeKey(ctx, f.ws.ID, f.user.ID, 0, 0, "second", "gateway", fmt.Sprintf("%064x", f.ws.ID), 30, 0); !errors.Is(e, ErrTenantCapacity) {
		t.Fatal("shared node limit", e)
	}
	state, e := f.repo.TenantOverview(ctx, f.ws.ID, f.user.ID)
	if e != nil || state.Revision != 3 || state.TenantPlan != plan || state.Usage == nil || state.Usage.Nodes != 1 || state.Usage.Workspaces != 2 || state.Usage.Models != 1 {
		t.Fatalf("summary mismatch %+v err %v", state, e)
	}
}

func TestTenantQuotaAtomicityAcrossReplicas(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	tenantFixturePlan(t, f)
	child := tenantFixtureChild(t, f)
	charge := func(ws int64, n int, abort bool) error {
		return pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
			if e := useTenantQuota(ctx, tx, ws, "observation", n); e != nil {
				return e
			}
			if abort {
				return ErrConflict
			}
			return nil
		})
	}
	if !errors.Is(charge(child.ID, 5, false), ErrTenantRate) || !errors.Is(charge(child.ID, 3, true), ErrConflict) {
		t.Fatal("batch accounting")
	}
	results := make(chan error, 12)
	for i := range cap(results) {
		go func() { results <- charge([]int64{f.ws.ID, child.ID}[i%2], 1, false) }()
	}
	var ok int
	for range cap(results) {
		if err := <-results; err == nil {
			ok++
		} else if !errors.Is(err, ErrTenantRate) {
			t.Error(err)
		}
	}
	if ok != 4 {
		t.Fatalf("accepted %d of 12, expected 4", ok)
	}
	if _, e := f.pool.Exec(ctx, `UPDATE plume.tenant_usage SET hour_at=hour_at-interval '1 hour' WHERE tenant_id=$1`, f.ws.ID); e != nil {
		t.Fatal(e)
	}
	if e := charge(child.ID, 2, false); e != nil {
		t.Fatal(e)
	}
	o, e := f.repo.TenantOverview(ctx, f.ws.ID, f.user.ID)
	if e != nil || o.Usage == nil || o.Usage.Observations != 2 {
		t.Fatal("hour did not reset", e)
	}
}

func TestTenantPauseDrainsGatewayAndDiscovery(t *testing.T) {
	ctx := t.Context()
	f, in := gatewayTestSetup(t, 100, 20, 200)
	tenantFixturePlan(t, f)
	grant, e := f.repo.AuthorizeGateway(ctx, in)
	if e != nil {
		t.Fatal(e)
	}
	if replay, e := f.repo.AuthorizeGateway(ctx, in); e != nil || !replay.Replayed {
		t.Fatal("replay debited again", e)
	}
	second := in
	second.RequestID = "request-quota-00002"
	if _, e = f.repo.AuthorizeGateway(ctx, second); !errors.Is(e, ErrTenantRate) {
		t.Fatal("gateway limit", e)
	}
	gatewayAssertUsage(t, f, 10, 0)
	source, _ := f.discovery(t, "mysql")
	if e = f.repo.QueueDiscoverySource(ctx, f.ws.ID, f.user.ID, source.ID, source.Revision, "collect"); e != nil {
		t.Fatal(e)
	}
	token := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d/mysql", f.ws.ID))))
	ref := strings.Repeat("a", 32)
	if e = f.repo.SetTenantAdmission(ctx, f.ws.ID, f.user.ID, 2, "Test", true); e != nil {
		t.Fatal(e)
	}
	if _, e = f.repo.AuthorizeGateway(ctx, in); !errors.Is(e, ErrTenantPaused) {
		t.Fatal("paused replay", e)
	}
	if _, e = f.repo.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: in.TokenHash}); !errors.Is(e, ErrTenantPaused) {
		t.Fatal("paused identity", e)
	}
	if _, e = f.repo.AcquireTenantModel(ctx, f.ws.ID, f.user.ID); !errors.Is(e, ErrTenantPaused) {
		t.Fatal("paused model", e)
	}
	if claim, e := f.repo.ClaimDiscovery(ctx, token, ref); e != nil || claim != nil {
		t.Fatal("paused discovery", e)
	}
	if e = f.repo.SettleGateway(ctx, gatewayTestSettlement(in, grant, true, "succeeded")); e != nil {
		t.Fatal("settlement refused", e)
	}
	if e = f.repo.SetTenantAdmission(ctx, f.ws.ID, f.user.ID, 3, "Test", false); e != nil {
		t.Fatal(e)
	}
	if claim, e := f.repo.ClaimDiscovery(ctx, token, ref); e != nil || claim == nil {
		t.Fatal("pending claim lost", e)
	}
	state, e := f.repo.TenantOverview(ctx, f.ws.ID, f.user.ID)
	if e != nil || state.Usage == nil || state.Usage.GatewayCalls != 1 {
		t.Fatal("quota mismatch", e)
	}
	h, e := f.repo.GatewayAudit(ctx, f.ws.ID, f.user.ID, 0, 100)
	if e != nil || !h.Valid {
		t.Fatal("audit chain", e)
	}
}

func TestTenantOperatorSuspensionCannotBeUndoneByOwner(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	p, err := f.repo.TenantContract(ctx, f.ws.Slug)
	if err != nil || p.ExpectedRevision != 1 || p.Suspended || p.Plan != "standard" {
		t.Fatal(err, p)
	}
	if err = f.repo.SetTenantAdmission(ctx, f.ws.ID, f.user.ID, 1, "Test", true); err != nil {
		t.Fatal(err)
	}
	p.Suspended = true
	if err = f.repo.ConfigureTenantPlan(ctx, f.ws.Slug, 2, p.TenantPlan); err != nil {
		t.Fatal(err)
	}
	if err = f.repo.SetTenantAdmission(ctx, f.ws.ID, f.user.ID, 3, "Override", false); !errors.Is(err, ErrTenantPaused) {
		t.Fatal("owner override", err)
	}
	p.Suspended = false
	if err = f.repo.ConfigureTenantPlan(ctx, f.ws.Slug, 3, p.TenantPlan); err != nil {
		t.Fatal(err)
	}
	state, err := f.repo.TenantOverview(ctx, f.ws.ID, f.user.ID)
	if err != nil || state.Suspended || !state.Paused || state.Name != "Test" {
		t.Fatal("operator changed owner pause", err)
	}
	if err = f.repo.SetTenantAdmission(ctx, f.ws.ID, f.user.ID, 4, "Test", false); err != nil {
		t.Fatal(err)
	}
	p.Suspended = true
	if err = f.repo.ConfigureTenantPlan(ctx, f.ws.Slug, 5, p.TenantPlan); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.AcquireTenantModel(ctx, f.ws.ID, f.user.ID); !errors.Is(err, ErrTenantPaused) {
		t.Fatal("model bypass", err)
	}
	if _, err = f.repo.IssueNodeKey(ctx, f.ws.ID, f.user.ID, 0, 0, "blocked", "gateway", strings.Repeat("9", 64), 1, 0); !errors.Is(err, ErrTenantPaused) {
		t.Fatal("new node", err)
	}
	state, err = f.repo.TenantOverview(ctx, f.ws.ID, f.user.ID)
	if err != nil || !state.Suspended || !state.Paused {
		t.Fatal("suspension missing", err)
	}
}

func TestNodeExpiryAndRevocationOnAuditSnapshot(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	digest := fmt.Sprintf("%064x", time.Now().UnixNano())
	node, err := f.repo.IssueNodeKey(ctx, f.ws.ID, f.user.ID, 0, 0, "audit", "audit", digest, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	auth := func() (context.Context, error) {
		return f.repo.AuthenticateNode(ctx, f.ws.Slug, digest, "audit", "", false)
	}
	pinned, err := auth()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.GatewayAuditMachine(pinned, f.ws.Slug, 0, 5); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.node_registrations SET expires_at=clock_timestamp()-interval '1 second' WHERE workspace_id=$1 AND id=$2`, f.ws.ID, node.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = auth(); !errors.Is(err, ErrForbidden) {
		t.Fatal("expired", err)
	}
	if _, err = f.repo.GatewayAuditMachine(pinned, f.ws.Slug, 0, 5); !errors.Is(err, ErrForbidden) {
		t.Fatal("stale audit authorization", err)
	}
	if err = f.repo.RevokeNode(ctx, f.ws.ID, f.user.ID, node.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.GatewayAuditMachine(pinned, f.ws.Slug, 0, 5); !errors.Is(err, ErrForbidden) {
		t.Fatal("revoked", err)
	}
}

func TestNodeCredentialPolicyWithRestrictedRole(t *testing.T) {
	f, other := assessmentSourceTestStore(t), assessmentSourceTestStore(t)
	ctx := t.Context()
	var super bool
	if err := f.pool.QueryRow(ctx, `SELECT rolsuper FROM pg_roles WHERE rolname=current_user`).Scan(&super); err != nil {
		t.Fatal(err)
	}
	if !super {
		t.Skip("a disposable PG administrator is needed to create the transaction-local test role")
	}
	var node NodeIssue
	for _, v := range []assessmentSourceFixture{f, other} {
		var e error
		node, e = v.repo.IssueNodeKey(ctx, v.ws.ID, v.user.ID, 0, 0, "scope", "audit", fmt.Sprintf("%064x", time.Now().UnixNano()), 30, 0)
		if e != nil {
			t.Fatal(e)
		}
	}
	tx, e := f.pool.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	role := pgx.Identifier{fmt.Sprintf("plume_test_scope_%d", time.Now().UnixNano())}.Sanitize()
	for _, stmt := range []string{
		"CREATE ROLE " + role + " NOLOGIN NOSUPERUSER NOBYPASSRLS",
		"GRANT USAGE ON SCHEMA plume TO " + role,
		"GRANT SELECT, INSERT ON plume.node_secrets TO " + role,
		"SET LOCAL ROLE " + role,
	} {
		if _, e = tx.Exec(ctx, stmt); e != nil {
			t.Fatal(e)
		}
	}
	check := func(want int64) {
		t.Helper()
		var count, actual int64
		if e := tx.QueryRow(ctx, `SELECT count(*),coalesce(min(workspace_id),0) FROM plume.node_secrets`).Scan(&count, &actual); e != nil || actual != want || count > 1 {
			t.Fatalf("scope got %d/%d want %d: %v", count, actual, want, e)
		}
	}
	check(0)
	savepoint, e := tx.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = scopeNodeSecrets(ctx, savepoint, f.ws.ID); e != nil {
		t.Fatal(e)
	}
	check(f.ws.ID)
	if e = savepoint.Rollback(ctx); e != nil {
		t.Fatal(e)
	}
	check(0)
	if e = scopeNodeSecrets(ctx, tx, other.ws.ID); e != nil {
		t.Fatal(e)
	}
	check(other.ws.ID)
	if e = scopeNodeSecrets(ctx, tx, f.ws.ID); e != nil {
		t.Fatal(e)
	}
	_, e = tx.Exec(ctx, `INSERT INTO plume.node_secrets(workspace_id,node_id,revision,token_digest,valid_until)
		VALUES($1,$2,2,$3,clock_timestamp()+interval '1 day')`, other.ws.ID, node.ID, fmt.Sprintf("%064x", time.Now().UnixNano()))
	var pgerr *pgconn.PgError
	if !errors.As(e, &pgerr) || pgerr.Code != "42501" {
		t.Fatal("wrong-workspace write did not fail the RLS check", e)
	}
}
