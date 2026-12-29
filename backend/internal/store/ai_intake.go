package store

import (
	"context"
	"fmt"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// PublishAISecurity takes this lock before replacing the catalog. Both
// registration paths must read the catalog after the lock, never before it.
func lockAIIntake(ctx context.Context, tx pgx.Tx, ws int64) error {
	_, err := tx.Exec(ctx, `SELECT id FROM plume.workspaces WHERE id=$1 FOR UPDATE`, ws)
	return err
}
func (s *Store) RegisterAIIntake(ctx context.Context, ws, actor int64, req receipt.AIIntakeRegistration) (out receipt.AIIntakePlan, err error) {
	if req.PublishedRevision < 0 || len(req.Bindings) > 100 || len(req.Bindings) > 0 && req.PublishedRevision < 1 || req.Apply && len(req.Bindings) == 0 {
		return out, ErrInvalid
	}
	selected := map[int]bool{}
	digests := map[string]bool{}
	for _, b := range req.Bindings {
		if b.Application < 1 || !digestPattern.MatchString(b.TokenDigest) || selected[b.Application] || digests[b.TokenDigest] {
			return out, ErrInvalid
		}
		selected[b.Application], digests[b.TokenDigest] = true, true
	}
	out.Assignments = []receipt.AIIntakeAssignment{}
	out.NeedsBinding = []int{}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		// Serialize with individual enrolment and publication. Do not rotate,
		// replace or revoke a customer node to make capacity available.
		if req.Apply {
			if e := lockAIIntake(ctx, tx, ws); e != nil {
				return e
			}
		}
		if e := tx.QueryRow(ctx, `SELECT published_revision FROM plume.ai_security_configurations WHERE workspace_id=$1 AND published_revision>0 FOR SHARE`, ws).Scan(&out.PublishedRevision); e != nil {
			return e
		}
		if req.PublishedRevision != 0 && req.PublishedRevision != out.PublishedRevision {
			return ErrConflict
		}
		c, digest, e := publishedAISecurityCatalog(ctx, tx, ws)
		if e != nil {
			return e
		}
		if aisecurity.ValidateConfig(c) != nil {
			return ErrConflict
		}
		if e = tx.QueryRow(ctx, `SELECT 100-count(*) FROM plume.ai_security_runtime_sources WHERE workspace_id=$1 AND revoked_at IS NULL`, ws).Scan(&out.RemainingSlots); e != nil {
			return e
		}
		asOf, e := aiSnapshotTime(ctx, tx)
		if e != nil {
			return e
		}
		_, coverage, e := readAIPublishedCoverage(ctx, tx, ws, asOf)
		if e != nil {
			return e
		}
		missing := map[int]bool{}
		for n, a := range c.Applications {
			if a.Enabled && (coverage[a.ID] == nil || coverage[a.ID].IntakeReadySources == 0) {
				out.NeedsBinding = append(out.NeedsBinding, n+1)
				missing[n+1] = true
			}
		}
		created := []receipt.AIIntakeAssignment{}
		for _, b := range req.Bindings {
			if b.Application > len(c.Applications) || !c.Applications[b.Application-1].Enabled {
				return ErrInvalid
			}
			a := c.Applications[b.Application-1]
			item := receipt.AIIntakeAssignment{Application: b.Application}
			if !missing[b.Application] {
				e = tx.QueryRow(ctx, `SELECT id FROM plume.ai_security_runtime_sources WHERE workspace_id=$1 AND created_by=$2 AND token_hash=$3 AND revoked_at IS NULL AND application_id=$4 AND catalog_digest=$5 AND receipt_count<$6`, ws, actor, b.TokenDigest, a.ID, digest, aiRuntimeReceiptLimit).Scan(&item.SourceID)
				if e == pgx.ErrNoRows {
					return ErrConflict
				}
				if e != nil {
					return e
				}
			} else {
				if out.RemainingSlots <= 0 {
					return ErrAIRuntimeSourceLimit
				}
				out.RemainingSlots--
				if req.Apply {
					e = tx.QueryRow(ctx, `INSERT INTO plume.ai_security_runtime_sources(workspace_id,created_by,name,application_id,catalog_digest,token_hash)
      VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, ws, actor, fmt.Sprintf("receipt-v%d-app-%d", out.PublishedRevision, b.Application), a.ID, digest, b.TokenDigest).Scan(&item.SourceID)
					if e != nil {
						return e
					}
					item.Created = true
					created = append(created, item)
				}
			}
			out.Assignments = append(out.Assignments, item)
		}
		if len(created) > 0 {
			out.NeedsBinding = slices.DeleteFunc(out.NeedsBinding, func(n int) bool { return selected[n] })
			if e = identityAudit(ctx, tx, ws, actor, "gateway.intake_registered", "ai_runtime", created); e != nil {
				return e
			}
			if e = queueControlCheck(ctx, tx, ws); e != nil {
				return e
			}
		}
		return nil
	})
	return out, storeError(err)
}
