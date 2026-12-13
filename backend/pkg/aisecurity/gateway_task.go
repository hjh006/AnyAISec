package aisecurity

import (
	"context"
	"errors"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

func (c *GatewayController) TaskControl(ctx context.Context, op TaskOperation) (gatewaygovernance.TaskGrant, error) {
	r := op.Request
	token, _ := ctx.Value(gatewayCredentialHashKey{}).(string)
	if !digest.MatchString(token) {
		return gatewaygovernance.TaskGrant{}, errors.New("invalid credential digest")
	}
	for _, category := range op.Decision.Categories {
		if !slices.Contains(resultCategories, category) {
			return gatewaygovernance.TaskGrant{}, errors.New("unsupported task category")
		}
	}
	selection := r
	var approvalDigest string
	if op.Stage == "complete" {
		// Terminal evidence must remain deliverable after revocation. The
		// completion carries no approval selector and still uses the bound step.
		selection.ApprovalID = ""
	} else if r.ApprovalID != "" {
		approvalDigest = RequestDigest(r)
	}
	target, documents, err := c.selection(ctx, selection, op.Decision.CatalogDigest, "", approvalDigest)
	if err != nil {
		return gatewaygovernance.TaskGrant{}, err
	}
	in := gatewaygovernance.TaskCheckInput{TaskContext: c.privateTaskBinding(taskBinding(ctx, r), r.ApprovalID), WorkspaceSlug: c.options.WorkspaceSlug, TokenHash: token, ApplicationID: r.ApplicationID, PrincipalID: r.PrincipalID, CatalogDigest: op.Decision.CatalogDigest, Kind: r.Kind, ModelID: r.ModelID, ToolID: r.ToolID, Action: r.Action, TargetRef: target, DocumentRefs: documents, Categories: append([]string(nil), op.Decision.Categories...)}
	if r.Kind == "tool" && r.ApprovalID != "" && op.Stage != "complete" {
		in.ApprovalID, in.RequestID, in.RequestDigest = r.ApprovalID, r.RequestID, approvalDigest
	}
	var out gatewaygovernance.TaskGrant
	switch op.Stage {
	case "check":
		err := c.postTask(ctx, "task/check", in, &out)
		if err == nil {
			err = c.localTaskSources(ctx, &out, op.Decision.CatalogDigest)
		}
		return out, err
	case "admit":
		err := c.postTask(ctx, "task/steps/admit", in, &out)
		if err == nil {
			err = c.localTaskSources(ctx, &out, op.Decision.CatalogDigest)
		}
		return out, err
	case "complete":
		if op.Audit == nil || !ValidResultID(op.Audit.EventID) {
			return out, errors.New("task completion evidence required")
		}
		err := c.postTask(ctx, "task/steps/complete", gatewaygovernance.TaskResultCompletion{TaskCheckInput: in, EventID: op.Audit.EventID}, &out)
		if err == nil {
			err = c.localTaskSources(ctx, &out, op.Decision.CatalogDigest)
		}
		return out, err
	default:
		return out, errors.New("task operation unsupported")
	}
}

func (c *GatewayController) postTask(ctx context.Context, operation string, input any, out *gatewaygovernance.TaskGrant) error {
	if e := c.post(ctx, operation, input, out); e != nil {
		return e
	}
	if !out.Allowed {
		return errors.New("task scope rejected")
	}
	return nil
}

func taskContextFromAudit(ctx context.Context, a AuditRecord) gatewaygovernance.TaskContext {
	if a.Decision.TaskID == "" {
		return gatewaygovernance.TaskContext{}
	}
	if current, ok := ctx.Value(gatewayTaskExecutionKey{}).(*gatewayTaskExecution); ok {
		return current.Binding
	}
	return gatewaygovernance.TaskContext{TaskID: a.Decision.TaskID, TaskStepID: a.RequestID, TaskStepDigest: a.Decision.RequestDigest, LeaseChainDigest: a.Decision.LeaseChainDigest, LeaseProtocolVersion: a.Decision.LeaseProtocolVersion}
}
