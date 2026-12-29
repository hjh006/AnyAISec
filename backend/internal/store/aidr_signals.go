package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

// Only closed vocabularies and workspace-scoped references reach the console.
// Signal receipt and gateway enforcement are intentionally independent.
type AIDRSignal struct {
	ID         int64     `json:"id"`
	SourceID   int64     `json:"sourceId"`
	EntityRef  string    `json:"entityRef"`
	Source     string    `json:"source"`
	Kind       string    `json:"kind"`
	Severity   string    `json:"severity"`
	Product    string    `json:"product"`
	ObservedAt time.Time `json:"observedAt"`
}

func validAIDRSource(in OperationsSourceInput) bool {
	return collector.ValidCatalogAlias("source", in.Name) && checkOwnerResult(in.OwnerTeam) != "未登记责任组" &&
		slices.Contains([]string{"endpoint", "edr", "xdr", "siem", "identity"}, in.SignalChannel)
}

func (s *Store) ReceiveAIDRSignal(ctx context.Context, digest string, r aidrsignal.Report) (aidrsignal.Receipt, error) {
	var out aidrsignal.Receipt
	if !r.Valid() {
		return out, ErrInvalid
	}
	r.ObservedAt = r.ObservedAt.UTC().Truncate(time.Microsecond)
	e := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		src, ws, _, err := operationsSourceActor(ctx, tx, "aidr", digest)
		if err != nil {
			return err
		}
		if src.Scope.Source != r.Channel() {
			return ErrForbidden
		}
		// Recheck authorization and freshness under the source lock. Count each
		// distinct accepted event once, including concurrent lost-reply retries.
		if err = tenantAccepting(ctx, tx, ws); err != nil {
			return err
		}
		var now time.Time
		if err = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return err
		}
		if !r.ObservedAt.After(now.Add(-24*time.Hour)) || r.ObservedAt.After(now.Add(time.Minute)) {
			return ErrInvalid
		}
		var same bool
		err = tx.QueryRow(ctx, `SELECT id,received_at,entity_ref=$4 AND source=$5 AND kind=$6 AND severity=$7 AND product=$8 AND observed_at=$9
   FROM plume.aidr_signals WHERE workspace_id=$1 AND source_id=$2 AND event_ref=$3`,
			ws, src.ID, r.EventRef, r.EntityRef, r.Source, r.Kind, r.Severity, r.Product, r.ObservedAt).Scan(&out.ID, &out.ReceivedAt, &same)
		if err == nil {
			if !same {
				return ErrConflict
			}
			out.Replayed = true
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err = useTenantQuota(ctx, tx, ws, "observation", 1); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `INSERT INTO plume.aidr_signals(workspace_id,source_id,event_ref,entity_ref,source,kind,severity,product,observed_at)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id,received_at`,
			ws, src.ID, r.EventRef, r.EntityRef, r.Source, r.Kind, r.Severity, r.Product, r.ObservedAt).Scan(&out.ID, &out.ReceivedAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE plume.operations_sources SET last_seen=$3 WHERE workspace_id=$1 AND id=$2`, ws, src.ID, out.ReceivedAt)
		return err
	})
	if e != nil {
		return aidrsignal.Receipt{}, storeError(e)
	}
	out.EventRef = r.EventRef
	return out, nil
}

// Caller verifies workspace permission in the same transaction. Logical expiry
// is independent of the worker backlog and the requested investigation range.
func readAIDRSignals(ctx context.Context, tx pgx.Tx, ws int64, since time.Time, limit int) ([]AIDRSignal, error) {
	if limit <= 0 || limit > 10001 {
		return nil, ErrInvalid
	}
	rows, e := tx.Query(ctx, `SELECT id,source_id,entity_ref,source,kind,severity,product,observed_at
  FROM plume.aidr_signals WHERE workspace_id=$1 AND observed_at >= $2
   AND observed_at > transaction_timestamp()-interval '168 hours'
   AND observed_at <= transaction_timestamp()
  ORDER BY observed_at DESC,id DESC LIMIT $3`, ws, since, limit)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AIDRSignal])
}

func (s *Store) PruneExpiredAIDRSignals(ctx context.Context) (int64, error) {
	deleted, e := s.pool.Exec(ctx, `DELETE FROM plume.aidr_signals WHERE id IN (
  SELECT id FROM plume.aidr_signals WHERE observed_at<=statement_timestamp()-interval '168 hours'
  ORDER BY observed_at,id LIMIT 500 FOR UPDATE SKIP LOCKED)`)
	return deleted.RowsAffected(), e
}
