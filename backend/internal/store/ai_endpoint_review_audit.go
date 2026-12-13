package store

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

const endpointAIReviewAuditTarget = "endpoint_inventory"

type endpointAIReviewAuditSummary struct {
	Version      int    `json:"summaryVersion"`
	Kind         string `json:"kind"`
	Revision     int64  `json:"revision"`
	Status       string `json:"status"`
	HasException bool   `json:"hasException"`
}

func (s endpointAIReviewAuditSummary) valid() bool {
	return s.Version == 1 && s.Revision > 0 && (s.Kind == "tool" || s.Kind == "skill") &&
		(s.Status == "approved" || s.Status == "risk" || s.Status == "exception") &&
		s.HasException == (s.Status == "exception")
}

func auditEndpointAIReview(ctx context.Context, tx pgx.Tx, ws, actor int64, kind string, revision int64, status string, hasException bool) error {
	summary := endpointAIReviewAuditSummary{Version: 1, Kind: kind, Revision: revision, Status: status, HasException: hasException}
	if !summary.valid() {
		return ErrInvalid
	}
	return identityAudit(ctx, tx, ws, actor, "endpoint_ai_review", endpointAIReviewAuditTarget, summary)
}

func isEndpointAIReviewAuditSummary(event GatewayAuditEvent) bool {
	if event.Target != endpointAIReviewAuditTarget {
		return false
	}
	var summary endpointAIReviewAuditSummary
	if json.Unmarshal(event.Payload, &summary) != nil || !summary.valid() {
		return false
	}
	// The original bytes are returned for independent hash verification. Only
	// our writer's exact encoding may pass through, including field names.
	raw, err := json.Marshal(summary)
	return err == nil && bytes.Equal(raw, event.Payload)
}
