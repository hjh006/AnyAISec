package store

import (
	"context"
	"errors"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// Before migration 099 the server embedded reviews in the immutable run.
// Read that proof only for pre-migration publications. It cannot be used to
// publish, authorize a request, or sign off a later configuration.
func verifiedLegacyPublication(ctx context.Context, tx pgx.Tx, ws int64, c aisecurity.Config, at time.Time) (bool, error) {
	if aisecurity.ValidateConfig(c) != nil {
		return false, nil
	}
	var packID int64
	var digest string
	var count int
	err := tx.QueryRow(ctx, `SELECT p.id,p.digest,jsonb_array_length(CASE WHEN jsonb_typeof(e.result->'cases')='array' THEN e.result->'cases' ELSE '[]' END)
 FROM plume.ai_security_configurations c
 JOIN plume.schema_migrations m ON m.version='099_ai_security_publication_reviews.sql' AND c.published_at<m.applied_at
 JOIN plume.ai_security_evaluations e ON e.workspace_id=c.workspace_id AND e.configuration_revision=c.published_revision
  AND e.catalog_digest=c.published_digest AND e.status='passed' AND e.created_at<=c.published_at
 JOIN plume.ai_security_regression_packs p ON p.workspace_id=e.workspace_id AND to_jsonb(p.id)=e.result#>'{pack,id}'
  AND p.digest=e.result#>>'{pack,digest}' AND p.created_at<=e.created_at
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(e.result->'publicationReviews')='array' THEN e.result->'publicationReviews' ELSE '[]' END) r
 WHERE c.workspace_id=$1 AND c.published_revision>0 AND c.published_digest=$2 AND c.published_at<=$3
  AND (c.revision<>c.published_revision OR c.updated_by<>c.published_by)
  AND e.actor_id<>c.published_by AND e.result->'configurationRevision'=to_jsonb(c.published_revision)
  AND e.result->>'catalogDigest'=c.published_digest AND e.result->>'status'='passed'
  AND e.result->>'gateVersion'=$4 AND e.result->>'engineVersion'=$5 AND e.result->>'inspectionVersion'=$6
  AND e.result->'gateEligible'='true'::jsonb AND e.result->'coverageGaps'='[]'::jsonb
  AND r->'actorId'=to_jsonb(c.published_by) AND r->'configurationRevision'=to_jsonb(c.published_revision)
  AND r->>'engineVersion'=$5 AND r->>'packDigest'=p.digest AND r->'createdAt'=r->'recheckedAt'
  AND CASE WHEN r->>'recheckedAt' ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,9})?Z$'
   AND pg_input_is_valid(r->>'recheckedAt','timestamp with time zone')
   THEN (r->>'recheckedAt')::timestamptz BETWEEN c.published_at AND least($3::timestamptz,m.applied_at,c.published_at+interval '5 minutes') ELSE false END
 ORDER BY e.id DESC LIMIT 1`, ws, aisecurity.ConfigDigest(c), at, AISecurityRegressionGate, aisecurity.RuntimeProtocolVersion, aisecurity.InspectionVersion).Scan(&packID, &digest, &count)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, pack, err := aiLoadFrozenPack(ctx, tx, ws, packID)
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil && pack.Digest == digest && count > 0 && pack.CaseCount == count, err
}
