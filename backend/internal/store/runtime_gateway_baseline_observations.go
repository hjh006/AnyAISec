package store

import (
	"context"
	"errors"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/jackc/pgx/v5"
)

type gatewayBaselineWitness struct {
	Method           string    `json:"method"`
	RouteKey         string    `json:"route_key"`
	ContractRouteRef string    `json:"contract_route_ref"`
	SeenAt           time.Time `json:"seen_at"`
}

// Called only for a new receipt under the same source row lock as registration.
// Never infer a key epoch or canonical operation from already retained counters.
func recordGatewayBaselineWitnesses(ctx context.Context, tx pgx.Tx, ws, source int64, observations []runtimesecurity.Observation) error {
	var revision int64
	var active bool
	var keyRef string
	var registered, received time.Time
	err := tx.QueryRow(ctx, `SELECT revision,active,key_ref,updated_at,clock_timestamp() FROM plume.runtime_gateway_route_baselines
		WHERE workspace_id=$1 AND source_id=$2 ORDER BY revision DESC LIMIT 1`, ws, source).Scan(&revision, &active, &keyRef, &registered, &received)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || !active {
		return err
	}
	events := make(map[runtimeRouteKey]gatewayBaselineWitness, len(observations))
	for _, o := range observations {
		seen := o.ObservedAt.UTC().Truncate(time.Microsecond)
		if !seen.After(registered) || seen.After(received) || seen.Before(received.Add(-24*time.Hour)) {
			continue
		}
		var key runtimeRouteKey
		var ref string
		if o.GatewayRouteVerified && o.GatewayKeyRef == keyRef {
			key = runtimeRouteKey{o.Method, o.Route}
			ref = o.GatewayContractRouteRef
		}
		// An untyped or different-key observation moves a source-wide
		// barrier. Each route needs newer compatible evidence again.
		w, ok := events[key]
		if !ok {
			events[key] = gatewayBaselineWitness{key.method, key.route, ref, seen}
			continue
		}
		if w.ContractRouteRef != ref {
			w.ContractRouteRef = ""
		}
		if w.SeenAt.Before(seen) {
			w.SeenAt = seen
		}
		events[key] = w
	}
	if len(events) == 0 {
		return nil
	}
	rows := make([]gatewayBaselineWitness, 0, len(events))
	for _, w := range events {
		rows = append(rows, w)
	}
	_, err = tx.Exec(ctx, `INSERT INTO plume.runtime_gateway_baseline_witnesses AS old(source_id,revision,method,route_key,contract_route_ref,seen_at)
		SELECT $1,$2,w.method,w.route_key,w.contract_route_ref,w.seen_at FROM jsonb_to_recordset($3::jsonb) AS w(method text,route_key text,contract_route_ref text,seen_at timestamptz)
		ON CONFLICT(source_id,revision,method,route_key) DO UPDATE SET seen_at=GREATEST(old.seen_at,excluded.seen_at),
		contract_route_ref=CASE WHEN old.contract_route_ref=excluded.contract_route_ref THEN old.contract_route_ref ELSE '' END
		WHERE excluded.seen_at>old.seen_at OR old.contract_route_ref<>'' AND old.contract_route_ref<>excluded.contract_route_ref`, source, revision, rows)
	return err
}

func applyGatewayBaselinePosture(ctx context.Context, tx pgx.Tx, ws int64, routes []RuntimeRoute) error {
	type routeIndex struct {
		source        int64
		method, route string
	}
	index := map[routeIndex]int{}
	sources := map[int64]bool{}
	for i, r := range routes {
		if r.Kind == "gateway" && runtimesecurity.ValidGatewayRouteResult(r.Route) {
			index[routeIndex{r.SourceID, r.Method, r.Route}] = i
			sources[r.SourceID] = true
		}
	}
	if len(index) == 0 {
		return nil
	}
	targets := make([]int64, 0, len(index))
	methods := make([]string, 0, len(index))
	literals := make([]string, 0, len(index))
	for k := range index {
		targets = append(targets, k.source)
		methods = append(methods, k.method)
		literals = append(literals, k.route)
	}
	ids := make([]int64, 0, len(sources))
	for id := range sources {
		ids = append(ids, id)
	}
	rows, err := tx.Query(ctx, `WITH current AS MATERIALIZED (
		SELECT DISTINCT ON(b.source_id) b.* FROM plume.runtime_gateway_route_baselines b
		WHERE b.workspace_id=$1 AND b.source_id=ANY($2::bigint[]) ORDER BY b.source_id,b.revision DESC)
		SELECT w.source_id,w.method,w.route_key,b.revision,(b.operations->>(w.method||':'||w.contract_route_ref))::boolean
		FROM current b JOIN plume.runtime_security_sources s ON s.id=b.source_id AND s.workspace_id=b.workspace_id
		JOIN plume.memberships signer ON signer.workspace_id=b.workspace_id AND signer.user_id=b.actor_id AND signer.role='owner'
		JOIN plume.memberships issuer ON issuer.workspace_id=s.workspace_id AND issuer.user_id=s.actor_id AND issuer.role='owner'
		JOIN plume.runtime_gateway_baseline_witnesses w ON (w.source_id,w.revision)=(b.source_id,b.revision) AND w.method<>'' AND w.contract_route_ref<>''
		JOIN unnest($3::bigint[],$4::text[],$5::text[]) t(source_id,method,route_key) ON (t.source_id,t.method,t.route_key)=(w.source_id,w.method,w.route_key)
		LEFT JOIN plume.runtime_gateway_baseline_witnesses barrier ON (barrier.source_id,barrier.revision)=(b.source_id,b.revision) AND barrier.method='' AND barrier.route_key=''
		WHERE b.active AND s.kind='gateway' AND s.revoked_at IS NULL AND s.last_seen>=statement_timestamp()-interval '24 hours'
		AND w.seen_at>=statement_timestamp()-interval '24 hours' AND w.seen_at<=statement_timestamp() AND (barrier.seen_at IS NULL OR w.seen_at>barrier.seen_at)`, ws, ids, targets, methods, literals)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k routeIndex
		var revision int64
		var deprecated *bool
		if err := rows.Scan(&k.source, &k.method, &k.route, &revision, &deprecated); err != nil {
			return err
		}
		i, ok := index[k]
		if !ok {
			continue
		}
		switch {
		case deprecated == nil && (k.method == "HEAD" || k.method == "OPTIONS"):
			continue
		case deprecated == nil:
			routes[i].Posture = "observed_only"
		case *deprecated:
			routes[i].Posture = "deprecated_active"
		default:
			routes[i].Posture = "documented"
		}
		routes[i].BaselineRevision = revision
		routes[i].BaselineBasis = "source_reported_contract"
	}
	return rows.Err()
}
