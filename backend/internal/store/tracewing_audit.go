package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidranalysis"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const tracewingAuditVersion = "tracewing-control-v1"

type tracewingChecks struct {
	key       flowResultKey
	events    []aidranalysis.Event
	published time.Time
	revision  int64
	digest    string
}

// A check keeps its opaque identity across revisions. Its evidence binds the
// inspected revision, relevant facts and outcome, never the page refresh time.
func (c *tracewingChecks) record(check, subject, kind, severity string, when time.Time, facts ...any) {
	ref := hex.EncodeToString(c.key.mac("tracewing-check", check, []byte(subject)))
	blob, _ := json.Marshal([]any{tracewingAuditVersion, ref, kind, severity, facts})
	id := "control:" + hex.EncodeToString(c.key.mac("tracewing-evidence", check, blob))
	c.events = append(c.events, aidranalysis.Event{ID: id, Source: "control", Control: check, ApplicationRef: subject, Kind: kind, Severity: severity, EntityRef: ref, ObservedAt: when.UTC()})
}

// tracewingAudit is workspace-scoped, read-only and requires no collectors
// or model connection. Callers verify membership or the worker's authority.
func tracewingAudit(ctx context.Context, tx pgx.Tx, ws int64, at time.Time) ([]aidranalysis.Event, []aidranalysis.Finding, error) {
	draft, err := aiConfiguration(ctx, tx, ws, false)
	if err != nil {
		return nil, nil, err
	}
	c := tracewingChecks{events: []aidranalysis.Event{}}
	if c.key, err = loadFlowResultKey(ctx, tx, ws); err != nil {
		return nil, nil, err
	}
	anchor := draft.UpdatedAt
	if anchor.IsZero() {
		// A fresh workspace has no catalog timestamp. Anchor that state to
		// the tenant record, never the wall clock or an invented epoch.
		if err = tx.QueryRow(ctx, `SELECT t.updated_at FROM plume.workspaces w JOIN plume.tenants t ON t.id=w.tenant_id WHERE w.id=$1`, ws).Scan(&anchor); err != nil {
			return nil, nil, err
		}
	}
	if draft.PublishedRevision <= 0 || draft.PublishedAt == nil {
		c.record("catalog_unpublished", "", "catalog_unpublished", "P2", anchor, draft.Revision, aisecurity.ConfigDigest(draft.Configuration))
		return c.events, aidranalysis.Analyze(c.events), nil
	}

	published, digest, err := publishedAISecurityCatalog(ctx, tx, ws)
	if err != nil {
		return nil, nil, err
	}
	if aisecurity.ValidateConfig(published) != nil || digest != draft.PublishedDigest || at.Before(*draft.PublishedAt) {
		return nil, nil, ErrConflict
	}
	c.published, c.revision, c.digest = draft.PublishedAt.UTC(), draft.PublishedRevision, digest
	c.check("catalog_unpublished", "", "P2", true, c.published)
	draftDigest := aisecurity.ConfigDigest(draft.Configuration)
	c.check("draft_pending", "", "P2", draft.Revision == draft.PublishedRevision && draftDigest == digest,
		laterControlTime(anchor, c.published), draft.Revision, draftDigest)

	// Reuse the deterministic baseline engine with an explicit published
	// snapshot. A newly saved draft never grants runtime assurance.
	probes := verifyDraft(AISecurityConfiguration{Revision: c.revision, Configuration: published}, at)
	c.check("policy_failed", "", "P1", probes.Status == "passed" && len(probes.Cases) > 0 && len(probes.CoverageGaps) == 0, c.published,
		probes.BaselineDigest, probes.EngineVersion, probes.InspectionVersion, probes.Status, probes.Cases, probes.CoverageGaps)

	gateway, err := gatewayConfig(ctx, tx, ws, "")
	if err != nil {
		return nil, nil, err
	}
	if gateway.Enabled {
		var updated time.Time
		if err = tx.QueryRow(ctx, `SELECT updated_at FROM plume.ai_gateway_settings WHERE workspace_id=$1 AND revision=$2`, ws, gateway.Revision).Scan(&updated); err != nil {
			return nil, nil, err
		}
		c.check("gateway_drift", "", "P1", gateway.CatalogDigest == digest, laterControlTime(updated, c.published), gateway.Revision, gateway.CatalogDigest)
	}

	evidence, err := continuousEvidence(ctx, tx, ws)
	if err != nil {
		return nil, nil, err
	}
	if evidence.PublishedRevision != c.revision || evidence.CatalogDigest != digest {
		return nil, nil, ErrConflict
	}
	c.applications(published, at, evidence)
	return c.events, aidranalysis.Analyze(c.events), nil
}

func laterControlTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (c *tracewingChecks) check(check, app, severity string, ok bool, when time.Time, facts ...any) {
	kind := check
	if ok {
		kind, severity = "control_verified", "P3"
	}
	c.record(check, app, kind, severity, when, c.revision, c.digest, facts)
}

// A passing binding check only attests to the listed catalog relations.
// Applications no longer in scope do not generate passing records.
func (c *tracewingChecks) applications(cfg aisecurity.Config, at time.Time, evidence ContinuousEvidence) {
	principals := map[string]aisecurity.Principal{}
	for _, p := range cfg.Principals {
		principals[p.ID] = p
	}
	tools := map[string]aisecurity.Tool{}
	for _, t := range cfg.Tools {
		tools[t.ID] = t
	}
	documents := map[string]aisecurity.Document{}
	for _, d := range cfg.Documents {
		documents[d.ID] = d
	}
	models := map[string]aisecurity.Model{}
	for _, m := range cfg.Models {
		models[m.ID] = m
	}
	coverage := map[string]ContinuousApplication{}
	for _, item := range evidence.Items {
		coverage[item.ApplicationRef] = item
	}
	authorized := func(expiry *time.Time) bool {
		if expiry == nil {
			return !cfg.Policy.RequireAuthorizationLeases
		}
		return expiry.After(at)
	}
	for _, app := range cfg.Applications {
		if !app.Enabled {
			continue
		}
		ref := c.key.ref("ai-decision-app", app.ID)
		valid := map[string]bool{}
		var invalid []string
		for _, id := range app.PrincipalIDs {
			p := principals[id]
			if p.Enabled && authorized(p.AuthorizationExpiresAt) && slices.Contains(p.ApplicationIDs, app.ID) {
				valid[id] = true
			} else {
				invalid = append(invalid, id)
			}
		}
		c.check("identity_gap", ref, "P2", len(valid) > 0 && len(invalid) == 0, c.published, invalid)

		eligible := func(ids []string) bool { return slices.ContainsFunc(ids, func(id string) bool { return valid[id] }) }

		if len(app.ToolIDs) > 0 {
			invalid = nil
			for _, id := range app.ToolIDs {
				t := tools[id]
				if !t.Enabled || !slices.Contains(t.AllowedApplicationIDs, app.ID) || !eligible(t.AllowedPrincipalIDs) ||
					len(t.Actions) == 0 || len(t.Targets) == 0 || !cfg.Policy.AllowsDestination(t.Handling, at) ||
					t.Protocol == "mcp_http" && len(t.DefinitionDigests) != len(t.Actions) {
					invalid = append(invalid, id)
				}
			}
			c.check("tool_gap", ref, "P2", len(invalid) == 0, c.published, invalid)
		}
		if len(app.DocumentIDs) > 0 {
			invalid = nil
			for _, id := range app.DocumentIDs {
				d := documents[id]
				if !d.Enabled || !authorized(d.AuthorizationExpiresAt) || !eligible(d.AllowedPrincipalIDs) ||
					d.KnowledgeBaseID == "" || d.Version == "" || d.ACLVersion == "" || d.UsePolicy != nil && len(d.UsePolicy.AllowedPurposes) == 0 ||
					cfg.Policy.RequirePinnedSourceContent && d.IntegrityDigest == "" {
					invalid = append(invalid, id)
				}
			}
			c.check("knowledge_gap", ref, "P2", len(invalid) == 0, c.published, invalid)
		}
		if len(app.ModelIDs) > 0 {
			invalid = nil
			for _, id := range app.ModelIDs {
				m := models[id]
				if !m.Enabled || !slices.Contains(m.AllowedApplicationIDs, app.ID) || !slices.Contains(cfg.Policy.AllowedModelRegions, m.Region) || !cfg.Policy.AllowsDestination(m.Handling, at) {
					invalid = append(invalid, id)
				}
			}
			c.check("model_gap", ref, "P2", len(invalid) == 0, c.published, invalid)
		}
		c.receipts(ref, coverage[ref], evidence.Truncated)
	}
}

func (c *tracewingChecks) receipts(ref string, item ContinuousApplication, truncated bool) {
	if item.Unknown > 0 || item.Conflicts > 0 {
		// A later successful request changes the coverage matrix and its
		// timestamp, but cannot change an unresolved attempt. Anchor this
		// check to the publication and the pending evidence only.
		c.record("receipt_gap", ref, "receipt_conflict", "P1", c.published,
			c.revision, c.digest, item.reviewReceiptID, item.Unknown, item.Conflicts)
		return
	}
	when := c.published
	if item.LastValidAt != nil {
		when = laterControlTime(when, *item.LastValidAt)
	}
	complete := item.ActiveSources > 0 && len(item.Checks) > 0 && !truncated && !item.Limited && item.Reason == "covered"
	for _, check := range item.Checks {
		complete = complete && check.ReceiptID > 0 && !check.ReceiptUnavailable
	}
	c.check("receipt_gap", ref, "P2", complete, when, item.ActiveSources, item.Checks, item.Reason, item.Limited, truncated)
}
