package httpapi

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

const runtimeBaselinePath = "/api/v1/workspaces/{slug}/api-security/runtime/sources/{source}/contract"

func (s *server) runtimeBaselineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+runtimeBaselinePath+"/history", s.workspace(false, s.runtimeContractHistory))
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		mux.HandleFunc(method+" "+runtimeBaselinePath, s.workspace(method != http.MethodGet, s.runtimeBaseline))
	}
}

func (s *server) runtimeBaseline(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	if ws.Role != "owner" {
		runtimeBaselineFailure(w, store.ErrForbidden)
		return
	}
	source, err := strconv.ParseInt(r.PathValue("source"), 10, 64)
	if err != nil || source < 1 {
		runtimeBaselineFailure(w, store.ErrNotFound)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		runtimeBaselineFailure(w, store.ErrInvalid)
		return
	}
	var revision int64
	if r.Method != http.MethodGet {
		if len(query) != 1 || len(query["expectedRevision"]) != 1 {
			runtimeBaselineFailure(w, store.ErrInvalid)
			return
		}
		value := query.Get("expectedRevision")
		revision, err = strconv.ParseInt(value, 10, 64)
		if err != nil || revision < 0 || strconv.FormatInt(revision, 10) != value {
			runtimeBaselineFailure(w, store.ErrInvalid)
			return
		}
	} else if len(query) > 0 {
		runtimeBaselineFailure(w, store.ErrInvalid)
		return
	}
	var result store.RuntimeRouteBaselineRecord
	switch r.Method {
	case http.MethodGet:
		result, err = s.store.RuntimeRouteBaseline(r.Context(), ws.ID, user.ID, source)
	case http.MethodPut:
		var raw json.RawMessage
		if !readJSONLimit(w, r, &raw, 128<<10) {
			return
		}
		baseline, decodeErr := decodeRuntimeBaseline(raw)
		if decodeErr != nil {
			runtimeBaselineFailure(w, decodeErr)
			return
		}
		result, err = s.store.SaveRuntimeRouteBaseline(r.Context(), ws.ID, user.ID, source, revision, baseline)
	case http.MethodDelete:
		if r.ContentLength != 0 {
			runtimeBaselineFailure(w, store.ErrInvalid)
			return
		}
		result, err = s.store.RetireRuntimeRouteBaseline(r.Context(), ws.ID, user.ID, source, revision)
	}
	if err != nil {
		runtimeBaselineFailure(w, err)
		return
	}
	respond(w, http.StatusOK, result)
}

func decodeRuntimeBaseline(raw []byte) (store.RuntimeRouteBaseline, error) {
	var wire struct {
		Review     *runtimesecurity.ContractScan `json:"review,omitempty"`
		KeyRef     string                        `json:"keyRef"`
		Complete   bool                          `json:"complete"`
		Operations []struct {
			Method     string `json:"method"`
			RouteRef   string `json:"routeRef"`
			Deprecated *bool  `json:"deprecated"`
		} `json:"operations"`
	}
	// The approval must be unambiguous even when another JSON consumer has
	// produced it. In particular, an omitted decision cannot mean "current".
	if err := jsonv2.Unmarshal(raw, &wire, jsonv2.RejectUnknownMembers(true)); err != nil {
		return store.RuntimeRouteBaseline{}, store.ErrInvalid
	}
	result := store.RuntimeRouteBaseline{Review: wire.Review, KeyRef: wire.KeyRef, Complete: wire.Complete, Operations: make([]store.RuntimeBaselineOperation, 0, len(wire.Operations))}
	for _, op := range wire.Operations {
		if op.Deprecated == nil {
			return store.RuntimeRouteBaseline{}, store.ErrInvalid
		}
		result.Operations = append(result.Operations, store.RuntimeBaselineOperation{Method: op.Method, RouteRef: op.RouteRef, Deprecated: *op.Deprecated})
	}
	return result, nil
}

func runtimeBaselineFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalid):
		fail(w, 400, "请提交完整的客户侧契约结果，并核对预期修订号。")
	case errors.Is(err, store.ErrForbidden):
		fail(w, 403, "只有工作区负责人可以管理运行时契约。")
	case errors.Is(err, store.ErrEvidenceRequired):
		fail(w, http.StatusUnprocessableEntity, "网关来源已停用，或来源签发人已失去负责人权限。")
	case errors.Is(err, store.ErrConflict):
		fail(w, 409, "运行时来源或契约版本已经变更，请刷新后重试。")
	case errors.Is(err, store.ErrNotFound):
		fail(w, 404, "找不到对应的运行时来源或契约。")
	default:
		storeFailure(w, err)
	}
}

func (s *server) runtimeContractHistory(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	source, err := strconv.ParseInt(r.PathValue("source"), 10, 64)
	if err != nil || source < 1 {
		runtimeBaselineFailure(w, store.ErrNotFound)
		return
	}
	q, err := exactQuery(r, "revision")
	if err != nil {
		runtimeBaselineFailure(w, store.ErrInvalid)
		return
	}
	var revision int64
	if q.Has("revision") {
		revision, err = strconv.ParseInt(q.Get("revision"), 10, 64)
		if err != nil || revision < 1 || strconv.FormatInt(revision, 10) != q.Get("revision") {
			runtimeBaselineFailure(w, store.ErrInvalid)
			return
		}
	}
	out, err := s.store.ContractHistory(r.Context(), ws.ID, u.ID, source, revision)
	if err != nil {
		runtimeBaselineFailure(w, err)
		return
	}
	respond(w, 200, out)
}
