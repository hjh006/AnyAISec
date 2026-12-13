package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) artifactResult(w http.ResponseWriter, r *http.Request, digest string) {
	var in store.ArtifactCheck
	if !readCustomerJSON(w, r, &in, 512) {
		return
	}
	if err := s.store.ReceiveArtifactCheck(r.Context(), digest, in); err != nil {
		operationsFailure(w, err)
		return
	}
	w.Header().Set(store.ArtifactReceiptHeader, in.Receipt())
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) artifactChecks(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	q, e := exactQuery(r, "after", "limit")
	if e != nil {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	after, limit, e := parseAfterLimitValues(q, 100)
	if e != nil || after < 0 || limit < 1 || limit > 100 {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	v, e := s.store.ArtifactChecks(r.Context(), ws.ID, u.ID, after, limit)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	body := map[string]any{"items": v, "hasMore": len(v) > limit}
	if len(v) > limit {
		body["items"] = v[:limit]
		body["nextAfter"] = v[limit-1].ID
	}
	respond(w, 200, body)
}
