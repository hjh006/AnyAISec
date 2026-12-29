package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) spearRoutes(mux *http.ServeMux) {
	const path = "/api/v1/workspaces/{slug}/spear"
	mux.HandleFunc("GET "+path, s.workspace(false, s.spearView))
	// The only mutation is emergency release of an existing hold.
	mux.HandleFunc("POST "+path, s.workspace(false, s.spearAction))
}

func (s *server) spearView(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if _, e := exactQuery(r); e != nil {
		operationsFailure(w, e)
		return
	}
	v, e := s.store.Spear(r.Context(), ws.ID, u.ID)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, v)
}

func (s *server) spearAction(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if _, e := exactQuery(r); e != nil {
		operationsFailure(w, e)
		return
	}
	var in store.SpearCommand
	if !readStrictResultJSON(w, r, &in, 512) {
		return
	}
	if e := s.store.ActOnSpear(r.Context(), ws.ID, u.ID, in); e != nil {
		defenseFailure(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
