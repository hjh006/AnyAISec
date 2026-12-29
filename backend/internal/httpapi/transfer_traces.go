package httpapi

import (
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"net/http"
)

func (s *server) transferReview(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	q, e := exactQuery(r, "event")
	var event int64
	if e == nil && q.Has("event") {
		event, e = positiveID(q.Get("event"))
	}
	if e != nil {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	out, e := s.store.TransferReview(r.Context(), ws.ID, u.ID, event)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, http.StatusOK, out)
}
func (s *server) transferDomain(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if ws.Role != "owner" {
		operationsFailure(w, store.ErrForbidden)
		return
	}
	var in store.TransferDomainCommand
	if !readGovernanceJSON(w, r, &in, 4096) {
		return
	}
	id, e := s.store.ChangeTransferDomain(r.Context(), ws.ID, u.ID, in)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, http.StatusOK, map[string]int64{"id": id})
}
