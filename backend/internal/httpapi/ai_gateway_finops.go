package httpapi

import (
	"net/http"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

type gatewayUsageCall struct {
	ReservationID   string                           `json:"reservationId"`
	RequestID       string                           `json:"requestId"`
	ParentRequestID string                           `json:"parentRequestId,omitempty"`
	Attempt         int                              `json:"attempt"`
	ApplicationID   string                           `json:"applicationId"`
	ModelID         string                           `json:"modelId"`
	Provider        string                           `json:"provider"`
	State           string                           `json:"state"`
	CreatedAt       time.Time                        `json:"createdAt"`
	Attempted       *bool                            `json:"attempted"`
	ProviderUsage   *aisecurity.GatewayProviderUsage `json:"providerUsage"`
}

func (s *server) getGatewayUsage(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	s.readGatewayUsage(w, r, u, ws, false)
}

func (s *server) getGatewayFinOps(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	s.readGatewayUsage(w, r, u, ws, true)
}

func (s *server) readGatewayUsage(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace, legacyFinOps bool) {
	if ws.Role != "owner" {
		fail(w, http.StatusForbidden, "需要工作空间负责人权限。")
		return
	}
	query, err := exactQuery(r, "requestId", "before")
	if err != nil || !store.ValidGatewayUsageRequestRef(query.Get("requestId")) {
		gatewayFailure(w, store.ErrInvalid)
		return
	}
	read := s.store.GatewayUsageHistory
	if legacyFinOps {
		read = s.store.GatewayFinOps
	}
	page, err := read(r.Context(), ws.ID, u.ID, query.Get("requestId"), query.Get("before"))
	if err != nil {
		gatewayFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if legacyFinOps {
		respond(w, http.StatusOK, page)
		return
	}
	usage := struct {
		Items      []gatewayUsageCall `json:"items"`
		NextCursor string             `json:"nextCursor,omitempty"`
	}{
		Items:      make([]gatewayUsageCall, 0, len(page.Items)),
		NextCursor: page.NextCursor,
	}
	for _, call := range page.Items {
		usage.Items = append(usage.Items, gatewayUsageCall{
			ReservationID:   call.ReservationID,
			RequestID:       call.RequestID,
			ParentRequestID: call.ParentRequestID,
			Attempt:         call.Attempt,
			ApplicationID:   call.ApplicationID,
			ModelID:         call.ModelID,
			Provider:        call.Provider,
			State:           call.State,
			CreatedAt:       call.CreatedAt,
			Attempted:       call.Attempted,
			ProviderUsage:   call.ProviderUsage,
		})
	}
	respond(w, http.StatusOK, usage)
}

func (s *server) retiredGatewayInvoice(w http.ResponseWriter, _ *http.Request, _ store.User, ws store.Workspace) {
	if ws.Role != "owner" {
		fail(w, http.StatusForbidden, "需要工作空间负责人权限。")
		return
	}
	fail(w, http.StatusGone, "网关供应商账单登记已停用。")
}
