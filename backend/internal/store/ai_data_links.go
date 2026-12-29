package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

type DataLinkOption struct {
	Ref           string `json:"ref"`
	DocumentID    string `json:"documentId"`
	Version       string `json:"version"`
	ACLVersion    string `json:"aclVersion"`
	KnowledgeBase string `json:"knowledgeBase"`
}
type DataLink struct {
	ID                     int64          `json:"id"`
	ActivityID             int64          `json:"activityId"`
	AssetID                int64          `json:"assetId"`
	BindingRevision        int64          `json:"bindingRevision"`
	ActivityRevision       int64          `json:"activityRevision"`
	ClassificationRevision int64          `json:"classificationRevision"`
	CatalogDigest          string         `json:"catalogDigest"`
	DocumentRef            string         `json:"documentRef"`
	EvidenceDigest         string         `json:"evidenceDigest"`
	State                  string         `json:"state"`
	ActorID                int64          `json:"actorId"`
	ProposedAt             time.Time      `json:"proposedAt"`
	ExpiresAt              time.Time      `json:"expiresAt"`
	ReviewerID             int64          `json:"reviewerId,omitempty"`
	ReviewedAt             *time.Time     `json:"reviewedAt,omitempty"`
	RevokedBy              int64          `json:"revokedBy,omitempty"`
	RevokedAt              *time.Time     `json:"revokedAt,omitempty"`
	Status                 string         `json:"status"`
	CategoryGap            bool           `json:"categoryGap,omitempty"`
	Paths                  []DataLinkPath `json:"paths,omitempty"`
	Truncated              bool           `json:"truncated,omitempty"`
}
type DataLinkPath struct {
	Principal string `json:"principal"`
	Kind      string `json:"kind"`
	Target    string `json:"target"`
	Reason    string `json:"reason"`
}
type DataLinkPage struct {
	ActorID                int64            `json:"actorId"`
	ActivityID             int64            `json:"activityId"`
	AssetID                int64            `json:"assetId"`
	BindingRevision        int64            `json:"bindingRevision"`
	ActivityRevision       int64            `json:"activityRevision"`
	ClassificationRevision int64            `json:"classificationRevision"`
	CatalogDigest          string           `json:"catalogDigest"`
	AssetRef               string           `json:"assetRef"`
	Current                bool             `json:"current"`
	Verified               bool             `json:"verified"`
	Documents              []DataLinkOption `json:"documents"`
	Links                  []DataLink       `json:"links"`
}
type DataLinkCommand struct {
	Action                 string `json:"action"`
	ID                     int64  `json:"id,omitempty"`
	BindingRevision        int64  `json:"bindingRevision,omitempty"`
	ActivityRevision       int64  `json:"activityRevision,omitempty"`
	ClassificationRevision int64  `json:"classificationRevision,omitempty"`
	CatalogDigest          string `json:"catalogDigest,omitempty"`
	DocumentRef            string `json:"documentRef,omitempty"`
	EvidenceDigest         string `json:"evidenceDigest"`
	Days                   int    `json:"days,omitempty"`
}

type linkContext struct {
	key          flowResultKey
	config       aisecurity.Config
	digest       string
	now          time.Time
	documents    map[string]aisecurity.Document
	applications map[string]aisecurity.Application
}

func newLinkContext(key flowResultKey, c aisecurity.Config, digest string, now time.Time) linkContext {
	x := linkContext{key: key, config: c, digest: digest, now: now, documents: map[string]aisecurity.Document{}, applications: map[string]aisecurity.Application{}}
	for _, a := range c.Applications {
		if a.Enabled {
			x.applications[a.ID] = a
		}
	}
	for _, d := range c.Documents {
		if d.Enabled {
			x.documents[taskEvidenceRef(key, "document", d.ID)] = d
		}
	}
	return x
}

type dataScope struct {
	id, asset, revision, binding, classification     int64
	application, catalog, category, level, statutory string
	current, verified                                bool
}

func (s dataScope) sensitive() bool {
	return s.category == "personal" || s.category == "sensitive_personal" || s.level == "confidential" || s.statutory == "important" || s.statutory == "core"
}

// Reuse the classification workbench predicate. Merely receiving a suggestion
// or retaining an old manual conclusion cannot establish current provenance.
func loadDataScopes(ctx context.Context, tx pgx.Tx, ws int64, ids []int64) (map[int64]dataScope, error) {
	scopes := map[int64]dataScope{}
	if len(ids) == 0 {
		return scopes, nil
	}
	rows, e := tx.Query(ctx, classificationWorkbenchCTE+`
 SELECT p.id,p.asset_id,p.revision,coalesce(b.revision,0),a.classification_revision,
 coalesce(b.application_id,''),coalesce(b.catalog_digest,''),a.category,a.business_level,a.statutory_category,
 coalesce(p.kind='ai' AND b.activity_revision=p.revision AND b.application_id<>'',false),
 coalesce(a.classification_origin='manual' AND a.classification_revision>0 AND a.category<>'unknown' AND a.business_level<>'unknown' AND NOT a.needs_review AND a.source_verified AND `+currentManualClassification+`,false)
 FROM plume.activities p JOIN workbench a ON a.workspace_id=p.workspace_id AND a.id=p.asset_id
 LEFT JOIN plume.ai_activity_applications b ON b.workspace_id=p.workspace_id AND b.activity_id=p.id AND b.asset_id=p.asset_id
 WHERE p.workspace_id=$1 AND p.id=ANY($2::bigint[])`, ws, ids)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var v dataScope
		if e = rows.Scan(&v.id, &v.asset, &v.revision, &v.binding, &v.classification, &v.application, &v.catalog, &v.category, &v.level, &v.statutory, &v.current, &v.verified); e != nil {
			return nil, e
		}
		scopes[v.id] = v
	}
	return scopes, rows.Err()
}
func (x linkContext) assetRef(asset int64) string {
	return x.key.ref("risk-data-asset", strconv.FormatInt(asset, 10))
}
func (x linkContext) valid(s dataScope) bool {
	return s.current && x.digest != "" && s.catalog == x.digest && x.applications[s.application].Enabled
}
func (x linkContext) document(s dataScope, ref string) (aisecurity.Document, bool) {
	d, ok := x.documents[ref]
	return d, ok && x.valid(s) && slices.Contains(x.applications[s.application].DocumentIDs, d.ID)
}
func (x linkContext) resolve(s dataScope, l *DataLink, budget *int) {
	l.Status = l.State
	if l.State != "pending" && l.State != "approved" {
		return
	}
	if !l.ExpiresAt.After(x.now) {
		l.Status = "expired"
		return
	}
	d, ok := x.document(s, l.DocumentRef)
	if !ok || !s.verified || l.AssetID != s.asset || l.BindingRevision != s.binding || l.ActivityRevision != s.revision || l.ClassificationRevision != s.classification || l.CatalogDigest != x.digest {
		l.Status = "stale"
		return
	}
	l.CategoryGap = s.category == "sensitive_personal" && !slices.Contains(d.Categories, "sensitive_personal") ||
		s.category == "personal" && !slices.Contains(d.Categories, "personal_information") && !slices.Contains(d.Categories, "sensitive_personal") ||
		s.level == "confidential" && !slices.Contains(d.Categories, "confidential") ||
		s.category == "business" && !slices.Contains(d.Categories, "business") && !slices.Contains(d.Categories, "confidential")
	if *budget <= 0 {
		l.Truncated = true
		return
	}
	paths, limited := x.config.InspectDataPaths(x.applications[s.application], d, x.now, min(64, *budget))
	l.Truncated = limited
	for _, p := range paths {
		reason := p.Reason
		if reason == "" {
			reason = "candidate"
		}
		l.Paths = append(l.Paths, DataLinkPath{Principal: taskEvidenceRef(x.key, "principal", p.Principal), Kind: p.Kind, Target: taskEvidenceRef(x.key, p.Kind, p.Target), Reason: reason})
	}
	*budget -= len(paths)
}

const dataLinksSelect = `SELECT l.id,l.activity_id,l.asset_id,l.binding_revision,l.activity_revision,l.classification_revision,
 l.catalog_digest,l.doc_ref,l.evidence_digest,l.state,l.actor_id,l.proposed_at,least(l.expires_at,l.proposed_at+w.result_retention_days*interval '24 hours'),coalesce(l.reviewer_id,0),l.reviewed_at,coalesce(l.revoked_by,0),l.revoked_at
 FROM plume.ai_data_links l JOIN plume.workspaces w ON w.id=l.workspace_id
 WHERE l.workspace_id=$1 AND l.proposed_at>now()-w.result_retention_days*interval '24 hours' `

func loadDataLinks(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]DataLink, error) {
	rows, e := tx.Query(ctx, dataLinksSelect+query, args...)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DataLink, error) {
		var l DataLink
		e := row.Scan(&l.ID, &l.ActivityID, &l.AssetID, &l.BindingRevision, &l.ActivityRevision, &l.ClassificationRevision, &l.CatalogDigest, &l.DocumentRef, &l.EvidenceDigest, &l.State, &l.ActorID, &l.ProposedAt, &l.ExpiresAt, &l.ReviewerID, &l.ReviewedAt, &l.RevokedBy, &l.RevokedAt)
		return l, e
	})
}
func linkState(ctx context.Context, tx pgx.Tx, ws, id int64) (linkContext, dataScope, error) {
	var x linkContext
	scopes, e := loadDataScopes(ctx, tx, ws, []int64{id})
	if e != nil {
		return x, dataScope{}, e
	}
	s, ok := scopes[id]
	if !ok {
		return x, s, ErrNotFound
	}
	key, e := loadFlowResultKey(ctx, tx, ws)
	if e != nil {
		return x, s, e
	}
	c, digest, e := publishedAISecurityCatalog(ctx, tx, ws)
	if e != nil && !errors.Is(e, ErrNotFound) {
		return x, s, e
	}
	return newLinkContext(key, c, digest, time.Now().UTC()), s, nil
}

func (repo *Store) AIDataLinks(ctx context.Context, ws, actor, id, before int64) (out DataLinkPage, err error) {
	err = pgx.BeginTxFunc(ctx, repo.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		x, s, e := linkState(ctx, tx, ws, id)
		if e != nil {
			return e
		}
		out = DataLinkPage{ActorID: actor, ActivityID: s.id, AssetID: s.asset, BindingRevision: s.binding, ActivityRevision: s.revision, ClassificationRevision: s.classification,
			Current: x.valid(s), Verified: s.verified, CatalogDigest: x.digest, AssetRef: x.assetRef(s.asset), Documents: []DataLinkOption{}}
		if out.Current {
			for _, d := range x.config.Documents {
				if !d.Enabled || !slices.Contains(x.applications[s.application].DocumentIDs, d.ID) {
					continue
				}
				out.Documents = append(out.Documents, DataLinkOption{Ref: taskEvidenceRef(x.key, "document", d.ID), DocumentID: d.ID, Version: d.Version, ACLVersion: d.ACLVersion, KnowledgeBase: d.KnowledgeBaseID})
			}
		}
		out.Links, e = loadDataLinks(ctx, tx, `AND l.activity_id=$2 AND ($3::bigint=0 OR l.id<$3) ORDER BY l.id DESC LIMIT 30`, ws, id, before)
		if e != nil {
			return e
		}
		budget := 256
		for i := range out.Links {
			x.resolve(s, &out.Links[i], &budget)
		}
		return nil
	})
	if err != nil {
		return DataLinkPage{}, storeError(err)
	}
	return out, nil
}

func (repo *Store) ChangeAIDataLink(ctx context.Context, ws, actor, id int64, in DataLinkCommand) (int64, error) {
	if id <= 0 || !securityHex(in.EvidenceDigest, 64) {
		return 0, ErrInvalid
	}
	if in.Action == "propose" {
		if in.ID != 0 || in.Days < 1 || in.Days > 30 || !securityHex(in.CatalogDigest, 64) || in.BindingRevision <= 0 || in.ActivityRevision <= 0 || in.ClassificationRevision <= 0 || len(in.DocumentRef) != 48 {
			return 0, ErrInvalid
		}
	} else if !slices.Contains([]string{"approve", "reject", "revoke"}, in.Action) || in.ID <= 0 || in.Days != 0 || in.CatalogDigest != "" || in.DocumentRef != "" || in.BindingRevision != 0 || in.ActivityRevision != 0 || in.ClassificationRevision != 0 {
		return 0, ErrInvalid
	}
	linkID := in.ID
	err := pgx.BeginFunc(ctx, repo.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if in.Action == "propose" && !checkEditor(role) || in.Action != "propose" && role != "owner" && role != "reviewer" {
			return ErrForbidden
		}
		var ignored int64
		// Binding updates take the same activity lock. Read the current revision
		// after acquiring it so a concurrent proposal cannot bypass deduplication.
		if e = tx.QueryRow(ctx, `SELECT p.id FROM plume.activities p JOIN plume.assets a ON a.workspace_id=p.workspace_id AND a.id=p.asset_id WHERE p.workspace_id=$1 AND p.id=$2 FOR UPDATE OF p FOR SHARE OF a`, ws, id).Scan(&ignored); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `SELECT workspace_id FROM plume.ai_security_configurations WHERE workspace_id=$1 FOR SHARE`, ws); e != nil {
			return e
		}
		x, s, e := linkState(ctx, tx, ws, id)
		if e != nil {
			return e
		}
		if in.Action == "propose" {
			if !s.verified || in.BindingRevision != s.binding || in.ActivityRevision != s.revision || in.ClassificationRevision != s.classification || in.CatalogDigest != x.digest {
				return ErrConflict
			}
			if _, ok := x.document(s, in.DocumentRef); !ok {
				return ErrInvalid
			}
			rows, e := loadDataLinks(ctx, tx, `AND l.activity_id=$2 AND l.doc_ref=$3 AND l.classification_revision=$4 AND l.binding_revision=$5 AND l.activity_revision=$6 AND l.catalog_digest=$7 AND l.state IN ('pending','approved') AND l.expires_at>now() LIMIT 1`, ws, id, in.DocumentRef, s.classification, s.binding, s.revision, x.digest)
			if e != nil {
				return e
			}
			if len(rows) > 0 {
				return ErrConflict
			}
			e = tx.QueryRow(ctx, `INSERT INTO plume.ai_data_links(workspace_id,activity_id,asset_id,binding_revision,activity_revision,classification_revision,catalog_digest,doc_ref,evidence_digest,actor_id,expires_at)
     SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now()+least($11::int,w.result_retention_days)*interval '24 hours' FROM plume.workspaces w WHERE w.id=$1 RETURNING id`, ws, id, s.asset, s.binding, s.revision, s.classification, x.digest, in.DocumentRef, in.EvidenceDigest, actor, in.Days).Scan(&linkID)
			if e != nil {
				return e
			}
		} else {
			links, e := loadDataLinks(ctx, tx, `AND l.activity_id=$2 AND l.id=$3 FOR UPDATE OF l`, ws, id, linkID)
			if e != nil {
				return e
			}
			if len(links) != 1 {
				return ErrNotFound
			}
			l := links[0]
			if l.EvidenceDigest != in.EvidenceDigest {
				return ErrConflict
			}
			if in.Action == "revoke" {
				if l.State != "pending" && l.State != "approved" {
					return ErrConflict
				}
				_, e = tx.Exec(ctx, `UPDATE plume.ai_data_links SET state='revoked',revoked_by=$3,revoked_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2`, ws, linkID, actor)
			} else {
				if l.ActorID == actor {
					return ErrForbidden
				}
				if l.State != "pending" {
					return ErrConflict
				}
				budget := 64
				x.resolve(s, &l, &budget)
				if in.Action == "approve" && l.Status != "pending" {
					return ErrConflict
				}
				state := "rejected"
				if in.Action == "approve" {
					state = "approved"
				}
				_, e = tx.Exec(ctx, `UPDATE plume.ai_data_links SET state=$3,reviewer_id=$4,reviewed_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2`, ws, linkID, state, actor)
				if e == nil && state == "approved" && l.CategoryGap {
					e = openSecurityWork(ctx, tx, ws, 0, []workSignal{{Kind: "data_link", Target: assessmentDigest([]any{"data_category_gap", id, l.DocumentRef}), Signal: "data_category_gap", SourceID: l.ID, Ref: x.assetRef(s.asset), Priority: 2}})
				}
			}
			if e != nil {
				return e
			}
		}
		return identityAudit(ctx, tx, ws, actor, "ai.data_link_"+in.Action, strconv.FormatInt(linkID, 10), map[string]any{"activityId": id, "assetId": s.asset, "linkId": linkID})
	})
	if err != nil {
		return 0, storeError(err)
	}
	return linkID, nil
}
