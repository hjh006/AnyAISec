package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

func TestAISecurityHistoryReachesBeyondPreviewsAndPreservesHistoricalGates(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	cfg := aiTestConfig()
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 0, cfg); err != nil {
		t.Fatal(err)
	}
	decision, _ := json.Marshal(aisecurity.Decision{Kind: "model", Outcome: "allow", CatalogVersion: "historical-v1", CatalogDigest: aisecurity.ConfigDigest(cfg)})
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_decisions(workspace_id,actor_id,configuration_revision,decision) SELECT $1,$2,1,$3 FROM generate_series(1,103)`, f.ws.ID, f.user.ID, decision); err != nil {
		t.Fatal(err)
	}
	evaluation, _ := json.Marshal(AISecurityEvaluation{ConfigurationRevision: 1, CatalogDigest: aisecurity.ConfigDigest(cfg), Status: "passed", GateEligible: true, GateVersion: "historical-gate", EngineVersion: "historical-engine", InspectionVersion: "historical-inspector", Scope: []string{}, Cases: []AISecurityEvaluationCase{}, CoverageGaps: []string{}})
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_evaluations(workspace_id,actor_id,configuration_revision,catalog_digest,status,result) SELECT $1,$2,1,$3,'passed',$4 FROM generate_series(1,33)`, f.ws.ID, f.user.ID, aisecurity.ConfigDigest(cfg), evaluation); err != nil {
		t.Fatal(err)
	}
	rawRequest, _ := json.Marshal(aisecurity.Request{RequestID: "synthetic-history-0001", Kind: "tool", ApplicationID: "enterprise-app", PrincipalID: "branch-user", ToolID: "approved-tool", Action: "update", Target: "crm-approved", Arguments: map[string]string{"record": "approved"}, IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour)})
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_approvals(workspace_id,configuration_revision,catalog_digest,request_digest,request_metadata,requested_by,status,expires_at) SELECT $1,1,$2,$3,$4,$5,'proposed',clock_timestamp()+interval '1 hour' FROM generate_series(1,103)`, f.ws.ID, aisecurity.ConfigDigest(cfg), strings.Repeat("b", 64), rawRequest, f.user.ID); err != nil {
		t.Fatal(err)
	}
	for i := range 101 {
		pack := BaselineAISecurityRegressionPack()
		pack.Version = fmt.Sprintf("history-v%d", i)
		pack.Digest = aiPackDigest(pack)
		raw, _ := json.Marshal(pack)
		if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_regression_packs(workspace_id,pack_id,version,digest,pack,created_by) VALUES($1,$2,$3,$4,$5,$6)`, f.ws.ID, pack.PackID, pack.Version, pack.Digest, raw, f.user.ID); err != nil {
			t.Fatal(err)
		}
	}
	bundle, err := f.repo.AISecurityBundle(ctx, f.ws.ID, f.user.ID)
	if err != nil || len(bundle.Decisions) != 100 || len(bundle.Evaluations) != 30 || len(bundle.Approvals) != 100 {
		t.Fatal("legacy preview contract changed", err)
	}
	for _, collection := range []string{"decisions", "evaluations", "approvals"} {
		window := bundle.HistoryCoverage[collection]
		if !window.HasMore || window.NextCursor == "" {
			t.Fatal("preview hides remaining history", collection, window)
		}
	}
	q := AISecurityHistoryQuery{Limit: 50}
	first, err := f.repo.AISecurityDecisions(ctx, f.ws.ID, f.user.ID, q)
	if err != nil || !first.HasMore || len(first.Items) != 50 {
		t.Fatal("decision first page", err)
	}
	q.Before, q.Kind = first.NextCursor, "rag"
	if _, err = f.repo.AISecurityDecisions(ctx, f.ws.ID, f.user.ID, q); !errors.Is(err, ErrInvalid) {
		t.Fatal("history cursor reused after filter change", err)
	}
	if _, err = f.repo.AISecurityApprovalsPage(ctx, f.ws.ID, f.user.ID, AISecurityHistoryQuery{Before: first.NextCursor, Limit: 50}); !errors.Is(err, ErrInvalid) {
		t.Fatal("history cursor reused across collections", err)
	}
	other := assessmentSourceTestStore(t)
	if _, err = f.repo.AISecurityDecisions(ctx, other.ws.ID, other.user.ID, AISecurityHistoryQuery{Before: first.NextCursor, Limit: 50}); !errors.Is(err, ErrInvalid) {
		t.Fatal("history cursor escaped workspace", err)
	}
	if _, err = f.repo.AISecurityDecision(ctx, other.ws.ID, other.user.ID, first.Items[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("history detail escaped workspace", err)
	}
	remaining, err := f.repo.AISecurityDecisions(ctx, f.ws.ID, f.user.ID, AISecurityHistoryQuery{Limit: 50, Before: bundle.HistoryCoverage["decisions"].NextCursor})
	if err != nil || len(remaining.Items) != 3 || remaining.HasMore {
		t.Fatal("preview continuation not usable", remaining, err)
	}
	for _, collection := range []string{"decisions", "evaluations", "approvals", "regression-packs"} {
		cursor, count := "", 0
		seen := map[int64]bool{}
		for {
			q := AISecurityHistoryQuery{Limit: 50, Before: cursor}
			ids, more, next := []int64{}, false, ""
			switch collection {
			case "decisions":
				p, e := f.repo.AISecurityDecisions(ctx, f.ws.ID, f.user.ID, q)
				err, more, next = e, p.HasMore, p.NextCursor
				for _, item := range p.Items {
					ids = append(ids, item.ID)
				}
			case "evaluations":
				p, e := f.repo.AISecurityEvaluationsPage(ctx, f.ws.ID, f.user.ID, q)
				err, more, next = e, p.HasMore, p.NextCursor
				for _, item := range p.Items {
					ids = append(ids, item.ID)
				}
			case "approvals":
				p, e := f.repo.AISecurityApprovalsPage(ctx, f.ws.ID, f.user.ID, q)
				err, more, next = e, p.HasMore, p.NextCursor
				for _, item := range p.Items {
					ids = append(ids, item.ID)
				}
			case "regression-packs":
				p, e := f.repo.AISecurityRegressionPackPage(ctx, f.ws.ID, f.user.ID, q)
				err, more, next = e, p.HasMore, p.NextCursor
				for _, item := range p.Items {
					ids = append(ids, item.ID)
				}
			}
			if err != nil {
				t.Fatal(collection, err)
			}
			for i, id := range ids {
				if seen[id] || i > 0 && ids[i-1] <= id {
					t.Fatal("unstable history keyset", collection)
				}
				seen[id] = true
			}
			count += len(ids)
			if !more {
				if next != "" {
					t.Fatal("terminal cursor")
				}
				break
			}
			cursor = next
		}
		if expected := map[string]int{"decisions": 103, "evaluations": 33, "approvals": 103, "regression-packs": 101}[collection]; count != expected {
			t.Fatal("history lost after preview", collection, count)
		}
	}
	item, err := f.repo.AISecurityDecision(ctx, f.ws.ID, f.user.ID, first.Items[0].ID)
	if err != nil || !strings.HasPrefix(item.Decision.CatalogVersion, "~") || item.Decision.CatalogVersion != first.Items[0].Decision.CatalogVersion || item.CreatedAt.IsZero() || item.Mode != "evaluation" {
		t.Fatal("historical decision rewritten", err)
	}
	evals, err := f.repo.AISecurityEvaluationsPage(ctx, f.ws.ID, f.user.ID, AISecurityHistoryQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	history, err := f.repo.AISecurityEvaluation(ctx, f.ws.ID, f.user.ID, evals.Items[0].ID)
	if err != nil || !strings.HasPrefix(history.EngineVersion, "~") || !strings.HasPrefix(history.InspectionVersion, "~") || history.EngineVersion != evals.Items[0].EngineVersion || history.InspectionVersion != evals.Items[0].InspectionVersion || !history.GateEligible {
		t.Fatal("historical evaluation recomputed", err)
	}
	reviewer := gatewayTestMember(t, f, "reviewer")
	if _, err = f.repo.PublishAISecurity(ctx, f.ws.ID, reviewer, 1, history.ID, "Synthetic historical gate must remain ineligible today"); !errors.Is(err, ErrEvidenceRequired) {
		t.Fatal("history read promoted an obsolete gate", err)
	}
}

func TestAISecurityBundleHistoryPreviewAtLimit(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	decision, err := json.Marshal(aisecurity.Decision{Kind: "model", Outcome: "allow", CatalogVersion: "historical-v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_security_decisions(workspace_id,actor_id,configuration_revision,decision) SELECT $1,$2,1,$3 FROM generate_series(1,100)`, f.ws.ID, f.user.ID, decision); err != nil {
		t.Fatal(err)
	}
	bundle, err := f.repo.AISecurityBundle(ctx, f.ws.ID, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Decisions) != 100 || bundle.Evaluations == nil || bundle.Approvals == nil {
		t.Fatal("bundle preview must preserve bounded rows and empty arrays")
	}
	for collection, limit := range map[string]int{"decisions": 100, "evaluations": 30, "approvals": 100} {
		if want, got := (AISecurityHistoryWindow{Limit: limit}), bundle.HistoryCoverage[collection]; got != want {
			t.Fatalf("bundle %s history coverage = %+v, want %+v", collection, got, want)
		}
	}
	page, err := f.repo.AISecurityDecisions(ctx, f.ws.ID, f.user.ID, AISecurityHistoryQuery{Limit: 100})
	if err != nil || !reflect.DeepEqual(bundle.Decisions, page.Items) || bundle.HistoryCoverage["decisions"] != page.AISecurityHistoryWindow {
		t.Fatal("bundle and history page must expose the same first window", err)
	}
}

func TestAISecurityHistoryDoesNotExpandExecutableApprovalLimit(t *testing.T) {
	f := assessmentSourceTestStore(t)
	cfg := aiTestConfig()
	raw, _ := json.Marshal(aisecurity.Request{RequestID: "synthetic-approval-cap", ApplicationID: "enterprise-app", PrincipalID: "branch-user", ToolID: "approved-tool", Action: "update", Target: "crm-approved", IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour)})
	if _, err := f.pool.Exec(t.Context(), `INSERT INTO plume.ai_security_approvals(workspace_id,configuration_revision,catalog_digest,request_digest,request_metadata,requested_by,reviewed_by,status,expires_at) SELECT $1,1,$2,$3,$4,$5,$5,'approved',clock_timestamp()+interval '1 hour' FROM generate_series(1,1001)`, f.ws.ID, aisecurity.ConfigDigest(cfg), strings.Repeat("b", 64), raw, f.user.ID); err != nil {
		t.Fatal(err)
	}
	count, cursor := 0, ""
	for {
		p, err := f.repo.AISecurityApprovalsPage(t.Context(), f.ws.ID, f.user.ID, AISecurityHistoryQuery{Limit: 200, Before: cursor, Status: "approved"})
		if err != nil {
			t.Fatal(err)
		}
		count += len(p.Items)
		if !p.HasMore {
			break
		}
		cursor = p.NextCursor
	}
	if count != 1001 {
		t.Fatal("history must reach records beyond the execution cap", count)
	}
	err := pgx.BeginTxFunc(t.Context(), f.pool, pgx.TxOptions{}, func(tx pgx.Tx) error { return aiAttachApprovals(t.Context(), tx, f.ws.ID, 1, &cfg) })
	if !errors.Is(err, ErrRuntimeLimit) {
		t.Fatal("history pagination changed executable approval cap", err)
	}
}

func TestDecisionHistoryPersistsOnlyResultsAndProjectsOlderRecords(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	cfg := aiTestConfig()
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 0, cfg); err != nil {
		t.Fatal(err)
	}
	const marker = "private-decision-fixture"
	now := time.Now().UTC()
	request := aisecurity.Request{RequestID: marker + "-request", ApplicationID: marker, PrincipalID: marker, IssuedAt: now, ExpiresAt: now.Add(time.Minute), Kind: "model"}
	saved, err := f.repo.EvaluateAISecurity(ctx, f.ws.ID, f.user.ID, request)
	if err != nil || saved.Decision.Outcome != "deny" || saved.Decision.Code != "application_or_principal_unknown" {
		t.Fatal("evaluation failed before result projection", saved.Decision.Code, err)
	}
	var stored []byte
	if err = f.pool.QueryRow(ctx, `SELECT decision FROM plume.ai_security_decisions WHERE id=$1`, saved.ID).Scan(&stored); err != nil || strings.Contains(string(stored), marker) || strings.Contains(string(stored), aisecurity.RequestDigest(request)) {
		t.Fatal("new evaluation persisted private fields", err)
	}
	read, err := f.repo.AISecurityDecision(ctx, f.ws.ID, f.user.ID, saved.ID)
	if err != nil || !reflect.DeepEqual(saved.Decision, read.Decision) {
		t.Fatal("saved decision result changed on read", err)
	}

	legacy := aisecurity.Decision{Kind: "model", Outcome: "deny", Code: marker, CatalogVersion: marker,
		RequestDigest: marker, SourceDigests: []string{marker}, MediaDigests: []string{marker}, LeaseChainDigest: marker, TaskScopeDigest: marker,
		TaskPurpose: marker, TaskID: marker, ApplicationID: marker, PrincipalID: marker, AllowedDocumentIDs: []string{marker}, RequiresApproval: true,
		Coverage: []string{marker, "context_guard_v2_request_blocked"}, Categories: []string{marker, "email"}, Rules: []string{marker, "document_acl_denied"}}
	raw, _ := json.Marshal(legacy)
	var id int64
	if err = f.pool.QueryRow(ctx, `INSERT INTO plume.ai_security_decisions(workspace_id,actor_id,configuration_revision,decision) VALUES($1,$2,1,$3) RETURNING id`, f.ws.ID, f.user.ID, raw).Scan(&id); err != nil {
		t.Fatal(err)
	}
	detail, err := f.repo.AISecurityDecision(ctx, f.ws.ID, f.user.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(detail)
	d := detail.Decision
	if strings.Contains(string(encoded), marker) || !d.RequiresApproval || d.Code != "policy_denied" || len(d.AllowedDocumentIDs) != 1 || len(d.Categories) != 2 || len(d.Rules) != 1 || len(d.Coverage) != 1 || d.PrincipalID == d.ApplicationID || d.ApplicationID != saved.Decision.ApplicationID {
		t.Fatal("legacy history lost result facts or exposed identifiers")
	}
}
