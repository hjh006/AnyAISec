package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

func readContinuousEvidence(t *testing.T, f assessmentSourceFixture) ContinuousEvidence {
	t.Helper()
	ctx := t.Context()
	tx, err := f.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	report, err := continuousEvidence(ctx, tx, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestContinuousEvidencePublishedSourcesAndRetention(t *testing.T) {
	ctx := t.Context()
	f := assessmentSourceTestStore(t)
	if got := readContinuousEvidence(t, f); got.Status != "unpublished" || got.Items == nil {
		t.Fatalf("unexpected empty state: %+v", got)
	}
	cfg := aiTestConfig()
	app := cfg.Applications[0].ID
	digest := aisecurity.ConfigDigest(cfg)
	publish := func(f assessmentSourceFixture) {
		t.Helper()
		_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(
			workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at)
			VALUES($1,2,$2,$3,1,$4,$5,$3,now()-interval '2 days')`, f.ws.ID, aisecurity.DefaultConfig(), f.user.ID, cfg, digest)
		if err != nil {
			t.Fatal(err)
		}
	}
	publish(f)
	token := operationsTestDigest(f.ws.Slug)
	source, err := f.repo.CreateAISecurityRuntimeSource(ctx, f.ws.ID, f.user.ID, AISecurityRuntimeSourceInput{
		Name: "Source private label", ApplicationID: app, CatalogDigest: digest,
	}, token)
	if err != nil {
		t.Fatal(err)
	}
	if got := readContinuousEvidence(t, f); got.Status != "missing" || got.Required != 5 || got.Items[0].ActiveSources != 1 || got.Items[0].Reason != "no_activity" {
		t.Fatalf("empty source counted or draft substituted: %+v", got)
	}
	now := time.Now().UTC().Add(-time.Minute)
	sendWithMedia := func(n int, kind, result string, observed time.Time, mediaVersion string) int64 {
		t.Helper()
		r := aisecurity.Result{
			EventID: fmt.Sprintf("%032x", n), AttemptID: fmt.Sprintf("%032x", n+100),
			Stage: "completed", ObservedAt: observed, Kind: kind, Code: "allowed", Decision: "allow",
			RuntimeVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion,
			Execution: aisecurity.Execution{Attempted: true, Outcome: result, HTTPStatus: 200},
		}
		if mediaVersion != "" {
			r.MediaCount, r.MediaVersion = 1, mediaVersion
		}
		if result != "succeeded" {
			r.Decision, r.Code = "deny", "policy_denied"
		}
		if result == "not_attempted" {
			r.Stage, r.Execution = "decision", aisecurity.Execution{Outcome: result}
		}
		rc, err := f.repo.ReceiveSourceResult(ctx, token, aisecurity.ResultEnvelope{Version: 1, Result: r})
		if err != nil {
			t.Fatal(err)
		}
		return rc.ID
	}
	send := func(n int, kind, result string, observed time.Time) int64 {
		return sendWithMedia(n, kind, result, observed, "")
	}
	ws, actor := f.ws.ID, f.user.ID
	if _, err = f.repo.SetContinuousVerification(ctx, ws, actor, ContinuousVerificationPlan{Enabled: true, IntervalHours: 24}); err != nil {
		t.Fatal(err)
	}
	advance := func(want int) {
		t.Helper()
		if n, e := f.repo.RunDueContinuousVerifications(ctx, 1); e != nil || n != want {
			t.Fatalf("due=%d, expected %d: %v", n, want, e)
		}
	}
	read := func() ContinuousVerificationState {
		t.Helper()
		state, e := f.repo.ContinuousVerification(ctx, ws, actor)
		if e != nil {
			t.Fatal(e)
		}
		return state
	}
	advance(1)
	sendWithMedia(11, "model", "succeeded", now, aisecurity.LegacyMediaInspectionVersion)
	if got := readContinuousEvidence(t, f); got.Observed != 0 {
		t.Fatalf("legacy media receipt counted as current: %+v", got)
	}
	send(1, "model", "succeeded", now.Add(-25*time.Hour))
	send(2, "model", "failed", now)
	send(3, "tool", "unknown", now.Add(-25*time.Hour))
	if read().ReceiptDueAt != nil {
		t.Fatal("failed, expired or incompatible receipt triggered a recheck")
	}
	send(4, "tool", "succeeded", now)
	pending := read()
	if pending.ReceiptDueAt == nil {
		t.Fatal("new matching evidence did not request recheck")
	}
	send(4, "tool", "succeeded", now)
	if again := read(); again.ReceiptDueAt == nil || !again.ReceiptDueAt.Equal(*pending.ReceiptDueAt) {
		t.Fatal("replay changed due slot")
	}
	_, err = f.pool.Exec(ctx, `UPDATE plume.structured_results SET observed_at=now()-interval '8 days' WHERE workspace_id=$1 AND event_id=$2`, f.ws.ID, fmt.Sprintf("%032x", 4))
	if err != nil {
		t.Fatal(err)
	}
	if got := readContinuousEvidence(t, f); got.Status != "missing" || got.Unknown != 0 || got.Observed != 0 {
		t.Fatalf("stale, failed or expired receipts counted: %+v", got)
	}
	ids := []int64{
		sendWithMedia(5, "model", "succeeded", now, aisecurity.MediaInspectionVersion), send(6, "rag", "succeeded", now), send(7, "tool", "succeeded", now),
		send(8, "model", "not_attempted", now), send(9, "model", "blocked_output", now),
	}
	advance(1)
	if active := read(); active.ReceiptDueAt != nil || active.Runs[0].Trigger != "retest" || active.Runs[0].Evidence.Observed != 5 {
		t.Fatal("worker did not incorporate all matching evidence")
	}
	send(7, "tool", "succeeded", now)
	if read().ReceiptDueAt != nil {
		t.Fatal("ordinary receipt for a covered check queued an extra run")
	}
	got := readContinuousEvidence(t, f)
	if got.Status != "covered" || got.Observed != 5 || got.Covered != 1 || got.PublishedRevision != 1 || got.CatalogDigest != digest {
		t.Fatalf("expected live published application scope: %+v", got)
	}
	key, err := loadFlowResultKey(ctx, f.pool, f.ws.ID)
	if err != nil || !key.valid("ai-decision-app", got.Items[0].ApplicationRef) {
		t.Fatal("invalid workspace application reference", err)
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), app) || strings.Contains(string(data), source.Name) || strings.Contains(string(data), "attemptId") {
		t.Fatalf("stored report contains source details: %s %v", data, err)
	}
	for i, c := range got.Items[0].Checks {
		if c.ReceiptID != ids[i] {
			t.Fatalf("wrong receipt for %s: %+v", c.Kind, c)
		}
		v, err := f.repo.AISecurityRuntimeInvestigation(ctx, f.ws.ID, f.user.ID, c.ReceiptID, "", "")
		if err != nil || v.ReceiptID != ids[i] {
			t.Fatalf("receipt did not open: %v", err)
		}
	}
	other := assessmentSourceTestStore(t)
	publish(other)
	if foreign := readContinuousEvidence(t, other); foreign.Status != "missing" || foreign.Items[0].ApplicationRef == got.Items[0].ApplicationRef {
		t.Fatalf("cross-workspace scope: %+v", foreign)
	}
	send(12, "tool", "succeeded", now.Add(-time.Second))
	if read().ReceiptDueAt != nil {
		t.Fatal("covered tool queued a recheck")
	}
	unresolved := send(10, "tool", "unknown", now)
	if queued := read(); queued.ReceiptDueAt == nil || !queued.ReceiptDueAt.After(time.Now()) {
		t.Fatal("unknown outcome did not respect coalescing interval")
	}
	advance(0)
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_verification_plans SET receipt_due_at=now() WHERE workspace_id=$1`, ws); err != nil {
		t.Fatal(err)
	}
	advance(1)
	if got := read().Runs[0]; got.Evidence.Unknown != 1 || got.Retest == nil || got.Retest.Open == 0 {
		t.Fatal("worker missed unknown outcome")
	}
	if got = readContinuousEvidence(t, f); got.Status != "partial" || got.Unknown != 1 || got.Observed != 5 {
		t.Fatalf("unknown outcome hidden: %+v", got)
	}
	review := reviewVerification(VerificationRun{Evidence: got}, AgentBehaviorReport{}, AIRiskGraph{})
	if !slices.ContainsFunc(review.Recommendations, func(v VerificationRecommendation) bool {
		return v.Role == "evidence" && v.ReceiptID == unresolved && v.GatewayReceiptID == 0
	}) {
		t.Fatal("missing independent runtime receipt reference")
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET published_revision=2,published_at=now() WHERE workspace_id=$1`, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	if got = readContinuousEvidence(t, f); got.Status != "missing" || got.Unknown != 0 || got.Observed != 0 {
		t.Fatalf("old receipt reused after publication: %+v", got)
	}
	next := cfg
	next.Applications[0].Name = "updated"
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET published_configuration=$2,published_digest=$3 WHERE workspace_id=$1`, ws, next, aisecurity.ConfigDigest(next)); err != nil {
		t.Fatal(err)
	}
	if r := readContinuousEvidence(t, f); r.Items[0].Reason != "version_changed" {
		t.Fatalf("version boundary: %s", r.Items[0].Reason)
	}
	send(13, "tool", "unknown", time.Now().UTC())
	if read().ReceiptDueAt != nil {
		t.Fatal("inactive source triggered recheck")
	}
	if err = f.repo.RevokeAISecurityRuntimeSource(ctx, f.ws.ID, f.user.ID, source.ID); err != nil {
		t.Fatal(err)
	}
	if got = readContinuousEvidence(t, f); got.Items[0].ActiveSources != 0 || got.Items[0].Reason != "revoked" {
		t.Fatalf("revoked source remained active: %+v", got)
	}
}

func TestContinuousEvidenceRejectsConflictsAndProfileGaps(t *testing.T) {
	done := runtimeChainFixture("completed", 1)
	denied := runtimeChainFixture("decision", 2)
	denied.Record.Decision.Outcome = "deny"
	legacy := done
	legacy.Record.RuntimeProtocolVersion = ""
	future := done
	future.Record.ObservedAt = done.Record.ObservedAt.Add(time.Hour)
	now := done.Record.ObservedAt.Add(time.Minute)
	for i, batch := range [][]AISecurityRuntimeEvent{{done, denied}, {legacy}, {future}} {
		item := ContinuousApplication{Checks: []ContinuousEvidenceCheck{{Kind: "model"}, {Kind: "denial"}}}
		item.observe(batch, now.Add(-24*time.Hour), now)
		if item.Checks[0].ReceiptID != 0 || item.Checks[1].ReceiptID != 0 || (item.Conflicts == 1) != (i == 0) || (item.reviewReceiptID > 0) != (i == 0) {
			t.Fatalf("ambiguous or incompatible evidence: %+v", item)
		}
	}
}

func TestContinuousEvidenceBoundedSources(t *testing.T) {
	f, source, _, digest := runtimeOperationsFixture(t)
	ctx := t.Context()
	// Keep one more receipt than the sample budget. Neither a full sample
	// nor a result from a second, idle source makes coverage exhaustive.
	record := runtimeChainFixture("decision", 1).Record
	record.Decision.ApplicationID, record.Decision.CatalogDigest = source.ApplicationID, digest
	record.Decision.Outcome, record.ObservedAt = "deny", f.dbNow(t)
	_, err := f.pool.Exec(ctx, `
		INSERT INTO plume.ai_security_runtime_events(source_id,event_id,payload_digest,record)
		SELECT $1,md5(n::text),$2,$3::jsonb || jsonb_build_object('eventId',md5(n::text),'attemptId',md5(n::text))
		FROM generate_series(1,$4::integer) n`, source.ID, digest, record, continuousReceiptLimit+1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.CreateAISecurityRuntimeSource(ctx, f.ws.ID, f.user.ID, source.AISecurityRuntimeSourceInput, operationsTestDigest(f.ws.Slug)); err != nil {
		t.Fatal(err)
	}
	got := readContinuousEvidence(t, f)
	if !got.Truncated || got.Status != "partial" || got.Observed != 1 || got.Items[0].ActiveSources != 2 {
		t.Fatalf("source limit or grouping incorrect: %+v", got)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.memberships SET role='viewer' WHERE workspace_id=$1 AND user_id=$2`, f.ws.ID, f.user.ID); err != nil {
		t.Fatal(err)
	}
	got = readContinuousEvidence(t, f)
	if got.Truncated || got.Status != "missing" || got.Observed != 0 || got.Items[0].ActiveSources != 0 {
		t.Fatalf("accepted evidence from former owner: %+v", got)
	}
}

func TestContinuousEvidenceApplicabilityAndSummaryLimit(t *testing.T) {
	cfg := aiTestConfig()
	cfg.Documents[0].Enabled = false
	cfg.Tools[0].AllowedApplicationIDs = nil
	if got := continuousChecks(cfg, cfg.Applications[0]); !slices.Equal(got, []ContinuousEvidenceCheck{{Kind: "model"}, {Kind: "denial"}, {Kind: "held"}}) {
		t.Fatalf("unavailable resources required: %+v", got)
	}
	var report ContinuousEvidence
	for i := 0; i < continuousDetailLimit+1; i++ {
		report.Items = append(report.Items, ContinuousApplication{Checks: []ContinuousEvidenceCheck{{Kind: "denial", ReceiptID: int64(i + 1)}}})
	}
	report.summarize()
	if !report.Truncated || report.Status == "covered" || len(report.Items) != continuousDetailLimit || report.Observed != continuousDetailLimit+1 {
		t.Fatalf("detail limit hid incomplete scope: %+v", report)
	}
}
