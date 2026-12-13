package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

type GatewayTaskStepPage struct {
	Items      []GatewayTaskStep `json:"items"`
	HasMore    bool              `json:"hasMore"`
	NextCursor string            `json:"nextCursor"`
}

func (s *Store) GatewayTaskSteps(ctx context.Context, ws, actor int64, task, cursor string, limit int) (out GatewayTaskStepPage, err error) {
	if !gatewayReserveID.MatchString(task) {
		return out, ErrNotFound
	}
	if limit < 1 || limit > 200 {
		return out, ErrInvalid
	}
	scope := aiOperationsScope("task-steps", ws, task)
	before, err := aiOperationsBefore(cursor, scope)
	if err != nil {
		return out, err
	}
	out.Items = []GatewayTaskStep{}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		if e := tx.QueryRow(ctx, `SELECT 1 FROM plume.ai_gateway_tasks WHERE workspace_id=$1 AND id=$2`, ws, task).Scan(new(int)); e != nil {
			return e
		}
		key, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		out.Items, out.HasMore, e = readGatewayTaskSteps(ctx, tx, key, ws, task, before, limit)
		return e
	})
	if err == nil && out.HasMore {
		out.NextCursor = aiOperationsNext(out.Items[len(out.Items)-1].ID, scope)
	}
	return out, storeError(err)
}

// A retained settlement can precede the separate, credential-fenced step
// completion request. Expose its receipt reference without changing step state.
func readGatewayTaskSteps(ctx context.Context, tx pgx.Tx, key flowResultKey, ws int64, task string, before int64, limit int) ([]GatewayTaskStep, bool, error) {
	rows, err := tx.Query(ctx, `
		SELECT s.id,s.step_digest,s.kind,s.model_id,s.tool_id,s.document_ids,s.categories,s.status,
		       s.sources,s.created_at,s.completed_at,COALESCE(receipt.id,0)
		FROM (SELECT * FROM plume.ai_gateway_task_steps
		      WHERE workspace_id=$1 AND task_id=$2 AND ($3::bigint=0 OR id<$3)
		      ORDER BY id DESC LIMIT $4) s
		LEFT JOIN LATERAL (
			SELECT e.id FROM (
				SELECT * FROM plume.ai_gateway_reservations
				WHERE workspace_id=s.workspace_id AND request_id=s.step_id
				UNION ALL
				SELECT * FROM plume.ai_gateway_reservations
				WHERE workspace_id=s.workspace_id AND parent_request_id<>'' AND parent_request_id=s.step_id
				  AND request_id<>s.step_id
			) r
			JOIN plume.retained_structured_results e ON e.workspace_id=r.workspace_id AND e.reservation_id=r.id
			  AND COALESCE(e.source_id,0)=0 AND e.source_id IS NULL AND e.event_id=r.last_audit->>'eventId'
			WHERE r.state='settled'
			  AND (s.status='admitted' OR s.closure_evidence->>'eventId'=e.event_id)
			  AND r.authorized->>'taskId'=s.task_id AND r.authorized->>'taskStepId'=s.step_id
			  AND r.authorized->>'taskStepDigest'=s.step_digest AND r.authorized->>'kind'=s.kind
			  AND r.authorized->>'leaseChainDigest'=s.lease_chain_digest
			ORDER BY e.id DESC LIMIT 1
		) receipt ON true ORDER BY s.id DESC`, ws, task, before, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items := []GatewayTaskStep{}
	for rows.Next() {
		var step GatewayTaskStep
		var docs, cats, sources []byte
		var receipt int64
		if err = rows.Scan(&step.ID, &step.StepDigest, &step.Kind, &step.ModelID, &step.ToolID, &docs, &cats, &step.Status, &sources, &step.CreatedAt, &step.CompletedAt, &receipt); err != nil {
			return nil, false, err
		}
		if json.Unmarshal(docs, &step.DocumentIDs) != nil || json.Unmarshal(cats, &step.Categories) != nil || json.Unmarshal(sources, &step.SourceEvidence) != nil {
			return nil, false, ErrInvalid
		}
		if len(items) == limit {
			return items, true, nil
		}
		step.StepID, step.StepDigest = taskStepRefs(key, task, step.ID, step.StepDigest)
		step.ModelID, step.ToolID = taskEvidenceRef(key, "model", step.ModelID), taskEvidenceRef(key, "tool", step.ToolID)
		step.DocumentIDs = taskEvidenceValues(key, "document", step.DocumentIDs)
		step.Categories = taskEvidenceCategories(key, step.Categories)
		step.SourceEvidence = taskEvidenceSources(key, step.SourceEvidence)
		if receipt > 0 {
			step.ResultEventID = taskReceiptRef(key, task, step.ID, receipt)
		}
		items = append(items, step)
	}
	return items, false, rows.Err()
}
