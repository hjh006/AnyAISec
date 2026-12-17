package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// The estimate deliberately reports references, not speculative byte savings.
type AssessmentStorage struct {
	Receipts int64 `json:"receipts"`
	Inline   int64 `json:"inline"`
	Bodies   int64 `json:"bodies"`
	Shared   int64 `json:"shared"`
}

func assessmentStorage(ctx context.Context, tx pgx.Tx, ws int64) (s AssessmentStorage, err error) {
	err = tx.QueryRow(ctx, `WITH refs AS (
  SELECT payload_id,count(*) n FROM plume.catalog_assessment_receipts WHERE workspace_id=$1 GROUP BY payload_id)
 SELECT coalesce(sum(n),0),coalesce(sum(n) FILTER (WHERE payload_id IS NULL),0),
 count(payload_id),coalesce(sum(n-1) FILTER (WHERE payload_id IS NOT NULL),0) FROM refs`, ws).Scan(&s.Receipts, &s.Inline, &s.Bodies, &s.Shared)
	return
}

type AssessmentCompaction struct {
	Rows        int   `json:"rows"`
	StoredBytes int64 `json:"storedBytes"`
	LastID      int64 `json:"lastId"`
	Applied     bool  `json:"applied"`
	More        bool  `json:"more"`
}

// Compact only one bounded page. Retry from zero after an interruption or use
// LastID to continue. A preview never locks evidence or writes any data.
func (s *Store) CompactAssessments(ctx context.Context, slug string, after int64, apply bool) (out AssessmentCompaction, err error) {
	if after < 0 || slug == "" {
		return out, ErrInvalid
	}
	opts := pgx.TxOptions{AccessMode: pgx.ReadOnly}
	if apply {
		opts.AccessMode = pgx.ReadWrite
	}
	err = pgx.BeginTxFunc(ctx, s.pool, opts, func(tx pgx.Tx) error {
		var ws int64
		if e := tx.QueryRow(ctx, `SELECT id FROM plume.workspaces WHERE slug=$1`, slug).Scan(&ws); e != nil {
			return storeError(e)
		}
		q := `SELECT id, pg_column_size(assessment) FROM plume.catalog_assessment_receipts WHERE workspace_id=$1 AND id>$2 AND payload_id IS NULL ORDER BY id LIMIT 251`
		if apply {
			if _, e := tx.Exec(ctx, `SET LOCAL lock_timeout='2s'`); e != nil {
				return e
			}
			q += " FOR UPDATE"
		}
		rows, e := tx.Query(ctx, q, ws, after)
		if e != nil {
			return e
		}
		// Bound pages by stored size as well as row count. A single unusually
		// large value gets its own page to keep the cursor advancing.
		var ids []int64
		for rows.Next() {
			var id, size int64
			if e := rows.Scan(&id, &size); e != nil {
				rows.Close()
				return e
			}
			if len(ids) == 250 || len(ids) > 0 && out.StoredBytes+size > 8<<20 {
				out.More = true
				break
			}
			ids = append(ids, id)
			out.StoredBytes += size
		}
		rows.Close()
		if e := rows.Err(); e != nil {
			return e
		}
		if len(ids) == 0 {
			return nil
		}
		out.LastID = ids[len(ids)-1]
		out.Rows = len(ids)
		if !apply {
			return nil
		}
		// Compare the complete original and reconstructed records, including
		// identity and timestamps, before committing this page.
		fingerprint := func() (string, error) {
			var sum string
			e := tx.QueryRow(ctx, `SELECT encode(sha256(convert_to(string_agg(
     encode(sha256(convert_to(to_jsonb(a)::text,'UTF8')),'hex'),'' ORDER BY id),'UTF8')),'hex')
     FROM plume.catalog_classification_assessments a WHERE workspace_id=$1 AND id=ANY($2)`, ws, ids).Scan(&sum)
			return sum, e
		}
		before, e := fingerprint()
		if e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.catalog_classification_assessments SET assessment=assessment WHERE workspace_id=$1 AND id=ANY($2)`, ws, ids)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != int64(len(ids)) {
			return ErrConflict
		}
		verify, e := fingerprint()
		if e != nil {
			return e
		}
		if before != verify {
			return ErrConflict
		}
		out.Applied = true
		return nil
	})
	if err != nil {
		return AssessmentCompaction{}, err
	}
	return out, nil
}
