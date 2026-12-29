package store

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/jackc/pgx/v5"
)

type ModelReleaseInput struct {
	PublicationID int64                       `json:"publicationId"`
	Projection    classificationml.Projection `json:"projection"`
}

type ModelReviewInput struct {
	Revision    int64  `json:"revision"`
	ModelDigest string `json:"modelDigest"`
	Decision    string `json:"decision"`
}

type ModelReview struct {
	Revision int64     `json:"revision"`
	Decision string    `json:"decision"`
	Reviewer int64     `json:"reviewer"`
	At       time.Time `json:"at"`
}

type ModelRelease struct {
	Own bool `json:"own"`
	ModelReleaseInput
	ID             int64                             `json:"id"`
	Creator        int64                             `json:"creator"`
	CreatedAt      time.Time                         `json:"createdAt"`
	SnapshotDigest string                            `json:"snapshotDigest"`
	Status         string                            `json:"status"`
	Revision       int64                             `json:"revision"`
	Metrics        []classificationml.ReleaseMetrics `json:"metrics"`
	Reviews        []ModelReview                     `json:"reviews"`
}

type ModelRegistry struct {
	Releases          []ModelRelease `json:"releases"`
	Rollouts          []ModelRollout `json:"rollouts"`
	Truncated         bool           `json:"truncated"`
	RolloutsTruncated bool           `json:"rolloutsTruncated"`
}

const modelReleaseQuery = `SELECT r.id,r.publication_id,r.projection,r.created_by,r.created_at,p.snapshot_digest,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('decision',decision,'revision',revision,'reviewer',reviewer_id,'at',reviewed_at) ORDER BY revision)
 FROM plume.classification_model_reviews WHERE workspace_id=r.workspace_id AND release_id=r.id),'[]'::jsonb)
 FROM plume.classification_model_releases r
 JOIN plume.classification_publications p ON (p.workspace_id,p.id)=(r.workspace_id,r.publication_id) WHERE r.workspace_id=$1 `

func scanModelRelease(row pgx.Row) (r ModelRelease, err error) {
	err = row.Scan(&r.ID, &r.PublicationID, &r.Projection, &r.Creator, &r.CreatedAt, &r.SnapshotDigest, &r.Reviews)
	if err != nil {
		return r, err
	}
	var ok bool
	r.Metrics, ok = r.Projection.Metrics()
	if !ok {
		return r, ErrConflict
	}
	r.Status = "pending"
	for _, review := range r.Reviews {
		r.Status, r.Revision = review.Decision, review.Revision
	}
	return
}

// Acquire the release lock before reading the review log in a fresh
// read-committed statement. A blocked transaction must observe a revocation.
func lockModelRelease(ctx context.Context, tx pgx.Tx, ws, id int64, write bool) (ModelRelease, error) {
	lock := " FOR SHARE"
	if write {
		lock = " FOR UPDATE"
	}
	var dummy int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM plume.classification_model_releases WHERE workspace_id=$1 AND id=$2`+lock, ws, id).Scan(&dummy); err != nil {
		return ModelRelease{}, err
	}
	return scanModelRelease(tx.QueryRow(ctx, modelReleaseQuery+"AND r.id=$2", ws, id))
}

func (s *Store) RegisterModelRelease(ctx context.Context, ws, actor int64, in ModelReleaseInput) (out ModelRelease, err error) {
	p := in.Projection
	if _, ok := p.Metrics(); !ok || in.PublicationID <= 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		var published bool
		if e = tx.QueryRow(ctx, `SELECT p.status='published' AND p.reviewed_by IS NOT NULL AND p.created_by<>p.reviewed_by
   AND EXISTS (SELECT FROM plume.classification_publication_items i WHERE i.workspace_id=p.workspace_id AND i.publication_id=p.id)
   FROM plume.classification_publications p WHERE p.workspace_id=$1 AND p.id=$2 FOR SHARE`, ws, in.PublicationID).Scan(&published); e != nil {
			return e
		}
		if !published {
			return ErrEvidenceRequired
		}
		_, e = tx.Exec(ctx, `INSERT INTO plume.classification_model_releases(workspace_id,publication_id,family_ref,version_ref,model_digest,projection,created_by)
  VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(workspace_id,family_ref,version_ref) DO NOTHING`, ws, in.PublicationID, p.FamilyRef, p.VersionRef, p.ModelDigest, p, actor)
		if e != nil {
			return e
		}
		out, e = scanModelRelease(tx.QueryRow(ctx, modelReleaseQuery+"AND r.family_ref=$2 AND r.version_ref=$3", ws, p.FamilyRef, p.VersionRef))
		if e != nil {
			return e
		}
		if !reflect.DeepEqual(out.ModelReleaseInput, in) {
			return ErrConflict
		}
		return nil
	})
	return out, storeError(err)
}

func (s *Store) ReviewModelRelease(ctx context.Context, ws, actor, id int64, in ModelReviewInput) (out ModelRelease, err error) {
	if id <= 0 || !classificationml.IsRef(in.ModelDigest) || !(in.Revision == 0 && (in.Decision == "approved" || in.Decision == "rejected") || in.Revision == 1 && in.Decision == "revoked") {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		r, e := lockModelRelease(ctx, tx, ws, id, true)
		if e != nil {
			return e
		}
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" && role != "reviewer" || r.Creator == actor && in.Decision != "revoked" {
			return ErrForbidden
		}
		if r.Projection.ModelDigest != in.ModelDigest {
			return ErrConflict
		}
		if r.Revision == in.Revision+1 && r.Status == in.Decision && r.Reviews[len(r.Reviews)-1].Reviewer == actor {
			out = r
			return nil
		}
		if r.Revision != in.Revision || in.Decision == "revoked" && r.Status != "approved" {
			return ErrConflict
		}
		if _, e = tx.Exec(ctx, `INSERT INTO plume.classification_model_reviews(workspace_id,release_id,revision,decision,reviewer_id)
    VALUES($1,$2,$3,$4,$5)`, ws, id, in.Revision+1, in.Decision, actor); e != nil {
			return e
		}
		out, e = scanModelRelease(tx.QueryRow(ctx, modelReleaseQuery+"AND r.id=$2", ws, id))
		return e
	})
	return out, storeError(err)
}

func (s *Store) ModelRegistry(ctx context.Context, ws, actor, before, beforeRollout int64) (out ModelRegistry, err error) {
	if before < 0 || beforeRollout < 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, modelReleaseQuery+"AND ($2::bigint=0 OR r.id<$2) ORDER BY r.id DESC LIMIT 51", ws, before)
		if e != nil {
			return e
		}
		out.Releases, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ModelRelease, error) { return scanModelRelease(row) })
		if e != nil {
			return e
		}
		for i := range out.Releases {
			out.Releases[i].Own = out.Releases[i].Creator == actor
		}
		if out.Truncated = len(out.Releases) > 50; out.Truncated {
			out.Releases = out.Releases[:50]
		}
		rows, e = tx.Query(ctx, modelRolloutQuery+" AND ($2::bigint=0 OR a.id<$2) ORDER BY a.id DESC LIMIT 101", ws, beforeRollout)
		if e != nil {
			return e
		}
		out.Rollouts, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ModelRollout, error) { return scanModelRollout(row) })
		if out.RolloutsTruncated = len(out.Rollouts) > 100; out.RolloutsTruncated {
			out.Rollouts = out.Rollouts[:100]
		}
		return e
	})
	return out, storeError(err)
}

func validateReleaseAuthority(ctx context.Context, tx pgx.Tx, ws, id int64) (ModelRelease, error) {
	r, e := lockModelRelease(ctx, tx, ws, id, false)
	if e != nil {
		return r, e
	}
	if r.Status != "approved" || len(r.Reviews) != 1 || r.Reviews[0].Reviewer == r.Creator {
		return r, ErrConflict
	}
	for i, user := range []int64{r.Creator, r.Reviews[0].Reviewer} {
		role, e := checkRole(ctx, tx, ws, user, true)
		if errors.Is(e, ErrNotFound) {
			return r, ErrEvidenceRequired
		}
		if e != nil {
			return r, e
		}
		if i == 0 && !checkEditor(role) || i == 1 && role != "reviewer" && role != "owner" {
			return r, ErrEvidenceRequired
		}
	}
	return r, nil
}
