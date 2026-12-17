package httpapi

import (
	"net/http"
	"strconv"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

func (s *server) gatewayTaskRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/ai-gateway/tasks"
	mux.HandleFunc("GET "+base, s.workspace(false, s.getGatewayTasks))
	mux.HandleFunc("POST "+base, s.workspace(false, s.createGatewayTask))
	mux.HandleFunc("GET "+base+"/{task}/steps", s.workspace(false, s.getGatewayTaskSteps))
	mux.HandleFunc("GET "+base+"/{task}", s.workspace(false, s.getGatewayTask))
	mux.HandleFunc("POST "+base+"/{task}/status", s.workspace(false, s.setGatewayTaskStatus))
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/task/check", privateGatewayNode(s.bounded(controlLane, s.priority().checkGatewayTask)))
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/task/steps/admit", privateGatewayNode(s.bounded(controlLane, s.priority().admitGatewayTask)))
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/task/steps/complete", privateGatewayNode(s.bounded(receiptLane, s.priority().completeGatewayTask)))
}

func gatewayTaskLimit(r *http.Request) (int, error) {
	values, present := r.URL.Query()["limit"]
	if !present {
		return 100, nil
	}
	if len(values) != 1 {
		return 0, store.ErrInvalid
	}
	n, e := strconv.Atoi(values[0])
	if e != nil || n < 1 || n > 200 {
		return 0, store.ErrInvalid
	}
	return n, nil
}
func (s *server) getGatewayTasks(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	query, e := exactQuery(r, "limit", "after")
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	limit, e := gatewayTaskLimit(r)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	out, e := s.store.GatewayTasks(r.Context(), ws.ID, u.ID, query.Get("after"), limit)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, out)
}
func (s *server) createGatewayTask(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in store.GatewayTaskInput
	if !readJSONLimit(w, r, &in, 65536) {
		return
	}
	out, e := s.store.CreateGatewayTask(r.Context(), ws.ID, u.ID, in)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 201, out)
}
func (s *server) getGatewayTask(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	_, e := exactQuery(r, "limit")
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	limit, e := gatewayTaskLimit(r)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	out, e := s.store.GatewayTaskDetail(r.Context(), ws.ID, u.ID, r.PathValue("task"), limit)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, out)
}
func (s *server) getGatewayTaskSteps(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	query, err := exactQuery(r, "limit", "before")
	if err != nil {
		gatewayFailure(w, err)
		return
	}
	limit, err := gatewayTaskLimit(r)
	if err != nil {
		gatewayFailure(w, store.ErrInvalid)
		return
	}
	out, err := s.store.GatewayTaskSteps(r.Context(), ws.ID, u.ID, r.PathValue("task"), query.Get("before"), limit)
	if err != nil {
		gatewayFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, out)
}

func (s *server) setGatewayTaskStatus(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in store.GatewayTaskStatusInput
	if !readJSONLimit(w, r, &in, 4096) {
		return
	}
	out, e := s.store.SetGatewayTaskStatus(r.Context(), ws.ID, u.ID, r.PathValue("task"), in)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, out)
}
func (s *server) checkGatewayTask(w http.ResponseWriter, r *http.Request) {
	var in gatewaygovernance.TaskCheckInput
	if !readCustomerJSON(w, r, &in, 32768) {
		return
	}
	ctx, authenticated := s.gatewayMachine(w, r, in.WorkspaceSlug, false)
	if !authenticated {
		return
	}
	if !acceptNodeTaskInput(w, in) {
		return
	}
	out, e := s.store.CheckGatewayTask(ctx, in)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) admitGatewayTask(w http.ResponseWriter, r *http.Request) {
	var in gatewaygovernance.TaskCheckInput
	if !readCustomerJSON(w, r, &in, 32768) {
		return
	}
	ctx, authenticated := s.gatewayMachine(w, r, in.WorkspaceSlug, false)
	if !authenticated {
		return
	}
	if !acceptNodeTaskInput(w, in) {
		return
	}
	out, e := s.store.AdmitGatewayTask(ctx, in)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) completeGatewayTask(w http.ResponseWriter, r *http.Request) {
	var in gatewaygovernance.TaskResultCompletion
	if !readCustomerJSON(w, r, &in, 131072) {
		return
	}
	ctx, authenticated := s.gatewayMachine(w, r, in.WorkspaceSlug, false)
	if !authenticated {
		return
	}
	if !acceptNodeTaskInput(w, in.TaskCheckInput) {
		return
	}
	out, e := s.store.CompleteGatewayResultTask(ctx, in)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	respond(w, 200, out)
}
