package store

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/jackc/pgx/v5"
)

const runtimeBaselineHistoryLimit = 5

var gatewayContractRef = regexp.MustCompile(`^[0-9a-f]{32}$`)

type RuntimeBaselineOperation = runtimesecurity.GatewayContractOperation
type RuntimeRouteBaseline = runtimesecurity.GatewayContractResult

type RuntimeRouteBaselineRecord struct {
	RuntimeRouteBaseline
	signerID  int64
	SourceID  int64     `json:"sourceId"`
	Revision  int64     `json:"revision"`
	Active    bool      `json:"active"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func runtimeBaselineOperationMap(in RuntimeRouteBaseline) (map[string]bool, error) {
	if !in.Complete || !gatewayContractRef.MatchString(in.KeyRef) || len(in.Operations) == 0 || len(in.Operations) > maxRuntimeRoutes {
		return nil, ErrInvalid
	}
	ops := make(map[string]bool, len(in.Operations))
	for _, op := range in.Operations {
		switch op.Method {
		case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE":
		default:
			return nil, ErrInvalid
		}
		if !gatewayContractRef.MatchString(op.RouteRef) {
			return nil, ErrInvalid
		}
		key := op.Method + ":" + op.RouteRef
		if _, ok := ops[key]; ok {
			return nil, ErrInvalid
		}
		ops[key] = op.Deprecated
	}
	if !validContractReview(in.Review, ops) {
		return nil, ErrInvalid
	}
	return ops, nil
}

func readGatewayRouteBaseline(ctx context.Context, tx pgx.Tx, ws, source int64) (RuntimeRouteBaselineRecord, map[string]bool, error) {
	var out RuntimeRouteBaselineRecord
	var ops map[string]bool
	err := tx.QueryRow(ctx, `SELECT source_id,revision,active,key_ref,operations,updated_at,actor_id,review FROM plume.runtime_gateway_route_baselines
		WHERE workspace_id=$1 AND source_id=$2 ORDER BY revision DESC LIMIT 1`, ws, source).Scan(&out.SourceID, &out.Revision, &out.Active, &out.KeyRef, &ops, &out.UpdatedAt, &out.signerID, &out.Review)
	if err != nil {
		return out, nil, err
	}
	out.Complete = true
	out.Operations = make([]RuntimeBaselineOperation, 0, len(ops))
	for _, key := range slices.Sorted(maps.Keys(ops)) {
		method, route, _ := strings.Cut(key, ":")
		out.Operations = append(out.Operations, RuntimeBaselineOperation{Method: method, RouteRef: route, Deprecated: ops[key]})
	}
	return out, ops, nil
}

func (s *Store) RuntimeRouteBaseline(ctx context.Context, ws, actor, source int64) (out RuntimeRouteBaselineRecord, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		out, _, e = readGatewayRouteBaseline(ctx, tx, ws, source)
		return e
	})
	return out, storeError(err)
}

func (s *Store) SaveRuntimeRouteBaseline(ctx context.Context, ws, actor, source, expectedRevision int64, in RuntimeRouteBaseline) (RuntimeRouteBaselineRecord, error) {
	ops, err := runtimeBaselineOperationMap(in)
	if err != nil {
		return RuntimeRouteBaselineRecord{}, err
	}
	return s.changeRuntimeRouteBaseline(ctx, ws, actor, source, expectedRevision, true, in.KeyRef, ops, in.Review)
}

func (s *Store) RetireRuntimeRouteBaseline(ctx context.Context, ws, actor, source, expectedRevision int64) (RuntimeRouteBaselineRecord, error) {
	return s.changeRuntimeRouteBaseline(ctx, ws, actor, source, expectedRevision, false, "", nil, nil)
}

func (s *Store) changeRuntimeRouteBaseline(ctx context.Context, ws, actor, source, expected int64, active bool, key string, ops map[string]bool, review *runtimesecurity.ContractScan) (out RuntimeRouteBaselineRecord, err error) {
	if source < 1 || expected < 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// This is also the first lock taken by delivery. Serialize CAS, receipt
		// facts and source rotation even when registering the first revision.
		var issuer int64
		var available bool
		if e := tx.QueryRow(ctx, `SELECT actor_id,revoked_at IS NULL FROM plume.runtime_security_sources WHERE id=$1 AND workspace_id=$2 AND kind='gateway' FOR NO KEY UPDATE`, source, ws).Scan(&issuer, &available); e != nil {
			return e
		}
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		if active {
			if !available {
				return ErrEvidenceRequired
			}
			if e := runtimeOwner(ctx, tx, ws, issuer); e != nil {
				if errors.Is(e, ErrForbidden) || errors.Is(e, ErrNotFound) {
					return ErrEvidenceRequired
				}
				return e
			}
		}
		current, previous, e := readGatewayRouteBaseline(ctx, tx, ws, source)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if !active && current.Revision == 0 {
			return ErrNotFound
		}
		// Never silently drop the scan when a route-only client replays the baseline.
		if current.Active && current.Review != nil && active && review == nil {
			return ErrConflict
		}
		same := current.Revision > 0 && current.Active == active && (!active || current.KeyRef == key && maps.Equal(previous, ops) && reflect.DeepEqual(current.Review, review))
		if expected != current.Revision && !(same && expected == current.Revision-1) {
			return ErrConflict
		}
		if same && active && current.signerID != actor && expected == current.Revision {
			// Only a current CAS can renew a lost endorsement. A retry for the
			// previous revision cannot transfer ownership or restore witnesses.
			role, err := checkRole(ctx, tx, ws, current.signerID, true)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			same = role == "owner"
		}
		if same {
			out = current
			return nil
		}
		if !active {
			key, ops, review = current.KeyRef, previous, current.Review
		}
		revision := current.Revision + 1
		if _, e = tx.Exec(ctx, `INSERT INTO plume.runtime_gateway_route_baselines(source_id,revision,workspace_id,actor_id,active,key_ref,operations,review) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, source, revision, ws, actor, active, key, ops, review); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `DELETE FROM plume.runtime_gateway_baseline_witnesses WHERE source_id=$1 AND revision<$2`, source, revision); e != nil {
			return e
		}
		if revision > runtimeBaselineHistoryLimit {
			if _, e = tx.Exec(ctx, `DELETE FROM plume.runtime_gateway_route_baselines WHERE source_id=$1 AND revision<=$2`, source, revision-runtimeBaselineHistoryLimit); e != nil {
				return e
			}
		}
		out, _, e = readGatewayRouteBaseline(ctx, tx, ws, source)
		if e == nil && active && review != nil {
			e = registerContractWork(ctx, tx, ws, out)
		}
		return e
	})
	return out, storeError(err)
}
