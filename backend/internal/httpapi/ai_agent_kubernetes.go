package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
)

func agentKubernetesOriginExempt(r *http.Request) bool {
	return r.Method == http.MethodPost && (r.URL.Path == aiagentinventory.KubernetesPath || r.URL.Path == aiagentinventory.LegacyKubernetesPath) && r.Header.Get("Origin") == ""
}

func (s *server) aiAgentKubernetesRoutes(mux *http.ServeMux, base string) {
	mux.HandleFunc("POST "+base+"/kubernetes", s.workspace(true, s.createAIAgentKubernetesSource))
	mux.HandleFunc("POST "+base+"/kubernetes/{source}/revoke", s.workspace(true, s.revokeAIAgentKubernetesSource))
	mux.HandleFunc("POST "+aiagentinventory.LegacyKubernetesPath, func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusGone, "请升级客户侧采集器并使用命名空间引用上报盘点结果。")
	})
	mux.HandleFunc("POST "+aiagentinventory.KubernetesPath, s.receiveAIAgentKubernetesObservation)
}

func (s *server) createAIAgentKubernetesSource(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in store.AIAgentKubernetesSourceInput
	if !readJSONLimit(w, r, &in, 2048) {
		return
	}
	if !aiagentinventory.ValidNamespaceRef(in.Namespace) {
		fail(w, http.StatusBadRequest, "请填写客户侧运行 scarlet-ai-agent-inventory -namespace <命名空间> -namespace-ref 生成的引用。")
		return
	}
	random, err := sessionToken()
	if err != nil {
		storeFailure(w, err)
		return
	}
	token := aiagentinventory.KubernetesTokenPrefix + random
	source, err := s.store.CreateAIAgentKubernetesSource(r.Context(), ws.ID, u.ID, in, sessionHash(token))
	if err != nil {
		operationsFailure(w, err)
		return
	}
	respond(w, http.StatusCreated, map[string]any{"source": source, "token": token})
}

func (s *server) revokeAIAgentKubernetesSource(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if err := s.store.RevokeAIAgentKubernetesSource(r.Context(), ws.ID, u.ID, r.PathValue("source")); err != nil {
		operationsFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) receiveAIAgentKubernetesObservation(w http.ResponseWriter, r *http.Request) {
	if !agentKubernetesOriginExempt(r) {
		fail(w, http.StatusForbidden, "采集入口仅接收独立来源请求。")
		return
	}
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || !aiagentinventory.ValidToken(token) {
		fail(w, http.StatusUnauthorized, "请使用有效的 Kubernetes 盘点来源令牌。")
		return
	}
	select {
	case s.runtimeSlots <- struct{}{}:
		defer func() { <-s.runtimeSlots }()
	default:
		fail(w, http.StatusTooManyRequests, "盘点接收繁忙，请稍后重试。")
		return
	}
	var observation aiagentinventory.KubernetesObservation
	if !readCustomerJSON(w, r, &observation, 64<<10) {
		return
	}
	receipt, err := aiagentinventory.ResultReceipt(observation)
	if err != nil {
		fail(w, http.StatusBadRequest, "盘点结果格式无效。")
		return
	}
	if err := s.store.ReceiveAIAgentKubernetesObservation(r.Context(), sessionHash(token), observation); err != nil {
		if errors.Is(err, store.ErrAutomationUnauthorized) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			fail(w, http.StatusUnauthorized, "盘点来源令牌无效或已撤销。")
			return
		}
		operationsFailure(w, err)
		return
	}
	w.Header().Set(aiagentinventory.ResultReceiptHeader, receipt)
	w.WriteHeader(http.StatusNoContent)
}
