package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) aidrRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/ai-security/aidr"
	mux.HandleFunc("GET "+base, s.workspace(false, s.aidrDashboard))
}

func (s *server) aidrDashboard(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	hours, ok := verificationWindow(w, r, 24)
	if !ok {
		return
	}
	result, e := s.store.AIDR(r.Context(), ws.ID, u.ID, hours)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, result)
}
