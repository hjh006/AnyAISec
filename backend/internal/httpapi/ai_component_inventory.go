package httpapi

import (
	ci "github.com/hjh006/scarlet-plume/backend/internal/componentinventory"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"net/http"
)

func (s *server) componentInventory(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		var in ci.Inventory
		if !readGovernanceJSON(w, r, &in, ci.MaxBytes) {
			return
		}
		out, e := s.store.RegisterComponentInventory(r.Context(), ws.ID, u.ID, in)
		if e != nil {
			operationsFailure(w, e)
			return
		}
		respond(w, http.StatusOK, out)
		return
	}
	q, e := exactQuery(r, "target", "before")
	var before int64
	if e == nil && q.Has("before") {
		before, e = positiveID(q.Get("before"))
	}
	if e != nil || q.Has("target") && len(q.Get("target")) != 39 || q.Has("before") && !q.Has("target") {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	out, e := s.store.ComponentInventories(r.Context(), ws.ID, u.ID, q.Get("target"), before)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, http.StatusOK, out)
}
