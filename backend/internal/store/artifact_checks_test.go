package store

import (
	"testing"
	"time"
)

// An identical digest mismatch is still a new observation if a human or
// a source has since acted on the incident. No successful local check or
// missing report can serve as an independent remediation decision.
func TestIntegrityMismatchAfterSubmissionAndVerification(t *testing.T) {
	f := newOperationsFixture(t)
	ctx, repo, ws, owner := f.ctx, f.repo, f.workspace.ID, f.owner.ID
	token := operationsTestDigest(f.slug + "-files")
	source, e := repo.CreateOperationsSource(ctx, ws, owner, OperationsSourceInput{Name: "File integrity", Kind: "security_events", OwnerTeam: "Models"}, token)
	f.must(t, e)
	asset, e := repo.CreateAsset(ctx, ws, "Approved model", "model", "Models")
	f.must(t, e)
	clock := func() time.Time {
		t.Helper()
		var stamp time.Time
		f.must(t, f.pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&stamp))
		return stamp.UTC()
	}
	fail := func(want int) OperationsSecurityEvent {
		t.Helper()
		at := clock()
		f.must(t, repo.ReceiveArtifactCheck(ctx, token, ArtifactCheck{AssetID: asset.ID, Kind: "model_weights", Method: "local_sha256", Status: "mismatch", CheckedAt: at, ScannedAt: &at, Findings: 1, IntervalSeconds: 900}))
		events, e := repo.ListOperationsSecurityEvents(ctx, ws, owner)
		f.must(t, e)
		if len(events) != want || events[0].SourceID != source.ID || events[0].AssetID != asset.ID {
			t.Fatal("unexpected evidence count or scope", len(events), want)
		}
		return events[0]
	}
	first := fail(1)
	fail(1)
	f.must(t, repo.SubmitCheck(ctx, ws, owner, first.CheckID))
	if v := fail(2); v.CheckID != first.CheckID || v.CheckStatus != "needs_work" {
		t.Fatal("fresh mismatch left pending submission in review")
	}
	fail(2)
	f.must(t, repo.AddEvidence(ctx, ws, owner, first.CheckID, EvidenceInput{Kind: "remediation", SourceSystem: "fixture", SourceRecord: "release", Summary: "Corrected condition", ObservedAt: clock()}))
	fail(3)
	fail(3)
	clear := first.SecurityEventInput
	clear.EventID = "ai-scan:" + operationsTestDigest("independent-retest")
	clear.ObservedAt = clock()
	clear.Outcome = "cleared"
	clear.Count = 0
	_, _, e = repo.ReceiveSecurityEvent(ctx, token, clear)
	f.must(t, e)
	fail(5)
	f.want(t, repo.SubmitCheck(ctx, ws, owner, first.CheckID), ErrEvidenceRequired)
	clear.EventID = "ai-scan:" + operationsTestDigest("fresh-retest")
	clear.ObservedAt = clock()
	_, _, e = repo.ReceiveSecurityEvent(ctx, token, clear)
	f.must(t, e)
	f.must(t, repo.SubmitCheck(ctx, ws, owner, first.CheckID))
	detail, e := repo.CheckDetail(ctx, ws, f.reviewer.ID, first.CheckID)
	f.must(t, e)
	f.must(t, repo.ReviewCheck(ctx, ws, f.reviewer.ID, first.CheckID, detail.ReviewRevision, "verified", "Reviewed after source retest"))
	if v := fail(7); v.CheckID == first.CheckID || v.CheckStatus != "draft" {
		t.Fatal("verified review masked a new mismatch")
	}
	fail(7)
}
