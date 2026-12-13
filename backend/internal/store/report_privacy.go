package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// A free-text search may return no observations. An archived selector must refer
// to a service or route already registered in this workspace.
func registeredReportScope(ctx context.Context, tx pgx.Tx, ws int64, scope RuntimeEvidenceScope) error {
	if scope.Service == "" && scope.Route == "" {
		return nil
	}
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM plume.runtime_security_sources s WHERE s.workspace_id=$1 AND ($2::bigint=0 OR s.id=$2) AND ($3='' OR s.service=$3)
		AND ($4='' OR EXISTS (SELECT FROM plume.runtime_security_routes r WHERE r.source_id=s.id AND r.route=$4 AND ($5='' OR r.method=$5)))
		UNION ALL
		SELECT FROM plume.api_validation_plans p WHERE p.workspace_id=$1 AND $2=0 AND ($3='' OR p.service=$3)
		AND ($4='' OR p.route=$4) AND ($5='' OR p.method=$5)
	)`, ws, scope.SourceID, scope.Service, scope.Route, scope.Method).Scan(&exists)
	if err != nil {
		return err
	}
	if !exists {
		return ErrInvalid
	}
	return nil
}
