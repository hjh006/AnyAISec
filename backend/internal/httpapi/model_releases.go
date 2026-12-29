package httpapi

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

const (
	modelDesiredPath = "/api/v1/classification-delivery-agent/models/desired"
	modelAdoptedPath = "/api/v1/classification-delivery-agent/models/receipts"
)

func (s *server) modelReleaseRoutes(mux *http.ServeMux) {
	const path = "/api/v1/workspaces/{slug}/classification/model-releases"
	mux.HandleFunc("GET "+path, s.workspace(false, s.modelRegistry))
	mux.HandleFunc("POST "+path, s.workspace(true, s.registerModel))
	mux.HandleFunc("POST "+path+"/{id}/review", s.workspace(false, s.reviewModel))
	mux.HandleFunc("POST "+path+"/{id}/rollouts", s.workspace(false, s.rolloutModel))
	mux.HandleFunc("POST "+modelDesiredPath, s.bounded(heartbeatLane, s.priority().modelSync))
	mux.HandleFunc("POST "+modelAdoptedPath, s.bounded(receiptLane, s.priority().modelSync))
}

// Result imports and approval commands must have a single interpretation.
// Forbid case aliases, additional fields, duplicate keys and URL parameters.
func readGovernanceJSON(w http.ResponseWriter, r *http.Request, target any, limit int64) bool {
	if r.URL.RawQuery != "" || len(r.Header.Values("Content-Encoding")) > 0 {
		operationsFailure(w, store.ErrInvalid)
		return false
	}
	var raw json.RawMessage
	if !readJSONLimit(w, r, &raw, limit) {
		return false
	}
	if len(raw) == 0 || raw[0] != '{' || jsonv2.Unmarshal(raw, target, jsonv2.RejectUnknownMembers(true)) != nil {
		fail(w, 400, "请只提交与版本匹配的结果字段，不能包含原始内容、未知字段或重复键。")
		return false
	}
	return true
}

func (s *server) modelRegistry(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	q, e := exactQuery(r, "before", "beforeRollout")
	if e != nil {
		operationsFailure(w, e)
		return
	}
	var before, beforeRollout int64
	if q.Has("before") {
		before, e = positiveID(q.Get("before"))
		if e != nil {
			operationsFailure(w, e)
			return
		}
	}
	if q.Has("beforeRollout") {
		beforeRollout, e = positiveID(q.Get("beforeRollout"))
		if e != nil {
			operationsFailure(w, e)
			return
		}
	}
	out, e := s.store.ModelRegistry(r.Context(), ws.ID, u.ID, before, beforeRollout)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) registerModel(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in store.ModelReleaseInput
	if !readGovernanceJSON(w, r, &in, 4096) {
		return
	}
	out, e := s.store.RegisterModelRelease(r.Context(), ws.ID, u.ID, in)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 201, out)
}
func (s *server) reviewModel(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := positiveID(r.PathValue("id"))
	if e != nil {
		operationsFailure(w, e)
		return
	}
	var in store.ModelReviewInput
	if !readGovernanceJSON(w, r, &in, 1024) {
		return
	}
	out, e := s.store.ReviewModelRelease(r.Context(), ws.ID, u.ID, id, in)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) rolloutModel(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := positiveID(r.PathValue("id"))
	if e != nil {
		operationsFailure(w, e)
		return
	}
	var in store.ModelRolloutInput
	if !readGovernanceJSON(w, r, &in, 1024) {
		return
	}
	out, e := s.store.RequestModelRollout(r.Context(), ws.ID, u.ID, id, in)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 201, out)
}
func (s *server) modelSync(w http.ResponseWriter, r *http.Request) {
	if !checkCustomerUpload(w, r) {
		return
	}
	digest, ok := classificationDeliveryBearer(w, r)
	if !ok {
		return
	}
	if r.Header.Get("X-Scarlet-Node-Protocol") != "results-v2" {
		fail(w, 426, "模型采用回执要求 results-v2。")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == modelDesiredPath {
		var input struct {
			NodeRef string `json:"nodeRef"`
		}
		if !readGovernanceJSON(w, r, &input, 1024) {
			return
		}
		a, e := s.store.DesiredModel(r.Context(), digest, input.NodeRef)
		if e != nil {
			operationsFailure(w, e)
			return
		}
		if a.AssignmentID == 0 {
			w.WriteHeader(204)
			return
		}
		respond(w, 200, a)
		return
	}
	var input store.ModelAdoption
	if !readGovernanceJSON(w, r, &input, 1024) {
		return
	}
	grant, e := s.store.ReceiveModelAdoption(r.Context(), digest, input)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	if grant != nil {
		respond(w, http.StatusOK, grant)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
