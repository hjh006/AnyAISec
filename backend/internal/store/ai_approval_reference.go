package store

import (
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

// CatalogApprovalRequest identifies configuration entries in one immutable revision.
// All references are one-based. Argument keys use lexicographic catalog order.
type CatalogApprovalRequest struct {
	RequestID     string               `json:"requestId"`
	TaskID        string               `json:"taskId,omitempty"`
	ApplicationID string               `json:"applicationId"`
	PrincipalID   string               `json:"principalId"`
	ToolID        string               `json:"toolId"`
	Action        string               `json:"action"`
	TargetRef     int                  `json:"targetRef"`
	ArgumentRefs  []CatalogArgumentRef `json:"argumentRefs,omitempty"`
	IssuedAt      time.Time            `json:"issuedAt"`
	ExpiresAt     time.Time            `json:"expiresAt"`
}

type CatalogArgumentRef struct {
	Key   int `json:"key"`
	Value int `json:"value"`
}

func approvalTool(cfg aisecurity.Config, id string) aisecurity.Tool {
	for _, tool := range cfg.Tools {
		if tool.ID == id {
			return tool
		}
	}
	return aisecurity.Tool{}
}

func approvalReference(tool aisecurity.Tool, r aisecurity.Request) (CatalogApprovalRequest, error) {
	ref := CatalogApprovalRequest{RequestID: r.RequestID, TaskID: r.TaskID, ApplicationID: r.ApplicationID, PrincipalID: r.PrincipalID, ToolID: r.ToolID, Action: r.Action, IssuedAt: r.IssuedAt, ExpiresAt: r.ExpiresAt, TargetRef: slices.Index(tool.Targets, r.Target) + 1}
	if tool.ID == "" || ref.TargetRef == 0 {
		return ref, ErrInvalid
	}
	for i, key := range slices.Sorted(maps.Keys(tool.AllowedArguments)) {
		value, supplied := r.Arguments[key]
		if !supplied {
			continue
		}
		n := slices.Index(tool.AllowedArguments[key], value)
		if n < 0 {
			return ref, ErrInvalid
		}
		ref.ArgumentRefs = append(ref.ArgumentRefs, CatalogArgumentRef{Key: i + 1, Value: n + 1})
	}
	if len(ref.ArgumentRefs) != len(r.Arguments) {
		return ref, ErrInvalid
	}
	return ref, nil
}

func (ref CatalogApprovalRequest) request(tool aisecurity.Tool) (aisecurity.Request, error) {
	if tool.ID == "" || tool.ID != ref.ToolID || ref.TargetRef < 1 || ref.TargetRef > len(tool.Targets) || len(ref.ArgumentRefs) > 32 {
		return aisecurity.Request{}, ErrInvalid
	}
	r := aisecurity.Request{Kind: "tool", RequestID: ref.RequestID, TaskID: ref.TaskID, ApplicationID: ref.ApplicationID, PrincipalID: ref.PrincipalID, ToolID: ref.ToolID, Action: ref.Action, IssuedAt: ref.IssuedAt, ExpiresAt: ref.ExpiresAt, Target: tool.Targets[ref.TargetRef-1]}
	if len(ref.ArgumentRefs) > 0 {
		keys := slices.Sorted(maps.Keys(tool.AllowedArguments))
		r.Arguments = make(map[string]string, len(ref.ArgumentRefs))
		for _, item := range ref.ArgumentRefs {
			if item.Key < 1 || item.Key > len(keys) {
				return aisecurity.Request{}, ErrInvalid
			}
			key := keys[item.Key-1]
			values := tool.AllowedArguments[key]
			if _, duplicate := r.Arguments[key]; duplicate || item.Value < 1 || item.Value > len(values) {
				return aisecurity.Request{}, ErrInvalid
			}
			r.Arguments[key] = values[item.Value-1]
		}
	}
	return r, nil
}

func opaqueApprovalID(id string) bool {
	raw, err := hex.DecodeString(id)
	return err == nil && len(raw) == 16 && hex.EncodeToString(raw) == id
}

// Old approvals retain their original short lifetime and all original authority checks.
func decodeApproval(raw []byte, tool aisecurity.Tool) (aisecurity.Request, error) {
	var ref CatalogApprovalRequest
	if err := json.Unmarshal(raw, &ref); err != nil {
		return aisecurity.Request{}, err
	}
	if ref.TargetRef != 0 {
		return ref.request(tool)
	}
	var legacy aisecurity.Request
	err := json.Unmarshal(raw, &legacy)
	return legacy, err
}
