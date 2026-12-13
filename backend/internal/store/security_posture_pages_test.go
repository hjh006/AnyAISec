package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type postureQueryTrace struct{ reads atomic.Int32 }

func (p *postureQueryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "plume.postgres_asset_inspections") || strings.Contains(q.SQL, "plume.asset_classification_history") {
		p.reads.Add(1)
	}
	return ctx
}

func (*postureQueryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestSecurityPostureBatchesEvidenceAndPreservesScope(t *testing.T) {
	f := newOperationsFixture(t)
	ctx, ws := f.ctx, f.workspace.ID
	job, _, pgAsset, _ := operationsPostgresFixture(t, f)
	_, err := f.pool.Exec(ctx, "UPDATE plume.managed_postgres_jobs SET enabled=true,next_run_at=now()+interval '5 minutes' WHERE job_id=$1", job.ID)
	f.must(t, err)
	manual, err := f.repo.CreateAsset(ctx, ws, "Reviewed", "Synthetic", "Security")
	f.must(t, err)
	_, err = f.repo.UpdateAssetClassification(ctx, ws, f.owner.ID, manual.ID, AssetClassificationInput{
		Category: "business", BusinessLevel: "internal", StatutoryCategory: "general", Basis: "Reviewed scope",
		StandardID: classificationstandards.DefaultID, LevelCode: "general", RuleID: "ordinary-grading",
	})
	f.must(t, err)
	_, err = f.pool.Exec(ctx, `INSERT INTO plume.assets(workspace_id,name,system,owner_team)
		SELECT $1,'Asset '||n,'Synthetic','Security' FROM generate_series(1,250) n`, ws)
	f.must(t, err)

	trace := &postureQueryTrace{}
	cfg := f.pool.Config()
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	f.must(t, err)
	defer pool.Close()
	repo := New(pool)
	check := func(stale bool) {
		t.Helper()
		trace.reads.Store(0)
		overview, err := repo.SecurityPlatform(ctx, ws, f.owner.ID)
		f.must(t, err)
		if !overview.Truncated || overview.Counts["assets"] != 252 || trace.reads.Load() > 2 {
			t.Fatalf("overview assets=%d truncated=%t evidence queries=%d", overview.Counts["assets"], overview.Truncated, trace.reads.Load())
		}
		trace.reads.Store(0)
		page, err := repo.SecurityPosturePage(ctx, ws, f.owner.ID, SecurityPostureFilter{}, "", 100)
		f.must(t, err)
		if !page.HasMore || len(page.Assets) != 100 || trace.reads.Load() > 2 {
			t.Fatalf("page assets=%d more=%t evidence queries=%d", len(page.Assets), page.HasMore, trace.reads.Load())
		}
		assets, err := f.repo.ListAssets(ctx, ws, 0, 2)
		f.must(t, err)
		if len(assets) != 2 || assets[0].ID != pgAsset.ID || assets[1].ID != manual.ID {
			t.Fatal("missing inspection or classification fixture")
		}
		tx, err := f.pool.Begin(ctx)
		f.must(t, err)
		defer tx.Rollback(ctx)
		for _, a := range assets {
			c, err := scenarioClassification(ctx, tx, ws, a.ID)
			f.must(t, err)
			p, err := readScenarioPostgresSource(ctx, tx, ws, a.ID)
			f.must(t, err)
			if a.ID == manual.ID && c.Usable == stale {
				t.Fatalf("manual confirmation usability did not match stale=%t", stale)
			}
			if a.ID == pgAsset.ID && (p == nil || p.Current == stale) {
				t.Fatalf("inspection currency did not match stale=%t", stale)
			}
			want := securityPostureFindings(a, c.Usable, p)
			for _, items := range [][]SecurityPostureFinding{overview.Findings, page.Items} {
				got := []SecurityPostureFinding{}
				for _, item := range items {
					if item.AssetID == a.ID {
						got = append(got, item)
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("batched evidence disagrees with asset %d, stale=%t: got %v want %v", a.ID, stale, got, want)
				}
			}
		}
	}
	check(false)
	// Neither an old confirmation nor a paused source is current evidence.
	_, err = f.pool.Exec(ctx, "UPDATE plume.assets SET category='personal' WHERE id=$1", manual.ID)
	f.must(t, err)
	_, err = f.pool.Exec(ctx, "UPDATE plume.managed_postgres_jobs SET enabled=false,next_run_at=NULL WHERE job_id=$1", job.ID)
	f.must(t, err)
	check(true)
}

func TestSecurityPostureRequiresCurrentCatalogIdentity(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, collect := f.discovery(t, "mysql")
	tables := []collector.DiscoveryTable{assessmentSourceTable("customers", "email")}
	collect("collect", "success", tables)
	entries, err := f.repo.ListCatalogEntries(ctx, f.ws.ID, "table", CatalogFixtureRef("table", "mysql", "inventory", "inventory", "customers"))
	must(err)
	if len(entries) != 1 {
		t.Fatal("missing synthetic table")
	}
	id := entries[0].AssetID
	detail, err := f.repo.GetAssetClassification(ctx, f.ws.ID, f.user.ID, id)
	must(err)
	_, err = f.repo.UpdateAssetClassification(ctx, f.ws.ID, f.user.ID, id, AssetClassificationInput{
		Revision: detail.Revision, Category: "personal", BusinessLevel: "internal", StatutoryCategory: "general", Basis: "Confirmed scope",
	})
	must(err)
	collect("collect", "success", tables)
	check := func(review bool) {
		t.Helper()
		page, err := f.repo.SecurityPosturePage(ctx, f.ws.ID, f.user.ID, SecurityPostureFilter{Code: "classification_review"}, "", 100)
		must(err)
		if !slices.ContainsFunc(page.Assets, func(a SecurityPostureAsset) bool { return a.ID == id }) {
			t.Fatal("confirmed asset missing")
		}
		if got := slices.ContainsFunc(page.Items, func(item SecurityPostureFinding) bool { return item.AssetID == id }); got != review {
			t.Fatalf("catalog asset requires review=%t, want %t", got, review)
		}
	}
	check(false)
	_, err = f.pool.Exec(ctx, "UPDATE plume.assets SET source_ref='changed' WHERE id=$1", id)
	must(err)
	check(true)
}

func TestSecurityPosturePagesTraverseBeyondOverviewAndFreezeAssetRange(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	_, err := f.pool.Exec(ctx, `INSERT INTO plume.assets(workspace_id,name,system,owner_team) SELECT $1,'Scope asset '||n,'Synthetic posture','Security' FROM generate_series(1,263) n`, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	filter := SecurityPostureFilter{Query: "Scope asset", Code: "classification_review"}
	page, err := f.repo.SecurityPosturePage(ctx, f.ws.ID, f.user.ID, filter, "", 100)
	if err != nil || len(page.Assets) != 100 || !page.HasMore || page.MatchingAssets != 263 {
		t.Fatalf("first page: %+v %v", page, err)
	}
	firstCursor := page.NextCursor
	late, err := f.repo.CreateAsset(ctx, f.ws.ID, "Scope asset late", "Synthetic posture", "Security")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for {
		if page.MatchingAssets != 263 {
			t.Fatalf("new asset entered fixed upper bound: %d", page.MatchingAssets)
		}
		for _, asset := range page.Assets {
			if seen[asset.ID] || asset.ID == late.ID {
				t.Fatalf("duplicate or new asset %d", asset.ID)
			}
			seen[asset.ID] = true
		}
		if len(page.Items) != len(page.Assets) {
			t.Fatalf("classification gaps omitted: %d / %d", len(page.Items), len(page.Assets))
		}
		if !page.HasMore {
			break
		}
		page, err = f.repo.SecurityPosturePage(ctx, f.ws.ID, f.user.ID, filter, page.NextCursor, 100)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 263 {
		t.Fatalf("older scope inaccessible: %d", len(seen))
	}
	other := assessmentSourceTestStore(t)
	for _, tc := range []struct {
		ws     int64
		filter SecurityPostureFilter
		cursor string
	}{
		{other.ws.ID, filter, firstCursor},
		{f.ws.ID, SecurityPostureFilter{Query: "changed"}, firstCursor},
		{f.ws.ID, filter, "malformed"},
	} {
		if _, err := f.repo.SecurityPosturePage(ctx, tc.ws, f.user.ID, tc.filter, tc.cursor, 100); !errors.Is(err, ErrInvalid) {
			t.Fatalf("scope/cursor accepted: %v", err)
		}
	}
	if _, err := f.repo.SecurityPosturePage(ctx, f.ws.ID, other.user.ID, filter, "", 100); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nonmember read: %v", err)
	}
	// A filtered page may have no findings while more admitted assets remain.
	empty, err := f.repo.SecurityPosturePage(ctx, f.ws.ID, f.user.ID, SecurityPostureFilter{Severity: "high"}, "", 1)
	if err != nil || len(empty.Items) != 0 || len(empty.Assets) != 1 || !empty.HasMore {
		t.Fatalf("empty filtered page hid continuation: %+v %v", empty, err)
	}
	for _, limit := range []int{0, 101} {
		if _, err := f.repo.SecurityPosturePage(ctx, f.ws.ID, f.user.ID, filter, "", limit); !errors.Is(err, ErrInvalid) {
			t.Fatal(fmt.Sprintf("invalid limit %d: %v", limit, err))
		}
	}
}
