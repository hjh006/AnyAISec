package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

const endpointAIDiscoveryPath = "/api/v1/endpoint/ai-discovery"
const endpointAIResultsPath = endpointAIDiscoveryPath + "/results"

func (s *server) endpointAIDiscoveryRoutes(mux *http.ServeMux) {
	const baselinePath = "/api/v1/workspaces/{slug}/ai-security/endpoint-inventory/baselines/{source}/{device}/{runtime}/{skill}"
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		mux.HandleFunc(method+" "+baselinePath, s.workspace(method != http.MethodGet, s.endpointAISkillBaseline))
	}
	mux.HandleFunc("POST "+endpointAIDiscoveryPath, func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusGone, "请升级客户侧终端采集器，使用技能引用上报巡检结果。")
	})
	mux.HandleFunc("POST "+endpointAIResultsPath, s.operationsExternal("security_events", s.receiveEndpointAIDiscovery))
	mux.HandleFunc("GET /api/v1/workspaces/{slug}/ai-security/endpoint-inventory", s.workspace(false, s.endpointAIInventory))
	mux.HandleFunc("PUT /api/v1/workspaces/{slug}/ai-security/endpoint-inventory/review", s.workspace(true, s.reviewEndpointAIInventory))
}

func (s *server) receiveEndpointAIDiscovery(w http.ResponseWriter, r *http.Request, tokenDigest string) {
	if len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Cookie")) != 0 || len(r.Header.Values("Authorization")) != 1 {
		fail(w, http.StatusForbidden, "需要客户侧来源令牌。")
		return
	}
	nonce, ok := gatewayReceiptChallenge(w, r)
	if !ok {
		return
	}
	if nonce == "" {
		fail(w, http.StatusBadRequest, "需要回执请求标识。")
		return
	}
	var report aiendpointdiscovery.Report
	if !readCustomerJSON(w, r, &report, aiendpointdiscovery.MaxReportBytes) {
		return
	}
	if report.ValidateResult() != nil {
		fail(w, http.StatusBadRequest, "终端巡检结果字段无效或重复。")
		return
	}
	out, err := s.store.ReceiveEndpointAIDiscovery(r.Context(), tokenDigest, report)
	if err != nil {
		operationsFailure(w, err)
		return
	}
	confirmGatewayWrite(w, nonce, out.DeviceRef, out)
}

func (s *server) reviewEndpointAIInventory(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	var in store.EndpointAIReviewInput
	if !readJSONLimit(w, r, &in, 8<<10) {
		return
	}
	if err := s.store.ReviewEndpointAI(r.Context(), ws.ID, user.ID, in); err != nil {
		operationsFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) endpointAIInventory(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	out, err := s.store.EndpointAIInventory(r.Context(), ws.ID, user.ID)
	if err != nil {
		operationsFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, out)
}
