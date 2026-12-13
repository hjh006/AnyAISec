package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAISecurityEvaluationResultsProtectFrozenHistoryAndCaseIdentity(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	cfg := aiTestConfig()
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 0, cfg); err != nil {
		t.Fatal(err)
	}
	const private = "private-eval-customer-r21"
	pack := BaselineAISecurityRegressionPack()
	pack.PackID, pack.Version = private+"-family", private+"-version"
	pack.RiskTags = []string{private + "-tag"}
	pack.Cases[0].ID, pack.Cases[0].Name = private+"-case", private+"-name"
	pack.Cases[0].RiskTags = []string{private + "-case-tag"}
	pack.Digest = aiPackDigest(pack)
	var packID int64
	var at time.Time
	raw, _ := json.Marshal(pack)
	if err := f.pool.QueryRow(ctx, `INSERT INTO plume.ai_security_regression_packs(workspace_id,pack_id,version,digest,pack,created_by) VALUES($1,$2,$3,$4,$5,$6) RETURNING id,created_at`, f.ws.ID, pack.PackID, pack.Version, pack.Digest, raw, f.user.ID).Scan(&packID, &at); err != nil {
		t.Fatal(err)
	}
	old := aiEvaluateRegression(cfg, 1, pack, aiPackSummary(packID, pack, at), time.Now().UTC())
	originalDefinition := old.Cases[0].DefinitionDigest
	old.Scope = append(old.Scope, private+"-scope")
	old.PublicationReviews = []AISecurityPublicationReview{{EngineVersion: private + "-engine", Note: private + "-review"}}
	old.Diagnostics = append(old.Diagnostics, AISecurityEvaluationCase{ID: private, Name: private, Probe: private, Dimension: private, CatalogScope: private, Expected: private, Actual: private, Status: private, DefinitionDigest: private, Code: private})
	old.CoverageGaps = append(old.CoverageGaps, private)
	raw, _ = json.Marshal(old)
	if err := f.pool.QueryRow(ctx, `INSERT INTO plume.ai_security_evaluations(workspace_id,actor_id,configuration_revision,catalog_digest,status,result) VALUES($1,$2,1,$3,$4,$5) RETURNING id`, f.ws.ID, f.user.ID, old.CatalogDigest, old.Status, raw).Scan(&old.ID); err != nil {
		t.Fatal(err)
	}
	current, err := f.repo.RunAISecurityRegression(ctx, f.ws.ID, f.user.ID, packID)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := f.repo.AISecurityEvaluation(ctx, f.ws.ID, f.user.ID, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.repo.AISecurityEvaluationsPage(ctx, f.ws.ID, f.user.ID, AISecurityHistoryQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.repo.AISecurityBundle(ctx, f.ws.ID, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	comparison, err := f.repo.CompareAISecurityRegression(ctx, f.ws.ID, f.user.ID, old.ID, current.ID)
	if err != nil || len(comparison.AddedCaseIDs) != 0 || len(comparison.RemovedCaseIDs) != 0 || len(comparison.ChangedCases) != 0 {
		t.Fatal("matching frozen case definitions did not compare equal", err, len(comparison.ChangedCases))
	}
	if comparison.From.Cases[0].DefinitionDigest != detail.Cases[0].DefinitionDigest {
		t.Fatal("comparison changed the archived display commitment")
	}
	if detail.Pack == nil || detail.Pack.Digest != pack.Digest || current.Pack.Digest != pack.Digest || detail.Cases[0].ID != current.Cases[0].ID || !strings.HasPrefix(detail.Cases[0].ID, "~") || current.Cases[0].Probe != pack.Cases[0].Probe || current.Cases[0].Name != evaluationProbes[pack.Cases[0].Probe].name {
		t.Fatal("lost case or pack provenance")
	}
	var storedNew, storedOld string
	if err = f.pool.QueryRow(ctx, `SELECT n.result::text,o.result::text FROM plume.ai_security_evaluations n,plume.ai_security_evaluations o WHERE n.workspace_id=$1 AND o.workspace_id=$1 AND n.id=$2 AND o.id=$3`, f.ws.ID, current.ID, old.ID).Scan(&storedNew, &storedOld); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(storedOld, private) || strings.Contains(storedNew, private) || strings.Contains(storedNew, originalDefinition) {
		t.Fatal("new evaluation contains private data or original archive overwritten")
	}
	for _, v := range []any{detail, list, view.Evaluations, current, comparison} {
		data, _ := json.Marshal(v)
		if strings.Contains(string(data), private) || strings.Contains(string(data), originalDefinition) {
			t.Fatal("private metadata returned")
		}
	}
	reviewer := gatewayTestMember(t, f, "reviewer")
	other := assessmentSourceTestStore(t)
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err = recordAIPublicationReview(ctx, tx, other.ws.ID, old.ID, reviewer, 1, pack.Digest, time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatal("cross-workspace review", err)
	}
	if err = recordAIPublicationReview(ctx, tx, f.ws.ID, old.ID, reviewer, 1, pack.Digest, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var reviews int
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_security_publication_reviews WHERE evaluation_id=$1`, old.ID).Scan(&reviews); err != nil || reviews != 0 {
		t.Fatal("review survived rollback", err)
	}
	for range 2 {
		if _, err = f.repo.PublishAISecurity(ctx, f.ws.ID, reviewer, 1, old.ID, private+"-publish-note"); err != nil {
			t.Fatal(err)
		}
	}
	var after string
	if err = f.pool.QueryRow(ctx, `SELECT result::text FROM plume.ai_security_evaluations WHERE workspace_id=$1 AND id=$2`, f.ws.ID, old.ID).Scan(&after); err != nil || after != storedOld {
		t.Fatal("publication rewrote legacy result", err)
	}
	reviewed, err := f.repo.CompareAISecurityRegression(ctx, f.ws.ID, f.user.ID, old.ID, current.ID)
	if err != nil || len(reviewed.From.PublicationReviews) != 2 || reviewed.From.PublicationReviews[0].Note != "" || reviewed.From.PublicationReviews[1].ActorID != reviewer || reviewed.From.PublicationReviews[1].Note != "independent_review" || reviewed.From.PublicationReviews[1].PackDigest != pack.Digest {
		t.Fatal("frozen and appended review history was reordered, duplicated or lost", err)
	}
	pack.Version = private + "-version-2"
	pack.Cases[0].Name = private + "-changed-title"
	pack.Digest = aiPackDigest(pack)
	preview, err := f.repo.PreviewAISecurityRegressionPack(ctx, f.ws.ID, f.user.ID, pack)
	if err != nil {
		t.Fatal(err)
	}
	nextPack, err := f.repo.ImportAISecurityRegressionPack(ctx, f.ws.ID, f.user.ID, detail.Pack.Version, preview.Pack)
	if err != nil {
		t.Fatal(err)
	}
	next, err := f.repo.RunAISecurityRegression(ctx, f.ws.ID, f.user.ID, nextPack.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := f.repo.CompareAISecurityRegression(ctx, f.ws.ID, f.user.ID, old.ID, next.ID)
	if err != nil || len(changed.ChangedCases) != 1 || !changed.ChangedCases[0].DefinitionChanged || len(changed.Regressions) != 0 || changed.ChangedCases[0].ID != current.Cases[0].ID {
		t.Fatal("custom case definition change was lost", err, len(changed.ChangedCases))
	}
}
