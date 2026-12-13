package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func securityRuntimeAuditFixture(t *testing.T, app, digest string) aisecurity.AuditRecord {
	t.Helper()
	var record aisecurity.AuditRecord
	raw := fmt.Sprintf(`{"eventId":"%s","requestId":"accepted-request-1","stage":"completed","observedAt":%q,"decision":{"outcome":"allow","code":"allowed","rules":[],"catalogVersion":"ai-security-v1","catalogDigest":%q,"requestDigest":"%s","kind":"model","applicationId":%q,"principalId":"user-a","allowedDocumentIds":[],"categories":[],"requiresApproval":false,"coverage":[]},"execution":{"attempted":true,"outcome":"succeeded","httpStatus":200}}`, strings.Repeat("a", 32), time.Now().UTC().Format(time.RFC3339Nano), digest, strings.Repeat("c", 64), app)
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		t.Fatal(err)
	}
	return record
}

func TestAISecurityRuntimeEvidenceIndependentSourceAndHistoricalVersion(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	config := aisecurity.DefaultConfig()
	config.Applications = []aisecurity.Application{{ID: "app-a", Name: "Approved enterprise AI", Enabled: true, PrincipalIDs: []string{}, DocumentIDs: []string{}, ModelIDs: []string{}, ToolIDs: []string{}}}
	digest := aisecurity.ConfigDigest(config)
	body, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at) VALUES($1,1,$2,$3,1,$2,$4,$3,now())`, f.ws.ID, body, f.user.ID, digest); err != nil {
		t.Fatal(err)
	}
	tokenHash := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("source/%d", f.ws.ID))))
	source, err := f.repo.CreateAISecurityRuntimeSource(ctx, f.ws.ID, f.user.ID, AISecurityRuntimeSourceInput{Name: "Customer runtime", ApplicationID: "app-a", CatalogDigest: digest}, tokenHash)
	if err != nil {
		t.Fatal(err)
	}
	if source.IntakeStatus != "accepting" || source.ReceiptLimit != aiRuntimeReceiptLimit ||
		source.RemainingReceipts != aiRuntimeReceiptLimit || source.LastObservedAt != nil {
		t.Fatalf("new source intake status is inaccurate: %+v", source)
	}
	if _, err = f.repo.CreateAISecurityRuntimeSource(ctx, f.ws.ID, f.user.ID, AISecurityRuntimeSourceInput{Name: "Unknown application", ApplicationID: "other-app", CatalogDigest: digest}, strings.Repeat("d", 64)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unpublished application accepted: %v", err)
	}
	record := securityRuntimeAuditFixture(t, "app-a", digest)
	record.ObservedAt = record.ObservedAt.Truncate(time.Microsecond)
	first, err := f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, record)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, record)
	if err != nil || !replayed.Replayed || replayed.ID != first.ID {
		t.Fatalf("idempotent receipt failed: %+v %v", replayed, err)
	}
	conflict := record
	conflict.Execution.Outcome = "failed"
	conflict.Decision.Outcome = "deny"
	if _, err = f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, conflict); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting replay accepted: %v", err)
	}
	foreign := record
	foreign.Decision.ApplicationID = "app-b"
	if _, err = f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, foreign); !errors.Is(err, ErrForbidden) {
		t.Fatalf("source escaped application: %v", err)
	}
	foreign = record
	foreign.Decision.CatalogDigest = strings.Repeat("e", 64)
	if _, err = f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, foreign); !errors.Is(err, ErrForbidden) {
		t.Fatalf("source escaped pinned catalogue: %v", err)
	}
	view, err := f.repo.AISecurityRuntimeEvidence(ctx, f.ws.ID, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Sources) != 1 || view.Sources[0].ReceiptCount != 1 || !view.Sources[0].Current || len(view.Events) != 1 || view.Events[0].Stage != "completed" {
		t.Fatalf("invalid execution evidence %+v", view)
	}
	if source := view.Sources[0]; source.LastSeen == nil || source.LastObservedAt == nil ||
		!source.LastObservedAt.Equal(record.ObservedAt) || source.RemainingReceipts != aiRuntimeReceiptLimit-1 {
		t.Fatalf("observation time or remaining capacity lost: %+v", source)
	}
	if len(view.Requests) != 1 || view.Requests[0].Status != "incomplete" || view.Requests[0].RuntimeCompatibility != "unversioned" || view.Events[0].RuntimeCompatibility != "unversioned" {
		t.Fatalf("legacy standalone completion promoted to versioned full execution chain: %+v", view.Requests)
	}
	config.Applications[0].Name = "New published configuration"
	newDigest := aisecurity.ConfigDigest(config)
	body, _ = json.Marshal(config)
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET revision=2,configuration=$2,published_revision=2,published_configuration=$2,published_digest=$3 WHERE workspace_id=$1`, f.ws.ID, body, newDigest); err != nil {
		t.Fatal(err)
	}
	view, err = f.repo.AISecurityRuntimeEvidence(ctx, f.ws.ID, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Sources[0].Current || view.Events[0].Current || view.Sources[0].IntakeStatus != "accepting" {
		t.Fatal("historical configuration promoted to current effect")
	}
	olderRecord := record
	olderRecord.EventID = strings.Repeat("b", 32)
	olderRecord.ObservedAt = record.ObservedAt.Add(-time.Hour)
	if _, err = f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, olderRecord); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, "UPDATE plume.ai_security_runtime_sources SET receipt_count=$2 WHERE id=$1", source.ID, aiRuntimeReceiptLimit); err != nil {
		t.Fatal(err)
	}
	report, err := f.repo.AISecurityRuntimeEvidence(ctx, f.ws.ID, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	capped := report.Sources[0]
	if capped.LastObservedAt == nil || !capped.LastObservedAt.Equal(record.ObservedAt) ||
		capped.IntakeStatus != "capacity_reached" || capped.RemainingReceipts != 0 {
		t.Fatalf("late delivery changed the newest observation or capacity was hidden: %+v", capped)
	}
	if replay, err := f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, record); err != nil || !replay.Replayed || replay.ID != first.ID {
		t.Fatalf("source at capacity stopped confirming already recorded receipts: %+v, %v", replay, err)
	}
	olderRecord.EventID = strings.Repeat("d", 32)
	if _, err = f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, olderRecord); !errors.Is(err, ErrAIRuntimeReceiptLimit) {
		t.Fatalf("new receipt accepted despite exhausted capacity: %v", err)
	}
	if err = f.repo.RevokeAISecurityRuntimeSource(ctx, f.ws.ID, f.user.ID, source.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.ReceiveAISecurityRuntimeEvent(ctx, tokenHash, record); !errors.Is(err, ErrAutomationUnauthorized) {
		t.Fatalf("revoked token still accepted: %v", err)
	}
	view, err = f.repo.AISecurityRuntimeEvidence(ctx, f.ws.ID, f.user.ID)
	if err != nil || len(view.Events) != 2 || view.Sources[0].RevokedAt == nil || view.Sources[0].IntakeStatus != "revoked" {
		t.Fatalf("revocation destroyed historical evidence: %v", err)
	}
}

func TestAISecurityRuntimeRecordRejectsUnboundedAndFutureClaims(t *testing.T) {
	now := time.Now()
	record := securityRuntimeAuditFixture(t, "app", strings.Repeat("f", 64))
	if !validAISecurityRuntimeRecord(record, now) {
		t.Fatal("valid record rejected")
	}
	record.ObservedAt = now.Add(time.Hour)
	if validAISecurityRuntimeRecord(record, now) {
		t.Fatal("future record accepted")
	}
	record.ObservedAt = now
	record.Decision.Coverage = []string{strings.Repeat("x", 2001)}
	if validAISecurityRuntimeRecord(record, now) {
		t.Fatal("oversize metadata accepted")
	}
	record.Decision.Coverage = nil
	record.RuntimeProtocolVersion = aisecurity.RuntimeProtocolVersion
	record.InspectionVersion = aisecurity.InspectionVersion
	if !validAISecurityRuntimeRecord(record, now) {
		t.Fatal("supported profile rejected")
	}
	record.RuntimeProtocolVersion = "unrecognized-next-version"
	if !validAISecurityRuntimeRecord(record, now) || aiRuntimeCompatibility(record) != "unsupported" {
		t.Fatal("unknown profile report must remain evidence with an explicit compatibility gap")
	}
	record.InspectionVersion = "multiline\nversion"
	if validAISecurityRuntimeRecord(record, now) {
		t.Fatal("malformed version accepted")
	}
}

// Historical archives predate the result contract. Seed those records only in tests
// that exercise historical report readers. Production has no AuditRecord writer.
func validAISecurityRuntimeRecord(in aisecurity.AuditRecord, now time.Time) bool {
	if in.AttemptID != "" && !securityHex(in.AttemptID, 32) {
		return false
	}
	if !validAIRuntimeVersions(in) || !validAIRuntimePhase(in) || !validGatewayRuntimeEvidence(in) {
		return false
	}
	if !securityHex(in.EventID, 32) || !securityText(in.RequestID, 160, true) || !securityHex(in.Decision.CatalogDigest, 64) || !securityHex(in.Decision.RequestDigest, 64) || !securityText(in.Decision.ApplicationID, 160, true) || !securityText(in.Decision.PrincipalID, 160, true) || !securityText(in.Decision.Code, 160, true) || !securityText(in.Decision.CatalogVersion, 160, true) {
		return false
	}
	if !slices.Contains([]string{"rag", "model", "tool", "output"}, in.Decision.Kind) || !slices.Contains([]string{"decision", "prepared", "completed"}, in.Stage) || !slices.Contains([]string{"allow", "deny", "approval_required", "unknown"}, in.Decision.Outcome) || !slices.Contains([]string{"not_attempted", "succeeded", "failed", "unknown", "blocked_output"}, in.Execution.Outcome) || in.Execution.HTTPStatus < 0 || in.Execution.HTTPStatus > 599 || (in.Execution.HTTPStatus > 0 && in.Execution.HTTPStatus < 100) {
		return false
	}
	if in.ObservedAt.IsZero() || in.ObservedAt.After(now.Add(5*time.Minute)) || in.ObservedAt.Before(now.Add(-aiRuntimeObservationDays*24*time.Hour)) {
		return false
	}
	if len(in.Decision.Rules) > 64 || len(in.Decision.AllowedDocumentIDs) > 100 || len(in.Decision.Categories) > 100 || len(in.Decision.Coverage) > 32 {
		return false
	}
	for _, items := range [][]string{in.Decision.Rules, in.Decision.AllowedDocumentIDs, in.Decision.Categories, in.Decision.Coverage} {
		for _, item := range items {
			if !securityText(item, 2000, false) {
				return false
			}
		}
	}
	return true
}

func (s *Store) ReceiveAISecurityRuntimeEvent(ctx context.Context, tokenHash string, in aisecurity.AuditRecord) (AISecurityRuntimeReceipt, error) {
	var out AISecurityRuntimeReceipt
	if !securityHex(tokenHash, 64) || !validAISecurityRuntimeRecord(in, time.Now()) {
		return out, ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var id int64
		var app, digest string
		var count int
		err := tx.QueryRow(ctx, `SELECT s.id,s.application_id,s.catalog_digest,s.receipt_count FROM plume.ai_security_runtime_sources s WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=s.workspace_id AND m.user_id=s.created_by AND m.role='owner') FOR UPDATE`, tokenHash).Scan(&id, &app, &digest, &count)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAutomationUnauthorized
		}
		if err != nil {
			return storeError(err)
		}
		if app != in.Decision.ApplicationID || digest != in.Decision.CatalogDigest {
			return ErrForbidden
		}
		body, err := json.Marshal(in)
		if err != nil {
			return err
		}
		payloadDigest := assessmentDigest(scenarioCanonicalJSON(body))
		var previous string
		err = tx.QueryRow(ctx, `SELECT id,payload_digest FROM plume.ai_security_runtime_events WHERE source_id=$1 AND event_id=$2`, id, in.EventID).Scan(&out.ID, &previous)
		if err == nil {
			if previous != payloadDigest {
				return ErrConflict
			}
			out.Replayed = true
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if count >= aiRuntimeReceiptLimit {
			return ErrAIRuntimeReceiptLimit
		}
		if err = tx.QueryRow(ctx, `INSERT INTO plume.ai_security_runtime_events(source_id,event_id,payload_digest,record) VALUES($1,$2,$3,$4) RETURNING id`, id, in.EventID, payloadDigest, body).Scan(&out.ID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE plume.ai_security_runtime_sources
			SET receipt_count=receipt_count+1,last_seen=GREATEST(last_seen,now()),last_observed_at=GREATEST(last_observed_at,$2)
			WHERE id=$1
		`, id, in.ObservedAt)
		return err
	})
	return out, storeError(err)
}
