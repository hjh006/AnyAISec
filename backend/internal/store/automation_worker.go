package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type WorkerRecovery struct {
	WorkerFailures int        `json:"workerFailures,omitempty"`
	WorkerRetryAt  *time.Time `json:"workerRetryAt,omitempty"`
}

// Each selector locks one eligible row with SKIP LOCKED. Do the work in a
// savepoint so failure rolls back all partial writes, while the outer row lock
// protects its retry deadline. Failure state contains no error text.
func (s *Store) runDue(ctx context.Context, limit, maximum int, isolation pgx.TxIsoLevel, table, selector string,
	handle func(pgx.Tx, int64, int64, int64) error) (int, error) {
	if limit < 1 || limit > maximum {
		return 0, ErrInvalid
	}
	retrySQL := `UPDATE ` + pgx.Identifier{"plume", table}.Sanitize() + `
        SET worker_retry_at=clock_timestamp()+make_interval(secs=>least(3600,30*(1<<least(worker_failures,7)))),
            worker_failures=least(worker_failures+1,1000000)
        WHERE workspace_id=$1 AND id=$2`
	completed := 0
	var first error
	for range limit {
		var ws, id, actor int64
		var failed error
		e := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: isolation}, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, selector).Scan(&ws, &id, &actor)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			failed = pgx.BeginFunc(ctx, tx, func(job pgx.Tx) error {
				if _, err := job.Exec(ctx, "SET LOCAL lock_timeout='1s'"); err != nil {
					return err
				}
				return handle(job, ws, id, actor)
			})
			if failed == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_, err = tx.Exec(ctx, retrySQL, ws, id)
			return err
		})
		if e != nil {
			return completed, storeError(e)
		}
		if id == 0 {
			break
		}
		if failed == nil {
			completed++
		} else if first == nil {
			first = storeError(failed)
		}
	}
	return completed, first
}
