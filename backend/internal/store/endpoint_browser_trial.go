package store

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// BrowserTrial is a manually imported, result-only local fixture report.
// It cannot create any runtime grant, deployed policy, or enforcement receipt.
type BrowserTrial struct {
	Protocol    string    `json:"protocol"`
	DeviceRef   string    `json:"deviceRef"`
	OS          string    `json:"os"`
	OSVersion   string    `json:"osVersion"`
	Browser     string    `json:"browser"`
	Build       string    `json:"build"`
	SuiteDigest string    `json:"suiteDigest"`
	CheckedAt   time.Time `json:"checkedAt"`
	Checks      []string  `json:"checks"`
}
type BrowserTrialInput struct {
	SourceID int64        `json:"sourceId"`
	Report   BrowserTrial `json:"report"`
}
type BrowserTrialRecord struct {
	ID           int64        `json:"id"`
	ActorID      int64        `json:"actorId"`
	Digest       string       `json:"digest"`
	Report       BrowserTrial `json:"report"`
	ReceivedAt   time.Time    `json:"receivedAt"`
	MatchesBuild bool         `json:"matchesBuild"`
}

// ManagedBrowserSuiteDigest binds new manual reports to the shipped runner,
// extension and fixtures. The digest alone is not a device attestation.
const ManagedBrowserSuiteDigest = "0f88bfcfabc60f9757d116462a18ef1c26a753a2bd764fe8d478fe73ccfeb9af"

var browserBuild = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){3}$`)
var trialChecks = []string{"sensitive_paste", "sensitive_submit", "sensitive_csv", "unsupported_pdf", "normal_submit", "changed_action", "unmanaged_page", "observe_delivery"}

func (b BrowserTrial) valid() bool {
	return b.Protocol == "managed-form-v1" && digestPattern.MatchString(b.DeviceRef) &&
		slices.Contains([]string{"darwin", "linux", "windows"}, b.OS) && endpointOSVersion.MatchString(b.OSVersion) &&
		slices.Contains([]string{"chrome", "edge", "chromium"}, b.Browser) && browserBuild.MatchString(b.Build) &&
		digestPattern.MatchString(b.SuiteDigest) && slices.Equal(b.Checks, trialChecks) && !b.CheckedAt.IsZero()
}

// MatchesRelease checks the local release profile independently of identity
// and freshness, which require registration and the controller's clock.
func (b BrowserTrial) MatchesRelease() bool {
	return b.valid() && b.SuiteDigest == ManagedBrowserSuiteDigest
}

func (b BrowserTrial) matches(d EndpointDevice) bool {
	return b.DeviceRef == d.DeviceRef && b.OS == d.OS && d.OSVersion == b.OSVersion
}

func (s *Store) RecordBrowserTrial(ctx context.Context, ws, actor int64, in BrowserTrialInput) (BrowserTrialRecord, bool, error) {
	var out BrowserTrialRecord
	b := in.Report
	b.CheckedAt = b.CheckedAt.UTC().Truncate(time.Microsecond)
	if in.SourceID < 1 || !b.valid() || b.CheckedAt.After(time.Now().Add(time.Minute)) || b.CheckedAt.Before(time.Now().Add(-24*time.Hour)) {
		return out, false, ErrInvalid
	}
	out.Report = b
	out.Digest = assessmentDigest(b)
	created := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, ws, actor, true)
		if err != nil {
			return err
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		if err = lockEndpointSource(ctx, tx, ws, in.SourceID, true); err != nil {
			return err
		}
		d, err := readEndpointDevice(ctx, tx, ws, in.SourceID)
		if err != nil {
			return err
		}
		if !d.Current || !b.matches(d) || !b.MatchesRelease() {
			return ErrConflict
		}
		out.MatchesBuild = true
		err = tx.QueryRow(ctx, `INSERT INTO plume.endpoint_browser_trials(workspace_id,source_id,actor_id,checked_at,digest,report)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id,actor_id,received_at`, ws, in.SourceID, actor, b.CheckedAt, out.Digest, b).Scan(&out.ID, &out.ActorID, &out.ReceivedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return tx.QueryRow(ctx, `SELECT id,actor_id,received_at FROM plume.endpoint_browser_trials WHERE workspace_id=$1 AND source_id=$2 AND digest=$3`, ws, in.SourceID, out.Digest).Scan(&out.ID, &out.ActorID, &out.ReceivedAt)
		}
		if err != nil {
			return err
		}
		created = true
		// Keep at most ten reports per browser and device. A new report may
		// arrive late, so do not silently return an already-pruned record.
		_, err = tx.Exec(ctx, `DELETE FROM plume.endpoint_browser_trials WHERE workspace_id=$1 AND source_id=$2 AND id IN (
 SELECT id FROM plume.endpoint_browser_trials WHERE workspace_id=$1 AND source_id=$2 AND report->>'browser'=$3 ORDER BY checked_at DESC,id DESC OFFSET 10)`, ws, in.SourceID, b.Browser)
		if err != nil {
			return err
		}
		var retained bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plume.endpoint_browser_trials WHERE workspace_id=$1 AND source_id=$2 AND id=$3)`, ws, in.SourceID, out.ID).Scan(&retained); err != nil {
			return err
		}
		if !retained {
			return ErrConflict
		}
		return nil
	})
	return out, created, err
}
func readBrowserTrials(ctx context.Context, tx pgx.Tx, ws int64, d EndpointDevice) ([]BrowserTrialRecord, error) {
	rows, err := tx.Query(ctx, `SELECT t.id,t.actor_id,t.digest,t.report,t.received_at FROM plume.endpoint_browser_trials t
 JOIN plume.workspaces w ON w.id=t.workspace_id WHERE t.workspace_id=$1 AND t.source_id=$2
 AND t.checked_at>now()-w.result_retention_days*interval '24 hours' ORDER BY t.checked_at DESC,t.id DESC LIMIT 30`, ws, d.SourceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BrowserTrialRecord, error) {
		var b BrowserTrialRecord
		if err := row.Scan(&b.ID, &b.ActorID, &b.Digest, &b.Report, &b.ReceivedAt); err != nil {
			return b, err
		}
		if !b.Report.valid() || b.Digest != assessmentDigest(b.Report) {
			return BrowserTrialRecord{}, ErrEvidenceRequired
		}
		b.MatchesBuild = b.Report.matches(d)
		return b, nil
	})
}
