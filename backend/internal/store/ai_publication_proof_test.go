package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestLegacyPublicationProofIsReadOnlyAndVersionBound(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ws, owner := f.ws.ID, f.user.ID
	c := aiTestConfig()
	_, e := f.repo.SaveAISecurityConfiguration(ctx, ws, owner, 0, c)
	must(e)
	var reviewer int64
	must(f.pool.QueryRow(ctx, `INSERT INTO plume.users(username,password_hash) VALUES($1,'unused') RETURNING id`, fmt.Sprintf("legacy-review-%d", ws)).Scan(&reviewer))
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM plume.workspaces WHERE id=$1", ws)
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM plume.users WHERE id=$1", reviewer)
	})
	_, e = f.pool.Exec(ctx, `INSERT INTO plume.memberships(workspace_id,user_id,role) VALUES($1,$2,'reviewer')`, ws, reviewer)
	must(e)
	pack, e := f.repo.ImportAISecurityRegressionPack(ctx, ws, owner, "", BaselineAISecurityRegressionPack())
	must(e)
	gate, e := f.repo.RunAISecurityRegression(ctx, ws, owner, pack.ID)
	must(e)
	_, e = f.repo.PublishAISecurity(ctx, ws, reviewer, 1, gate.ID, "independent")
	must(e)
	status := func(want string) {
		t.Helper()
		m, e := f.repo.AIMarketReadiness(ctx, ws, owner, []string{"CN"})
		must(e)
		if m.PublicationReviewSource != want {
			t.Fatal("review mismatch", want, m.PublicationReviewSource)
		}
	}
	status("recorded")
	exec := func(sql string, args ...any) { t.Helper(); _, e := f.pool.Exec(ctx, sql, args...); must(e) }
	exec("DELETE FROM plume.ai_security_publication_reviews WHERE evaluation_id=$1", gate.ID)
	at := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Millisecond)
	evidence := AISecurityPublicationReview{ActorID: reviewer, ConfigurationRevision: 1, RecheckedAt: &at, CreatedAt: at, EngineVersion: aisecurity.RuntimeProtocolVersion, PackDigest: gate.Pack.Digest}
	record := func(v AISecurityPublicationReview) {
		exec(`UPDATE plume.ai_security_evaluations SET result=jsonb_set(result,'{publicationReviews}',$2::jsonb) WHERE id=$1`, gate.ID, []AISecurityPublicationReview{v})
	}
	record(evidence)
	status("missing")
	exec(`UPDATE plume.ai_security_configurations SET published_at=$1::timestamptz-interval '2 milliseconds' WHERE workspace_id=$2`, at, ws)
	exec(`UPDATE plume.ai_security_evaluations SET created_at=$1::timestamptz-interval '1 minute' WHERE id=$2`, at, gate.ID)
	exec(`UPDATE plume.ai_security_regression_packs SET created_at=$1::timestamptz-interval '2 minutes' WHERE id=$2`, at, pack.ID)
	status("legacy_verified")
	for _, mutate := range []func(*AISecurityPublicationReview){
		func(r *AISecurityPublicationReview) { r.ActorID = owner },
		func(r *AISecurityPublicationReview) { r.PackDigest = "wrong" },
		func(r *AISecurityPublicationReview) { r.ConfigurationRevision++ },
		func(r *AISecurityPublicationReview) { r.EngineVersion = "old" },
		func(r *AISecurityPublicationReview) { r.RecheckedAt = nil },
		func(r *AISecurityPublicationReview) { t := at.Add(time.Hour); r.RecheckedAt = &t; r.CreatedAt = t },
	} {
		modified := evidence
		mutate(&modified)
		record(modified)
		status("missing")
	}
	record(evidence)
	status("legacy_verified")
	var count int
	must(f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.ai_security_publication_reviews WHERE evaluation_id=$1", gate.ID).Scan(&count))
	if count != 0 {
		t.Fatal("readiness wrote a new review")
	}
	exec(`UPDATE plume.ai_security_regression_packs SET pack='{}' WHERE id=$1`, pack.ID)
	status("missing")
}
