package httpapi

import (
	"errors"
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func workFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrConflict):
		fail(w, 409, "事项版本、复测或隔离状态已变化，请刷新并核对处理条件。")
	case errors.Is(err, store.ErrInvalid):
		fail(w, 400, "请核对事项、证据摘要和处理方式。")
	default:
		defenseFailure(w, err)
	}
}

func (s *server) securityWorkList(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	q, err := exactQuery(r, "kind", "state", "mine", "caseId", "runId", "priority", "page", "limit")
	if err != nil || q.Has("mine") && q.Get("mine") != "true" && q.Get("mine") != "false" {
		workFailure(w, store.ErrInvalid)
		return
	}
	f := store.WorkFilter{State: q.Get("state"), Kind: q.Get("kind"), Mine: q.Get("mine") == "true", Page: 1, Limit: 20}
	for _, k := range []string{"caseId", "runId", "priority", "page", "limit"} {
		if !q.Has(k) {
			continue
		}
		id, err := positiveID(q.Get(k))
		if err != nil {
			workFailure(w, err)
			return
		}
		switch k {
		case "caseId":
			f.CaseID = id
		case "runId":
			f.RunID = id
		case "priority":
			if id > 3 {
				workFailure(w, store.ErrInvalid)
				return
			}
			f.Priority = int(id)
		case "page":
			f.Page = int(id)
		case "limit":
			f.Limit = int(id)
		}
	}
	out, err := s.store.SecurityWorkQueue(r.Context(), ws.ID, u.ID, f)
	if err != nil {
		workFailure(w, err)
		return
	}
	respond(w, 200, out)
}

func (s *server) securityWorkRefer(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := exactQuery(r); err != nil {
		workFailure(w, err)
		return
	}
	var in struct {
		Kind string `json:"kind"`
		ID   int64  `json:"id"`
	}
	if !readStrictResultJSON(w, r, &in, 512) {
		return
	}
	out, err := s.store.ReferSecurityWork(r.Context(), ws.ID, u.ID, in.Kind, in.ID)
	if err != nil {
		workFailure(w, err)
		return
	}
	respond(w, 200, out)
}

func (s *server) securityWorkDetail(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := exactQuery(r); err != nil {
		workFailure(w, err)
		return
	}
	id, err := positiveID(r.PathValue("id"))
	if err != nil {
		workFailure(w, err)
		return
	}
	out, err := s.store.SecurityWorkDetail(r.Context(), ws.ID, u.ID, id)
	if err != nil {
		workFailure(w, err)
		return
	}
	respond(w, 200, out)
}

func (s *server) securityWorkAct(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := exactQuery(r); err != nil {
		workFailure(w, err)
		return
	}
	id, err := positiveID(r.PathValue("id"))
	if err != nil {
		workFailure(w, err)
		return
	}
	if ws.Role != "owner" && ws.Role != "operator" && ws.Role != "reviewer" {
		workFailure(w, store.ErrForbidden)
		return
	}
	var in store.WorkCommand
	if !readStrictResultJSON(w, r, &in, 1024) {
		return
	}
	if err = s.store.ActOnSecurityWork(r.Context(), ws.ID, u.ID, id, in); err != nil {
		workFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
