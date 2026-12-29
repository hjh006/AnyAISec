package store

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/apisecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/jackc/pgx/v5"
)

func validContractReview(review *runtimesecurity.ContractScan, ops map[string]bool) bool {
	if review == nil {
		return true
	}
	if review.Engine != runtimesecurity.ContractEngine || !securityHex(review.VersionRef, 64) || !securityHex(review.Digest, 64) || len(review.Operations) != len(ops) || len(ops) > apisecurity.MaxOperations {
		return false
	}
	for id, deprecated := range ops {
		a, ok := review.Operations[id]
		if !ok || !securityHex(a.Digest, 64) || a.Sensitive < 0 || a.Sensitive > 3000 || a.Rules == nil || len(a.Rules) > 6 || !slices.IsSorted(a.Rules) {
			return false
		}
		switch a.Auth {
		case "required", "invalid", "anonymous", "unspecified":
		default:
			return false
		}
		for i, rule := range a.Rules {
			if apisecurity.CatalogFinding(rule).Code == "unknown" || i > 0 && a.Rules[i-1] == rule {
				return false
			}
		}
		has := func(k string) bool { return slices.Contains(a.Rules, k) }
		sensitive := has("sensitive_response_auth")
		if has("deprecated_operation") != deprecated || has("invalid_security") != (a.Auth == "invalid") ||
			has("authentication_review") != (!sensitive && (a.Auth == "unspecified" || a.Auth == "anonymous")) ||
			sensitive && a.Auth == "required" || (sensitive || has("credential_response")) && a.Sensitive == 0 {
			return false
		}
	}
	return true
}

func contractTarget(source int64, key, operation string) string {
	return assessmentDigest([]any{"openapi", source, key, operation})
}

func registerContractWork(ctx context.Context, tx pgx.Tx, ws int64, c RuntimeRouteBaselineRecord) error {
	var alerts []workSignal
	for id, op := range c.Review.Operations {
		for _, rule := range op.Rules {
			if apisecurity.CatalogFinding(rule).Severity != "high" {
				continue
			}
			alerts = append(alerts, workSignal{Kind: "contract", Target: contractTarget(c.SourceID, c.KeyRef, id), SourceID: c.Revision, Ref: id, Signal: rule, Priority: 1})
			break
		}
	}
	return openSecurityWork(ctx, tx, ws, 0, alerts)
}

type ContractHistory struct {
	SourceID   int64             `json:"sourceId"`
	Revision   int64             `json:"revision"`
	Previous   int64             `json:"previous,omitempty"`
	Comparison string            `json:"comparison"`
	Versions   []ContractVersion `json:"versions"`
	Operations []ContractChange  `json:"operations"`
}

type ContractVersion struct {
	Revision   int64     `json:"revision"`
	Active     bool      `json:"active"`
	UpdatedAt  time.Time `json:"updatedAt"`
	Count      int       `json:"count"`
	Engine     string    `json:"engine,omitempty"`
	VersionRef string    `json:"versionRef,omitempty"`
	Digest     string    `json:"digest,omitempty"`
}

type ContractChange struct {
	Method   string                         `json:"method"`
	RouteRef string                         `json:"routeRef"`
	Status   string                         `json:"status"`
	SeenAt   *time.Time                     `json:"seenAt,omitempty"`
	CaseID   int64                          `json:"caseId,omitempty"`
	WorkID   int64                          `json:"workId,omitempty"`
	Before   *runtimesecurity.OperationScan `json:"before,omitempty"`
	After    *runtimesecurity.OperationScan `json:"after,omitempty"`
}

type contractHistoricalRow struct {
	version ContractVersion
	key     string
	ops     map[string]bool
	review  *runtimesecurity.ContractScan
}

func (c contractHistoricalRow) scan(id string) *runtimesecurity.OperationScan {
	if c.review == nil {
		return nil
	}
	s, ok := c.review.Operations[id]
	if !ok {
		return nil
	}
	return &s
}

// Keys are stable only in one customer epoch. An inactive or rotated
// baseline is never treated as removal or proof of remediation.
func (o *ContractHistory) compare(current, previous contractHistoricalRow, include bool) {
	o.Comparison = "first"
	if include {
		o.Previous = previous.version.Revision
		switch {
		case !current.version.Active || !previous.version.Active:
			o.Comparison = "inactive"
		case current.key != previous.key:
			o.Comparison = "key_changed"
		case current.review == nil || previous.review == nil:
			o.Comparison = "routes_only"
		case current.review.Engine != previous.review.Engine:
			o.Comparison = "engine_changed"
		default:
			o.Comparison = "comparable"
		}
	}
	ids := maps.Clone(current.ops)
	if o.Comparison == "comparable" || o.Comparison == "routes_only" {
		maps.Copy(ids, previous.ops)
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		method, route, _ := strings.Cut(id, ":")
		item := ContractChange{Method: method, RouteRef: route, Status: "baseline", After: current.scan(id)}
		if o.Comparison == "comparable" || o.Comparison == "routes_only" {
			item.Before = previous.scan(id)
			old, before := previous.ops[id]
			now, after := current.ops[id]
			switch {
			case !before:
				item.Status = "added"
			case !after:
				item.Status = "removed"
			case old != now || o.Comparison == "comparable" && !reflect.DeepEqual(item.Before, item.After):
				item.Status = "changed"
			default:
				item.Status = "unchanged"
			}
		}
		o.Operations = append(o.Operations, item)
	}
}

func (s *Store) ContractHistory(ctx context.Context, ws, actor, source, revision int64) (out ContractHistory, err error) {
	if source <= 0 || revision < 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		rows, e := tx.Query(ctx, `SELECT revision,active,updated_at,key_ref,operations,review FROM plume.runtime_gateway_route_baselines
   WHERE workspace_id=$1 AND source_id=$2 ORDER BY revision DESC LIMIT $3`, ws, source, runtimeBaselineHistoryLimit)
		if e != nil {
			return e
		}
		records, e := pgx.CollectRows(rows, func(row pgx.CollectableRow) (r contractHistoricalRow, err error) {
			v := &r.version
			err = row.Scan(&v.Revision, &v.Active, &v.UpdatedAt, &r.key, &r.ops, &r.review)
			v.Count = len(r.ops)
			if r.review != nil {
				v.Engine = r.review.Engine
				v.VersionRef = r.review.VersionRef
				v.Digest = r.review.Digest
			}
			return
		})
		if e != nil {
			return e
		}
		index := -1
		for i, r := range records {
			out.Versions = append(out.Versions, r.version)
			if revision == r.version.Revision || revision == 0 && i == 0 {
				index = i
			}
		}
		if index < 0 {
			return ErrNotFound
		}
		current := records[index]
		out.SourceID, out.Revision = source, current.version.Revision
		previous := contractHistoricalRow{}
		if index+1 < len(records) {
			previous = records[index+1]
		}
		out.compare(current, previous, previous.version.Revision > 0)
		// Observations belong to the current endorsement only. Never attach a
		// witness to a prior revision just because its path reference matches.
		if index != 0 || !current.version.Active {
			return nil
		}
		return out.enrich(ctx, tx, ws, current.key)
	})
	return out, storeError(err)
}

func (o *ContractHistory) enrich(ctx context.Context, tx pgx.Tx, ws int64, key string) error {
	lookup := make(map[string]int)
	var ids, targets []string
	for i, op := range o.Operations {
		id := op.Method + ":" + op.RouteRef
		lookup[id] = i
		ids = append(ids, id)
		targets = append(targets, contractTarget(o.SourceID, key, id))
	}
	rows, err := tx.Query(ctx, `WITH valid AS (
  SELECT w.method||':'||w.contract_route_ref AS id,max(w.seen_at) AS seen
  FROM plume.runtime_gateway_route_baselines b
  JOIN plume.runtime_security_sources s ON s.id=b.source_id AND s.workspace_id=b.workspace_id
  JOIN plume.memberships a ON a.workspace_id=b.workspace_id AND a.user_id=b.actor_id AND a.role='owner'
  JOIN plume.memberships z ON z.workspace_id=b.workspace_id AND z.user_id=s.actor_id AND z.role='owner'
  JOIN plume.runtime_gateway_baseline_witnesses w USING(source_id,revision)
  LEFT JOIN plume.runtime_gateway_baseline_witnesses barrier
   ON (barrier.source_id,barrier.revision)=(b.source_id,b.revision) AND barrier.method='' AND barrier.route_key=''
  WHERE b.workspace_id=$1 AND b.source_id=$2 AND b.revision=$3 AND b.active AND s.kind='gateway' AND s.revoked_at IS NULL
   AND s.last_seen>=now()-interval '24 hours' AND w.contract_route_ref<>'' AND w.seen_at BETWEEN now()-interval '24 hours' AND now()
   AND (barrier.seen_at IS NULL OR w.seen_at>barrier.seen_at) GROUP BY 1)
 SELECT t.id,v.seen,coalesce(i.id,0),coalesce(i.case_id,0)
 FROM unnest($4::text[],$5::text[]) t(id,target) LEFT JOIN valid v ON v.id=t.id
 LEFT JOIN plume.security_work_items i ON i.workspace_id=$1 AND i.kind='contract' AND i.target_digest=t.target AND i.state<>'closed'
 AND i.opened_at>now()-(SELECT result_retention_days FROM plume.workspaces WHERE id=$1)*interval '24 hours'`, ws, o.SourceID, o.Revision, ids, targets)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var seen *time.Time
		var work, caseID int64
		if e := rows.Scan(&id, &seen, &work, &caseID); e != nil {
			return e
		}
		item := &o.Operations[lookup[id]]
		item.SeenAt, item.WorkID, item.CaseID = seen, work, caseID
	}
	return rows.Err()
}
