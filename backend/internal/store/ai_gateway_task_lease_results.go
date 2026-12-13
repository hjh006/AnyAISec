package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

const leaseProposalReason = "申请切换任务执行凭据。"
const leaseRebindReason = "独立复核后切换任务执行凭据。"
const leaseRenewalReason = "同一工作负载身份续期。"
const leaseAuditTarget = "task-lease-result"

func leaseReceiptIntent(k flowResultKey, kind string, v any) string {
	raw, _ := json.Marshal(v)
	return hex.EncodeToString(k.mac("intent", "lease-"+kind, raw))
}

func leaseResultOperation(k flowResultKey, kind, task string, id int64) string {
	number := strconv.FormatInt(id, 10)
	return k.ref("lease-"+kind, task+"/"+number) + "." + number
}

func leaseResultID(k flowResultKey, kind, task, ref string) (int64, error) {
	_, n, ok := strings.Cut(ref, ".")
	if !ok {
		return 0, ErrInvalid
	}
	id, e := strconv.ParseInt(n, 10, 64)
	if e != nil || id < 1 || leaseResultOperation(k, kind, task, id) != ref {
		return 0, ErrInvalid
	}
	return id, nil
}

func leaseIdentityResult(k flowResultKey, i *TaskLeaseIdentity) *TaskLeaseIdentity {
	if i == nil {
		return nil
	}
	return &TaskLeaseIdentity{BindingID: i.BindingID, Revision: i.Revision, Issuer: k.ref("lease-issuer", i.Issuer), Audience: k.ref("lease-audience", i.Audience), Subject: k.ref("lease-subject", i.Subject)}
}

// Bind the exact old comparison facts without archiving the configured OIDC
// identifiers, credential names, prefixes or revocation text.
func freezeLeasePlan(k flowResultKey, p TaskLeaseCredentialPlan) TaskLeaseCredentialPlan {
	raw, _ := json.Marshal(p)
	return TaskLeaseCredentialPlan{TaskID: p.TaskID, Source: gatewayTaskCredentialResult(k, p.Source), Target: gatewayTaskCredentialResult(k, p.Target), SourceIdentity: leaseIdentityResult(k, p.SourceIdentity), TargetIdentity: leaseIdentityResult(k, p.TargetIdentity), FactsRef: k.ref("lease-plan", string(raw))}
}

// Frozen records are immutable. Still only expose independently typed
// fields: a version marker does not authorize arbitrary historic metadata.
func frozenLeaseCredential(k flowResultKey, c GatewayCredential) GatewayCredential {
	app := c.ApplicationID
	c = gatewayTaskCredentialResult(k, c)
	c.ApplicationID = ""
	if strings.HasPrefix(app, "application-r.") && k.valid("gateway-usage-application", "~"+strings.TrimPrefix(app, "application-r.")) {
		c.ApplicationID = app
	}
	return c
}

func frozenLeaseIdentity(k flowResultKey, i *TaskLeaseIdentity) *TaskLeaseIdentity {
	if i == nil {
		return nil
	}
	typed := *i
	if !k.valid("lease-issuer", typed.Issuer) {
		typed.Issuer = ""
	}
	if !k.valid("lease-audience", typed.Audience) {
		typed.Audience = ""
	}
	if !k.valid("lease-subject", typed.Subject) {
		typed.Subject = ""
	}
	return &typed
}

func publicLeaseProposal(k flowResultKey, p TaskLeaseProposal) TaskLeaseProposal {
	newFormat := k.valid("lease-operation", p.OperationID)
	for i, plan := range p.CredentialPlan {
		if !newFormat {
			plan = freezeLeasePlan(k, plan)
		}
		plan.FactsRef = ""
		plan.Source = frozenLeaseCredential(k, plan.Source)
		plan.Target = frozenLeaseCredential(k, plan.Target)
		plan.SourceIdentity = frozenLeaseIdentity(k, plan.SourceIdentity)
		plan.TargetIdentity = frozenLeaseIdentity(k, plan.TargetIdentity)
		p.CredentialPlan[i] = plan
	}
	p.OperationID = leaseResultOperation(k, "proposal", p.TaskID, p.ID)
	p.Reason = leaseProposalReason
	switch p.Status {
	case "applied":
		p.Note = "独立复核已批准。"
	case "rejected":
		p.Note = "独立复核已拒绝。"
	case "invalidated":
		p.Note = "申请已失效。"
	default:
		p.Note = ""
	}
	return p
}

func publicLeaseChange(k flowResultKey, c TaskLeaseChange) TaskLeaseChange {
	c.OperationID = leaseResultOperation(k, "change", c.TaskID, c.ID)
	c.Reason = leaseRebindReason
	if c.Mode == "renewal" {
		c.Reason = leaseRenewalReason
	}
	return c
}

func projectTaskLeaseView(ctx context.Context, tx pgx.Tx, ws int64, out *TaskLeaseView, machine bool) error {
	key, e := loadFlowResultKey(ctx, tx, ws)
	if e != nil {
		return e
	}
	for i := range out.Chain {
		n := &out.Chain[i]
		n.ApplicationID = taskEvidenceRef(key, "application", n.ApplicationID)
		n.PrincipalID = taskEvidenceRef(key, "principal", n.PrincipalID)
		n.Credential = gatewayTaskCredentialResult(key, n.Credential)
		n.ScopeDigest = taskEvidenceRef(key, "task-scope", n.ScopeDigest)
		n.Identity = leaseIdentityResult(key, n.Identity)
		if machine {
			n.Identity = nil
			n.Credential.Name = ""
		}
	}
	return nil
}

type leaseResultAudit struct {
	Version  int   `json:"version"`
	RecordID int64 `json:"recordId"`
	Count    int   `json:"count"`
}

func writeLeaseResultAudit(ctx context.Context, tx pgx.Tx, ws, actor int64, action string, id int64, count int) error {
	return identityAudit(ctx, tx, ws, actor, action, leaseAuditTarget, leaseResultAudit{1, id, count})
}
func publicLeaseResultAudit(event GatewayAuditEvent, browser bool) GatewayAuditEvent {
	var result leaseResultAudit
	if event.Target == leaseAuditTarget && json.Unmarshal(event.Payload, &result) == nil && result.Version == 1 && result.RecordID > 0 && result.Count >= 1 && result.Count <= 5 {
		raw, e := json.Marshal(result)
		if e == nil && string(raw) == string(event.Payload) {
			return event
		}
	}
	anchor := withheldGatewayAuditEvent(event)
	if browser {
		anchor.Action, anchor.OccurredAt = event.Action, event.OccurredAt
	}
	return anchor
}

func leasePlanMatches(k flowResultKey, p TaskLeaseProposal, current []TaskLeaseCredentialPlan) bool {
	if len(current) != len(p.CredentialPlan) {
		return false
	}
	for i := range current {
		prior := p.CredentialPlan[i]
		current[i].Source.Enabled = prior.Source.Enabled
		current[i].Target.Enabled = prior.Target.Enabled
		if k.valid("lease-operation", p.OperationID) {
			if freezeLeasePlan(k, current[i]).FactsRef != prior.FactsRef {
				return false
			}
		} else if gatewayDigest(current[i]) != gatewayDigest(prior) {
			return false
		}
	}
	return true
}

func lookupLeaseProposal(ctx context.Context, tx pgx.Tx, k flowResultKey, ws, actor int64, task, original string, mutation bool) (TaskLeaseProposal, error) {
	if strings.HasPrefix(original, "~") {
		id, e := leaseResultID(k, "proposal", task, original)
		if e != nil {
			return TaskLeaseProposal{}, e
		}
		return taskLeaseProposal(ctx, tx, ws, task, id, actor, "")
	}
	var id int64
	var bound string
	e := tx.QueryRow(ctx, `SELECT id,task_id FROM plume.ai_gateway_task_lease_proposals WHERE workspace_id=$1 AND operation_id=ANY($2::text[])`, ws, []string{k.ref("lease-operation", original), original}).Scan(&id, &bound)
	if e != nil {
		return TaskLeaseProposal{}, storeError(e)
	}
	if bound != task {
		if mutation {
			return TaskLeaseProposal{}, ErrConflict
		}
		return TaskLeaseProposal{}, ErrNotFound
	}
	return taskLeaseProposal(ctx, tx, ws, task, id, actor, "")
}
