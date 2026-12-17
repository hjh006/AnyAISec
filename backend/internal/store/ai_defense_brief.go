package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// These read-only questions have a closed vocabulary. Names, source values and
// other free text are returned to the local UI only, never to a model.
type DefenseQuestion struct {
	Intent       string `json:"intent"`
	CaseID       int64  `json:"caseId,omitempty"`
	CredentialID int64  `json:"credentialId,omitempty"`
}
type DefenseBrief struct {
	AsOf      time.Time            `json:"asOf"`
	Intent    string               `json:"intent"`
	Counts    map[string]int64     `json:"counts"`
	Apps      []*DefensePortrait   `json:"apps,omitempty"`
	Documents []DefenseDocumentGap `json:"documents,omitempty"`
	Decisions []DefenseReviewRate  `json:"decisions,omitempty"`
	Impacts   []DefenseImpact      `json:"impacts,omitempty"`
	Cases     []DefenseCase        `json:"cases,omitempty"`
	Digest    string               `json:"digest"`
}
type DefenseImpact struct {
	ID           int64  `json:"id"`
	Application  string `json:"application"`
	Reservations int64  `json:"reservations"`
	Tasks        int64  `json:"tasks"`
	Cases        int64  `json:"cases"`
	Held         bool   `json:"held"`
}
type DefenseReviewRate struct {
	Signal   string `json:"signal"`
	Benign   int64  `json:"benign"`
	Reviewed int64  `json:"reviewed"`
	CaseID   int64  `json:"caseId"`
}
type DefenseDocumentGap struct {
	Application string `json:"application"`
	ID          string `json:"id"`
	Base        string `json:"base"`
	Reason      string `json:"reason"`
}

func (s *Store) DefenseBriefing(ctx context.Context, ws, actor int64, q DefenseQuestion) (out DefenseBrief, err error) {
	if q.CredentialID < 0 || q.CaseID < 0 || q.Intent != "impact" && q.CredentialID != 0 || q.Intent != "plan" && q.CaseID != 0 {
		return out, ErrInvalid
	}
	out.Intent = q.Intent
	out.Counts = map[string]int64{}
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		if !checkEditor(role) && (role != "reviewer" || q.Intent == "impact") {
			return ErrForbidden
		}
		if e = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&out.AsOf); e != nil {
			return e
		}
		switch q.Intent {
		case "sensitive", "permissions":
			view, e := loadLandscape(ctx, tx, ws, actor, false)
			if e != nil {
				return e
			}
			out.Counts["applications"] = int64(len(view.Applications))
			if q.Intent == "sensitive" {
				out.Counts["unmatchedExecutions"] = view.UnmatchedExecutions
				out.Counts["unmatchedSensitive"] = view.UnmatchedSensitive
			}
			for _, a := range view.Applications {
				if q.Intent == "sensitive" {
					out.Counts["attempted"] += a.Executions
					out.Counts["classified"] += a.Sensitive
					out.Counts["confidential"] += a.Confidential
					if a.Sensitive == 0 {
						continue
					}
				} else {
					if !a.Enabled && !a.Gateway || len(a.Mismatch)+len(a.ModelMismatch)+len(a.Impact) == 0 && !a.Drift {
						continue
					}
					if a.Drift {
						out.Counts["versionConflicts"]++
					}
					out.Counts["toolConflicts"] += int64(len(a.Mismatch))
					out.Counts["modelConflicts"] += int64(len(a.ModelMismatch))
					out.Counts["highImpactTools"] += int64(len(a.Impact))
				}
				out.Apps = append(out.Apps, a)
			}
			out.Counts["flaggedApplications"] = int64(len(out.Apps))
			if q.Intent == "sensitive" {
				var unlinked int64
				e = tx.QueryRow(ctx, `SELECT count(*) FROM plume.ai_observations WHERE workspace_id=$1 AND observed_at BETWEEN transaction_timestamp()-interval '24 hours' AND transaction_timestamp()
               AND jsonb_array_length(event->'categories')>0`, ws).Scan(&unlinked)
				out.Counts["observerSignals"] = unlinked
				return e
			}
		case "knowledge":
			cfg, _, e := publishedAISecurityCatalog(ctx, tx, ws)
			if e != nil && !errors.Is(e, ErrNotFound) {
				return e
			}
			out.documentGaps(cfg)
			var scans, hits int64
			e = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE event->>'signal'='sensitive_storage')
         FROM plume.ai_observations WHERE workspace_id=$1 AND event->>'operation'='knowledge_scan'
         AND observed_at BETWEEN transaction_timestamp()-interval '24 hours' AND transaction_timestamp()`, ws).Scan(&scans, &hits)
			out.Counts["scans"], out.Counts["storageSignals"] = scans, hits
			return e
		case "benign":
			out.Decisions, e = listDefenseRows[DefenseReviewRate](ctx, tx, `WITH reviewed AS (
          SELECT DISTINCT ON (a.case_id) c.signal,a.action,a.case_id,a.id
          FROM plume.ai_defense_actions a JOIN plume.ai_defense_cases c ON c.workspace_id=a.workspace_id AND c.id=a.case_id
          WHERE a.workspace_id=$1 AND a.action IN ('benign','mitigated') AND a.occurred_at>transaction_timestamp()-interval '7 days'
          ORDER BY a.case_id,a.id DESC)
          SELECT signal,count(*) FILTER(WHERE action='benign'),count(*),max(case_id) FILTER(WHERE action='benign')
          FROM reviewed GROUP BY signal HAVING bool_or(action='benign') ORDER BY 2 DESC,3 DESC,signal`, ws)
			if e != nil {
				return e
			}
			for _, row := range out.Decisions {
				out.Counts["benign"] += row.Benign
			}
			out.Counts["signalTypes"] = int64(len(out.Decisions))
			var total int64
			e = tx.QueryRow(ctx, `SELECT count(DISTINCT case_id) FROM plume.ai_defense_actions WHERE workspace_id=$1
             AND action IN ('benign','mitigated') AND occurred_at>transaction_timestamp()-interval '7 days'`, ws).Scan(&total)
			out.Counts["reviewedCases"] = total
			return e
		case "impact":
			out.Impacts, e = listDefenseRows[DefenseImpact](ctx, tx, `SELECT c.id,c.application_id,
          (SELECT count(*) FROM plume.ai_gateway_reservations r WHERE r.workspace_id=c.workspace_id AND r.credential_id=c.id AND r.created_at>transaction_timestamp()-interval '24 hours'),
          (SELECT count(*) FROM plume.ai_gateway_tasks t WHERE t.workspace_id=c.workspace_id AND t.credential_id=c.id AND t.status='active'),
          (SELECT count(*) FROM plume.ai_defense_cases a WHERE a.workspace_id=c.workspace_id AND a.credential_id=c.id AND a.state<>'resolved' AND a.changed_at>transaction_timestamp()-interval '90 days'),
          EXISTS(SELECT FROM plume.ai_defense_holds h WHERE h.workspace_id=c.workspace_id AND h.credential_id=c.id AND h.released_at IS NULL AND h.until_at>transaction_timestamp())
          FROM plume.ai_gateway_credentials c WHERE c.workspace_id=$1 AND ($2::bigint=0 OR c.id=$2) AND c.enabled AND c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at>transaction_timestamp())
          ORDER BY 4 DESC,3 DESC,c.id`, ws, q.CredentialID)
			if e != nil {
				return e
			}
			if q.CredentialID != 0 && len(out.Impacts) == 0 {
				return ErrNotFound
			}
			out.Counts["credentials"] = int64(len(out.Impacts))
			for _, v := range out.Impacts {
				out.Counts["reservations"] += v.Reservations
				out.Counts["activeTasks"] += v.Tasks
				out.Counts["activeCases"] += v.Cases
				if v.Held {
					out.Counts["activeHolds"]++
				}
			}
		case "quality":
			var batches, failed, accepted, checked, duplicates, limited, unhealthy int64
			e = tx.QueryRow(ctx, `SELECT coalesce(sum(batches),0),coalesce(sum(failed),0),coalesce(sum(accepted),0),coalesce(sum(checked),0),
             coalesce(sum(duplicates),0),coalesce(sum(limited),0),
             (SELECT count(*) FROM plume.ai_observer_health WHERE workspace_id=$1 AND status IN ('feed_blocked','feed_stale','feed_silent','source_owner'))
             FROM plume.ai_observer_quality WHERE workspace_id=$1 AND bucket>=date_trunc('minute',transaction_timestamp())-interval '1439 minutes'`, ws).Scan(&batches, &failed, &accepted, &checked, &duplicates, &limited, &unhealthy)
			out.Counts = map[string]int64{"batches": batches, "failed": failed, "accepted": accepted, "checked": checked, "duplicates": duplicates, "limited": limited, "unhealthy": unhealthy}
			return e
		case "overview", "plan":
			out.Cases, e = listDefenseRows[DefenseCase](ctx, tx, `SELECT `+defenseCaseColumns+` FROM plume.ai_defense_cases c
        WHERE c.workspace_id=$1 AND c.changed_at>transaction_timestamp()-interval '90 days' AND
          (($2::bigint=0 AND c.state<>'resolved') OR c.id=$2) ORDER BY priority,changed_at DESC,c.id DESC LIMIT 8`, ws, q.CaseID)
			if e != nil {
				return e
			}
			if q.CaseID != 0 {
				if len(out.Cases) == 0 {
					return ErrNotFound
				}
				c := out.Cases[0]
				out.Counts = map[string]int64{"priority": int64(c.Priority), "hits": c.Hits, "verifiedDenials": c.Denied, "reportedDenials": c.ReportedDenied}
				if c.Hold != nil {
					out.Counts["activeHolds"] = 1
				}
				return nil
			}
			var active, urgent, held, unverified int64
			e = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE priority=1),
         (SELECT count(*) FROM plume.ai_defense_holds WHERE workspace_id=$1 AND released_at IS NULL AND until_at>transaction_timestamp()),
         (SELECT count(*) FROM plume.ai_defense_holds WHERE workspace_id=$1 AND released_at IS NULL AND until_at>transaction_timestamp() AND enforced_at IS NULL)
         FROM plume.ai_defense_cases WHERE workspace_id=$1 AND state<>'resolved' AND changed_at>transaction_timestamp()-interval '90 days'`, ws).Scan(&active, &urgent, &held, &unverified)
			out.Counts = map[string]int64{"activeCases": active, "criticalCases": urgent, "activeHolds": held, "unverifiedHolds": unverified}
			return e
		default:
			return ErrInvalid
		}
		return nil
	})
	if err == nil {
		out.Digest = gatewayDigest([]any{ws, actor, q, out.Counts})
	}
	return out, storeError(err)
}

// A configuration gap is not evidence of an unauthorized read. Evaluate both
// sides of the ACL and its lease, using the same scope as agent inventory.
func (b *DefenseBrief) documentGaps(cfg aisecurity.Config) {
	valid := func(exp *time.Time) bool {
		return exp == nil && !cfg.Policy.RequireAuthorizationLeases || exp != nil && exp.After(b.AsOf)
	}
	principals := map[string]aisecurity.Principal{}
	for _, p := range cfg.Principals {
		if p.Enabled && valid(p.AuthorizationExpiresAt) {
			principals[p.ID] = p
		}
	}
	docs := make(map[string]aisecurity.Document, len(cfg.Documents))
	for _, d := range cfg.Documents {
		docs[d.ID] = d
	}
	// Check one application/document path at a time. A principal valid for
	// one application must not satisfy a different application's ACL.
	for _, app := range cfg.Applications {
		if !app.Enabled {
			continue
		}
		allowed := map[string]bool{}
		for _, pid := range app.PrincipalIDs {
			if p, ok := principals[pid]; ok && slices.Contains(p.ApplicationIDs, app.ID) {
				allowed[pid] = true
			}
		}
		for _, id := range app.DocumentIDs {
			doc, ok := docs[id]
			b.Counts["documents"]++
			reason := ""
			switch {
			case !ok:
				reason = "missing"
			case !doc.Enabled:
				reason = "disabled"
			case !valid(doc.AuthorizationExpiresAt):
				reason = "lease"
			case cfg.Policy.RequirePinnedSourceContent && doc.IntegrityDigest == "":
				reason = "unpinned"
			case len(doc.AllowedPrincipalIDs) == 0:
				reason = "empty_acl"
			case !slices.ContainsFunc(doc.AllowedPrincipalIDs, func(pid string) bool { return allowed[pid] }):
				reason = "no_principal"
			case doc.UsePolicy != nil && len(doc.UsePolicy.AllowedPurposes) == 0:
				reason = "no_purpose"
			}
			if reason != "" {
				b.Documents = append(b.Documents, DefenseDocumentGap{Application: app.ID, ID: id, Base: doc.KnowledgeBaseID, Reason: reason})
			}
		}
	}
	b.Counts["documentGaps"] = int64(len(b.Documents))
}

// Authorize only the specific aggregate the owner previewed. The audit trail
// records consent, not the prompt, model output, case data or credentials.
func (s *Store) AuthorizeDefenseAdvice(ctx context.Context, ws, actor, id, rev, engineRev int64, brief DefenseBrief) error {
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, e := defenseAssetRole(ctx, tx, ws, actor, true); e != nil {
			return e
		}
		var enabled bool
		if e := tx.QueryRow(ctx, `SELECT COALESCE((SELECT mode='hybrid' AND revision=$2 FROM plume.classification_engine_settings WHERE workspace_id=$1 FOR SHARE),false)`, ws, engineRev).Scan(&enabled); e != nil {
			return e
		}
		if !enabled {
			return ErrForbidden
		}
		var allowed bool
		if e := tx.QueryRow(ctx, `SELECT enabled AND allow_metadata AND revision=$3 FROM plume.classification_ai_profiles WHERE workspace_id=$1 AND id=$2 FOR SHARE`, ws, id, rev).Scan(&allowed); e != nil {
			return e
		}
		if !allowed {
			return ErrConflict
		}
		return identityAudit(ctx, tx, ws, actor, "defense.advice_requested", "defense", map[string]any{"profileId": id, "revision": rev, "engineRevision": engineRev, "intent": brief.Intent, "digest": brief.Digest})
	}))
}
