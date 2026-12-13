package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

func (s *server) endpointAISkillBaseline(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if ws.Role != "owner" || len(r.Header.Values("Authorization")) != 0 {
		operationsFailure(w, store.ErrForbidden)
		return
	}
	source, ok := operationPathID(w, r, "source")
	if !ok {
		return
	}
	device, runtime, skill := r.PathValue("device"), r.PathValue("runtime"), r.PathValue("skill")
	var result store.EndpointAISkillBaselineRecord
	var err error
	switch r.Method {
	case http.MethodGet:
		result, err = s.store.EndpointAISkillBaseline(r.Context(), ws.ID, user.ID, source, device, runtime, skill)
	case http.MethodPut:
		var in struct {
			ExpectedRevision *int64                            `json:"expectedRevision"`
			Baseline         aiendpointdiscovery.SkillBaseline `json:"baseline"`
		}
		if !readStrictResultJSON(w, r, &in, 4<<10) {
			return
		}
		if in.ExpectedRevision == nil || *in.ExpectedRevision < 0 || in.Baseline.Validate() != nil ||
			in.Baseline.DeviceRef != device || in.Baseline.Runtime != runtime || in.Baseline.SkillRef != skill {
			operationsFailure(w, store.ErrInvalid)
			return
		}
		result, err = s.store.RegisterEndpointAISkillBaseline(r.Context(), ws.ID, user.ID, source, *in.ExpectedRevision, in.Baseline)
	case http.MethodDelete:
		var in struct {
			ExpectedRevision *int64 `json:"expectedRevision"`
		}
		if !readStrictResultJSON(w, r, &in, 1024) {
			return
		}
		if in.ExpectedRevision == nil || *in.ExpectedRevision < 1 {
			operationsFailure(w, store.ErrInvalid)
			return
		}
		result, err = s.store.RevokeEndpointAISkillBaseline(r.Context(), ws.ID, user.ID, source, *in.ExpectedRevision, device, runtime, skill)
	}
	if err != nil {
		operationsFailure(w, err)
		return
	}
	respond(w, http.StatusOK, result)
}
