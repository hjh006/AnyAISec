package store

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// GatewayCoverage counts gateway steps separately from independent application
// checks. The two receipt namespaces have independent denominators.
type GatewayCoverage struct {
	ApplicationRef string     `json:"applicationRef,omitempty"`
	CatalogDigest  string     `json:"catalogDigest,omitempty"`
	Scanned        int        `json:"scanned"`
	Verified       int        `json:"verified"`
	LastValidAt    *time.Time `json:"lastValidAt,omitempty"`
	TaskID         string     `json:"taskId,omitempty"`
	Reason         string     `json:"reason"`
}

type ContinuousSource struct {
	ID          int64      `json:"id"`
	Reason      string     `json:"reason"`
	Received    int        `json:"received"`
	Valid       []string   `json:"valid,omitempty"`
	LastValidAt *time.Time `json:"lastValidAt,omitempty"`
}

func (app *ContinuousApplication) observeSource(id int64, events []AISecurityRuntimeEvent, limited bool, since, at time.Time) {
	src := ContinuousApplication{ApplicationRef: app.ApplicationRef, refKey: app.refKey, ActiveSources: 1, Limited: limited}
	for _, c := range app.Checks {
		src.Checks = append(src.Checks, ContinuousEvidenceCheck{Kind: c.Kind})
	}
	src.observe(events, since, at)
	entry := ContinuousSource{ID: id, Received: len(events), LastValidAt: src.LastValidAt}
	for i, c := range src.Checks {
		if c.ReceiptID > 0 {
			entry.Valid = append(entry.Valid, c.Kind)
			app.Checks[i].ReceiptID = max(app.Checks[i].ReceiptID, c.ReceiptID)
		}
	}
	entry.Reason = src.reason(len(entry.Valid) == len(src.Checks))
	if entry.Reason == "no_activity" && len(events) > 0 {
		entry.Reason = "no_eligible"
	}
	app.Sources = append(app.Sources, entry)
	app.Limited = app.Limited || limited
	app.Unknown += src.Unknown
	app.Conflicts += src.Conflicts
	app.Discarded += src.Discarded
	app.reviewReceiptID = max(app.reviewReceiptID, src.reviewReceiptID)
	app.reviews = append(app.reviews, src.reviews...)
	if src.LastValidAt != nil && (app.LastValidAt == nil || src.LastValidAt.After(*app.LastValidAt)) {
		app.LastValidAt = src.LastValidAt
	}
}
func (app ContinuousApplication) reason(complete bool) string {
	switch {
	case app.ActiveSources == 0:
		if len(app.Sources) > 0 {
			return app.Sources[0].Reason
		}
		return "no_source"
	case app.Conflicts > 0:
		return "conflict"
	case app.Unknown > 0:
		return "unknown"
	case app.Limited:
		return "limited"
	case !complete && app.Discarded > 0:
		return "unsupported"
	case app.LastValidAt == nil && !complete:
		if slices.ContainsFunc(app.Sources, func(s ContinuousSource) bool { return s.Received > 0 }) {
			return "no_eligible"
		}
		return "no_activity"
	case !complete:
		return "partial"
	default:
		return "covered"
	}
}

// Explain missing authority without ever using an inactive source to grant
// coverage. Include only the latest inactive binding per enabled application.
func inactiveVerificationSources(ctx context.Context, tx pgx.Tx, ws int64, out *ContinuousEvidence, index map[string]int) error {
	apps := make([]string, 0, len(index))
	for app := range index {
		apps = append(apps, app)
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (s.application_id) s.application_id,s.id,
 CASE WHEN s.revoked_at IS NOT NULL THEN 'revoked' WHEN m.user_id IS NULL THEN 'owner_lost' ELSE 'version_changed' END
 FROM plume.ai_security_runtime_sources s LEFT JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.created_by AND m.role='owner'
 WHERE s.workspace_id=$1 AND s.application_id=ANY($2) AND (s.revoked_at IS NOT NULL OR m.user_id IS NULL OR s.catalog_digest<>$3)
 ORDER BY s.application_id,(s.catalog_digest=$3) DESC,s.id DESC`, ws, apps, out.CatalogDigest)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var src ContinuousSource
		if err = rows.Scan(&id, &src.ID, &src.Reason); err != nil {
			return err
		}
		a := &out.Items[index[id]]
		a.Sources = append(a.Sources, src)
	}
	return rows.Err()
}

type gatewayMatrix map[[2]string]*GatewayCoverage

func (m gatewayMatrix) sample(key flowResultKey, app, catalog string) *GatewayCoverage {
	k := [2]string{app, catalog}
	if m[k] == nil {
		entry := &GatewayCoverage{ApplicationRef: key.ref("ai-decision-app", app)}
		if securityHex(catalog, 64) {
			entry.CatalogDigest = catalog
		}
		m[k] = entry
	}
	m[k].Scanned++
	return m[k]
}
func (row *GatewayCoverage) valid(p behaviorPoint) {
	row.Verified++
	if row.LastValidAt == nil || p.At.After(*row.LastValidAt) {
		at := p.At
		row.LastValidAt = &at
		row.TaskID = p.TaskID
	}
}
func (m gatewayMatrix) finish(r *AgentBehaviorReport) {
	for _, entry := range m {
		switch {
		case entry.ApplicationRef == "":
			entry.Reason = "missing_lineage"
		case entry.Verified < entry.Scanned:
			entry.Reason = "incomplete"
		default:
			entry.Reason = "covered"
		}
		r.Coverage = append(r.Coverage, *entry)
	}
	slices.SortFunc(r.Coverage, func(a, b GatewayCoverage) int {
		return cmp.Or(cmp.Compare(b.Scanned, a.Scanned), cmp.Compare(a.ApplicationRef, b.ApplicationRef), cmp.Compare(a.CatalogDigest, b.CatalogDigest))
	})
	if len(r.Coverage) > continuousDetailLimit {
		r.Coverage = r.Coverage[:continuousDetailLimit]
		r.Truncated = true
	}
}
