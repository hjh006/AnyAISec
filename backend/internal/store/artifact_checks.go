package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const ArtifactCheckPath = "/api/v1/automation/artifacts/results"
const ArtifactReceiptHeader = "X-Scarlet-Artifact-Receipt"

// This is operational telemetry, not a signed admission or remediation result.
type ArtifactCheck struct {
	AssetID         int64      `json:"assetId"`
	Kind            string     `json:"artifactKind"`
	Method          string     `json:"method"`
	Status          string     `json:"status"`
	CheckedAt       time.Time  `json:"checkedAt"`
	ScannedAt       *time.Time `json:"scannedAt,omitempty"`
	Findings        int        `json:"findings"`
	IntervalSeconds int        `json:"intervalSeconds"`
}

func (a ArtifactCheck) Receipt() string {
	b, _ := json.Marshal(a)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (a ArtifactCheck) valid(now time.Time) bool {
	if a.Kind != "model_weights" && a.Kind != "dataset" || a.AssetID < 0 || a.IntervalSeconds < 30 || a.IntervalSeconds > 86400 ||
		a.CheckedAt.Before(now.Add(-5*time.Minute)) || a.CheckedAt.After(now.Add(time.Minute)) || a.CheckedAt.Nanosecond()%1000 != 0 ||
		a.Method != "local_sha256" && a.Method != "scanner_report" || a.Method == "local_sha256" && a.AssetID == 0 {
		return false
	}
	if a.Status == "error" {
		return a.ScannedAt == nil && a.Findings == 0
	}
	if a.ScannedAt == nil || a.ScannedAt.Nanosecond()%1000 != 0 {
		return false
	}
	if a.Method == "local_sha256" {
		return a.ScannedAt.Equal(a.CheckedAt) && (a.Status == "matched" && a.Findings == 0 || a.Status == "mismatch" && a.Findings == 1)
	}
	return !a.ScannedAt.Before(now.Add(-7*24*time.Hour)) && !a.ScannedAt.After(a.CheckedAt.Add(5*time.Minute)) &&
		(a.Status == "no_findings" && a.Findings == 0 || a.Status == "findings" && a.Findings > 0 && a.Findings <= 32)
}

// Each dedicated source is already serialized by operationsSourceActor.
// Never let a delayed report replace newer scan evidence, even across errors.
func (s *Store) ReceiveArtifactCheck(ctx context.Context, digest string, in ArtifactCheck) error {
	if !in.valid(time.Now()) {
		return ErrInvalid
	}
	receipt := in.Receipt()
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		src, ws, _, e := operationsSourceActor(ctx, tx, "security_events", digest)
		if e != nil {
			return e
		}
		if in.AssetID > 0 {
			var ok bool
			if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM plume.assets WHERE workspace_id=$1 AND id=$2)", ws, in.AssetID).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				return ErrAutomationUnauthorized
			}
		}
		var prev time.Time
		var scanned *time.Time
		var count *int
		var previousReceipt string
		e = tx.QueryRow(ctx, `SELECT checked_at,last_scan_at,last_findings,receipt FROM plume.artifact_checks
    WHERE source_id=$1 AND asset_id=$2 AND artifact_kind=$3 AND method=$4`, src.ID, in.AssetID, in.Kind, in.Method).Scan(&prev, &scanned, &count, &previousReceipt)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if previousReceipt == receipt {
			return nil
		}
		if !in.CheckedAt.After(prev) || scanned != nil && in.ScannedAt != nil &&
			(in.ScannedAt.Before(*scanned) || in.ScannedAt.Equal(*scanned) && *count != in.Findings) {
			return ErrConflict
		}
		if in.Status == "mismatch" {
			rule := sha256.Sum256([]byte("scarlet.local-integrity.v1"))
			event := SecurityEventInput{EventID: "ai-scan:" + receipt, AssetID: in.AssetID, ObservedAt: in.CheckedAt, Category: "config",
				Outcome: "observed", Rule: "ai-scan:" + in.Kind + ":integrity_violation:" + hex.EncodeToString(rule[:]), Severity: "high", Count: 1, WindowSeconds: 1}
			repeated := count != nil && *count == 1
			if _, _, e = receiveSecurityEvent(ctx, tx, digest, event, repeated); e != nil {
				return e
			}
		}
		if in.ScannedAt != nil {
			scanned, count = in.ScannedAt, &in.Findings
		}
		_, e = tx.Exec(ctx, `INSERT INTO plume.artifact_checks(workspace_id,source_id,asset_id,artifact_kind,method,status,checked_at,last_scan_at,last_findings,interval_seconds,receipt)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
    ON CONFLICT(source_id,asset_id,artifact_kind,method) DO UPDATE SET
     status=excluded.status,checked_at=excluded.checked_at,last_scan_at=excluded.last_scan_at,last_findings=excluded.last_findings,
     interval_seconds=excluded.interval_seconds,receipt=excluded.receipt`, ws, src.ID, in.AssetID, in.Kind, in.Method, in.Status, in.CheckedAt, scanned, count, in.IntervalSeconds, receipt)
		return e
	}))
}

// "Fresh" here only describes the feed. A seven-day-old third-party snapshot
// cannot be made fresh indefinitely by repeatedly polling it.
const artifactStaleSQL = `(a.checked_at<=now()-make_interval(secs=>greatest(3600,3*a.interval_seconds))
 OR a.last_scan_at<=now()-interval '7 days')`

type ArtifactCheckItem struct {
	ID                    int64      `json:"id"`
	SourceID              int64      `json:"sourceId"`
	AssetID               int64      `json:"assetId"`
	Kind                  string     `json:"artifactKind"`
	Method                string     `json:"method"`
	Status                string     `json:"status"`
	CheckedAt             time.Time  `json:"checkedAt"`
	LastScanAt            *time.Time `json:"lastScanAt,omitempty"`
	LastFindings          *int       `json:"lastFindings,omitempty"`
	IntervalSeconds       int        `json:"intervalSeconds"`
	Stale                 bool       `json:"stale"`
	AuthorizationRequired bool       `json:"authorizationRequired"`
}

func (s *Store) ArtifactChecks(ctx context.Context, ws, actor, after int64, limit int) ([]ArtifactCheckItem, error) {
	if after < 0 || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	var items []ArtifactCheckItem
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT a.id,a.source_id,a.asset_id,a.artifact_kind,a.method,a.status,a.checked_at,a.last_scan_at,a.last_findings,
   a.interval_seconds,coalesce(`+artifactStaleSQL+`,false),NOT EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner')
   FROM plume.artifact_checks a JOIN plume.operations_sources s ON s.workspace_id=a.workspace_id AND s.id=a.source_id
   WHERE a.workspace_id=$1 AND s.revoked_at IS NULL AND a.id>$2 ORDER BY a.id LIMIT $3`, ws, after, limit+1)
		if e != nil {
			return e
		}
		items, e = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ArtifactCheckItem, error) {
			var v ArtifactCheckItem
			e := r.Scan(&v.ID, &v.SourceID, &v.AssetID, &v.Kind, &v.Method, &v.Status, &v.CheckedAt, &v.LastScanAt, &v.LastFindings, &v.IntervalSeconds, &v.Stale, &v.AuthorizationRequired)
			return v, e
		})
		return e
	})
	return items, storeError(err)
}
