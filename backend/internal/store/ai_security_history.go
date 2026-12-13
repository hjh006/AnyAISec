package store

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

type AISecurityHistoryQuery struct {
	Before  string
	Limit   int
	Kind    string
	Outcome string
	Status  string
}

type AISecurityHistoryWindow struct {
	Limit      int    `json:"limit"`
	HasMore    bool   `json:"hasMore"`
	NextCursor string `json:"nextCursor"`
}

type AISecurityHistoryPage[T any] struct {
	AISecurityHistoryWindow
	Items []T `json:"items"`
}

func aiHistoryScope(collection string, ws int64, q AISecurityHistoryQuery) string {
	return aiOperationsScope("ai-history:"+collection, ws, q.Kind, q.Outcome, q.Status)
}

func validAIHistoryQuery(collection string, q AISecurityHistoryQuery) bool {
	if q.Limit < 1 || q.Limit > 200 {
		return false
	}
	switch collection {
	case "decisions":
		return q.Status == "" && (q.Kind == "" || slices.Contains([]string{"rag", "model", "tool", "unknown"}, q.Kind)) && (q.Outcome == "" || slices.Contains([]string{"allow", "deny", "approval_required"}, q.Outcome))
	case "approvals":
		return q.Kind == "" && q.Outcome == "" && (q.Status == "" || slices.Contains([]string{"proposed", "approved", "rejected", "invalidated"}, q.Status))
	case "evaluations":
		return q.Kind == "" && q.Outcome == "" && (q.Status == "" || q.Status == "passed" || q.Status == "failed")
	case "regression-packs":
		return q.Kind == "" && q.Outcome == "" && q.Status == ""
	}
	return false
}

type aiSecurityHistory[T any] struct {
	collection string
	query      string
	filters    func(AISecurityHistoryQuery) []any
	scan       func(pgx.Row) (T, error)
	id         func(T) int64
}

func (history aiSecurityHistory[T]) page(ctx context.Context, s *Store, ws, actor int64, q AISecurityHistoryQuery) (out AISecurityHistoryPage[T], err error) {
	if !validAIHistoryQuery(history.collection, q) {
		return out, ErrInvalid
	}
	before, err := aiOperationsBefore(q.Before, aiHistoryScope(history.collection, ws, q))
	if err != nil {
		return out, err
	}
	out.Limit, out.Items = q.Limit, []T{}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, ws, actor, false); err != nil {
			return err
		}
		var err error
		out, err = history.read(ctx, tx, ws, before, q)
		return err
	})
	return out, storeError(err)
}

// read uses the caller's authorized transaction so the bundle previews share a snapshot.
func (history aiSecurityHistory[T]) read(ctx context.Context, tx pgx.Tx, ws, before int64, q AISecurityHistoryQuery) (out AISecurityHistoryPage[T], err error) {
	out.Limit, out.Items = q.Limit, []T{}
	args := []any{ws, before, q.Limit + 1}
	if history.filters != nil {
		args = append(args, history.filters(q)...)
	}
	rows, err := tx.Query(ctx, history.query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Items) == q.Limit {
			out.HasMore = true
			break
		}
		item, err := history.scan(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if out.HasMore {
		out.NextCursor = aiOperationsNext(history.id(out.Items[len(out.Items)-1]), aiHistoryScope(history.collection, ws, q))
	}
	return out, nil
}

const aiDecisionColumns = `id,configuration_revision,decision,created_at,(SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1)`

func aiScanDecision(row pgx.Row) (out AISecurityDecisionRecord, err error) {
	var raw []byte
	var key flowResultKey
	err = row.Scan(&out.ID, &out.ConfigurationRevision, &raw, &out.CreatedAt, &key)
	if err == nil {
		err = json.Unmarshal(raw, &out.Decision)
		out.Decision = decisionHistoryResult(key, out.Decision)
		out.Mode = "evaluation"
	}
	return out, storeError(err)
}

// Corroborate the pack commitment using its workspace and exact numeric ID.
const aiEvaluationColumns = `id,configuration_revision,catalog_digest,status,result,created_at,
(SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1),
COALESCE((SELECT p.digest FROM plume.ai_security_regression_packs p WHERE p.workspace_id=$1
AND p.id=CASE WHEN jsonb_typeof(result#>'{pack,id}')='number'
AND (result#>'{pack,id}') BETWEEN '1'::jsonb AND '9223372036854775807'::jsonb
THEN (result#>>'{pack,id}')::numeric::bigint END),''),
COALESCE((SELECT jsonb_agg(jsonb_build_object(
'actorId',r.actor_id,'configurationRevision',r.configuration_revision,
'packDigest',r.pack_digest,'engineVersion',r.engine_version,'note','independent_review',
'createdAt',r.rechecked_at,'recheckedAt',r.rechecked_at) ORDER BY r.id)
FROM plume.ai_security_publication_reviews r WHERE r.evaluation_id=ai_security_evaluations.id),'[]'::jsonb)`

func aiScanEvaluation(row pgx.Row) (out AISecurityEvaluation, err error) {
	var raw []byte
	var newReviews []byte
	var id, revision int64
	var at time.Time
	var digest, status, packDigest string
	var key flowResultKey
	if err = row.Scan(&id, &revision, &digest, &status, &raw, &at, &key, &packDigest, &newReviews); err != nil {
		return out, storeError(err)
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		return AISecurityEvaluation{}, ErrConflict
	}
	out.ID, out.ConfigurationRevision, out.CatalogDigest, out.Status, out.CreatedAt = id, revision, digest, status, at
	if out.Pack != nil && out.Pack.Digest != packDigest {
		out.Pack.Digest = ""
	}
	var reviews []AISecurityPublicationReview
	if err = json.Unmarshal(newReviews, &reviews); err != nil {
		return AISecurityEvaluation{}, ErrConflict
	}
	out.PublicationReviews = append(out.PublicationReviews, reviews...)
	out.legacyDefinitions = out.ResultProjectionVersion != 1
	return aiEvaluationResult(key, out, !out.legacyDefinitions), nil
}

var aiDecisionHistory = aiSecurityHistory[AISecurityDecisionRecord]{
	collection: "decisions",
	query:      `SELECT ` + aiDecisionColumns + ` FROM plume.ai_security_decisions WHERE workspace_id=$1 AND ($2::bigint=0 OR id<$2) AND ($4::text='' OR decision->>'kind'=$4) AND ($5::text='' OR decision->>'outcome'=$5) ORDER BY id DESC LIMIT $3`,
	filters:    func(q AISecurityHistoryQuery) []any { return []any{q.Kind, q.Outcome} },
	scan:       aiScanDecision,
	id:         func(v AISecurityDecisionRecord) int64 { return v.ID },
}

var aiApprovalHistory = aiSecurityHistory[AISecurityApproval]{
	collection: "approvals",
	query:      `SELECT ` + aiApprovalResultColumns + ` FROM plume.ai_security_approvals WHERE workspace_id=$1 AND ($2::bigint=0 OR id<$2) AND ($4::text='' OR status=$4) ORDER BY id DESC LIMIT $3`,
	filters:    func(q AISecurityHistoryQuery) []any { return []any{q.Status} },
	scan:       aiScanApprovalResult,
	id:         func(v AISecurityApproval) int64 { return v.ID },
}

var aiEvaluationHistory = aiSecurityHistory[AISecurityEvaluation]{
	collection: "evaluations",
	query:      `SELECT ` + aiEvaluationColumns + ` FROM plume.ai_security_evaluations WHERE workspace_id=$1 AND ($2::bigint=0 OR id<$2) AND ($4::text='' OR status=$4) ORDER BY id DESC LIMIT $3`,
	filters:    func(q AISecurityHistoryQuery) []any { return []any{q.Status} },
	scan:       aiScanEvaluation,
	id:         func(v AISecurityEvaluation) int64 { return v.ID },
}

var aiRegressionPackHistory = aiSecurityHistory[AISecurityRegressionPackSummary]{
	collection: "regression-packs",
	query:      `SELECT ` + aiFrozenPackColumns + ` FROM plume.ai_security_regression_packs WHERE workspace_id=$1 AND ($2::bigint=0 OR id<$2) ORDER BY id DESC LIMIT $3`,
	scan:       aiScanPackSummary,
	id:         func(v AISecurityRegressionPackSummary) int64 { return v.ID },
}

func (s *Store) AISecurityDecisions(ctx context.Context, ws, actor int64, q AISecurityHistoryQuery) (AISecurityHistoryPage[AISecurityDecisionRecord], error) {
	return aiDecisionHistory.page(ctx, s, ws, actor, q)
}

func (s *Store) AISecurityApprovalsPage(ctx context.Context, ws, actor int64, q AISecurityHistoryQuery) (AISecurityHistoryPage[AISecurityApproval], error) {
	return aiApprovalHistory.page(ctx, s, ws, actor, q)
}

func (s *Store) AISecurityEvaluationsPage(ctx context.Context, ws, actor int64, q AISecurityHistoryQuery) (AISecurityHistoryPage[AISecurityEvaluation], error) {
	return aiEvaluationHistory.page(ctx, s, ws, actor, q)
}

func (s *Store) AISecurityRegressionPackPage(ctx context.Context, ws, actor int64, q AISecurityHistoryQuery) (AISecurityHistoryPage[AISecurityRegressionPackSummary], error) {
	return aiRegressionPackHistory.page(ctx, s, ws, actor, q)
}

func aiHistoryItem[T any](ctx context.Context, s *Store, ws, actor, id int64, query string, scan func(pgx.Row) (T, error)) (out T, err error) {
	if id < 1 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		out, e = scan(tx.QueryRow(ctx, query, ws, id))
		return e
	})
	return out, storeError(err)
}

func (s *Store) AISecurityDecision(ctx context.Context, ws, actor, id int64) (AISecurityDecisionRecord, error) {
	return aiHistoryItem(ctx, s, ws, actor, id, `SELECT `+aiDecisionColumns+` FROM plume.ai_security_decisions WHERE workspace_id=$1 AND id=$2`, aiScanDecision)
}

func (s *Store) AISecurityApproval(ctx context.Context, ws, actor, id int64) (AISecurityApproval, error) {
	return aiHistoryItem(ctx, s, ws, actor, id, `SELECT `+aiApprovalResultColumns+` FROM plume.ai_security_approvals WHERE workspace_id=$1 AND id=$2`, aiScanApprovalResult)
}

func (s *Store) AISecurityEvaluation(ctx context.Context, ws, actor, id int64) (AISecurityEvaluation, error) {
	return aiHistoryItem(ctx, s, ws, actor, id, `SELECT `+aiEvaluationColumns+` FROM plume.ai_security_evaluations WHERE workspace_id=$1 AND id=$2`, aiScanEvaluation)
}
