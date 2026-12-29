package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) tracewingRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/ai-security/tracewing"
	mux.HandleFunc("GET "+base, s.workspace(false, s.tracewingDashboard))
	mux.HandleFunc("POST "+base+"/investigations", s.workspace(true, s.tracewingOpen))
	mux.HandleFunc("POST "+base+"/investigations/{id}", s.workspace(true, s.tracewingUpdate))
	mux.HandleFunc("PUT "+base+"/automation", s.workspace(true, s.tracewingAutomation))
}

func (s *server) tracewingDashboard(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	hours, ok := verificationWindow(w, r, 24)
	if !ok {
		return
	}
	result, e := s.store.Tracewing(r.Context(), ws.ID, u.ID, hours)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, result)
}

func tracewingBody(w http.ResponseWriter, r *http.Request, body any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if _, e := exactQuery(r); e != nil {
		operationsFailure(w, e)
		return false
	}
	return readStrictResultJSON(w, r, body, 512)
}

func (s *server) tracewingOpen(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in struct {
		Key   string `json:"key"`
		Hours int    `json:"hours"`
	}
	if !tracewingBody(w, r, &in) {
		return
	}
	result, e := s.store.OpenTracewingCase(r.Context(), ws.ID, u.ID, in.Hours, in.Key)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, result)
}
func (s *server) tracewingUpdate(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in struct {
		Revision   int64  `json:"revision"`
		Action     string `json:"action"`
		Resolution string `json:"resolution,omitempty"`
	}
	if !tracewingBody(w, r, &in) {
		return
	}
	id, e := positiveID(r.PathValue("id"))
	if e != nil {
		operationsFailure(w, e)
		return
	}
	result, e := s.store.UpdateTracewingCase(r.Context(), ws.ID, u.ID, id, in.Revision, in.Action, in.Resolution)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, result)
}
func (s *server) tracewingAutomation(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in struct {
		Revision *int64 `json:"revision"`
		Enabled  *bool  `json:"enabled"`
	}
	if !tracewingBody(w, r, &in) {
		return
	}
	if in.Enabled == nil || in.Revision == nil {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	result, e := s.store.SetTracewingPlan(r.Context(), ws.ID, u.ID, *in.Revision, *in.Enabled)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, result)
}
