package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/aialert"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

const alertPath = aialert.Path
const alertTokenPrefix = aialert.Prefix

func (s *server) alertRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/ai-defense/alert-readers"
	mux.HandleFunc("POST "+base, s.workspace(true, s.createAlertReader))
	mux.HandleFunc("DELETE "+base+"/{id}", s.workspace(true, s.revokeAlertReader))
	mux.HandleFunc("GET "+alertPath, s.priority().consumerAlerts)
	mux.HandleFunc("POST "+alertPath+"/ack", s.priority().consumerAlerts)
}
func (s *server) createAlertReader(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if ws.Role != "owner" {
		defenseFailure(w, store.ErrForbidden)
		return
	}
	var in store.AlertReaderInput
	if !readStrictResultJSON(w, r, &in, 1024) {
		return
	}
	v, e := sessionToken()
	if e != nil {
		storeFailure(w, e)
		return
	}
	token := alertTokenPrefix + v
	reader, e := s.store.CreateAlertReader(r.Context(), ws.ID, u.ID, in, sessionHash(token))
	if errors.Is(e, store.ErrRuntimeLimit) {
		fail(w, 422, "每个工作区最多启用 8 个告警订阅。")
		return
	}
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 201, map[string]any{"reader": reader, "token": token})
}
func (s *server) revokeAlertReader(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := positiveID(r.PathValue("id"))
	if e == nil {
		e = s.store.RevokeAlertReader(r.Context(), ws.ID, u.ID, id)
	}
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) consumerAlerts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	suffix, prefixed := strings.CutPrefix(value, alertTokenPrefix)
	if len(r.Header.Values("Authorization")) != 1 || !ok || !strings.EqualFold(scheme, "Bearer") || !prefixed || !validFeedToken("application", suffix) || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Cookie")) != 0 {
		operationsFailure(w, store.ErrAutomationUnauthorized)
		return
	}
	lane := pullLane
	if r.Method == http.MethodPost {
		lane = ackLane
	}
	digest := sessionHash(value)
	releasePermit := s.takeAlert(w, lane, digest)
	if releasePermit == nil {
		return
	}
	defer releasePermit()
	if r.Method == http.MethodPost {
		var in struct {
			Items []store.AlertVersion `json:"items"`
		}
		if !readCustomerJSON(w, r, &in, 8192) {
			return
		}
		if e := s.store.ConfirmDefenseAlerts(r.Context(), digest, in.Items); e != nil {
			defenseFailure(w, e)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q, e := exactQuery(r, "limit")
	limit := int64(50)
	if e == nil && q.Has("limit") {
		limit, e = positiveID(q.Get("limit"))
	}
	if e != nil || limit > 100 {
		defenseFailure(w, store.ErrInvalid)
		return
	}
	items, e := s.store.PullDefenseAlerts(r.Context(), digest, int(limit))
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.Header().Set("Content-Type", aialert.MediaType)
	_ = json.NewEncoder(w).Encode(items)
}
