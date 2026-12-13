package store

import (
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Machine commands retain the source's exact target. Human reads derive the
// service from its registration to handle both old and already-projected specs.
const controlActionResultSelect = `SELECT a.id,a.kind,'成员 #'||a.actor_id,COALESCE('成员 #'||a.approved_by,''),
	a.runtime_source_id,a.operations_source_id,a.asset_id,a.check_id,a.spec,a.reason,a.status,a.revision,a.result,a.expires_at,a.created_at,a.updated_at,
	w.data_flow_result_key,COALESCE(s.service,'') FROM plume.control_actions a JOIN plume.workspaces w ON w.id=a.workspace_id
	LEFT JOIN plume.runtime_security_sources s ON s.id=a.runtime_source_id AND s.workspace_id=a.workspace_id`

func controlReasonCode(value, fallback string) string {
	switch value {
	case "policy_violation", "risk_containment", "risk_resolved", "scope_changed", "expired", "configuration_mismatch":
		return value
	default:
		return fallback
	}
}

func controlReasonLabel(value, fallback string) string {
	switch value {
	case "policy_violation":
		return "检测到策略违规"
	case "risk_containment":
		return "限制已观察到的风险"
	case "risk_resolved":
		return "风险已解除"
	case "scope_changed":
		return "作用范围已变化"
	case "expired":
		return "限定有效期已结束"
	case "configuration_mismatch":
		return "执行配置与目标不符"
	case "scenario_finding":
		return "场景检查发现触发处置申请"
	}
	return fallback
}

func scanControlActionResult(row pgx.Row) (ControlAction, error) {
	var a ControlAction
	var key flowResultKey
	var registeredService string
	if err := row.Scan(append(a.scanFields(), &key, &registeredService)...); err != nil {
		return ControlAction{}, storeError(err)
	}
	out := reportControl(a)
	out.Actor, out.ApprovedBy = a.Actor, a.ApprovedBy
	out.Result = controlResultView(a.Kind, a.Result)
	if strings.HasPrefix(a.Reason, "场景检查#") && strings.HasSuffix(a.Reason, "：scenario_finding") {
		out.Reason = controlReasonLabel("scenario_finding", "")
	} else {
		out.Reason = controlReasonLabel(a.Reason, "人工申请限定处置")
	}
	switch out.Kind {
	case "block_api":
		out.Spec = ControlSpec{Method: resultEnum(a.Spec.Method, "GET", "HEAD", "PUT", "POST", "PATCH", "DELETE", "OPTIONS", "TRACE"), Service: key.service(registeredService), Route: key.runtimeRoute(a.Spec.Route)}
	case "revoke_select":
		role := a.Spec.Role
		if role != "PUBLIC" {
			role = key.ref("pg-role", role)
		}
		out.Spec = ControlSpec{Host: key.ref("pg-host", a.Spec.Host), Port: a.Spec.Port, Database: key.ref("database", a.Spec.Database), Schema: key.ref("schema", a.Spec.Schema), Table: key.ref("table", a.Spec.Table), Role: role, ExpectedSelect: a.Spec.ExpectedSelect}
	}
	return out, nil
}

func controlFailureCode(code string) string {
	return resultEnum(code, "scope_changed", "database_unavailable", "permission_denied", "execution_failed", "expired", "configuration_mismatch")
}

func controlReceiptCode(code string) string {
	if controlFailureCode(code) != "" {
		return code
	}
	return resultEnum(code, "route_blocked", "route_released", "select_revoked", "select_restored")
}

func controlSuccessCode(kind, phase string) string {
	switch {
	case kind == "block_api" && phase == "apply":
		return "route_blocked"
	case kind == "block_api" && phase == "rollback":
		return "route_released"
	case kind == "revoke_select" && phase == "apply":
		return "select_revoked"
	case kind == "revoke_select" && phase == "rollback":
		return "select_restored"
	}
	return ""
}

func controlResultView(kind string, in *ControlResult) *ControlResult {
	if in == nil {
		return nil
	}
	out := ControlResult{Phase: resultEnum(in.Phase, "apply", "rollback"), ObservedAt: in.ObservedAt}
	validSQLState := kind != "revoke_select" || in.HadSelect != nil && in.HasSelect != nil && (out.Phase != "apply" || *in.HadSelect && !*in.HasSelect)
	if in.Success && validSQLState && in.Code != "" && in.Code == controlSuccessCode(kind, out.Phase) {
		out.Success = true
		out.Code = in.Code
	} else if !in.Success && out.Phase != "" {
		out.Code = controlFailureCode(in.Code)
	}
	if out.Code == "" {
		out.Code = "unknown"
	}
	if kind == "revoke_select" {
		out.HadSelect, out.HasSelect = in.HadSelect, in.HasSelect
	}
	return &out
}

func controlEventView(kind, action string, actorID int64, note string, automated bool) ControlEvent {
	e := ControlEvent{Action: resultEnum(action, "proposed", "approved", "rollback_requested", "applied", "failed", "rolled_back"), Actor: fmt.Sprintf("成员 #%d", actorID), Automated: automated}
	switch e.Action {
	case "proposed":
		e.Note = controlReasonLabel(note, "人工申请限定处置")
	case "approved":
		e.Note = "已独立批准限定目标、有效期及回滚范围"
	case "rollback_requested":
		e.Note = controlReasonLabel(note, "人工申请回滚")
	case "applied":
		e.Note = resultEnum(note, controlSuccessCode(kind, "apply"))
	case "rolled_back":
		e.Note = resultEnum(note, controlSuccessCode(kind, "rollback"))
	case "failed":
		e.Note = controlFailureCode(note)
	}
	return e
}
