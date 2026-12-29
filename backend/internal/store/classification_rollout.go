package store

import (
	"context"
	"crypto/hmac"
	"errors"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/jackc/pgx/v5"
)

type ModelRolloutInput struct {
	DeliveryID         int64  `json:"deliveryId"`
	NodeRef            string `json:"nodeRef"`
	ExpectedGeneration int64  `json:"expectedGeneration"`
	ModelDigest        string `json:"modelDigest"`
	Action             string `json:"action"`
}

type ModelRollout struct {
	ID             int64      `json:"id"`
	ReleaseID      int64      `json:"releaseId"`
	DeliveryID     int64      `json:"deliveryId"`
	TargetID       int64      `json:"targetId"`
	TargetRevision int64      `json:"targetRevision"`
	ModelDigest    string     `json:"modelDigest"`
	NodeRef        string     `json:"nodeRef"`
	Generation     int64      `json:"generation"`
	RequestedBy    int64      `json:"requestedBy"`
	RequestedAt    time.Time  `json:"requestedAt"`
	Action         string     `json:"action"`
	Status         string     `json:"status"`
	ReceivedAt     *time.Time `json:"receivedAt,omitempty"`
	ReceiptDigest  string     `json:"receiptDigest,omitempty"`
	LastCheckAt    *time.Time `json:"lastCheckAt,omitempty"`
	LastOutcome    string     `json:"lastOutcome,omitempty"`
	Confirmed      bool       `json:"confirmed"`
	Latest         bool       `json:"latest"`
	Authorized     bool       `json:"authorized"`
}

type ModelAdoption struct {
	IssuedAt     int64  `json:"issuedAt"`
	Challenge    string `json:"challenge"`
	AssignmentID int64  `json:"assignmentId"`
	Generation   int64  `json:"generation"`
	NodeRef      string `json:"nodeRef"`
	ModelDigest  string `json:"modelDigest"`
	Status       string `json:"status"`
}

const modelRolloutQuery = `SELECT a.id,a.release_id,a.delivery_id,a.target_id,a.target_revision,r.model_digest,a.node_ref,a.generation,
 a.requested_by,a.requested_at,a.action,a.status,a.received_at,a.receipt_digest,a.last_check_at,a.last_outcome,
 COALESCE(a.last_outcome='adopted' AND a.last_check_at>clock_timestamp()-interval '2 minutes',false),
 NOT EXISTS(SELECT FROM plume.classification_model_rollouts x WHERE x.workspace_id=a.workspace_id AND x.target_id=a.target_id AND x.generation>a.generation),
 t.enabled AND t.revision=a.target_revision AND d.status='accepted'
 AND EXISTS(SELECT FROM plume.memberships m WHERE m.workspace_id=a.workspace_id AND m.user_id=t.created_by AND m.role='owner')
 AND EXISTS(SELECT FROM plume.memberships m WHERE m.workspace_id=a.workspace_id AND m.user_id=a.requested_by AND m.role='owner')
 AND EXISTS(SELECT FROM plume.memberships m WHERE m.workspace_id=a.workspace_id AND m.user_id=r.created_by AND m.role IN ('owner','operator'))
 AND EXISTS(SELECT FROM plume.classification_model_reviews v JOIN plume.memberships m ON m.workspace_id=v.workspace_id
  AND m.user_id=v.reviewer_id AND m.role IN('owner','reviewer')
  WHERE v.workspace_id=a.workspace_id AND v.release_id=r.id AND v.decision='approved')
 AND NOT EXISTS(SELECT FROM plume.classification_model_reviews v WHERE v.workspace_id=a.workspace_id AND v.release_id=r.id AND v.decision='revoked')
 FROM plume.classification_model_rollouts a
 JOIN plume.classification_model_releases r ON (r.workspace_id,r.id)=(a.workspace_id,a.release_id)
 JOIN plume.classification_delivery_targets t ON (t.workspace_id,t.id)=(a.workspace_id,a.target_id)
 JOIN plume.classification_deliveries d ON d.id=a.delivery_id AND d.workspace_id=a.workspace_id AND d.target_id=t.id
 AND d.resource_kind='classification_publication' AND d.resource_id=r.publication_id
 WHERE a.workspace_id=$1 `

func scanModelRollout(row pgx.Row) (a ModelRollout, e error) {
	e = row.Scan(&a.ID, &a.ReleaseID, &a.DeliveryID, &a.TargetID, &a.TargetRevision, &a.ModelDigest, &a.NodeRef, &a.Generation, &a.RequestedBy, &a.RequestedAt, &a.Action, &a.Status, &a.ReceivedAt, &a.ReceiptDigest, &a.LastCheckAt, &a.LastOutcome, &a.Confirmed, &a.Latest, &a.Authorized)
	a.Confirmed = a.Confirmed && a.Latest && a.Authorized
	return
}
func latestModelRollout(ctx context.Context, tx pgx.Tx, ws, target int64, lock bool) (ModelRollout, error) {
	q := modelRolloutQuery + "AND a.target_id=$2 ORDER BY a.generation DESC LIMIT 1"
	if lock {
		q += " FOR UPDATE OF a"
	}
	return scanModelRollout(tx.QueryRow(ctx, q, ws, target))
}

func (s *Store) RequestModelRollout(ctx context.Context, ws, actor, release int64, in ModelRolloutInput) (out ModelRollout, err error) {
	if release < 1 || in.DeliveryID < 1 || in.ExpectedGeneration < 0 || !classificationml.IsRef(in.ModelDigest) || !classificationml.IsRef(in.NodeRef) || in.Action != "adopt" && in.Action != "rollback" {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var target, revision, pub, issuer int64
		e := tx.QueryRow(ctx, `SELECT t.id,t.revision,d.resource_id,t.created_by FROM plume.classification_delivery_targets t
   JOIN plume.classification_deliveries d ON d.workspace_id=t.workspace_id AND t.id=d.target_id AND t.revision=d.target_revision
   WHERE t.workspace_id=$1 AND d.id=$2 AND d.status='accepted' AND d.resource_kind='classification_publication' AND t.enabled FOR UPDATE OF t`, ws, in.DeliveryID).Scan(&target, &revision, &pub, &issuer)
		if e != nil {
			return e
		}
		if e = runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		if e = runtimeOwner(ctx, tx, ws, issuer); e != nil {
			return e
		}
		r, e := validateReleaseAuthority(ctx, tx, ws, release)
		if e != nil {
			return e
		}
		if r.PublicationID != pub || r.Projection.ModelDigest != in.ModelDigest {
			return ErrConflict
		}
		prev, e := latestModelRollout(ctx, tx, ws, target, false)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if prev.Generation != in.ExpectedGeneration {
			if prev.Generation == in.ExpectedGeneration+1 && prev.NodeRef == in.NodeRef && prev.ReleaseID == release && prev.Action == in.Action && prev.DeliveryID == in.DeliveryID && prev.RequestedBy == actor {
				out = prev
				return nil
			}
			return ErrConflict
		}
		// A target selects a single managed node. Rebinding requires an
		// independently rotated target and fresh accepted publication delivery.
		if prev.Generation > 0 && prev.TargetRevision == revision && prev.NodeRef != in.NodeRef {
			return ErrConflict
		}
		if in.Action == "rollback" {
			var adopted bool
			e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.classification_model_rollouts
    WHERE workspace_id=$1 AND target_id=$2 AND node_ref=$3 AND release_id=$4 AND status='adopted' AND generation<$5)`, ws, target, in.NodeRef, release, prev.Generation).Scan(&adopted)
			if e != nil {
				return e
			}
			if !adopted || prev.ReleaseID == release {
				return ErrEvidenceRequired
			}
		}
		if _, e = tx.Exec(ctx, `INSERT INTO plume.classification_model_rollouts(workspace_id,release_id,target_id,target_revision,delivery_id,node_ref,generation,action,requested_by)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, ws, release, target, revision, in.DeliveryID, in.NodeRef, prev.Generation+1, in.Action, actor); e != nil {
			return e
		}
		out, e = latestModelRollout(ctx, tx, ws, target, false)
		return e
	})
	return out, storeError(err)
}

func adoptionChallenge(k flowResultKey, a ModelAdoption) string {
	return k.ref("model-authorization", assessmentDigest([]any{a.AssignmentID, a.Generation, a.NodeRef, a.ModelDigest, a.IssuedAt}))
}

func (s *Store) DesiredModel(ctx context.Context, token, node string) (out ModelAdoption, err error) {
	if !classificationml.IsRef(node) || !classificationml.IsRef(token) {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		target, ws, e := classificationDeliveryActor(ctx, tx, token)
		if e != nil {
			return e
		}
		a, e := latestModelRollout(ctx, tx, ws, target.ID, false)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		if a.NodeRef != node || a.TargetRevision != target.Revision || !a.Authorized || a.Status == "failed" || a.Status == "unknown" {
			return nil
		}
		if _, e = validateReleaseAuthority(ctx, tx, ws, a.ReleaseID); e != nil {
			return e
		}
		k, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		var at time.Time
		if e = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&at); e != nil {
			return e
		}
		out = ModelAdoption{AssignmentID: a.ID, Generation: a.Generation, NodeRef: a.NodeRef, ModelDigest: a.ModelDigest, Status: a.Status, IssuedAt: at.UnixMicro()}
		out.Challenge = adoptionChallenge(k, out)
		return nil
	})
	return out, storeError(err)
}

// The desired-state challenge cannot attest to a locally activated model. Issue
// an independent, short-lived permission only after the node has checked and
// staged that artifact. Do not turn a permission into an adoption receipt.
func activationChallenge(k flowResultKey, a ModelAdoption) string {
	return k.ref("model-activation", adoptionChallenge(k, a))
}

func (s *Store) ReceiveModelAdoption(ctx context.Context, token string, in ModelAdoption) (permit *ModelAdoption, err error) {
	if !classificationml.IsRef(token) || !classificationml.IsRef(in.NodeRef) || !classificationml.IsRef(in.ModelDigest) || in.IssuedAt < 1 || in.Challenge == "" || in.AssignmentID < 1 || in.Generation < 1 ||
		in.Status != "prepared" && in.Status != "adopted" && in.Status != "failed" && in.Status != "unknown" {
		return nil, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		target, ws, e := classificationDeliveryActor(ctx, tx, token)
		if e != nil {
			return e
		}
		a, e := latestModelRollout(ctx, tx, ws, target.ID, true)
		if e != nil {
			return e
		}
		if a.ID != in.AssignmentID || a.NodeRef != in.NodeRef || a.Generation != in.Generation || a.ModelDigest != in.ModelDigest || !a.Authorized || a.TargetRevision != target.Revision {
			return ErrConflict
		}
		if e = runtimeOwner(ctx, tx, ws, a.RequestedBy); e != nil {
			return e
		}
		if _, e = validateReleaseAuthority(ctx, tx, ws, a.ReleaseID); e != nil {
			return e
		}
		k, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		desired := hmac.Equal([]byte(in.Challenge), []byte(adoptionChallenge(k, in)))
		activation := hmac.Equal([]byte(in.Challenge), []byte(activationChallenge(k, in)))
		if (!desired && !activation) || (in.Status == "prepared" && !desired) || (in.Status == "adopted" && !activation) {
			return ErrConflict
		}
		at := time.UnixMicro(in.IssuedAt)
		var now time.Time
		if e = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); e != nil {
			return e
		}
		if at.After(now) || now.Sub(at) > time.Minute || a.LastCheckAt != nil && at.Before(*a.LastCheckAt) {
			return ErrConflict
		}
		if a.LastCheckAt != nil && at.Equal(*a.LastCheckAt) {
			if in.Status != a.LastOutcome {
				return ErrConflict
			}
			return nil
		}
		if a.Status != "requested" && a.Status != "adopted" {
			return ErrConflict
		}
		if in.Status == "prepared" {
			grant := in
			grant.Status = "authorized"
			grant.Challenge = activationChallenge(k, in)
			permit = &grant
			return nil
		}
		_, e = tx.Exec(ctx, `UPDATE plume.classification_model_rollouts SET
          status=CASE WHEN status='requested' THEN $3 ELSE status END,
          received_at=coalesce(received_at,clock_timestamp()),
          receipt_digest=CASE WHEN status='requested' THEN $4 ELSE receipt_digest END,
          last_check_at=$5,last_outcome=$3 WHERE workspace_id=$1 AND id=$2`, ws, a.ID, in.Status, assessmentDigest(in), at)
		return e
	})
	if err != nil {
		return nil, storeError(err)
	}
	return permit, nil
}
