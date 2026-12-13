package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// HistoryProjection is deliberately limited to counts. Customer text, keys and
// even database errors must not escape through the maintenance command.
type HistoryProjection struct {
	Applied       bool             `json:"applied"`
	Changed       map[string]int64 `json:"changed"`
	GatewayEvents int64            `json:"verifiedGatewayEvents"`
	Archives      int64            `json:"verifiedReports"`
	Held          int64            `json:"heldReports"`
}

func historyIDs(ctx context.Context, tx pgx.Tx, query string, ws int64) ([]int64, error) {
	rows, err := tx.Query(ctx, query, ws)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

type historyHead struct {
	sequence int64
	hash     string
}

func verifyHistoryHead(ctx context.Context, tx pgx.Tx, ws int64) (historyHead, error) {
	var head historyHead
	rows, err := tx.Query(ctx, `SELECT sequence,actor_id,action,target,payload,occurred_at,previous_hash,hash
 FROM plume.ai_gateway_audit WHERE workspace_id=$1 ORDER BY sequence`, ws)
	if err != nil {
		return head, err
	}
	defer rows.Close()
	for rows.Next() {
		e := GatewayAuditEvent{WorkspaceID: ws}
		var raw string
		if err = rows.Scan(&e.Sequence, &e.ActorID, &e.Action, &e.Target, &raw, &e.OccurredAt, &e.PreviousHash, &e.Hash); err != nil {
			return head, err
		}
		e.Payload = json.RawMessage(raw)
		e.OccurredAt = e.OccurredAt.UTC()
		if e.Sequence != head.sequence+1 || e.PreviousHash != head.hash || gatewayAuditHash(e) != e.Hash {
			return head, ErrReportArchiveIntegrity
		}
		head = historyHead{e.Sequence, e.Hash}
	}
	if err = rows.Err(); err != nil {
		return head, err
	}
	var stored historyHead
	err = tx.QueryRow(ctx, "SELECT sequence,head_hash FROM plume.ai_gateway_audit_heads WHERE workspace_id=$1", ws).Scan(&stored.sequence, &stored.hash)
	if errors.Is(err, pgx.ErrNoRows) && head.sequence == 0 {
		return head, nil
	}
	if err != nil || head != stored {
		return head, ErrReportArchiveIntegrity
	}
	return head, nil
}

// Only the database operator can invoke this operation. A rehearsal rolls back the transactional checks. Large catalog pages are
// grouped and projected in memory without generating a second copy in WAL.
func (s *Store) ProjectHistory(ctx context.Context, slug string, apply bool) (HistoryProjection, error) {
	out := HistoryProjection{Changed: map[string]int64{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return out, errors.New("history transaction unavailable")
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='4s'; SET LOCAL TIME ZONE 'UTC'`); err != nil {
		return out, errors.New("history transaction setup failed")
	}
	var ws int64
	// Serialize maintenance per workspace, without blocking normal ingestion
	// through FK checks or a workspace row lock. Conflicting writes to the
	// projected records still abort this repeatable-read transaction.
	var locked bool
	if err = tx.QueryRow(ctx, `SELECT id,pg_try_advisory_xact_lock(hashtextextended('plume:project-history',id))
        FROM plume.workspaces WHERE slug=$1`, slug).Scan(&ws, &locked); err != nil || !locked {
		return out, errors.New("workspace not found or busy")
	}
	head, err := verifyHistoryHead(ctx, tx, ws)
	if err != nil {
		return out, errors.New("gateway chain failed verification")
	}
	out.GatewayEvents = head.sequence
	// Scan the large append-only tables before locking mutable business rows.
	out.Changed["catalog"], err = projectHistoryCatalog(ctx, tx, ws, apply)
	if err != nil {
		return out, errors.New("catalog history projection failed")
	}
	// Refresh comparisons must see the original activities and classifications.
	for _, step := range []struct {
		name string
		run  func(context.Context, pgx.Tx, int64) (int64, error)
	}{
		{"assessments", projectHistoryAssessments},
		{"activities", projectHistoryActivities},
		{"classifications", projectHistoryClassifications},
		{"discoveryRules", projectHistoryDiscoveryRules},
		{"checks", projectHistoryChecks},
		{"flows", projectHistoryFlows},
		{"scenarios", projectHistoryScenarios},
	} {
		changed, e := step.run(ctx, tx, ws)
		if e != nil {
			return out, fmt.Errorf("history projection failed at %s", step.name)
		}
		out.Changed[step.name] = changed
	}
	if err = projectHistoryReports(ctx, tx, ws, &out); err != nil {
		return out, errors.New("history archive validation or projection failed")
	}
	after, err := verifyHistoryHead(ctx, tx, ws)
	if err != nil || after != head {
		return out, errors.New("gateway chain changed during projection")
	}
	if apply {
		if err = tx.Commit(ctx); err != nil {
			return out, errors.New("history transaction could not be confirmed")
		}
		out.Applied = true
	} else if err = tx.Rollback(ctx); err != nil {
		return out, errors.New("history rehearsal rollback failed")
	}
	return out, nil
}

func historyReceipt(ctx context.Context, tx pgx.Tx, ws int64, kind string, id int64, before, after string) error {
	_, err := tx.Exec(ctx, `INSERT INTO plume.history_result_receipts(workspace_id,kind,record_id,source_digest,result_digest)
 VALUES($1,$2,$3,$4,$5)`, ws, kind, id, before, after)
	return err
}

func projectHistoryActivities(ctx context.Context, tx pgx.Tx, ws int64) (int64, error) {
	k, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return 0, err
	}
	ids, err := historyIDs(ctx, tx, "SELECT id FROM plume.activities WHERE workspace_id=$1 ORDER BY id FOR UPDATE", ws)
	if err != nil {
		return 0, err
	}
	var n int64
	for _, id := range ids {
		a, err := scanActivity(tx.QueryRow(ctx, activitySelect+" WHERE p.workspace_id=$1 AND p.id=$2", ws, id))
		if err != nil {
			return n, err
		}
		v := k.activityInput(a.ActivityInput)
		if v == a.ActivityInput {
			continue
		}
		if _, err = tx.Exec(ctx, `UPDATE plume.activities SET name=$3,purpose=$4,recipient=$5,region=$6,retention_policy=$7,transfer_path=$8,safeguards=$9 WHERE workspace_id=$1 AND id=$2`, ws, id, v.Name, v.Purpose, v.Recipient, v.Region, v.RetentionPolicy, v.TransferPath, v.Safeguards); err != nil {
			return n, err
		}
		n++
	}
	ids, err = historyIDs(ctx, tx, "SELECT id FROM plume.activity_changes WHERE workspace_id=$1 ORDER BY id FOR UPDATE", ws)
	if err != nil {
		return n, err
	}
	for _, id := range ids {
		var a, b Activity
		var before, after string
		if err = tx.QueryRow(ctx, `SELECT before_snapshot,after_snapshot,encode(sha256(convert_to(jsonb_build_array(before_snapshot,after_snapshot)::text,'UTF8')),'hex') FROM plume.activity_changes WHERE workspace_id=$1 AND id=$2`, ws, id).Scan(&a, &b, &before); err != nil {
			return n, err
		}
		err = tx.QueryRow(ctx, `UPDATE plume.activity_changes SET before_snapshot=$3,after_snapshot=$4 WHERE workspace_id=$1 AND id=$2
     AND (before_snapshot,after_snapshot) IS DISTINCT FROM ($3::jsonb,$4::jsonb)
     RETURNING encode(sha256(convert_to(jsonb_build_array(before_snapshot,after_snapshot)::text,'UTF8')),'hex')`, ws, id, k.activitySnapshot(a), k.activitySnapshot(b)).Scan(&after)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return n, err
		}
		if err = historyReceipt(ctx, tx, ws, "activity_change", id, before, after); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func projectHistoryClassifications(ctx context.Context, tx pgx.Tx, ws int64) (int64, error) {
	var n int64
	for _, q := range []string{
		`UPDATE plume.assets SET description='',classification_basis=CASE WHEN classification_basis='' THEN ''
    WHEN classification_origin='automatic' THEN '依据源内格式统计自动分类'
    WHEN classification_origin='manual' THEN '人工确认分类分级' ELSE '已登记分类依据' END
   WHERE workspace_id=$1 AND (description<>'' OR classification_basis NOT IN ('','依据源内格式统计自动分类','人工确认分类分级','已登记分类依据'))`,
		`UPDATE plume.asset_classification_history SET previous_basis='',basis=CASE WHEN basis='' THEN ''
     WHEN origin='automatic' THEN '依据源内格式统计自动分类' ELSE '人工确认分类分级' END
   WHERE workspace_id=$1 AND (previous_basis<>'' OR basis NOT IN ('','依据源内格式统计自动分类','人工确认分类分级'))`,
		`UPDATE plume.postgres_asset_inspections i SET inspection=(i.inspection-'comment') ||
    CASE WHEN i.inspection ? 'columns' THEN jsonb_build_object('columns',COALESCE(
      (SELECT jsonb_agg(c-'comment' ORDER BY ord) FROM jsonb_array_elements(i.inspection->'columns') WITH ORDINALITY cols(c,ord)), '[]'::jsonb))
    ELSE '{}'::jsonb END
    FROM plume.assets a WHERE i.asset_id=a.id AND a.workspace_id=$1 AND
    (i.inspection ? 'comment' OR EXISTS(SELECT FROM jsonb_array_elements(i.inspection->'columns') c WHERE c ? 'comment'))`,
		`UPDATE plume.discovery_sources SET service='' WHERE workspace_id=$1 AND provider<>'openmetadata' AND service<>''`,
	} {
		tag, err := tx.Exec(ctx, q, ws)
		if err != nil {
			return n, err
		}
		n += tag.RowsAffected()
	}
	return n, nil
}

func projectHistoryFlows(ctx context.Context, tx pgx.Tx, ws int64) (int64, error) {
	ids, err := historyIDs(ctx, tx, `SELECT id FROM plume.data_flow_snapshots WHERE workspace_id=$1 AND status='ready' AND result_protocol=0 ORDER BY id FOR UPDATE`, ws)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		snap, err := readDataFlowSnapshot(ctx, tx, ws, id)
		if err != nil || !snap.StructureVerified {
			return 0, ErrReportArchiveIntegrity
		}
		var original string
		if err = tx.QueryRow(ctx, `SELECT digest FROM plume.data_flow_snapshots WHERE workspace_id=$1 AND id=$2`, ws, id).Scan(&original); err != nil {
			return 0, err
		}
		if _, err = tx.Exec(ctx, `UPDATE plume.data_flow_snapshots SET payload=$3,scope=$4,digest=$5,result_protocol=1,origin=$6 WHERE workspace_id=$1 AND id=$2`, ws, id, snap.Graph, snap.Scope, snap.Digest, snap.Origin); err != nil {
			return 0, err
		}
		if err = historyReceipt(ctx, tx, ws, "flow", id, original, snap.Digest); err != nil {
			return 0, err
		}
		check, err := readDataFlowSnapshot(ctx, tx, ws, id)
		if err != nil || !check.StructureVerified || check.Digest != snap.Digest {
			return 0, ErrReportArchiveIntegrity
		}
	}
	return int64(len(ids)), nil
}
