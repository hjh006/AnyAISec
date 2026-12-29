package store

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"time"

	ci "github.com/hjh006/scarlet-plume/backend/internal/componentinventory"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

type ComponentTarget struct {
	Subject      ci.Subject `json:"subject"`
	AssetID      string     `json:"assetId"`
	Publisher    string     `json:"publisher"`
	Applications []string   `json:"applications"`
	Trusted      bool       `json:"trusted"`
	Status       string     `json:"status"`
	LastObserved *time.Time `json:"lastObserved,omitempty"`
	publicKey    ed25519.PublicKey
}
type ComponentVersion struct {
	ID         int64         `json:"id"`
	ActorID    int64         `json:"actorId"`
	ReceivedAt time.Time     `json:"receivedAt"`
	Digest     string        `json:"digest"`
	Result     ci.Inventory  `json:"result"`
	Summary    ci.Summary    `json:"summary"`
	Comparison ci.Comparison `json:"comparison"`
	Status     string        `json:"status"`
	publicKey  ed25519.PublicKey
}
type ComponentPage struct {
	Targets  []ComponentTarget  `json:"targets"`
	Versions []ComponentVersion `json:"versions"`
	Selected string             `json:"selected,omitempty"`
	More     bool               `json:"more"`
}
type ComponentReceipt struct {
	ID       int64  `json:"id"`
	Digest   string `json:"digest"`
	Replayed bool   `json:"replayed"`
}

func componentTargets(c aisecurity.Config, key flowResultKey, digest string) []ComponentTarget {
	out := []ComponentTarget{}
	policy := c.Policy.ArtifactProvenance
	if policy == nil {
		return out
	}
	keys := map[string]ed25519.PublicKey{}
	for _, p := range policy.Publishers {
		k, _ := hex.DecodeString(p.PublicKey)
		keys[p.ID] = k
	}
	for _, a := range aisecurity.ArtifactProvenanceResults(c) {
		trusted := a.Signature == "verified" && (a.CatalogMatch == "matches" || a.Kind == "skill" && a.SkillPackageStatus == "catalog_trusted")
		status := "missing"
		if !trusted {
			status = "untrusted"
		}
		out = append(out, ComponentTarget{Subject: ci.Subject{TargetRef: key.ref("component-target", a.Kind+"/"+a.AssetID), Kind: a.Kind, CatalogDigest: digest, ExpectedDigest: a.ExpectedDigest}, AssetID: a.AssetID, Publisher: a.PublisherID, Applications: a.ApplicationIDs, Trusted: trusted, Status: status, publicKey: keys[a.PublisherID]})
	}
	return out
}
func (t ComponentTarget) status(i ci.Inventory, now time.Time) string {
	switch {
	case !t.Trusted:
		return "untrusted"
	case t.Subject != i.Subject:
		return "historical"
	case !i.ObservedAt.After(now.Add(-ci.MaxAge)):
		return "expired"
	case i.ObservedDigest != t.Subject.ExpectedDigest:
		return "mismatch"
	case i.Coverage == "inventory_only":
		return "unassessed"
	}
	summary := i.Summary()
	if summary.Critical+summary.High > 0 {
		return "attention"
	}
	if summary.Unassessed > 0 {
		return "unassessed"
	}
	return "reviewed"
}

const componentFields = `r.id,r.actor_id,r.received_at,r.digest,r.result,r.publisher_key,r.observed_at,r.target_ref,r.catalog_digest`
const retainedComponent = ` FROM plume.ai_component_inventories r JOIN plume.workspaces w ON w.id=r.workspace_id
 WHERE r.workspace_id=$1 AND r.observed_at>now()-w.result_retention_days*interval '24 hours' `

func scanComponentVersion(row pgx.CollectableRow) (ComponentVersion, error) {
	var v ComponentVersion
	var observed time.Time
	var target, digest string
	if e := row.Scan(&v.ID, &v.ActorID, &v.ReceivedAt, &v.Digest, &v.Result, &v.publicKey, &observed, &target, &digest); e != nil {
		return v, e
	}
	if !v.Result.Verify(v.publicKey) || v.Digest != v.Result.Digest() || !observed.Equal(v.Result.ObservedAt) || target != v.Result.Subject.TargetRef || digest != v.Result.Subject.CatalogDigest {
		return v, ErrConflict
	}
	v.Summary = v.Result.Summary()
	return v, nil
}
func recentComponents(ctx context.Context, tx pgx.Tx, ws int64, ref string, before int64, n int) ([]ComponentVersion, error) {
	rows, e := tx.Query(ctx, "SELECT "+componentFields+retainedComponent+`AND r.target_ref=$2 AND ($3::bigint=0 OR r.id<$3) ORDER BY r.id DESC LIMIT $4`, ws, ref, before, n)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, scanComponentVersion)
}

func (repo *Store) ComponentInventories(ctx context.Context, ws, actor int64, target string, before int64) (out ComponentPage, err error) {
	out.Targets = []ComponentTarget{}
	out.Versions = []ComponentVersion{}
	err = pgx.BeginTxFunc(ctx, repo.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		key, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		if target != "" && !key.valid("component-target", target) {
			return ErrNotFound
		}
		c, digest, e := publishedAISecurityCatalog(ctx, tx, ws)
		if e != nil && !errors.Is(e, ErrNotFound) {
			return e
		}
		out.Targets = componentTargets(c, key, digest)
		// Return only the timestamp for unselected targets. A "received" result
		// has not yet been verified in this read and must not be shown as safe.
		refs := make([]string, len(out.Targets))
		byRef := map[string]*ComponentTarget{}
		for j := range out.Targets {
			t := &out.Targets[j]
			refs[j] = t.Subject.TargetRef
			byRef[refs[j]] = t
		}
		rows, e := tx.Query(ctx, `SELECT latest.target_ref,latest.observed_at,latest.catalog_digest FROM unnest($2::text[]) k(ref)
  CROSS JOIN LATERAL (SELECT r.target_ref,r.observed_at,r.catalog_digest `+retainedComponent+` AND r.target_ref=k.ref ORDER BY r.id DESC LIMIT 1) latest`, ws, refs)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var k, catalog string
			var when time.Time
			if e = rows.Scan(&k, &when, &catalog); e != nil {
				return e
			}
			t := byRef[k]
			t.LastObserved = &when
			if t.Trusted {
				switch {
				case catalog != digest:
					t.Status = "historical"
				case time.Since(when) >= ci.MaxAge:
					t.Status = "expired"
				default:
					t.Status = "received"
				}
			}
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if target == "" {
			return nil
		}
		t := byRef[target]
		if t == nil {
			return ErrNotFound
		}
		versions, e := recentComponents(ctx, tx, ws, target, before, 6)
		if e != nil {
			return e
		}
		out.Selected = target
		out.More = len(versions) > 5
		for j, v := range versions[:min(len(versions), 5)] {
			v.Status = t.status(v.Result, time.Now().UTC())
			if v.Result.Subject == t.Subject && !slices.Equal(v.publicKey, t.publicKey) {
				return ErrConflict
			}
			if j == 0 && before == 0 {
				t.Status = v.Status
			}
			if j+1 < len(versions) {
				v.Comparison = v.Result.Compare(versions[j+1].ID, versions[j+1].Result)
			} else {
				v.Comparison = v.Result.Compare(0, ci.Inventory{})
			}
			out.Versions = append(out.Versions, v)
		}
		return nil
	})
	if err != nil {
		return ComponentPage{}, storeError(err)
	}
	return out, nil
}

func componentWork(v ComponentVersion) []workSignal {
	ref := v.Result.Subject.TargetRef
	out := []workSignal{}
	add := func(reason string, priority int) {
		out = append(out, workSignal{Kind: "supply", Target: assessmentDigest([]string{reason, ref}), Priority: priority, Signal: reason, SourceID: v.ID, Ref: ref})
	}
	if !v.Summary.Matched {
		add("component_digest_mismatch", 1)
	}
	if v.Summary.High+v.Summary.Critical > 0 {
		add("component_risk", 1)
	}
	if v.Summary.Unassessed > 0 {
		add("component_unassessed", 3)
	}
	if v.Comparison.Status == "incomparable" {
		add("component_key_change", 2)
	}
	if slices.ContainsFunc(v.Comparison.Changes, func(c ci.Change) bool { return c.Change != "assessment" }) {
		add("component_drift", 2)
	}
	return out
}

func (repo *Store) RegisterComponentInventory(ctx context.Context, ws, actor int64, i ci.Inventory) (out ComponentReceipt, err error) {
	if !i.Valid() {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, repo.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		// Serializes monotonic observations and publication. Concurrent duplicate
		// uploads return the original receipt without generating a second alert.
		if _, e = tx.Exec(ctx, `SELECT workspace_id FROM plume.ai_security_configurations WHERE workspace_id=$1 FOR NO KEY UPDATE`, ws); e != nil {
			return e
		}
		key, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		c, digest, e := publishedAISecurityCatalog(ctx, tx, ws)
		if e != nil {
			return e
		}
		targets := componentTargets(c, key, digest)
		idx := slices.IndexFunc(targets, func(t ComponentTarget) bool { return t.Subject.TargetRef == i.Subject.TargetRef })
		if idx < 0 {
			return ErrNotFound
		}
		t := targets[idx]
		if !t.Trusted || t.Subject != i.Subject {
			return ErrConflict
		}
		if !i.Verify(t.publicKey) {
			return ErrInvalid
		}
		now := time.Now().UTC()
		if i.ObservedAt.After(now.Add(2*time.Minute)) || !i.ObservedAt.After(now.Add(-ci.MaxAge)) {
			return ErrInvalid
		}
		var retained bool
		if e = tx.QueryRow(ctx, `SELECT $2::timestamptz>now()-result_retention_days*interval '24 hours' FROM plume.workspaces WHERE id=$1`, ws, i.ObservedAt).Scan(&retained); e != nil {
			return e
		}
		if !retained {
			return ErrInvalid
		}
		out.Digest = i.Digest()
		e = tx.QueryRow(ctx, `SELECT id FROM plume.ai_component_inventories WHERE workspace_id=$1 AND digest=$2`, ws, out.Digest).Scan(&out.ID)
		if e == nil {
			out.Replayed = true
			return nil
		}
		if e != pgx.ErrNoRows {
			return e
		}
		previous, e := recentComponents(ctx, tx, ws, i.Subject.TargetRef, 0, 1)
		if e != nil {
			return e
		}
		v := ComponentVersion{Summary: i.Summary(), Result: i}
		if len(previous) > 0 {
			p := previous[0]
			if !i.ObservedAt.After(p.Result.ObservedAt) {
				return ErrConflict
			}
			v.Comparison = i.Compare(p.ID, p.Result)
		}
		e = tx.QueryRow(ctx, `INSERT INTO plume.ai_component_inventories(workspace_id,actor_id,publisher_key,target_ref,catalog_digest,digest,observed_at,result)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, ws, actor, []byte(t.publicKey), i.Subject.TargetRef, digest, out.Digest, i.ObservedAt, i).Scan(&out.ID)
		if e != nil {
			return e
		}
		v.ID = out.ID
		if e = openSecurityWork(ctx, tx, ws, 0, componentWork(v)); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `DELETE FROM plume.ai_component_inventories WHERE workspace_id=$1 AND target_ref=$2 AND id IN
  (SELECT id FROM plume.ai_component_inventories WHERE workspace_id=$1 AND target_ref=$2 ORDER BY id DESC OFFSET 30)`, ws, i.Subject.TargetRef); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "ai.component_inventory", strconv.FormatInt(out.ID, 10), map[string]any{"id": out.ID, "kind": i.Subject.Kind, "components": len(i.Components), "high": v.Summary.High, "critical": v.Summary.Critical})
	})
	if err != nil {
		return ComponentReceipt{}, storeError(err)
	}
	return out, nil
}
