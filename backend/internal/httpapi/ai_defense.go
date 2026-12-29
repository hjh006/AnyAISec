package httpapi

import (
	"errors"
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

const aiObservationsPath = aiobserve.Path

func (s *server) defenseRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/ai-defense"
	mux.HandleFunc("GET "+base, s.workspace(false, s.defenseOverview))
	mux.HandleFunc("GET "+base+"/work", s.workspace(false, s.securityWorkList))
	mux.HandleFunc("GET "+base+"/work/{id}", s.workspace(false, s.securityWorkDetail))
	mux.HandleFunc("POST "+base+"/work", s.workspace(true, s.securityWorkRefer))
	mux.HandleFunc("POST "+base+"/work/{id}/actions", s.workspace(false, s.securityWorkAct))
	mux.HandleFunc("GET "+base+"/briefing", s.workspace(false, s.defenseBriefing))
	mux.HandleFunc("POST "+base+"/briefing/advice", s.workspace(true, s.defenseAdvice))
	mux.HandleFunc("GET "+base+"/landscape", s.workspace(false, s.defenseLandscape))
	mux.HandleFunc("PUT "+base+"/attribution", s.workspace(true, s.defenseAttribution))
	mux.HandleFunc("GET "+base+"/quality", s.workspace(false, s.defenseQuality))
	mux.HandleFunc("GET "+base+"/observations", s.workspace(false, s.defenseObservations))
	mux.HandleFunc("GET "+base+"/proofs", s.workspace(false, s.defenseProofs))
	mux.HandleFunc("POST "+base+"/holds/{id}/review", s.workspace(true, s.reviewHold))
	mux.HandleFunc("GET "+base+"/actions", s.workspace(false, s.defenseActions))
	mux.HandleFunc("GET "+base+"/cases", s.workspace(false, s.defenseCases))
	mux.HandleFunc("GET "+base+"/cases/{id}", s.workspace(false, s.defenseDetail))
	mux.HandleFunc("POST "+base+"/cases/{id}/actions", s.workspace(true, s.defenseRespond))
	mux.HandleFunc("POST "+base+"/observers", s.workspace(true, s.createObserver))
	mux.HandleFunc("DELETE "+base+"/observers/{id}", s.workspace(true, s.revokeObserver))
	mux.HandleFunc("POST "+base+"/policy/preview", s.workspace(true, s.defensePolicy))
	mux.HandleFunc("PUT "+base+"/policy", s.workspace(true, s.defensePolicy))
	mux.HandleFunc("POST "+aiObservationsPath, s.receiveAIObservations)
}

func defenseFailure(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, store.ErrInvalid):
		fail(w, 400, "请检查观测格式、事件时间或策略范围。")
	case errors.Is(e, store.ErrConflict):
		fail(w, 409, "事件、来源或策略版本已变化，请刷新后重新核对。")
	case errors.Is(e, store.ErrForbidden):
		fail(w, 403, "无权操作该范围，请核对角色和凭据状态。")
	case errors.Is(e, store.ErrRuntimeLimit):
		fail(w, 422, "已达到 50 个有效观测来源的上限。")
	default:
		operationsFailure(w, e)
	}
}

func (s *server) receiveAIObservations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	nonce := r.Header.Get("X-Scarlet-Observation")
	if len(r.Header.Values("X-Scarlet-Observation")) != 1 || !aisecurity.ValidResultID(nonce) {
		fail(w, 400, "请提供唯一的回执确认编号。")
		return
	}
	digest := runtimeDigest(r.Header.Get("Authorization"))
	if digest == "" {
		operationsFailure(w, store.ErrAutomationUnauthorized)
		return
	}
	releasePermit := s.take(w, observationLane)
	if releasePermit == nil {
		return
	}
	defer releasePermit()
	var in aiobserve.Batch
	if !checkCustomerUpload(w, r) {
		return
	}
	if !readStrictResultJSON(w, r, &in, aiobserve.MaxResultBytes) {
		s.store.RecordUnreadableObservation(r.Context(), digest)
		return
	}
	rc, e := s.store.ReceiveAIObservations(r.Context(), digest, in)
	if errors.Is(e, store.ErrRuntimeLimit) {
		w.Header().Set("Retry-After", "60")
		w.Header().Set("X-Scarlet-Limit", "observationSource")
		fail(w, 429, "本小时的观测额度已用完，请稍后重试。")
		return
	}
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.Header().Set("X-Scarlet-Observation", "v1."+nonce)
	respond(w, 200, rc)
}

func (s *server) createObserver(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if ws.Role != "owner" {
		defenseFailure(w, store.ErrForbidden)
		return
	}
	var in store.AIObserverInput
	if !readStrictResultJSON(w, r, &in, 1024) {
		return
	}
	value, e := sessionToken()
	if e != nil {
		storeFailure(w, e)
		return
	}
	token := runtimeTokenPrefix + value
	src, e := s.store.CreateAIObserver(r.Context(), ws.ID, u.ID, in, sessionHash(token))
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 201, map[string]any{"source": src, "token": token})
}

func (s *server) revokeObserver(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := positiveID(r.PathValue("id"))
	if e == nil {
		e = s.store.RevokeAIObserver(r.Context(), ws.ID, u.ID, id)
	}
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) defenseOverview(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if _, e := exactQuery(r); e != nil {
		defenseFailure(w, e)
		return
	}
	out, e := s.store.DefenseOverview(r.Context(), ws.ID, u.ID)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) defenseCases(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	q, e := exactQuery(r, "lane", "origin", "state", "priority", "page", "limit", "sourceId", "credentialId")
	if e != nil {
		defenseFailure(w, e)
		return
	}
	f := store.DefenseFilter{Lane: q.Get("lane"), State: q.Get("state"), Origin: q.Get("origin"), Page: 1, Limit: 20}
	for key, target := range map[string]*int{"page": &f.Page, "limit": &f.Limit, "priority": &f.Priority} {
		if q.Has(key) {
			n, e := positiveID(q.Get(key))
			if e != nil {
				defenseFailure(w, e)
				return
			}
			*target = int(n)
		}
	}
	for key, target := range map[string]*int64{"sourceId": &f.SourceID, "credentialId": &f.CredentialID} {
		if q.Has(key) {
			n, e := positiveID(q.Get(key))
			if e != nil {
				defenseFailure(w, e)
				return
			}
			*target = n
		}
	}
	out, e := s.store.DefenseCases(r.Context(), ws.ID, u.ID, f)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) defenseDetail(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := positiveID(r.PathValue("id"))
	if e != nil {
		defenseFailure(w, e)
		return
	}
	var ref int64
	q, e := exactQuery(r, "anchor")
	if e == nil && q.Has("anchor") {
		ref, e = positiveID(q.Get("anchor"))
	}
	if e != nil {
		defenseFailure(w, e)
		return
	}
	out, e := s.store.DefenseCaseDetail(r.Context(), ws.ID, u.ID, id, ref)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) defenseRespond(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := positiveID(r.PathValue("id"))
	if e != nil {
		defenseFailure(w, e)
		return
	}
	var in store.DefenseCommand
	if !readStrictResultJSON(w, r, &in, 512) {
		return
	}
	if e = s.store.ActOnDefenseCase(r.Context(), ws.ID, u.ID, id, in); e != nil {
		defenseFailure(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) defensePolicy(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if ws.Role != "owner" {
		defenseFailure(w, store.ErrForbidden)
		return
	}
	var in store.DefenseProposal
	if !readStrictResultJSON(w, r, &in, 4096) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		out, e := s.store.PreviewDefense(r.Context(), ws.ID, u.ID, in)
		if e != nil {
			defenseFailure(w, e)
			return
		}
		respond(w, 200, out)
		return
	}
	out, e := s.store.SaveDefense(r.Context(), ws.ID, u.ID, in)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func defensePage(r *http.Request) (store.DefensePageFilter, error) {
	q, e := exactQuery(r, "limit", "before", "sourceId", "facet")
	f := store.DefensePageFilter{Limit: 20}
	if e != nil {
		return f, e
	}
	f.Facet = q.Get("facet")
	if q.Has("limit") {
		id, err := positiveID(q.Get("limit"))
		if err != nil || id > 100 {
			return f, store.ErrInvalid
		}
		f.Limit = int(id)
	}
	for key, dest := range map[string]*int64{"before": &f.Before, "sourceId": &f.SourceID} {
		if q.Has(key) {
			n, err := positiveID(q.Get(key))
			if err != nil {
				return f, store.ErrInvalid
			}
			*dest = n
		}
	}
	return f, nil
}
func (s *server) defenseObservations(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	f, e := defensePage(r)
	if e != nil {
		defenseFailure(w, store.ErrInvalid)
		return
	}
	page, e := s.store.DefenseObservations(r.Context(), ws.ID, u.ID, f)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, page)
}
func (s *server) defenseActions(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	f, e := defensePage(r)
	if e != nil {
		defenseFailure(w, store.ErrInvalid)
		return
	}
	page, e := s.store.DefenseActions(r.Context(), ws.ID, u.ID, f)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, page)
}
