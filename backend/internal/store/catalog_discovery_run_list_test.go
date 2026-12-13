package store

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type discoveryListTrace struct{ reads atomic.Int32 }

func (t *discoveryListTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "FROM plume.discovery_sources") || strings.Contains(q.SQL, "FROM plume.discovery_runs") {
		t.reads.Add(1)
	}
	return ctx
}
func (*discoveryListTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestDiscoveryRunListsBatchWithoutDuplicatingSources(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := f.pool.Exec(ctx, `INSERT INTO plume.discovery_sources(workspace_id,source,provider,system,database_name,interval_minutes,token_hash,created_by)
		SELECT $1,'fixture-'||n,'mysql','mysql','fixture',5,repeat(md5($1::bigint::text||':'||n),2),$2 FROM generate_series(1,5) n`, f.ws.ID, f.user.ID)
	must(err)
	_, err = f.pool.Exec(ctx, `INSERT INTO plume.discovery_runs(workspace_id,source_id,source_revision,run_ref,mode,status,observed_at,coverage,payload_digest)
		SELECT s.workspace_id,s.id,1,md5(n::text),'collect','success',now(),'{"content":"bounded_sample"}',repeat('f',64)
		FROM plume.discovery_sources s CROSS JOIN generate_series(1,35) n WHERE s.workspace_id=$1 AND s.source<>'fixture-5'`, f.ws.ID)
	must(err)
	_, err = f.pool.Exec(ctx, `UPDATE plume.discovery_sources s SET latest_run_id=(SELECT max(id) FROM plume.discovery_runs r WHERE r.source_id=s.id) WHERE s.workspace_id=$1`, f.ws.ID)
	must(err)

	tracer := &discoveryListTrace{}
	cfg := f.pool.Config()
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	must(err)
	defer pool.Close()
	repo := New(pool)
	sources, err := repo.ListDiscoverySources(ctx, f.ws.ID)
	must(err)
	if len(sources) != 5 || tracer.reads.Load() > 2 {
		t.Fatalf("loaded %d sources in %d source/run queries", len(sources), tracer.reads.Load())
	}
	for _, s := range sources {
		tracer.reads.Store(0)
		page, err := repo.ListDiscoveryRuns(ctx, f.ws.ID, s.ID)
		must(err)
		if tracer.reads.Load() != 1 {
			t.Fatalf("run list used %d queries", tracer.reads.Load())
		}
		if s.Source == "fixture-5" {
			if s.LatestRun != nil || page == nil || len(page) != 0 {
				t.Fatal("source with no runs did not return an empty list")
			}
			continue
		}
		if len(page) != 30 || s.LatestRun == nil || s.LatestRun.ID != page[0].ID || s.LatestRun.SourceID != s.ID {
			t.Fatal("source latest run does not match bounded history")
		}
		for i, r := range page {
			if r.SourceID != s.ID || r.Coverage.Content != "bounded_sample" || i > 0 && r.ID >= page[i-1].ID {
				t.Fatal("run order, scope or recorded coverage changed")
			}
		}
	}
	// Keep a historical run visible even if an old worker persisted a scalar
	// instead of a warnings array. Its neighbors must still load.
	badID := sources[0].LatestRun.ID
	_, err = f.pool.Exec(ctx, `UPDATE plume.discovery_runs SET coverage='{"warnings":"synthetic-old-driver-message"}'::jsonb WHERE id=$1`, badID)
	must(err)
	reloaded, err := repo.ListDiscoverySources(ctx, f.ws.ID)
	must(err)
	if len(reloaded) != 5 {
		t.Fatal("malformed legacy coverage hid its source")
	}
	limited := reloaded[0].LatestRun
	if limited == nil || limited.ID != badID || limited.Status != "success" || limited.Coverage.Metadata != "unknown" || len(limited.Coverage.Warnings) != 1 || limited.Coverage.Warnings[0] != "source_reported_limits" {
		t.Fatal("legacy coverage shape prevented reading the source or overclaimed coverage")
	}

}
