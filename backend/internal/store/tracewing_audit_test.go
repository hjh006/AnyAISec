package store

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidranalysis"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

func tracewingAuditFixture(t *testing.T, f assessmentSourceFixture) ([]aidranalysis.Event, []aidranalysis.Finding) {
	t.Helper()
	ctx := t.Context()
	tx, err := f.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var at time.Time
	if err = tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&at); err != nil {
		t.Fatal(err)
	}
	events, findings, err := tracewingAudit(ctx, tx, f.ws.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range findings {
		if report := aidranalysis.InvestigateOffline(finding, events); len(report.Steps) < 5 || !strings.Contains(report.Steps[0].Summary, "检查版本") {
			t.Fatalf("not independently reviewable: %s", finding.Rule)
		}
	}
	return events, findings
}

func tracewingControl(t *testing.T, events []aidranalysis.Event, check, want string) aidranalysis.Event {
	t.Helper()
	for _, e := range events {
		if e.Control != check {
			continue
		}
		if e.Kind != want || e.Source != "control" || !strings.HasPrefix(e.ID, "control:") || len(e.EntityRef) != 64 {
			t.Fatalf("%s wanted %s, got %+v", check, want, e)
		}
		return e
	}
	t.Fatalf("missing %s", check)
	return aidranalysis.Event{}
}

func TestTracewingAuditNoCollectorsAndPublishedAuthority(t *testing.T) {
	ctx := t.Context()
	f := assessmentSourceTestStore(t)
	empty, issues := tracewingAuditFixture(t, f)
	start := tracewingControl(t, empty, "catalog_unpublished", "catalog_unpublished")
	if len(issues) != 1 || issues[0].Rule != "catalog_unpublished" {
		t.Fatalf("missing independent investigation: %+v", issues)
	}
	again, repeat := tracewingAuditFixture(t, f)
	if !reflect.DeepEqual(empty, again) || !reflect.DeepEqual(issues, repeat) {
		t.Fatal("refresh changed evidence")
	}
	other := assessmentSourceTestStore(t)
	isolated, _ := tracewingAuditFixture(t, other)
	if isolated[0].EntityRef == start.EntityRef || isolated[0].ID == start.ID {
		t.Fatal("workspace key not applied")
	}

	cfg := aiTestConfig()
	draft := aiTestConfig()
	draft.Policy.BlockedInputPatterns = []string{"configuration gate synthetic"}
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(
		workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at)
		VALUES($1,2,$2,$3,1,$4,$5,$3,now()-interval '1 day')`, f.ws.ID, draft, f.user.ID, cfg, aisecurity.ConfigDigest(cfg)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_settings(workspace_id,revision,configuration)
		VALUES($1,1,$2)`, f.ws.ID, GatewayConfig{Enabled: true, CatalogDigest: strings.Repeat("0", 64)}); err != nil {
		t.Fatal(err)
	}
	events, findings := tracewingAuditFixture(t, f)
	if len(findings) != 3 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
	if tracewingControl(t, events, "catalog_unpublished", "control_verified").EntityRef != start.EntityRef {
		t.Fatal("first publication did not verify same control")
	}
	draftEvent := tracewingControl(t, events, "draft_pending", "draft_pending")
	drift := tracewingControl(t, events, "gateway_drift", "gateway_drift")
	policy := tracewingControl(t, events, "policy_failed", "control_verified")
	for _, check := range []string{"identity_gap", "tool_gap", "knowledge_gap", "model_gap"} {
		if e := tracewingControl(t, events, check, "control_verified"); !strings.HasPrefix(e.ApplicationRef, "~") {
			t.Errorf("missing application ref %s", check)
		}
	}
	tracewingControl(t, events, "receipt_gap", "receipt_gap")
	data, _ := json.Marshal([]any{events, findings})
	for _, secret := range []string{"branch-user", "enterprise-app", "approved-tool", "approved-document", "crm-approved", "configuration gate synthetic", aisecurity.ConfigDigest(cfg)} {
		if strings.Contains(string(data), secret) {
			t.Fatal("local evidence exposed a catalog identifier")
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET published_revision=revision,
		published_configuration=configuration,published_digest=$2,published_at=now() WHERE workspace_id=$1`, f.ws.ID, aisecurity.ConfigDigest(draft)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE plume.ai_gateway_settings SET revision=2,configuration=$2 WHERE workspace_id=$1`, f.ws.ID, GatewayConfig{Enabled: true, CatalogDigest: aisecurity.ConfigDigest(draft)}); err != nil {
		t.Fatal(err)
	}
	current, _ := tracewingAuditFixture(t, f)
	if failed := tracewingControl(t, current, "policy_failed", "policy_failed"); failed.EntityRef != policy.EntityRef || failed.ID == policy.ID {
		t.Fatal("policy evidence not bound to revision")
	}
	if tracewingControl(t, current, "draft_pending", "control_verified").EntityRef != draftEvent.EntityRef || tracewingControl(t, current, "gateway_drift", "control_verified").EntityRef != drift.EntityRef {
		t.Fatal("retest lost control identity")
	}
	if _, err := f.pool.Exec(ctx, `UPDATE plume.ai_gateway_settings SET configuration=$2 WHERE workspace_id=$1`, f.ws.ID, GatewayConfig{}); err != nil {
		t.Fatal(err)
	}
	inactive, _ := tracewingAuditFixture(t, f)
	if slices.ContainsFunc(inactive, func(e aidranalysis.Event) bool { return e.Control == "gateway_drift" }) {
		t.Fatal("inactive gateway falsely verified")
	}
}

func TestTracewingBindingsAndEvidenceGaps(t *testing.T) {
	now := time.Now().UTC()
	expires := now.Add(time.Hour)
	cfg := aiTestConfig()
	cfg.Policy.RequireAuthorizationLeases = true
	cfg.Principals[0].AuthorizationExpiresAt = &expires
	cfg.Documents[0].AuthorizationExpiresAt = &expires
	newChecks := func() tracewingChecks {
		return tracewingChecks{key: flowResultKey(strings.Repeat("k", 32)), revision: 1, published: now.Add(-time.Hour), digest: aisecurity.ConfigDigest(cfg)}
	}
	c := newChecks()
	receipts := ContinuousApplication{ApplicationRef: c.key.ref("ai-decision-app", cfg.Applications[0].ID), Reason: "covered", ActiveSources: 1,
		Checks: []ContinuousEvidenceCheck{{Kind: "model", ReceiptID: 1}, {Kind: "rag", ReceiptID: 2}, {Kind: "tool", ReceiptID: 3}, {Kind: "denial", ReceiptID: 4}, {Kind: "held", ReceiptID: 5}}}
	run := func(at time.Time, item ContinuousApplication, truncated bool) []aidranalysis.Event {
		c := newChecks()
		c.applications(cfg, at, ContinuousEvidence{Items: []ContinuousApplication{item}, Truncated: truncated})
		return c.events
	}
	events := run(now, receipts, false)
	if len(events) != 5 || len(aidranalysis.Analyze(events)) != 0 {
		t.Fatalf("initial control state %+v", events)
	}
	after := run(expires, receipts, false)
	for _, check := range []string{"identity_gap", "tool_gap", "knowledge_gap"} {
		before := tracewingControl(t, events, check, "control_verified")
		stale := tracewingControl(t, after, check, check)
		if stale.ID == before.ID || stale.EntityRef != before.EntityRef {
			t.Fatalf("incorrect expiry evidence: %s", check)
		}
	}
	cfg.Tools[0].AllowedApplicationIDs = nil
	cfg.Documents[0].AllowedPrincipalIDs = nil
	cfg.Models[0].Region = "other"
	missing := run(now, receipts, false)
	for _, check := range []string{"tool_gap", "knowledge_gap", "model_gap"} {
		tracewingControl(t, missing, check, check)
	}
	tracewingControl(t, missing, "identity_gap", "control_verified")
	tracewingControl(t, run(now, receipts, true), "receipt_gap", "receipt_gap")
	tracewingControl(t, run(now, ContinuousApplication{}, false), "receipt_gap", "receipt_gap")
	receipts.Unknown = 1
	conflict := tracewingControl(t, run(now, receipts, false), "receipt_gap", "receipt_conflict")
	if conflict.EntityRef != tracewingControl(t, events, "receipt_gap", "control_verified").EntityRef || conflict.Severity != "P1" {
		t.Fatal("unknown execution masked")
	}
	receipts.Unknown = 0
	receipts.Conflicts = 1
	tracewingControl(t, run(now, receipts, false), "receipt_gap", "receipt_conflict")
	receipts.Conflicts = 0
	receipts.Checks[1].ReceiptUnavailable = true
	tracewingControl(t, run(now, receipts, false), "receipt_gap", "receipt_gap")
	cfg.Applications[0].Enabled = false
	if len(run(now, receipts, false)) != 0 {
		t.Fatal("disabled application can claim a passing check")
	}
}

func TestTracewingAuditRetestStandalone(t *testing.T) {
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", "")
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "")
	ctx := t.Context()
	f := assessmentSourceTestStore(t)
	dashboard, err := f.repo.Tracewing(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || len(dashboard.Findings) != 1 || dashboard.Findings[0].Rule != "catalog_unpublished" {
		t.Fatalf("workspace without sources: %v %+v", err, dashboard.Findings)
	}
	c, err := f.repo.OpenTracewingCase(ctx, f.ws.ID, f.user.ID, 24, dashboard.Findings[0].Key)
	if err != nil || c.ID <= 0 || len(c.Events) != 1 || c.Events[0].Source != "control" {
		t.Fatalf("open without collector: %v %+v", err, c)
	}
	retest := func(want string) {
		t.Helper()
		c, err = f.repo.UpdateTracewingCase(ctx, f.ws.ID, f.user.ID, c.ID, c.Revision, "retest", "")
		if err != nil || c.Verification == nil || c.Verification.FollowUp != want || c.Verification.Sampled != 1 {
			t.Fatalf("want %s, got %+v (%v)", want, c.Verification, err)
		}
	}
	retest("still_present")
	cfg := aiTestConfig()
	if _, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(
		workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at)
		VALUES($1,1,$2,$3,1,$2,$4,$3,now())`, f.ws.ID, cfg, f.user.ID, aisecurity.ConfigDigest(cfg)); err != nil {
		t.Fatal(err)
	}
	retest("no_longer_detected")
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET revision=revision+1 WHERE workspace_id=$1`, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.UpdateTracewingCase(ctx, f.ws.ID, f.user.ID, c.ID, c.Revision, "close", "verified"); err != ErrEvidenceRequired {
		t.Fatalf("stale retest accepted: %v", err)
	}
	retest("no_longer_detected")
	c, err = f.repo.UpdateTracewingCase(ctx, f.ws.ID, f.user.ID, c.ID, c.Revision, "close", "verified")
	if err != nil || c.Resolution != "verified" || c.Status != "closed" {
		t.Fatalf("verified disposition: %v %+v", err, c.Verification)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET published_revision=revision,published_at=now() WHERE workspace_id=$1`, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	updated, err := f.repo.Tracewing(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || len(updated.Findings) != 1 || updated.Findings[0].Rule != "receipt_gap" {
		t.Fatalf("missing independent receipt gap after publication: %v %+v", err, updated.Findings)
	}
	c, err = f.repo.OpenTracewingCase(ctx, f.ws.ID, f.user.ID, 24, updated.Findings[0].Key)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Applications[0].Enabled = false
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET revision=3,published_revision=3,
		configuration=$2,published_configuration=$2,published_digest=$3,published_at=now() WHERE workspace_id=$1`, f.ws.ID, cfg, aisecurity.ConfigDigest(cfg)); err != nil {
		t.Fatal(err)
	}
	c, err = f.repo.UpdateTracewingCase(ctx, f.ws.ID, f.user.ID, c.ID, c.Revision, "retest", "")
	if err != nil || c.Verification == nil || c.Verification.FollowUp != "insufficient" || c.Verification.Sampled != 0 {
		t.Fatalf("removed application counted as remediation: %v %+v", err, c.Verification)
	}
}

func TestTracewingAuditPendingReceiptIdentity(t *testing.T) {
	published := time.Now().UTC().Add(-2 * time.Hour)
	check := func(item ContinuousApplication) (aidranalysis.Event, aidranalysis.Finding) {
		t.Helper()
		c := tracewingChecks{key: flowResultKey(strings.Repeat("k", 32)), revision: 1, published: published, digest: strings.Repeat("a", 64)}
		c.receipts("test-app", item, false)
		event := tracewingControl(t, c.events, "receipt_gap", "receipt_conflict")
		findings := aidranalysis.Analyze(c.events)
		if len(findings) != 1 || findings[0].Severity != "P1" {
			t.Fatalf("missing unresolved receipt: %+v", findings)
		}
		return event, findings[0]
	}
	for _, item := range []ContinuousApplication{
		{Unknown: 1, reviewReceiptID: 22},
		{Conflicts: 1, reviewReceiptID: 22},
	} {
		first, initial := check(item)
		later := published.Add(time.Hour)
		item.LastValidAt = &later
		item.ActiveSources = 1
		item.Checks = []ContinuousEvidenceCheck{{Kind: "model", ReceiptID: 23}, {Kind: "tool", ReceiptID: 24}}
		again, same := check(item)
		if first != again || initial.Key != same.Key {
			t.Fatal("ordinary coverage changed the pending investigation key")
		}
		item.reviewReceiptID = 25
		next, changed := check(item)
		if next.EntityRef != first.EntityRef || changed.Key == initial.Key {
			t.Fatal("different pending evidence was merged with the old investigation")
		}
	}
}
