package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestGatewayTaskLeasePrivateHistoryFrozenReviewAndRecovery(t *testing.T) {
	f, in := leaseTestSetup(t)
	ctx := t.Context()
	ws, owner := f.ws.ID, f.user.ID
	viewer := gatewayTestMember(t, f, "viewer")
	reviewer := gatewayTestMember(t, f, "reviewer")

	task, e := f.repo.CreateGatewayTask(ctx, ws, owner, taskTestInput(t, f, in))
	if e != nil {
		t.Fatal(e)
	}
	const marker = "private-lease-archive-fixture"
	binding, sign := workloadStoreFixture(t, f, marker)
	issued, e := f.repo.ExchangeGatewayWorkloadToken(ctx, f.ws.Slug, binding.ID, sign(marker+"-assertion"))
	if e != nil {
		t.Fatal(e)
	}
	target := issued.Credential
	var storedName, storedPrefix string
	if e = f.pool.QueryRow(ctx, `SELECT name,prefix FROM plume.ai_gateway_credentials WHERE id=$1`, target.ID).Scan(&storedName, &storedPrefix); e != nil || storedName != "" || storedPrefix != "" || target.Prefix != "" {
		t.Fatal("exchange retained original label or token prefix", e)
	}
	if _, e = f.pool.Exec(ctx, `UPDATE plume.ai_gateway_credentials SET name=$1,prefix=$2 WHERE workspace_id=$3 AND id=$4`, marker+"-name", marker+"-prefix", ws, target.ID); e != nil {
		t.Fatal(e)
	}

	assertPrivate := func(label string, value any) {
		t.Helper()
		raw, e := json.Marshal(value)
		if e != nil {
			t.Fatal(e)
		}
		for _, bad := range []string{marker, binding.Issuer, binding.Subject, binding.Audience, "synthetic-key-1", issued.Token, "jtiDigest", "publicKeysDigest"} {
			if strings.Contains(string(raw), bad) {
				t.Fatalf("%s exposed fixture value", label)
			}
		}
	}
	view := leaseTestView(t, f, task.ID)
	current := leaseTestProposal(view, target.ID, marker+"-new-operation")
	current.Reason = marker + "-new-reason"
	proposal, e := f.repo.ProposeGatewayTaskCredentialBinding(ctx, ws, owner, task.ID, current)
	if e != nil {
		t.Fatal(e)
	}
	if len(proposal.CredentialPlan) != 1 || proposal.CredentialPlan[0].TargetIdentity == nil || proposal.CredentialPlan[0].TargetIdentity.BindingID != binding.ID || proposal.CredentialPlan[0].Target.ApplicationID != view.Chain[0].ApplicationID || !gatewayRuntimeID.MatchString(view.Chain[0].ApplicationID) {
		t.Fatal("credential and task selectors or identity binding lost")
	}
	assertPrivate("new member proposal", proposal)

	var archivedID int64
	legacy := current
	legacy.OperationID = marker + "-old-operation"
	legacy.Reason = marker + "-old-reason"
	e = pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		chain, creds, e := lockTaskLeaseChange(ctx, tx, ws, task.ID, legacy.ExpectedChain, legacy.Changes)
		if e != nil {
			return e
		}
		plans, _, e := validateTaskLeaseChange(ctx, tx, ws, chain, creds, legacy.ExpectedLeaseChainDigest, legacy.ExpectedChain, legacy.Changes, false, time.Now())
		if e != nil {
			return e
		}
		raw, e := json.Marshal(plans)
		if e != nil {
			return e
		}
		// Insert a pre-upgrade frozen proposal without rewriting an immutable row.
		e = tx.QueryRow(ctx, `INSERT INTO plume.ai_gateway_task_lease_proposals(workspace_id,task_id,operation_id,intent_digest,expected_digest,expected_chain,changes,credential_plan,source_ids,target_ids,path_ids,reason,proposal_digest,proposed_by,expires_at) SELECT workspace_id,task_id,$1,$2,expected_digest,expected_chain,changes,$3,source_ids,target_ids,path_ids,$4,$5,proposed_by,expires_at FROM plume.ai_gateway_task_lease_proposals WHERE workspace_id=$6 AND id=$7 RETURNING id`, legacy.OperationID, gatewayDigest(legacy), raw, legacy.Reason, gatewayDigest(plans), ws, proposal.ID).Scan(&archivedID)
		if e != nil {
			return e
		}
		for _, action := range []string{"gateway.task_credential_binding_proposed", "gateway.task_execution_lease_changed", "gateway.workload_binding_saved", "gateway.workload_binding_revoked", "gateway.workload_token_exchanged"} {
			if e = identityAudit(ctx, tx, ws, owner, action, marker, map[string]any{"issuer": binding.Issuer, "private": marker}); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	var frozen string
	if e = f.pool.QueryRow(ctx, `SELECT row_to_json(p)::text FROM plume.ai_gateway_task_lease_proposals p WHERE id=$1`, proposal.ID).Scan(&frozen); e != nil {
		t.Fatal(e)
	}
	assertPrivate("new database proposal", frozen)
	if !strings.Contains(frozen, "factsRef") {
		t.Fatal("immutable exact-facts binding missing")
	}
	for _, req := range []TaskLeaseProposalInput{current, legacy} {
		p, e := f.repo.ProposeGatewayTaskCredentialBinding(ctx, ws, owner, task.ID, req)
		if e != nil {
			t.Fatal("old or new replay failed", e)
		}
		if p.OperationID == req.OperationID || p.CredentialPlan[0].FactsRef != "" {
			t.Fatal("raw operation or private comparison proof exposed")
		}
		echoed := req
		echoed.OperationID = p.OperationID
		again, e := f.repo.ProposeGatewayTaskCredentialBinding(ctx, ws, owner, task.ID, echoed)
		if e != nil || again.ID != p.ID {
			t.Fatal("response operation could not replay an identical request", e)
		}
		echoed.Reason = marker + "-mismatch"
		if _, e = f.repo.ProposeGatewayTaskCredentialBinding(ctx, ws, owner, task.ID, echoed); !errors.Is(e, ErrConflict) {
			t.Fatal("signed receipt accepted a different intent", e)
		}
		for _, key := range []string{req.OperationID, p.OperationID} {
			got, e := f.repo.GatewayTaskLeaseProposal(ctx, ws, viewer, task.ID, 0, key)
			if e != nil || got.ID != p.ID {
				t.Fatal("lookup by original/issued operation lost", e)
			}
			assertPrivate("operation lookup", got)
		}
		bad := p.OperationID + "0"
		if _, e = f.repo.GatewayTaskLeaseProposal(ctx, ws, viewer, task.ID, 0, bad); !errors.Is(e, ErrInvalid) {
			t.Fatal("tampered operation reference accepted", e)
		}
	}
	all, e := f.repo.GatewayTaskLeaseProposals(ctx, ws, viewer, task.ID, "", 10)
	if e != nil || len(all.Items) != 2 {
		t.Fatal("proposal history lost a row", e)
	}
	assertPrivate("all proposals", all)
	if _, e = f.pool.Exec(ctx, `UPDATE plume.ai_gateway_credentials SET name=$1 WHERE id=$2`, marker+"-changed", target.ID); e != nil {
		t.Fatal(e)
	}
	review := TaskLeaseReviewInput{ExpectedRevision: 1, Decision: "approve", Note: marker + "-review"}
	for _, id := range []int64{proposal.ID, archivedID} {
		_, e = f.repo.ReviewGatewayTaskCredentialBinding(ctx, ws, reviewer, task.ID, id, review)
		var blocked *TaskLeaseError
		if !errors.As(e, &blocked) || blocked.Code != "credential_plan_changed" {
			t.Fatal("frozen identity facts drifted without conflict", e)
		}
	}
	if _, e = f.pool.Exec(ctx, `UPDATE plume.ai_gateway_credentials SET name=$1 WHERE id=$2`, marker+"-name", target.ID); e != nil {
		t.Fatal(e)
	}
	applied, e := f.repo.ReviewGatewayTaskCredentialBinding(ctx, ws, reviewer, task.ID, archivedID, review)
	if e != nil || applied.ID != archivedID || applied.Status != "applied" {
		t.Fatal("legacy frozen approval lost", e)
	}
	assertPrivate("legacy proposal review", applied)
	if e = f.pool.QueryRow(ctx, `SELECT row_to_json(c)::text FROM plume.ai_gateway_task_lease_changes c WHERE workspace_id=$1 AND proposal_id=$2`, ws, archivedID).Scan(&frozen); e != nil {
		t.Fatal(e)
	}
	assertPrivate("new change from legacy review", frozen)
	history, e := f.repo.GatewayTaskLeaseHistory(ctx, ws, viewer, task.ID, "", 10)
	if e != nil || len(history.Items) != 1 || history.Items[0].Changes[0].NewCredentialID != target.ID {
		t.Fatal("typed history lost", e)
	}
	assertPrivate("history", history)
	if e = f.pool.QueryRow(ctx, `SELECT credential_plan::text FROM plume.ai_gateway_task_lease_proposals WHERE id=$1`, archivedID).Scan(&frozen); e != nil || !strings.Contains(frozen, binding.Issuer) {
		t.Fatal("original frozen facts rewritten", e)
	}

	// Both audit deliveries verify the immutable originals. Each of the five retired
	// payloads yields a continuity anchor. Newly appended events retain numeric outcomes.
	page, e := f.repo.GatewayAudit(ctx, ws, viewer, 0, 500)
	if e != nil || !page.Valid {
		t.Fatal("browser history lost chain", e)
	}
	assertPrivate("browser ledger", page)
	var anchors int
	for _, event := range page.Items {
		if event.PayloadWithheld {
			anchors++
		}
	}
	if anchors < 5 {
		t.Fatal("legacy private audit missing safe anchors")
	}
	export, e := f.repo.GatewayAuditMachine(ctx, f.ws.Slug, 0, 500)
	if e != nil || !export.Valid || export.HeadHash != page.HeadHash {
		t.Fatal("machine export lost chain", e)
	}
	assertPrivate("machine ledger", export)
	for _, kind := range []string{"gateway.task_credential_binding_proposed", "gateway.task_execution_lease_changed", "gateway.workload_binding_saved", "gateway.workload_token_exchanged"} {
		found := false
		for _, entry := range export.Items {
			if entry.Action == kind && !entry.PayloadWithheld {
				found = true
			}
		}
		if !found {
			t.Fatal("new result missing from export", kind)
		}
	}
	nowView := leaseTestView(t, f, task.ID)
	assertPrivate("console lease", nowView)
	if nowView.Chain[0].Identity == nil || nowView.Chain[0].Identity.Subject != applied.CredentialPlan[0].TargetIdentity.Subject {
		t.Fatal("currently bound identity evidence lost")
	}
	candidates, e := f.repo.GatewayCredentials(ctx, ws, viewer, "", "active", nowView.Chain[0].ApplicationID, 100)
	if e != nil || len(candidates.Items) < 2 {
		t.Fatal("unchanged UI candidate route unusable", e)
	}
	for _, c := range candidates.Items {
		if c.ApplicationID != nowView.Chain[0].ApplicationID || c.Name != fmt.Sprintf("credential-%d", c.ID) {
			t.Fatal("candidate equality/label mismatch")
		}
	}
	assertPrivate("candidates", candidates)
}
