package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

const CatalogDiscoveryPreflightPath = CatalogDiscoveryRunPath + "/preflight"
const CatalogDiscoveryClaimPath = CatalogDiscoveryRunPath + "/claim"
const CatalogDiscoveryRunPath = "/api/v1/discovery-agent/results"

func (s *server) catalogDiscoveryRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}"
	s.valueFingerprintRoutes(mux)
	mux.HandleFunc("POST "+base+"/discovery/automation/batch", s.workspace(false, s.batchDiscoverySchedule))
	mux.HandleFunc("POST "+base+"/discovery/automation/preview", s.workspace(false, s.previewDiscoverySchedule))
	mux.HandleFunc("GET "+base+"/discovery/sources", s.workspace(false, s.listDiscoverySources))
	mux.HandleFunc("POST "+base+"/discovery/sources", s.workspace(false, s.saveDiscoverySource))
	mux.HandleFunc("PUT "+base+"/discovery/sources/{id}", s.workspace(false, s.saveDiscoverySource))
	mux.HandleFunc("POST "+base+"/discovery/sources/{id}/token", s.workspace(false, s.rotateDiscoveryToken))
	mux.HandleFunc("POST "+base+"/discovery/sources/{id}/run", s.workspace(false, s.queueDiscovery))
	mux.HandleFunc("GET "+base+"/discovery/sources/{id}/runs", s.workspace(false, s.listDiscoveryRuns))
	mux.HandleFunc("GET "+base+"/discovery/rules", s.workspace(false, s.listDiscoveryRules))
	mux.HandleFunc("POST "+base+"/discovery/rules", s.workspace(false, customerNodeOnly))
	mux.HandleFunc("POST "+base+"/discovery/rules/references", s.workspace(false, s.saveDiscoveryRule))
	mux.HandleFunc("POST "+base+"/discovery/rules/publish", s.workspace(false, s.publishDiscoveryRule))
	mux.HandleFunc("GET "+base+"/catalog", s.workspace(false, s.listCatalog))
	mux.HandleFunc("GET "+base+"/catalog/summary", s.workspace(false, s.catalogSummary))
	mux.HandleFunc("GET "+base+"/catalog/{id}/history", s.workspace(false, s.catalogHistory))
	mux.HandleFunc("PUT "+base+"/catalog/{id}/metadata", s.workspace(false, s.confirmCatalog))
	mux.HandleFunc("POST "+base+"/catalog/cmdb", s.workspace(false, s.importCMDB))
	mux.HandleFunc("POST "+CatalogDiscoveryPreflightPath, s.preflightDiscovery)
	mux.HandleFunc("POST "+CatalogDiscoveryClaimPath, s.bounded(heartbeatLane, s.priority().claimDiscovery))
	mux.HandleFunc("POST "+CatalogDiscoveryRunPath, s.bounded(ingestLane, s.submitDiscovery))
}
func discoveryID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil || id <= 0 {
		fail(w, 400, "记录标识无效。")
		return 0, false
	}
	return id, true
}
func (s *server) listDiscoverySources(w http.ResponseWriter, r *http.Request, _ store.User, ws store.Workspace) {
	q, queryErr := exactQuery(r, "after", "limit")
	after, limit, err := parseAfterLimitValues(q, 100)
	if queryErr != nil || err != nil || after < 0 || limit < 1 || limit > 100 {
		fail(w, 400, "请指定非负游标和 1 至 100 条的分页大小。")
		return
	}
	v, e := s.store.DiscoverySourcePage(r.Context(), ws.ID, after, limit+1)
	if e != nil {
		automationFailure(w, e)
		return
	}
	body := map[string]any{"items": v, "hasMore": len(v) > limit}
	if len(v) > limit {
		body["items"] = v[:limit]
		body["nextAfter"] = v[limit-1].ID
	}
	respond(w, 200, body)
}
func (s *server) saveDiscoverySource(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	var form struct {
		store.DiscoverySourceInput
		Enabled *bool `json:"enabled"`
		Minutes *int  `json:"intervalMinutes"`
	}
	if r.Method == http.MethodPost {
		enabled, minutes := true, store.DefaultDiscoveryMinutes
		form.Enabled, form.Minutes = &enabled, &minutes
	}
	if !readStrictResultJSON(w, r, &form, maxRequestBytes) {
		return
	}
	if form.Enabled == nil || form.Minutes == nil || *form.Minutes < 1 || *form.Minutes > 1440 {
		fail(w, 400, "请明确启用或暂停，并将采集间隔设为 1 至 1440 分钟。")
		return
	}
	input := form.DiscoverySourceInput
	input.Enabled, input.IntervalMinutes = *form.Enabled, *form.Minutes
	if !collector.ValidRegisteredScopes(collector.DiscoveryConfig{Provider: input.Provider, System: input.System, Database: input.Database, Scopes: input.Scopes, Service: input.Service}) {
		fail(w, 400, "请使用客户节点生成的完整登记引用。普通 MySQL 和 MariaDB 按库授权，按表授权仅适用于 TiDB。")
		return
	}
	if input.Schedule != nil {
		if _, e := store.PreviewDiscoverySchedule(time.Now(), input.IntervalMinutes, *input.Schedule); e != nil {
			invalidDiscoverySchedule(w)
			return
		}
	}
	var id int64
	var ok bool
	token := ""
	digest := ""
	if r.Method == http.MethodPut {
		id, ok = discoveryID(w, r)
		if !ok {
			return
		}
	} else {
		var e error
		token, e = sessionToken()
		if e != nil {
			storeFailure(w, e)
			return
		}
		digest = sessionHash(token)
	}
	v, e := s.store.SaveDiscoverySource(r.Context(), ws.ID, user.ID, id, input, digest)
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]any{"source": v, "token": token})
}
func (s *server) batchDiscoverySchedule(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	var in store.DiscoveryBatch
	if !readStrictResultJSON(w, r, &in, 16<<10) {
		return
	}
	result, err := s.store.PlanDiscoveryBatch(r.Context(), ws.ID, user.ID, in)
	switch {
	case errors.Is(err, store.ErrInvalid):
		fail(w, 400, "请选择 1 至 50 个不重复的来源和修订号。请指定要修改的参数，文件设置仅适用于文件来源。")
	case errors.Is(err, store.ErrDiscoveryInProgress):
		fail(w, 409, "部分来源仍在运行或待续扫，整批未保存。可等当前任务结束，或明确指定 cancelPending 后重排。")
	case errors.Is(err, store.ErrConflict):
		fail(w, 409, "部分来源或版本已变化，整批未保存。请刷新来源列表并重新预览。")
	case errors.Is(err, store.ErrForbidden):
		fail(w, 403, "请由工作区负责人操作。恢复采集前需确认原来源授权仍有效。")
	case err != nil:
		automationFailure(w, err)
	default:
		respond(w, 200, result)
	}
}

func invalidDiscoverySchedule(w http.ResponseWriter) {
	fail(w, 400, "请检查采集间隔（1 至 1440 分钟）、时区（如 Asia/Shanghai）和起止时间（HH:mm，不能相同）。重试、规则更新和后续文件批次可选 automatic 或 interval，文件扫描可选 incremental 或 full。")
}

func (s *server) previewDiscoverySchedule(w http.ResponseWriter, r *http.Request, _ store.User, _ store.Workspace) {
	input := struct {
		Minutes  int                     `json:"intervalMinutes"`
		Schedule store.DiscoverySchedule `json:"schedule"`
	}{Minutes: store.DefaultDiscoveryMinutes}
	if !readStrictResultJSON(w, r, &input, 4096) {
		return
	}
	plan, e := store.PreviewDiscoverySchedule(time.Now(), input.Minutes, input.Schedule)
	if e != nil {
		invalidDiscoverySchedule(w)
		return
	}
	respond(w, 200, plan)
}

func (s *server) queueDiscovery(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	id, ok := discoveryID(w, r)
	if !ok {
		return
	}
	var input struct {
		Revision int64  `json:"revision"`
		Mode     string `json:"mode"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if e := s.store.QueueDiscoverySource(r.Context(), ws.ID, user.ID, id, input.Revision, input.Mode); e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 202, map[string]bool{"queued": true})
}
func (s *server) listDiscoveryRuns(w http.ResponseWriter, r *http.Request, _ store.User, ws store.Workspace) {
	id, ok := discoveryID(w, r)
	if !ok {
		return
	}
	v, e := s.store.ListDiscoveryRuns(r.Context(), ws.ID, id)
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]any{"items": v})
}
func (s *server) listDiscoveryRules(w http.ResponseWriter, r *http.Request, _ store.User, ws store.Workspace) {
	v, e := s.store.ListDiscoveryRules(r.Context(), ws.ID)
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]any{"items": v})
}
func (s *server) saveDiscoveryRule(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	var ref struct {
		Key      string `json:"key"`
		Version  int    `json:"version"`
		Kind     string `json:"kind"`
		Target   string `json:"target"`
		Category string `json:"category"`
		Status   string `json:"status"`
	}
	if !readJSON(w, r, &ref) {
		return
	}
	input := collector.DiscoveryRule{Key: ref.Key, Version: ref.Version, Kind: ref.Kind, Target: ref.Target, Category: ref.Category, Status: ref.Status}
	v, e := s.store.SaveDiscoveryRule(r.Context(), ws.ID, user.ID, input)
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 201, v)
}
func (s *server) publishDiscoveryRule(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	var input struct {
		Key     string `json:"key"`
		Version int    `json:"version"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if e := s.store.PublishDiscoveryRule(r.Context(), ws.ID, user.ID, input.Key, input.Version); e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]bool{"published": true})
}
func (s *server) listCatalog(w http.ResponseWriter, r *http.Request, _ store.User, ws store.Workspace) {
	q, err := exactQuery(r, "kind", "q")
	if err != nil {
		fail(w, http.StatusBadRequest, "请核对目录类型和搜索条件。")
		return
	}
	v, e := s.store.ListCatalogEntries(r.Context(), ws.ID, q.Get("kind"), q.Get("q"))
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]any{"items": v, "limit": 1000, "truncated": len(v) == 1000})
}
func (s *server) catalogSummary(w http.ResponseWriter, r *http.Request, _ store.User, ws store.Workspace) {
	v, e := s.store.CatalogDiscoverySummary(r.Context(), ws.ID)
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, v)
}
func (s *server) catalogHistory(w http.ResponseWriter, r *http.Request, _ store.User, ws store.Workspace) {
	id, ok := discoveryID(w, r)
	if !ok {
		return
	}
	v, e := s.store.CatalogEntryHistory(r.Context(), ws.ID, id)
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]any{"items": v})
}
func (s *server) confirmCatalog(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	id, ok := discoveryID(w, r)
	if !ok {
		return
	}
	var input struct {
		Revision int64             `json:"revision"`
		Metadata map[string]string `json:"metadata"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if e := s.store.ConfirmCatalogMetadata(r.Context(), ws.ID, user.ID, id, input.Revision, input.Metadata); e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]bool{"saved": true})
}
func (s *server) importCMDB(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	var input store.CMDBImport
	if !readStrictResultJSON(w, r, &input, maxRequestBytes) {
		return
	}
	v, e := s.store.ImportCMDB(r.Context(), ws.ID, user.ID, input)
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, v)
}
func discoveryAuth(w http.ResponseWriter, r *http.Request) (string, bool) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == r.Header.Get("Authorization") || len(token) != 43 {
		fail(w, 401, "采集任务令牌无效。")
		return "", false
	}
	return sessionHash(token), true
}
func (s *server) preflightDiscovery(w http.ResponseWriter, r *http.Request) {
	digest, ok := discoveryAuth(w, r)
	if !ok || !readCustomerJSON(w, r, &struct{}{}, 128) {
		return
	}
	requirements, err := s.store.DiscoveryRequirements(r.Context(), digest)
	if err != nil {
		automationFailure(w, err)
		return
	}
	respond(w, http.StatusOK, requirements)
}

func (s *server) claimDiscovery(w http.ResponseWriter, r *http.Request) {
	digest, ok := discoveryAuth(w, r)
	if !ok {
		return
	}
	var input struct{}
	if !readCustomerJSON(w, r, &input, maxRequestBytes) {
		return
	}
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		storeFailure(w, e)
		return
	}
	claim, e := s.store.ClaimDiscovery(r.Context(), digest, hex.EncodeToString(b))
	if e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]any{"claim": claim})
}
func (s *server) submitDiscovery(w http.ResponseWriter, r *http.Request) {
	digest, ok := discoveryAuth(w, r)
	if !ok {
		return
	}
	var input store.DiscoverySubmission
	if !readCustomerJSON(w, r, &input, 4*1024*1024) {
		return
	}
	v, e := s.store.SubmitDiscovery(r.Context(), digest, input)
	if e != nil {
		automationFailure(w, e)
		return
	}

	respond(w, 200, v)
}

func (s *server) rotateDiscoveryToken(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	id, ok := discoveryID(w, r)
	if !ok {
		return
	}
	var input struct {
		Revision int64 `json:"revision"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	token, e := sessionToken()
	if e != nil {
		storeFailure(w, e)
		return
	}
	if e = s.store.RotateDiscoveryToken(r.Context(), ws.ID, user.ID, id, input.Revision, sessionHash(token)); e != nil {
		automationFailure(w, e)
		return
	}
	respond(w, 200, map[string]string{"token": token})
}
