package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

func (s *server) gatewayRoutes(mux *http.ServeMux) {
	s.gatewayTaskRoutes(mux)
	s.gatewayWorkloadRoutes(mux)
	const base = "/api/v1/workspaces/{slug}/ai-gateway"
	for _, route := range []struct {
		pattern string
		fn      workspaceAction
	}{
		{"GET " + base, s.getGateway}, {"PUT " + base + "/config", s.saveGateway}, {"GET " + base + "/config/export", s.exportGateway},
		{"POST " + base + "/credentials", s.createGatewayCredential}, {"DELETE " + base + "/credentials/{id}", s.revokeGatewayCredential},
		{"GET " + base + "/audit", s.getGatewayAudit}, {"GET " + base + "/audit/export", s.getGatewayAudit},
		{"GET " + base + "/audit/{sequence}/response-target", s.getGatewayResponseTarget},
		{"GET " + base + "/reservations", s.getGatewayReservations}, {"POST " + base + "/cache/invalidate", s.invalidateGatewayCache},
		{"GET " + base + "/usage", s.getGatewayUsage},
		{"GET " + base + "/results", s.getStructuredResults},
		{"GET " + base + "/results/retention", s.resultRetention}, {"PUT " + base + "/results/retention", s.resultRetention},
		{"GET " + base + "/finops", s.getGatewayFinOps},
		{"PUT " + base + "/finops/{reservationId}/invoice", s.retiredGatewayInvoice},
	} {
		mux.HandleFunc(route.pattern, s.workspace(false, route.fn))
	}
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/cache/get", retiredGatewayCache)
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/cache/put", retiredGatewayCache)
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/resolve", privateGatewayNode(s.bounded(controlLane, s.priority().resolveGateway)))
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/authorize", privateGatewayNode(s.bounded(controlLane, s.priority().authorizeGateway)))
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/settle", retiredGatewayAuditUpload)
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/heartbeat", privateGatewayNode(s.bounded(heartbeatLane, s.priority().heartbeatGateway)))
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/events", retiredGatewayAuditUpload)
	mux.HandleFunc("POST /api/v1/internal/ai-gateway/results", s.bounded(receiptLane, s.priority().receiveGatewayResult))
	mux.HandleFunc("GET /api/v1/internal/ai-gateway/audit/export", s.bounded(batchLane, s.exportGatewayMachineAudit))
}

// Negotiate before parsing anything from a legacy process. A refused
// resolve prevents that node from proceeding to any content-bearing operation.
func privateGatewayNode(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Scarlet-Node-Protocol") != "results-v1" {
			fail(w, http.StatusUpgradeRequired, "请升级为仅上报结果的客户侧网关。")
			return
		}
		next(w, r)
	}
}

// References are either an existing random node nonce or a workspace HMAC.
func gatewayOpaqueRef(value string) bool {
	if len(value) != 32 && len(value) != 64 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func validNodeTaskRefs(b gatewaygovernance.TaskContext) bool {
	return (b.TaskID == "" || len(b.TaskID) == 32 && gatewayOpaqueRef(b.TaskID)) && (b.TaskStepID == "" || gatewayOpaqueRef(b.TaskStepID))
}
func acceptNodeTaskInput(w http.ResponseWriter, in gatewaygovernance.TaskCheckInput) bool {
	if !validNodeTaskRefs(in.TaskContext) || in.RequestID != "" && !gatewayOpaqueRef(in.RequestID) || in.Kind == "tool" && in.TargetRef <= 0 {
		fail(w, 400, "节点请求引用无效。")
		return false
	}
	return true
}
func gatewayFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrGatewayCircuit):
		fail(w, 503, "此路由熔断中，请使用已获授权的备用路由。")
	case errors.Is(err, store.ErrInvalid):
		fail(w, 400, "网关字段或运行回执无效。")
	case errors.Is(err, store.ErrForbidden):
		fail(w, 403, "应用、身份、任务或模型/工具范围无效、已撤权或目录未获授权。")
	case errors.Is(err, store.ErrGatewayBudget):
		fail(w, 402, "应用或任务保守占额已达到硬额度；未决调用仍保留占额。")
	case errors.Is(err, store.ErrGatewayTaskSteps):
		fail(w, 429, "任务或祖先步骤额度已用尽；请核对当前任务范围。")
	case errors.Is(err, store.ErrGatewayRate):
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "应用请求或令牌速率已达到上限。")
	default:
		storeFailure(w, err)
	}
}

// Keep only the current immutable configuration. No per-request scan of all
// legacy workspaces. A repeated token is disabled for every affected workspace.
type legacyControls struct {
	raw         string
	byWorkspace map[string]string
}

var legacyConfig atomic.Pointer[legacyControls]

func gatewayControlToken(slug string) string {
	if raw := os.Getenv("SCARLET_GATEWAY_CONTROL_TOKENS"); raw != "" {
		if cached := legacyConfig.Load(); cached != nil && cached.raw == raw {
			return cached.byWorkspace[slug]
		}
		cfg := &legacyControls{raw: raw}
		var tokens map[string]string
		if len(raw) <= 1<<20 && dataformat.UniqueJSONKeys(json.NewDecoder(strings.NewReader(raw))) &&
			json.Unmarshal([]byte(raw), &tokens) == nil && len(tokens) <= 1000 {
			count := make(map[string]int, len(tokens))
			for _, token := range tokens {
				count[token]++
			}
			for name, token := range tokens {
				if count[token] != 1 || len(token) < 32 || len(token) > 512 {
					delete(tokens, name)
				}
			}
			cfg.byWorkspace = tokens
		}
		legacyConfig.Store(cfg)
		return cfg.byWorkspace[slug]
	}
	if os.Getenv("SCARLET_GATEWAY_WORKSPACE") != slug {
		return ""
	}
	token := os.Getenv("SCARLET_GATEWAY_CONTROL_TOKEN")
	if len(token) < 32 || len(token) > 512 {
		return ""
	}
	return token
}

const nodeCredentialPrefix = "scarlet_node_v1_"

func (s *server) gatewayMachine(w http.ResponseWriter, r *http.Request, slug string, audit bool) (context.Context, bool) {
	auth := r.Header.Get("Authorization")
	token, present := strings.CutPrefix(auth, "Bearer ")
	registered := strings.HasPrefix(token, nodeCredentialPrefix) && len(token) == len(nodeCredentialPrefix)+43
	legacy := false
	if !registered {
		configured := gatewayControlToken(slug)
		if configured == "" {
			fail(w, 503, "此工作区未匹配可用的节点凭据。")
			return nil, false
		}
		legacy = subtle.ConstantTimeCompare([]byte(configured), []byte(token)) == 1
	}
	if !present || len(r.Header.Values("Authorization")) != 1 || len(r.Header.Values("X-Scarlet-Node-Ref")) > 1 || !legacy && !registered {
		fail(w, 401, "网关节点认证失败。")
		return nil, false
	}
	purpose := "gateway"
	if audit {
		purpose = "audit"
	}
	ctx, err := s.store.AuthenticateNode(r.Context(), slug, sessionHash(token), purpose, r.Header.Get("X-Scarlet-Node-Ref"), legacy)
	if err != nil {
		if errors.Is(err, store.ErrForbidden) {
			fail(w, 401, "节点凭据已失效、用途不符或工作区错误。")
		} else {
			storeFailure(w, err)
		}
		return nil, false
	}
	return ctx, true
}
func (s *server) getGateway(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	out, e := s.store.GatewayOverview(r.Context(), ws.ID, u.ID)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	for i := range out.Config.Applications {
		out.Config.Applications[i].CachePolicy = store.GatewayCachePolicy{}
	}
	out.Runtime.Configured, e = s.store.GatewayControlConfigured(r.Context(), ws.ID, gatewayControlToken(ws.Slug) != "")
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) saveGateway(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in struct {
		ExpectedRevision int64                      `json:"expectedRevision"`
		Enabled          bool                       `json:"enabled"`
		CatalogDigest    string                     `json:"catalogDigest"`
		Applications     []store.GatewayApplication `json:"applications"`
		Providers        []store.GatewayProvider    `json:"providers"`
	}
	if !readJSONLimit(w, r, &in, 1<<20) {
		return
	}
	for _, app := range in.Applications {
		if app.CachePolicy.Enabled {
			fail(w, 400, "完整回答缓存已关闭。")
			return
		}
	}
	out, e := s.store.SaveGatewayConfig(r.Context(), ws.ID, u.ID, in.ExpectedRevision, store.GatewayConfig{CatalogDigest: in.CatalogDigest, Enabled: in.Enabled, Applications: in.Applications, Providers: in.Providers})
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) exportGateway(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	query, err := exactQuery(r, "providerId")
	if err != nil || (query.Has("providerId") && strings.TrimSpace(query.Get("providerId")) == "") {
		gatewayFailure(w, store.ErrInvalid)
		return
	}
	out, e := s.store.GatewayOverview(r.Context(), ws.ID, u.ID)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	if id := query.Get("providerId"); id != "" {
		root := ""
		routes := map[string]store.GatewayProvider{}
		for _, p := range out.Config.Providers {
			routes[p.ModelID] = p
			if p.ID == id {
				root = p.ModelID
			}
		}
		if root == "" {
			gatewayFailure(w, store.ErrInvalid)
			return
		}
		included := map[string]bool{}
		var include func(string)
		include = func(model string) {
			if included[model] {
				return
			}
			included[model] = true
			for _, fallback := range routes[model].FallbackModelIDs {
				include(fallback)
			}
		}
		include(root)
		providers := []store.GatewayProvider{}
		for _, p := range out.Config.Providers {
			if included[p.ModelID] {
				providers = append(providers, p)
			}
		}
		out.Config.Providers = providers
		apps := []store.GatewayApplication{}
		for _, app := range out.Config.Applications {
			hasRoot := false
			models := []string{}
			for _, model := range app.ModelIDs {
				if model == root {
					hasRoot = true
				}
				if included[model] {
					models = append(models, model)
				}
			}
			if hasRoot {
				app.ModelIDs = models
				apps = append(apps, app)
			}
		}
		out.Config.Applications = apps
	}

	for i := range out.Config.Applications {
		out.Config.Applications[i].CachePolicy = store.GatewayCachePolicy{}
	}
	w.Header().Set("Content-Disposition", `attachment; filename="scarlet-gateway-config.json"`)
	respond(w, 200, out.Config)
}
func (s *server) createGatewayCredential(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in struct {
		ApplicationID string `json:"applicationId"`
		Name          string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	credential, token, e := s.store.CreateGatewayCredential(r.Context(), ws.ID, u.ID, in.ApplicationID, in.Name)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 201, map[string]any{"credential": credential, "token": token})
}
func (s *server) revokeGatewayCredential(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if e != nil {
		gatewayFailure(w, store.ErrInvalid)
		return
	}
	if e = s.store.RevokeGatewayCredential(r.Context(), ws.ID, u.ID, id); e != nil {
		gatewayFailure(w, e)
		return
	}
	w.WriteHeader(204)
}
func gatewayPagination(r *http.Request) (int64, int, error) {
	return parseAfterLimit(r, 100)
}

func parseAfterLimit(r *http.Request, defaultLimit int) (after int64, limit int, err error) {
	limit = defaultLimit
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return
	}
	return parseAfterLimitValues(query, defaultLimit)
}

func parseAfterLimitValues(query url.Values, defaultLimit int) (after int64, limit int, err error) {
	limit = defaultLimit
	if values, ok := query["after"]; ok {
		if len(values) != 1 {
			return 0, 0, store.ErrInvalid
		}
		after, err = strconv.ParseInt(values[0], 10, 64)
		if err != nil {
			return
		}
	}
	if values, ok := query["limit"]; ok {
		if len(values) != 1 {
			return 0, 0, store.ErrInvalid
		}
		limit, err = strconv.Atoi(values[0])
	}
	return
}
func (s *server) getGatewayAudit(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	query, e := exactQuery(r, "after", "limit", "providerId")
	if e != nil || (query.Has("providerId") && strings.TrimSpace(query.Get("providerId")) == "") {
		gatewayFailure(w, store.ErrInvalid)
		return
	}
	after, limit, e := parseAfterLimitValues(query, 100)
	if e != nil {
		gatewayFailure(w, store.ErrInvalid)
		return
	}
	read := s.store.GatewayAuditRoute
	if strings.HasSuffix(r.URL.Path, "/export") {
		read = s.store.GatewayAuditRouteExport
	}
	out, e := read(r.Context(), ws.ID, u.ID, after, limit, query.Get("providerId"))
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasSuffix(r.URL.Path, "/export") {
		w.Header().Set("Content-Disposition", `attachment; filename="scarlet-gateway-audit.json"`)
	}
	respond(w, 200, out)
}
func (s *server) getGatewayResponseTarget(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, ok := operationPathID(w, r, "sequence")
	if !ok {
		return
	}
	out, err := s.store.GatewayAuditResponseTarget(r.Context(), ws.ID, u.ID, id)
	if err != nil {
		gatewayFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, out)
}

func (s *server) getGatewayReservations(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	query, err := exactQuery(r, "after", "limit")
	if err != nil {
		gatewayFailure(w, err)
		return
	}
	limit := 100
	if raw := query.Get("limit"); raw != "" {
		var e error
		limit, e = strconv.Atoi(raw)
		if e != nil {
			gatewayFailure(w, store.ErrInvalid)
			return
		}
	}
	after := query.Get("after")
	items, e := s.store.GatewayReservations(r.Context(), ws.ID, u.ID, after, limit)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	next := after
	if len(items) > 0 {
		next, _ = items[len(items)-1]["id"].(string)
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, map[string]any{"items": items, "nextCursor": next})
}
func (s *server) resolveGateway(w http.ResponseWriter, r *http.Request) {
	var in store.GatewayResolveInput
	if !readCustomerJSON(w, r, &in, 8192) {
		return
	}
	ctx, authenticated := s.gatewayMachine(w, r, in.WorkspaceSlug, false)
	if !authenticated {
		return
	}
	out, e := s.store.ResolveGateway(ctx, in)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) authorizeGateway(w http.ResponseWriter, r *http.Request) {
	var in store.GatewayAuthorizeInput
	if !readCustomerJSON(w, r, &in, 16384) {
		return
	}
	ctx, authenticated := s.gatewayMachine(w, r, in.WorkspaceSlug, false)
	if !authenticated {
		return
	}
	if !gatewayOpaqueRef(in.RequestID) || in.ParentRequestID != "" && !gatewayOpaqueRef(in.ParentRequestID) || !validNodeTaskRefs(in.TaskContext) || in.Kind == "tool" && in.TargetRef <= 0 {
		fail(w, 400, "节点请求引用无效。")
		return
	}
	in.ResultsOnly = true
	out, e := s.store.AuthorizeGateway(ctx, in)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	respond(w, 200, out)
}

func (s *server) heartbeatGateway(w http.ResponseWriter, r *http.Request) {
	var in struct {
		WorkspaceSlug string   `json:"workspaceSlug"`
		ID            string   `json:"id"`
		Status        string   `json:"status"`
		Failures      int      `json:"failures"`
		Capabilities  []string `json:"capabilities"`
		Version       string   `json:"version"`
	}
	if !readCustomerJSON(w, r, &in, 8192) {
		return
	}
	if ref := r.Header.Get("X-Scarlet-Node-Ref"); ref != "" && ref != in.ID {
		fail(w, 400, "节点引用与心跳不一致。")
		return
	}
	ctx, authenticated := s.gatewayMachine(w, r, in.WorkspaceSlug, false)
	if !authenticated {
		return
	}
	if len(in.ID) != 64 || !gatewayOpaqueRef(in.ID) || in.Version != "scarlet-gateway-v4" {
		fail(w, 400, "节点标识或协议无效。")
		return
	}
	nonce, ok := gatewayReceiptChallenge(w, r)
	if !ok {
		return
	}
	if e := s.store.GatewayHeartbeat(ctx, in.WorkspaceSlug, store.GatewayNode{ID: in.ID, Status: in.Status, Failures: in.Failures, Capabilities: in.Capabilities, Version: in.Version}); e != nil {
		gatewayFailure(w, e)
		return
	}
	confirmGatewayWrite(w, nonce, in.ID, map[string]bool{"accepted": true})
}

func (s *server) exportGatewayMachineAudit(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("workspaceSlug")
	ctx, authenticated := s.gatewayMachine(w, r, slug, true)
	if !authenticated {
		return
	}
	after, limit, e := gatewayPagination(r)
	if e != nil {
		gatewayFailure(w, store.ErrInvalid)
		return
	}
	page, e := s.store.GatewayAuditMachine(ctx, slug, after, limit)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, page)
}

// A retired node must never supply a body for the controller to parse or persist.
func retiredGatewayCache(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail(w, http.StatusGone, "网关仅接收处理结果，完整回答缓存接口已关闭。")
}

func (s *server) invalidateGatewayCache(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in struct {
		ApplicationID string `json:"applicationId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	n, e := s.store.InvalidateGatewayCache(r.Context(), ws.ID, u.ID, in.ApplicationID)
	if e != nil {
		gatewayFailure(w, e)
		return
	}
	respond(w, 200, map[string]int64{"invalidated": n})
}
