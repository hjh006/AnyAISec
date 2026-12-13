package httpapi

import (
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
)

const feedPreflightPath = agentpoll.PreflightPath

func (s *server) preflightFeed(w http.ResponseWriter, r *http.Request) {
	var input agentpoll.PreflightRequest
	if !readCustomerJSON(w, r, &input, 256) {
		return
	}
	nonce, e := hex.DecodeString(input.Nonce)
	if e != nil || len(nonce) != 16 || input.Nonce != hex.EncodeToString(nonce) {
		fail(w, 400, "请使用新的采集确认编号。")
		return
	}
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || !validFeedToken(input.Channel, token) {
		operationsFailure(w, store.ErrAutomationUnauthorized)
		return
	}
	select {
	case s.runtimeSlots <- struct{}{}:
		defer func() { <-s.runtimeSlots }()
	default:
		fail(w, http.StatusTooManyRequests, "来源授权核对繁忙，请稍后重试。")
		return
	}
	if err := s.store.PreflightFeed(r.Context(), sessionHash(token), input.Scope); err != nil {
		operationsFailure(w, err)
		return
	}
	w.Header().Set(agentpoll.PreflightHeader, "v1."+input.Nonce)
	w.WriteHeader(http.StatusNoContent)
}

func validFeedToken(channel, token string) bool {
	switch channel {
	case "ai_receipts":
		v, ok := strings.CutPrefix(token, aiSecurityRuntimePrefix)
		return ok && validFeedToken("application", v)
	case "application":
		if len(token) != 43 {
			return false
		}
		b, e := base64.RawURLEncoding.Strict().DecodeString(token)
		return e == nil && len(b) == 32
	case "kubernetes":
		return aiagentinventory.ValidToken(token)
	case "artifact", "security_events", "gateway", "otlp":
		return runtimesecurity.ValidSourceToken(token)
	}
	return false
}

const listenerHeartbeatPath = agentpoll.HeartbeatPath

func (s *server) listenerHeartbeat(w http.ResponseWriter, r *http.Request) {
	var input agentpoll.ListenerHeartbeat
	if !readCustomerJSON(w, r, &input, 192) {
		return
	}
	digest := runtimeDigest(r.Header.Get("Authorization"))
	if digest == "" {
		operationsFailure(w, store.ErrAutomationUnauthorized)
		return
	}
	select {
	case s.runtimeSlots <- struct{}{}:
		defer func() { <-s.runtimeSlots }()
	default:
		fail(w, 429, "监听状态接收繁忙，请稍后重试。")
		return
	}
	if err := s.store.RecordListenerHeartbeat(r.Context(), digest, input); err != nil {
		operationsFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) getListenerPolicy(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	q, err := exactQuery(r, "channel", "sourceId")
	id, parseErr := positiveID(q.Get("sourceId"))
	if err != nil || parseErr != nil {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	policy, err := s.store.ListenerPolicy(r.Context(), ws.ID, u.ID, q.Get("channel"), id)
	if err != nil {
		operationsFailure(w, err)
		return
	}
	respond(w, http.StatusOK, policy)
}

func (s *server) setListenerPolicy(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if ws.Role != "owner" {
		operationsFailure(w, store.ErrForbidden)
		return
	}
	var input store.ListenerPolicy
	if !readStrictResultJSON(w, r, &input, 192) {
		return
	}
	if err := s.store.SetListenerPolicy(r.Context(), ws.ID, u.ID, input); err != nil {
		operationsFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
