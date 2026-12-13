package store

import (
	"context"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/jackc/pgx/v5"
)

func (k flowResultKey) runtimeRoute(route string) string {
	if route == "" {
		return ""
	}
	return "/" + k.ref("runtime-route", runtimesecurity.RouteKey(route))
}

func hasOpaqueRuntimeBaseline(routes map[runtimeRouteKey]bool) bool {
	for key := range routes {
		if runtimesecurity.ValidGatewayRouteResult(key.route) {
			return true
		}
	}
	return false
}

func IsRuntimeResultRoute(route string) bool {
	return strings.HasPrefix(route, "/~") || runtimesecurity.ValidGatewayRouteResult(route)
}

func projectRuntimePolicyRoutes(ctx context.Context, tx pgx.Tx, ws int64, policies []RuntimeDetectionPolicy) error {
	key, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return err
	}
	for i := range policies {
		policies[i].Route = key.runtimeRoute(policies[i].Route)
	}
	return nil
}

// A signed display reference grants no action on a legacy route. Bind it to an
// observed gateway result in this workspace, source and method.
func resolveGatewayRouteScope(ctx context.Context, tx pgx.Tx, ws, source int64, method, route string) (string, error) {
	if source < 1 || method == "" {
		return "", ErrInvalid
	}
	key, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return "", err
	}
	signed := key.valid("runtime-route", strings.TrimPrefix(route, "/")) && strings.HasPrefix(route, "/")
	if !signed && !runtimesecurity.ValidGatewayRouteResult(route) {
		return "", ErrEvidenceRequired
	}
	rows, err := tx.Query(ctx, `SELECT r.route_key FROM plume.runtime_security_routes r JOIN plume.runtime_security_sources s ON s.id=r.source_id
		WHERE s.workspace_id=$1 AND s.id=$2 AND s.kind='gateway' AND s.revoked_at IS NULL AND r.method=$3 AND r.gateway_result_verified
		AND EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner') FOR SHARE OF s`, ws, source, method)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var candidate string
		if err := rows.Scan(&candidate); err != nil {
			return "", err
		}
		if runtimesecurity.ValidGatewayRouteResult(candidate) && (signed && key.runtimeRoute(candidate) == route || !signed && candidate == route) {
			return candidate, nil
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return "", ErrEvidenceRequired
}
