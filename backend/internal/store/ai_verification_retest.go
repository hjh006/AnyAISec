package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// Bound the persisted report even under noisy runtime sources. Current
// execution anomalies take precedence over ordinary missing checkpoints.
const verificationRetestLimit = 320

type VerificationRetest struct {
	Open      int                      `json:"open"`
	Recovered int                      `json:"recovered"`
	Truncated bool                     `json:"truncated"`
	Items     []VerificationRetestItem `json:"items"`
}

type VerificationRetestItem struct {
	ReceiptUnavailable bool       `json:"receiptUnavailable,omitempty"`
	OriginRunID        int64      `json:"originRunId,omitempty"`  // omitted on first observation
	OriginStatus       string     `json:"originStatus,omitempty"` // response-only when a full report rotated out
	FirstSeen          *time.Time `json:"firstSeen,omitempty"`
	Kind               string     `json:"kind"`
	Key                string     `json:"key"`
	ApplicationRef     string     `json:"applicationRef,omitempty"`
	ScopeRef           string     `json:"scopeRef,omitempty"`
	Status             string     `json:"status"`
	ReceiptID          int64      `json:"receiptId,omitempty"`
}

func (i VerificationRetestItem) target() [4]string {
	return [4]string{i.Kind, i.Key, i.ApplicationRef, i.ScopeRef}
}

// The baseline is catalog-wide: a new application or model could satisfy
// the same probe after the original resources were removed. Bind findings
// to the enabled inventory, leaving policy and ACL edits free to remediate.
// No catalog identifier or customer label is retained in the report.
func verificationScope(key flowResultKey, cfg aisecurity.Config) string {
	var ids []string
	for _, a := range cfg.Applications {
		if a.Enabled {
			ids = append(ids, "app:"+a.ID)
		}
	}
	for _, p := range cfg.Principals {
		if p.Enabled {
			ids = append(ids, "principal:"+p.ID)
		}
	}
	for _, d := range cfg.Documents {
		if d.Enabled {
			ids = append(ids, "rag:"+d.ID)
		}
	}
	for _, m := range cfg.Models {
		if m.Enabled {
			ids = append(ids, "model:"+m.ID)
		}
	}
	for _, t := range cfg.Tools {
		if t.Enabled {
			ids = append(ids, "tool:"+t.ID)
		}
	}
	slices.Sort(ids)
	return key.ref("ai-retest-scope", assessmentDigest(ids))
}

// Called in the draft/publication transaction, after its compare-and-swap.
// Lock first, then read history so a just-finished worker's findings are
// visible. Touch an already queued row too: a worker with an older snapshot
// must retry rather than consume the request against an obsolete draft.
func queueVerificationRetest(ctx context.Context, tx pgx.Tx, ws int64) error {
	var id int64
	err := tx.QueryRow(ctx, `SELECT id FROM plume.ai_verification_plans
		WHERE workspace_id=$1 AND next_run_at IS NOT NULL FOR UPDATE`, ws).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	history, err := verificationHistory(ctx, tx, ws, 1)
	if err != nil || len(history) == 0 {
		return err
	}
	last := history[0]
	if (last.Retest != nil && last.Retest.Open == 0) || (last.Retest == nil && len(verificationFindings(last)) == 0) {
		return nil
	}
	_, err = tx.Exec(ctx, `UPDATE plume.ai_verification_plans
		SET retest_requested_at=COALESCE(retest_requested_at,clock_timestamp())
		WHERE workspace_id=$1 AND id=$2`, ws, id)
	return err
}

func verificationFindings(run VerificationRun) []VerificationRetestItem {
	var items []VerificationRetestItem
	for _, c := range run.Cases {
		if c.Status == "failed" {
			items = append(items, VerificationRetestItem{Kind: "probe", Key: c.Probe, Status: "pending"})
		}
	}
	hasFailures := len(items) != 0
	for _, gap := range run.CoverageGaps {
		// Failed probes also generate one coverage gap each. Keep the precise
		// probe target rather than counting the same failure twice.
		if probe, ok := strings.CutPrefix(gap, "missing_or_failed_probe:"); ok {
			if !slices.ContainsFunc(items, func(i VerificationRetestItem) bool { return i.Kind == "probe" && i.Key == probe }) {
				items = append(items, VerificationRetestItem{Kind: "probe", Key: probe, Status: "pending"})
			}
		} else if gap != "current_configuration_diagnostics_failed" || !hasFailures {
			items = append(items, VerificationRetestItem{Kind: "coverage", Key: gap, Status: "pending"})
		}
	}
	if run.Pack != nil {
		for _, c := range run.Pack.Cases {
			if c.Status == "failed" {
				items = append(items, VerificationRetestItem{Kind: "pack", Key: c.Key, Status: "pending"})
			}
		}
	}
	for _, app := range run.Evidence.Items {
		items = append(items, app.reviews...)
		// Older reports recorded counts but did not capture the attempt.
		// Such a gap requires human review and can never prove recovery.
		if len(app.reviews) == 0 {
			for _, c := range []struct {
				kind string
				n    int
			}{{"unknown", app.Unknown}, {"conflict", app.Conflicts}} {
				if c.n > 0 {
					items = append(items, VerificationRetestItem{Kind: "execution", Key: c.kind, ApplicationRef: app.ApplicationRef, ReceiptID: app.reviewReceiptID, Status: "pending"})
				}
			}
		}
	}
	for _, app := range run.Evidence.Items {
		for _, check := range app.Checks {
			if check.ReceiptID == 0 {
				items = append(items, VerificationRetestItem{Kind: "runtime", ApplicationRef: app.ApplicationRef, Key: check.Kind, Status: "pending"})
			}
		}
	}
	return items
}

type verificationOrigin struct {
	createdAt  time.Time
	comparable bool
	revision   int64
}

// Fetch only the metadata needed to prove the original run is in the same
// workspace and still inside its retention period. Never extend an expired
// finding by perpetually copying it from the previous report.
func verificationOrigins(ctx context.Context, tx pgx.Tx, ws int64, run *VerificationRun, ids []int64) (map[int64]verificationOrigin, error) {
	rows, err := tx.Query(ctx, `SELECT o.run_id,o.first_seen,o.configuration_revision,
        o.baseline_digest=$2 AND o.engine_version=$3 AND o.inspection_version=$4
        FROM plume.ai_verification_origins o JOIN plume.workspaces w ON w.id=o.workspace_id
        WHERE o.workspace_id=$1 AND o.first_seen>now()-w.result_retention_days*interval '24 hours'
        AND o.run_id=ANY($5::bigint[])`, ws, run.BaselineDigest, run.EngineVersion, run.InspectionVersion, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]verificationOrigin{}
	for rows.Next() {
		var id int64
		var origin verificationOrigin
		if err = rows.Scan(&id, &origin.createdAt, &origin.revision, &origin.comparable); err != nil {
			return nil, err
		}
		out[id] = origin
	}
	return out, rows.Err()
}

// continuousEvidence already checked scope, profile, active source and
// publication window. Additionally require both clocks to follow the first
// finding. Re-uploading a historical observation cannot close a gap.
func verificationReceiptTimes(ctx context.Context, tx pgx.Tx, ws int64, evidence ContinuousEvidence) (map[int64]time.Time, error) {
	var ids []int64
	for _, app := range evidence.Items {
		for _, c := range app.Checks {
			if c.ReceiptID != 0 {
				ids = append(ids, c.ReceiptID)
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT e.id,e.received_at,e.record->>'observedAt'
		FROM plume.retained_ai_runtime_events e JOIN plume.ai_security_runtime_sources s ON s.id=e.source_id
		WHERE s.workspace_id=$1 AND e.id=ANY($2) AND s.catalog_digest=$3 AND s.revoked_at IS NULL`, ws, ids, evidence.CatalogDigest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]time.Time, len(ids))
	for rows.Next() {
		var id int64
		var received time.Time
		var value string
		if err = rows.Scan(&id, &received, &value); err != nil {
			return nil, err
		}
		if observed, e := time.Parse(time.RFC3339Nano, value); e == nil {
			if received.Before(observed) {
				observed = received
			}
			out[id] = observed
		}
	}
	return out, rows.Err()
}

// Publishing a changed draft is necessary but not sufficient. The original
// check must actually run and pass. Removing its scope or turning off a
// requirement is never a passing retest.
func policyRetest(item VerificationRetestItem, origin verificationOrigin, run *VerificationRun, draft AISecurityConfiguration, published bool) string {
	if !origin.comparable || run.Status == "unconfigured" {
		return "unverified"
	}
	if item.Kind == "pack" {
		if run.Pack == nil {
			return "unverified"
		}
		idx := slices.IndexFunc(run.Pack.Cases, func(c VerificationPackCase) bool { return c.Key == item.Key })
		if idx < 0 {
			return "unverified"
		}
		if v := run.Pack.Cases[idx].Status; v != "passed" {
			return v
		}
	} else if item.Kind == "probe" {
		i := slices.IndexFunc(run.Cases, func(c VerificationCase) bool { return c.Probe == item.Key })
		if i < 0 {
			return "unverified"
		}
		switch run.Cases[i].Status {
		case "failed", "not_applicable":
			return run.Cases[i].Status
		case "passed":
		default:
			return "unverified"
		}
	} else {
		if slices.Contains(run.CoverageGaps, item.Key) {
			return "failed"
		}
		switch item.Key {
		case "destination_privacy_evidence_required":
			c := draft.Configuration
			if !c.Policy.RequireZeroRetentionNoTraining ||
				!slices.ContainsFunc(c.Models, func(m aisecurity.Model) bool { return m.Enabled }) &&
					!slices.ContainsFunc(c.Tools, func(t aisecurity.Tool) bool { return t.Enabled }) {
				return "not_applicable"
			}
			if !aisecurity.DestinationPublicationAllowed(c, run.CreatedAt) {
				return "failed"
			}
		case "current_configuration_diagnostics_failed":
			if !slices.ContainsFunc(run.Cases, func(c VerificationCase) bool {
				return strings.HasSuffix(c.Probe, ".scope") && c.Status == "passed"
			}) {
				return "not_applicable"
			}
		default:
			return "unverified"
		}
	}
	if !published || run.Status != "passed" || run.ConfigurationRevision <= origin.revision {
		return "unverified"
	}
	return "recovered"
}

func runtimeRetest(item VerificationRetestItem, origin verificationOrigin, evidence ContinuousEvidence, times map[int64]time.Time, published bool) (string, int64) {
	if !published || evidence.Truncated {
		return "unverified", 0
	}
	for _, app := range evidence.Items {
		if app.ApplicationRef != item.ApplicationRef {
			continue
		}
		for _, check := range app.Checks {
			if check.Kind != item.Key {
				continue
			}
			if check.ReceiptID > 0 && app.ActiveSources > 0 && app.Unknown == 0 && app.Conflicts == 0 &&
				times[check.ReceiptID].After(origin.createdAt) {
				return "recovered", check.ReceiptID
			}
			return "unverified", 0
		}
	}
	return "not_applicable", 0
}

func trackVerificationRetest(ctx context.Context, tx pgx.Tx, ws int64, run *VerificationRun, history []VerificationRun, draft AISecurityConfiguration) error {
	current := verificationFindings(*run)
	var carry []VerificationRetestItem
	if len(history) > 0 {
		last := history[0]
		var issues []VerificationRetestItem
		if last.Retest != nil {
			issues = last.Retest.Items
		} else {
			issues = verificationFindings(last) // pre-migration reports
		}
		for _, item := range issues {
			if item.Status == "recovered" {
				continue
			}
			if item.OriginRunID == 0 {
				item.OriginRunID = last.ID
			}
			carry = append(carry, item)
		}
	}
	if err := excludeReviewedExecutions(ctx, tx, ws, &current, &carry); err != nil {
		return err
	}
	if len(current) == 0 && len(carry) == 0 {
		return nil
	}
	report := &VerificationRetest{Items: []VerificationRetestItem{}}
	run.Retest = report
	var scope string
	isPolicy := func(i VerificationRetestItem) bool {
		return i.Kind == "probe" || i.Kind == "coverage" || i.Kind == "pack"
	}
	if slices.ContainsFunc(current, isPolicy) || slices.ContainsFunc(carry, isPolicy) {
		key, err := loadFlowResultKey(ctx, tx, ws)
		if err != nil {
			return err
		}
		scope = verificationScope(key, draft.Configuration)
		for i := range current {
			if isPolicy(current[i]) {
				current[i].ScopeRef = scope
			}
		}
	}
	if len(carry) > 0 {
		ids := make([]int64, len(carry))
		for i := range carry {
			ids[i] = carry[i].OriginRunID
		}
		origins, err := verificationOrigins(ctx, tx, ws, run, ids)
		if err != nil {
			return err
		}
		var times map[int64]time.Time
		if slices.ContainsFunc(carry, func(i VerificationRetestItem) bool { return i.Kind == "runtime" }) {
			times, err = verificationReceiptTimes(ctx, tx, ws, run.Evidence)
			if err != nil {
				return err
			}
		}
		published := draft.Revision > 0 && draft.Revision == draft.PublishedRevision &&
			run.ConfigurationRevision == draft.Revision && run.Evidence.PublishedRevision == draft.PublishedRevision &&
			run.Evidence.CatalogDigest == aisecurity.ConfigDigest(draft.Configuration)
		for i := range carry {
			item := &carry[i]
			origin, ok := origins[item.OriginRunID]
			if !ok {
				item.Status = ""
				report.Truncated = true
				continue
			}
			if item.Kind == "execution" {
				item.Status = "unverified"
				continue
			}
			item.ReceiptID = 0
			if item.Kind == "runtime" {
				item.Status, item.ReceiptID = runtimeRetest(*item, origin, run.Evidence, times, published)
			} else {
				item.Status = policyRetest(*item, origin, run, draft, published)
				if item.ScopeRef != scope && item.Status != "not_applicable" {
					item.Status = "unverified"
				}
			}
		}
	}
	// Prioritize current findings over old, removed scopes. Keep their
	// original run numbers across retries, and never count one target twice.
	positions := make(map[[4]string]int)
	for _, item := range append(current, carry...) {
		if item.Status == "" {
			continue
		}
		if index, exists := positions[item.target()]; exists {
			if item.Kind == "execution" {
				item.ReceiptID = max(item.ReceiptID, report.Items[index].ReceiptID)
			}
			report.Items[index] = item
			continue
		}
		if len(report.Items) >= verificationRetestLimit {
			if item.Kind != "runtime" && item.OriginRunID == 0 {
				run.overflow = append(run.overflow, item)
			}
			report.Truncated = true
			continue
		}
		positions[item.target()] = len(report.Items)
		report.Items = append(report.Items, item)
	}
	for _, item := range report.Items {
		if item.Status == "recovered" {
			report.Recovered++
		} else {
			report.Open++
		}
	}
	return nil
}

// Mark links using the same snapshot as the returned history. Never expose
// expired origin metadata simply because a newer report references it.
func annotateOriginAvailability(ctx context.Context, tx pgx.Tx, ws int64, runs []VerificationRun) error {
	live := map[int64]bool{}
	for _, r := range runs {
		live[r.ID] = true
	}
	var missing []*VerificationRetestItem
	var ids []int64
	for _, r := range runs {
		if r.Retest == nil {
			continue
		}
		for i := range r.Retest.Items {
			item := &r.Retest.Items[i]
			if item.OriginRunID > 0 && !live[item.OriginRunID] {
				missing = append(missing, item)
				ids = append(ids, item.OriginRunID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	facts, err := verificationOrigins(ctx, tx, ws, &runs[0], ids)
	if err != nil {
		return err
	}
	for _, i := range missing {
		if f, ok := facts[i.OriginRunID]; ok {
			i.OriginStatus = "summary"
			i.FirstSeen = &f.createdAt
		} else {
			i.OriginRunID = 0
			i.OriginStatus = "expired"
		}
	}
	return nil
}

// The sender cannot execute any tool or override a receipt using this signal.
// The ordinary worker re-reads all eligible evidence, under a new snapshot.
// Ignore retries before this call, bound the intake scan by the source attempt
// index and avoid loading the previous report when coverage was complete.
func queueReceiptRecheck(ctx context.Context, tx pgx.Tx, ws, source, id int64, appRef, catalog string, r aisecurity.Result) error {
	a := r.Audit()
	a.Decision.MediaInspectionVersion = r.MediaVersion
	if aiRuntimeCompatibility(a) != "supported_profile" {
		return nil
	}
	kind := ""
	unknown := r.Stage == "completed" && r.Execution.Attempted && r.Execution.Outcome == "unknown"
	switch {
	case r.Stage == "decision" && r.Decision == "deny":
		kind = "denial"
	case r.Stage == "completed" && r.Execution.Outcome == "blocked_output" && !r.Execution.OutputReleased:
		kind = "held"
	case r.Stage == "completed" && r.Execution.Outcome == "succeeded":
		kind = r.Kind
	}
	_, err := tx.Exec(ctx, `UPDATE plume.ai_verification_plans p SET
 receipt_due_at=GREATEST(clock_timestamp(),p.receipt_last_run_at+interval '5 minutes')
 FROM plume.ai_security_configurations c
 WHERE p.workspace_id=$1 AND c.workspace_id=p.workspace_id AND c.published_revision>0 AND c.published_digest=$2
 AND p.next_run_at IS NOT NULL AND p.receipt_due_at IS NULL AND p.retest_requested_at IS NULL
 AND $3::timestamptz BETWEEN GREATEST(c.published_at,now()-interval '24 hours') AND clock_timestamp()
 AND ($4::bool OR
  (p.missing_evidence AND $6<>'' AND EXISTS (
   SELECT 1 FROM (SELECT v.report->'evidence' AS e FROM plume.ai_verification_runs v
      JOIN plume.workspaces w ON w.id=v.workspace_id
      WHERE v.workspace_id=$1 AND v.created_at>now()-w.result_retention_days*interval '24 hours'
      ORDER BY v.id DESC LIMIT 1) r,
      jsonb_array_elements(r.e->'items') AS item, jsonb_array_elements(item->'checks') AS ck
   WHERE r.e->>'catalogDigest'=$2 AND r.e->>'publishedRevision'=c.published_revision::text
      AND item->>'applicationRef'=$5 AND ck->>'kind'=$6 AND NOT (ck ? 'receiptId')))
  OR ($7<>'' AND EXISTS(
    SELECT 1 FROM plume.structured_results s
    WHERE s.workspace_id=$1 AND s.source_id=$8 AND s.result ? 'attemptId' AND NOT s.historical_source_replay
     AND s.result->>'attemptId'=$7 AND s.id<>$9 AND s.observed_at>=GREATEST(c.published_at,now()-interval '24 hours')
     AND (s.result->>'stage'=$10 OR s.result->>'kind'<>$11 OR s.result->>'decision'<>$12
          OR (s.observed_at>$3 AND $10='completed') OR (s.observed_at<$3 AND $10='decision'))
  )))`, ws, catalog, r.ObservedAt, unknown, appRef, kind, r.AttemptID, source, id, r.Stage, r.Kind, r.Decision)
	return err
}
