package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const (
	continuousSourceLimit  = 100 // same bound as CreateAISecurityRuntimeSource
	continuousReceiptLimit = 128 // retained receipts per active source
	continuousDetailLimit  = 50  // application details retained per run
)

// ContinuousEvidence describes reports from authenticated sources, not
// independent tests of a deployment. Only workspace references and receipt
// row numbers survive in a run; never copy the audit record into history.
type ContinuousEvidence struct {
	Status            string                  `json:"status"`
	WindowHours       int                     `json:"windowHours"`
	PublishedRevision int64                   `json:"publishedRevision"`
	CatalogDigest     string                  `json:"catalogDigest"`
	Applications      int                     `json:"applications"`
	Covered           int                     `json:"covered"`
	Required          int                     `json:"required"`
	Observed          int                     `json:"observed"`
	Unknown           int                     `json:"unknown"`
	Conflicts         int                     `json:"conflicts"`
	Truncated         bool                    `json:"truncated"`
	Items             []ContinuousApplication `json:"items"`
}

type ContinuousApplication struct {
	Sources []ContinuousSource `json:"sources,omitempty"`
	// An example for the review agent only. Never use it to satisfy a check.
	reviewReceiptID int64
	reviews         []VerificationRetestItem
	refKey          flowResultKey
	LastValidAt     *time.Time                `json:"lastValidAt,omitempty"`
	Discarded       int                       `json:"discarded,omitempty"`
	Limited         bool                      `json:"limited,omitempty"`
	Reason          string                    `json:"reason,omitempty"`
	ApplicationRef  string                    `json:"applicationRef"`
	ActiveSources   int                       `json:"activeSources"`
	Unknown         int                       `json:"unknown"`
	Conflicts       int                       `json:"conflicts"`
	Checks          []ContinuousEvidenceCheck `json:"checks"`
}

type ContinuousEvidenceCheck struct {
	ReceiptUnavailable bool   `json:"receiptUnavailable,omitempty"`
	Kind               string `json:"kind"`
	ReceiptID          int64  `json:"receiptId,omitempty"`
}

// Applicability follows the enabled assets linked to this application in
// the published catalog. User permissions are checked by the policy probes.
func continuousChecks(cfg aisecurity.Config, app aisecurity.Application) []ContinuousEvidenceCheck {
	var checks []ContinuousEvidenceCheck
	if slices.ContainsFunc(cfg.Models, func(m aisecurity.Model) bool {
		return m.Enabled && slices.Contains(app.ModelIDs, m.ID) && slices.Contains(m.AllowedApplicationIDs, app.ID)
	}) {
		checks = append(checks, ContinuousEvidenceCheck{Kind: "model"})
	}
	if slices.ContainsFunc(cfg.Documents, func(d aisecurity.Document) bool {
		return d.Enabled && slices.Contains(app.DocumentIDs, d.ID)
	}) {
		checks = append(checks, ContinuousEvidenceCheck{Kind: "rag"})
	}
	if slices.ContainsFunc(cfg.Tools, func(t aisecurity.Tool) bool {
		return t.Enabled && slices.Contains(app.ToolIDs, t.ID) && slices.Contains(t.AllowedApplicationIDs, app.ID)
	}) {
		checks = append(checks, ContinuousEvidenceCheck{Kind: "tool"})
	}
	checks = append(checks, ContinuousEvidenceCheck{Kind: "denial"})
	if len(checks) > 1 {
		checks = append(checks, ContinuousEvidenceCheck{Kind: "held"})
	}
	return checks
}

// continuousEvidence runs in the caller's repeatable-read snapshot. A new
// publication, even of an identical digest, starts a new observation window.
func continuousEvidence(ctx context.Context, tx pgx.Tx, ws int64) (ContinuousEvidence, error) {
	out := ContinuousEvidence{Status: "unpublished", WindowHours: 24, Items: []ContinuousApplication{}}
	var key flowResultKey
	var since, asOf time.Time
	err := tx.QueryRow(ctx, `
		SELECT c.published_revision,w.data_flow_result_key,
			GREATEST(c.published_at,transaction_timestamp()-interval '24 hours'),transaction_timestamp()
		FROM plume.ai_security_configurations c JOIN plume.workspaces w ON w.id=c.workspace_id
		WHERE c.workspace_id=$1 AND c.published_revision>0`, ws).Scan(&out.PublishedRevision, &key, &since, &asOf)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	cfg, digest, err := publishedAISecurityCatalog(ctx, tx, ws)
	if err != nil {
		return out, err
	}
	out.CatalogDigest = digest
	byApp := make(map[string]int)
	for _, app := range cfg.Applications {
		if app.Enabled {
			byApp[app.ID] = len(out.Items)
			out.Items = append(out.Items, ContinuousApplication{
				ApplicationRef: key.ref("ai-decision-app", app.ID), refKey: key,
				Checks: continuousChecks(cfg, app),
			})
		}
	}
	out.Applications = len(out.Items)
	if out.Applications == 0 {
		out.Status = "inactive"
		return out, nil
	}
	// The active source quota bounds the lateral scans. Keep sources with
	// zero eligible reports visible to distinguish them from missing setup.
	rows, err := tx.Query(ctx, `
		WITH sources AS (
			SELECT s.application_id,s.id FROM plume.ai_security_runtime_sources s
			WHERE s.workspace_id=$1 AND s.catalog_digest=$2 AND s.revoked_at IS NULL
				AND EXISTS (SELECT 1 FROM plume.memberships m
					WHERE m.workspace_id=s.workspace_id AND m.user_id=s.created_by AND m.role='owner')
			ORDER BY s.id DESC LIMIT $5
		)
		SELECT s.application_id,s.id,COALESCE(e.id,0),COALESCE(e.record,'{}'::jsonb),
		       COALESCE(r.result->>'mediaVersion','')
		FROM sources s
		LEFT JOIN LATERAL (
			SELECT id,event_id,record FROM plume.retained_ai_runtime_events
			WHERE source_id=s.id AND received_at BETWEEN $3 AND $4
			ORDER BY id DESC LIMIT $6
		) e ON true
		LEFT JOIN plume.retained_structured_results r
		  ON r.workspace_id=$1 AND COALESCE(r.source_id,0)=s.id AND r.event_id=e.event_id
		ORDER BY s.id DESC,e.id DESC`, ws, digest, since, asOf, continuousSourceLimit+1, continuousReceiptLimit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var source int64
	var sources, receipts int
	var item *ContinuousApplication
	var events []AISecurityRuntimeEvent
	for rows.Next() {
		var app, mediaVersion string
		var event AISecurityRuntimeEvent
		if err = rows.Scan(&app, &event.SourceID, &event.ID, &event.Record, &mediaVersion); err != nil {
			return out, err
		}
		// The reconstructed source audit omits media metadata. Consult the
		// retained result so a legacy inspector cannot count as current.
		if event.Record.Decision.MediaInspectionVersion == "" {
			event.Record.Decision.MediaInspectionVersion = mediaVersion
		}
		index, ok := byApp[app]
		if !ok {
			continue
		}
		if event.SourceID != source {
			if sources == continuousSourceLimit {
				out.Truncated = true
				break
			}
			if item != nil {
				item.observeSource(source, events, receipts > continuousReceiptLimit, since, asOf)
			}
			source, item, events = event.SourceID, &out.Items[index], events[:0]
			sources++
			receipts = 0
			item.ActiveSources++
		}
		receipts++
		if receipts > continuousReceiptLimit {
			item.Limited = true
			out.Truncated = true
			continue
		}
		if event.ID != 0 && event.Record.Decision.ApplicationID == app && event.Record.Decision.CatalogDigest == digest {
			events = append(events, event)
		}
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if item != nil {
		item.observeSource(source, events, receipts > continuousReceiptLimit, since, asOf)
	}
	rows.Close()
	if err = inactiveVerificationSources(ctx, tx, ws, &out, byApp); err != nil {
		return out, err
	}
	out.summarize()
	return out, nil
}

func (app *ContinuousApplication) observe(events []AISecurityRuntimeEvent, since, asOf time.Time) {
	// Use the same conflict checks as the full request view. A terminal
	// receipt can prove a reported outcome even if earlier stages are absent.
	events = slices.DeleteFunc(events, func(e AISecurityRuntimeEvent) bool {
		return e.Record.ObservedAt.Before(since) || e.Record.ObservedAt.After(asOf)
	})
	conflict := map[int64]bool{}
	for _, chain := range aiRuntimeRequests(events) {
		if len(chain.Issues) != 0 {
			app.Conflicts++
			app.addReview("conflict", chain.SourceID, chain.AttemptID, chain.RequestID, slices.Max(chain.EventIDs))
			for _, id := range chain.EventIDs {
				conflict[id] = true
				app.reviewReceiptID = max(app.reviewReceiptID, id)
			}
		}
	}
	for _, e := range events {
		r := e.Record
		if aiRuntimeCompatibility(r) != "supported_profile" {
			app.Discarded++
			continue
		}
		if r.Stage == "completed" && r.Execution.Attempted && r.Execution.Outcome == "unknown" {
			app.Unknown++
			app.addReview("unknown", e.SourceID, r.AttemptID, r.RequestID, e.ID)
			app.reviewReceiptID = max(app.reviewReceiptID, e.ID)
		}
		if conflict[e.ID] {
			continue
		}
		var kind string
		switch {
		case r.Stage == "decision" && r.Decision.Outcome == "deny":
			kind = "denial"
		case r.Stage == "completed" && r.Execution.Outcome == "blocked_output" && !r.Execution.OutputReleased:
			kind = "held"
		case r.Stage == "completed" && r.Execution.Outcome == "succeeded" &&
			(r.Decision.Kind == "model" || r.Decision.Kind == "rag" || r.Decision.Kind == "tool"):
			kind = r.Decision.Kind
		default:
			continue
		}
		for i := range app.Checks {
			if app.Checks[i].Kind == kind {
				if app.LastValidAt == nil || app.LastValidAt.Before(r.ObservedAt) {
					at := r.ObservedAt
					app.LastValidAt = &at
				}
				app.Checks[i].ReceiptID = max(app.Checks[i].ReceiptID, e.ID)
			}
		}
	}
}

// Keep one opaque target per attempt and issue type. The original attempt,
// request and any customer data never enter verification history.
func (app *ContinuousApplication) addReview(kind string, source int64, attempt, request string, id int64) {
	if attempt == "" {
		attempt = request
	}
	if attempt == "" {
		attempt = fmt.Sprint(id)
	}
	ref := app.refKey.ref("ai-execution-review", fmt.Sprintf("%d/%s", source, attempt))
	app.reviews = append(app.reviews, VerificationRetestItem{Kind: "execution", Key: kind, ApplicationRef: app.ApplicationRef, ScopeRef: ref, ReceiptID: id, Status: "pending"})
}

func (out *ContinuousEvidence) summarize() {
	for i := range out.Items {
		item := &out.Items[i]
		out.Unknown += item.Unknown
		out.Conflicts += item.Conflicts
		out.Required += len(item.Checks)
		complete := true
		for _, check := range item.Checks {
			if check.ReceiptID > 0 {
				out.Observed++
			} else {
				complete = false
			}
		}
		item.Reason = item.reason(complete)
		if complete && item.Unknown == 0 && item.Conflicts == 0 && !item.Limited {
			out.Covered++
		}
	}
	if len(out.Items) > continuousDetailLimit {
		out.Items = out.Items[:continuousDetailLimit]
		out.Truncated = true
	}
	switch {
	case out.Observed == 0:
		out.Status = "missing"
	case !out.Truncated && out.Unknown == 0 && out.Conflicts == 0 && out.Observed == out.Required:
		out.Status = "covered"
	default:
		out.Status = "partial"
	}
}
