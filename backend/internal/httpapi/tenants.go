package httpapi

import (
	"errors"
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) tenantRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/tenant"
	for _, route := range []struct {
		pattern string
		fn      workspaceAction
	}{
		{"GET " + base, s.readTenant}, {"PUT " + base, s.changeTenant}, {"POST " + base + "/workspaces", s.addWorkspace},
		{"GET " + base + "/nodes", s.readNodes}, {"POST " + base + "/nodes", s.issueNode},
		{"POST " + base + "/nodes/{id}/rotate", s.issueNode}, {"POST " + base + "/nodes/{id}/revoke", s.revokeNode},
		{"PUT " + base + "/legacy-access", s.setLegacyAccess},
	} {
		mux.HandleFunc(route.pattern, s.workspace(false, func(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
			if ws.Role != "owner" {
				storeFailure(w, store.ErrForbidden)
				return
			}
			if r.URL.RawQuery != "" && route.pattern != "GET "+base+"/nodes" {
				storeFailure(w, store.ErrInvalid)
				return
			}
			route.fn(w, r, u, ws)
		}))
	}
}
func tenantFailure(w http.ResponseWriter, e error) {
	if errors.Is(e, store.ErrConflict) {
		fail(w, 409, "名称或标识已使用，或设置已更新。请刷新后核对。")
		return
	}
	storeFailure(w, e)
}
func (s *server) readTenant(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	out, e := s.store.TenantOverview(r.Context(), ws.ID, u.ID)
	if e != nil {
		tenantFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) changeTenant(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var v struct {
		ExpectedRevision int64  `json:"expectedRevision"`
		Name             string `json:"name"`
		Paused           *bool  `json:"paused"`
	}
	if !readStrictResultJSON(w, r, &v, 2048) {
		return
	}
	if v.Paused == nil {
		storeFailure(w, store.ErrInvalid)
		return
	}
	if e := s.store.SetTenantAdmission(r.Context(), ws.ID, u.ID, v.ExpectedRevision, v.Name, *v.Paused); e != nil {
		tenantFailure(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) addWorkspace(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var v struct {
		ExpectedRevision int64  `json:"expectedRevision"`
		Slug             string `json:"slug"`
		Name             string `json:"name"`
	}
	if !readStrictResultJSON(w, r, &v, 2048) {
		return
	}
	out, e := s.store.CreateTenantWorkspace(r.Context(), ws.ID, u.ID, v.ExpectedRevision, v.Slug, v.Name)
	if e != nil {
		tenantFailure(w, e)
		return
	}
	respond(w, 201, out)
}
func (s *server) readNodes(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	q, e := exactQuery(r, "before", "q", "state")
	var before int64
	if e == nil && q.Has("before") {
		before, e = positiveID(q.Get("before"))
	}
	if e != nil {
		storeFailure(w, store.ErrInvalid)
		return
	}
	out, e := s.store.NodeDirectory(r.Context(), ws.ID, u.ID, before, q.Get("q"), q.Get("state"))
	if e != nil {
		tenantFailure(w, e)
		return
	}
	out.LegacyConfigured = gatewayControlToken(ws.Slug) != ""
	respond(w, 200, out)
}
func (s *server) issueNode(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var id, rev int64
	var name, purpose string
	var days, grace int
	if key := r.PathValue("id"); key != "" {
		var in struct {
			ExpectedRevision int64 `json:"expectedRevision"`
			Days             int   `json:"days"`
			GraceMinutes     *int  `json:"graceMinutes"`
		}
		if !readStrictResultJSON(w, r, &in, 1024) {
			return
		}
		n, e := positiveID(key)
		if e != nil || in.GraceMinutes == nil {
			storeFailure(w, store.ErrInvalid)
			return
		}
		id, rev, days, grace = n, in.ExpectedRevision, in.Days, *in.GraceMinutes
	} else {
		var in struct {
			Name    string `json:"name"`
			Purpose string `json:"purpose"`
			Days    int    `json:"days"`
		}
		if !readStrictResultJSON(w, r, &in, 1024) {
			return
		}
		name, purpose, days = in.Name, in.Purpose, in.Days
	}
	raw, e := sessionToken()
	if e != nil {
		storeFailure(w, e)
		return
	}
	token := nodeCredentialPrefix + raw
	issued, e := s.store.IssueNodeKey(r.Context(), ws.ID, u.ID, id, rev, name, purpose, sessionHash(token), days, grace)
	if e != nil {
		tenantFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 201, map[string]any{"node": issued, "token": token})
}
func (s *server) revokeNode(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var v struct {
		ExpectedRevision int64 `json:"expectedRevision"`
	}
	if !readStrictResultJSON(w, r, &v, 512) {
		return
	}
	id, e := positiveID(r.PathValue("id"))
	if e == nil {
		e = s.store.RevokeNode(r.Context(), ws.ID, u.ID, id, v.ExpectedRevision)
	}
	if e != nil {
		tenantFailure(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) setLegacyAccess(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var v struct {
		ExpectedRevision int64 `json:"expectedRevision"`
		Enabled          *bool `json:"enabled"`
	}
	if !readStrictResultJSON(w, r, &v, 512) {
		return
	}
	if v.Enabled == nil || v.ExpectedRevision < 1 {
		storeFailure(w, store.ErrInvalid)
		return
	}
	if e := s.store.SetLegacyGatewayAccess(r.Context(), ws.ID, u.ID, v.ExpectedRevision, *v.Enabled); e != nil {
		tenantFailure(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
