package store

import (
	"bytes"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

type gatewayTaskAuditSummary struct {
	Version            int    `json:"summaryVersion"`
	Kind               string `json:"kind,omitempty"`
	Status             string `json:"status,omitempty"`
	StepRowID          int64  `json:"stepRowId,omitempty"`
	CredentialID       int64  `json:"credentialId,omitempty"`
	Depth              int    `json:"depth,omitempty"`
	Revision           int64  `json:"revision,omitempty"`
	ModelCount         int    `json:"modelCount,omitempty"`
	ToolCount          int    `json:"toolCount,omitempty"`
	DocumentCount      int    `json:"documentCount,omitempty"`
	CategoryCount      int    `json:"categoryCount,omitempty"`
	DescendantsStopped bool   `json:"descendantsStopped,omitempty"`
}

func taskAuditResult(e GatewayAuditEvent, browser bool) GatewayAuditEvent {
	var v gatewayTaskAuditSummary
	if json.Unmarshal(e.Payload, &v) == nil && v.Version == 1 && gatewayReserveID.MatchString(e.Target) {
		canPublish := false
		switch e.Action {
		case "gateway.task_created":
			canPublish = v.Status == "active" && v.CredentialID > 0 && v.Kind == ""
		case "gateway.task_step_admitted":
			canPublish = v.Status == "admitted" && v.StepRowID > 0 && (v.Kind == "model" || v.Kind == "tool" || v.Kind == "rag")
		case "gateway.task_cancelled", "gateway.task_completed":
			canPublish = v.Status == strings.TrimPrefix(e.Action, "gateway.task_") && v.Kind == "" && v.Revision > 0
		}
		canonical, _ := json.Marshal(v)
		if canPublish && bytes.Equal(canonical, e.Payload) {
			return e
		}
	}
	anchor := withheldGatewayAuditEvent(e)
	if browser {
		anchor.Action, anchor.OccurredAt = e.Action, e.OccurredAt
	}
	return anchor
}

func taskEvidenceRef(key flowResultKey, domain, value string) string {
	return gatewayHistoryAlias(key, domain, value, nil)
}
func taskEvidenceValues(key flowResultKey, domain string, values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = taskEvidenceRef(key, domain, v)
	}
	return out
}
func taskEvidenceCategories(key flowResultKey, values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		switch v {
		case "confidential", "image", "audio", "other":
			out[i] = v
		default:
			out[i] = key.category(v)
		}
	}
	return out
}
func taskEvidenceSources(key flowResultKey, sources []gatewaygovernance.TaskSource) []gatewaygovernance.TaskSource {
	out := make([]gatewaygovernance.TaskSource, len(sources))
	for i, s := range sources {
		out[i] = gatewaygovernance.TaskSource{
			DocumentID: taskEvidenceRef(key, "document", s.DocumentID), Version: taskEvidenceRef(key, "source-version", s.Version),
			ACLVersion: taskEvidenceRef(key, "source-acl", s.ACLVersion), ContentDigest: taskEvidenceRef(key, "source-content", s.ContentDigest),
		}
	}
	return out
}

func gatewayTaskResult(key flowResultKey, t GatewayTask, editableConfiguration bool) GatewayTask {
	t.ObservedCategories = taskEvidenceCategories(key, t.ObservedCategories)
	t.Sources = taskEvidenceSources(key, t.Sources)
	if editableConfiguration {
		return t
	}
	t.ApplicationID = taskEvidenceRef(key, "application", t.ApplicationID)
	t.PrincipalID = taskEvidenceRef(key, "principal", t.PrincipalID)
	t.Purpose = taskEvidenceRef(key, "purpose", t.Purpose)
	t.ScopeDigest = taskEvidenceRef(key, "task-scope", t.ScopeDigest)
	t.CatalogDigest = taskEvidenceRef(key, "task-catalog", t.CatalogDigest)
	t.ModelIDs = taskEvidenceValues(key, "model", t.ModelIDs)
	t.ToolIDs = taskEvidenceValues(key, "tool", t.ToolIDs)
	t.DocumentIDs = taskEvidenceValues(key, "document", t.DocumentIDs)
	t.AllowedCategories = taskEvidenceCategories(key, t.AllowedCategories)
	scopes := make([]gatewaygovernance.TaskToolScope, len(t.ToolScopes))
	for i, s := range t.ToolScopes {
		scopes[i] = gatewaygovernance.TaskToolScope{ToolID: taskEvidenceRef(key, "tool", s.ToolID), Actions: taskEvidenceValues(key, "task-action", s.Actions), Targets: taskEvidenceValues(key, "task-target", s.Targets)}
	}
	t.ToolScopes = scopes
	return t
}

func gatewayTaskCredentialResult(key flowResultKey, c GatewayCredential) GatewayCredential {
	if c.ID != 0 {
		c.Name = "credential-" + strconv.FormatInt(c.ID, 10)
	} else {
		c.Name = ""
	}
	c.Prefix = ""
	switch c.RevocationReason {
	case "manual", "binding_changed", "binding_revoked":
	default:
		c.RevocationReason = ""
	}
	c.ApplicationID = taskEvidenceRef(key, "application", c.ApplicationID)
	return c
}

func taskStepRefs(key flowResultKey, task string, row int64, digest string) (id, proof string) {
	scope := task + "/" + strconv.FormatInt(row, 10)
	return hex.EncodeToString(key.mac("task-step", "id", []byte(scope))[:16]), hex.EncodeToString(key.mac("task-step", "digest", []byte(scope+"/"+digest)))
}
func taskReceiptRef(key flowResultKey, task string, step, receipt int64) string {
	id := strconv.FormatInt(receipt, 10)
	tag := key.mac("task-receipt", task+"/"+strconv.FormatInt(step, 10), []byte(id))[:16]
	return "result-" + id + "." + hex.EncodeToString(tag)
}
func taskReceiptRow(ref string) (int64, bool) {
	v, ok := strings.CutPrefix(ref, "result-")
	if !ok {
		return 0, false
	}
	row, tag, ok := strings.Cut(v, ".")
	if !ok || !gatewayReserveID.MatchString(tag) {
		return 0, false
	}
	id, err := strconv.ParseInt(row, 10, 64)
	return id, err == nil && id > 0 && row == strconv.FormatInt(id, 10)
}
func matchesTaskReceipt(key flowResultKey, task string, step, receipt int64, ref string) bool {
	return hmac.Equal([]byte(ref), []byte(taskReceiptRef(key, task, step, receipt)))
}
