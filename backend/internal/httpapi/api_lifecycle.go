package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) apiLifecycleRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/api-security/lifecycle"
	mux.HandleFunc("GET "+base, s.workspace(false, s.apiLifecycle(false)))
	mux.HandleFunc("GET "+base+"/export", s.workspace(false, s.apiLifecycle(true)))
}

func (s *server) apiLifecycle(export bool) workspaceAction {
	return func(w http.ResponseWriter, r *http.Request, user store.User, workspace store.Workspace) {
		query, err := exactQuery(r, "service", "sourceId")
		if err != nil {
			storeFailure(w, err)
			return
		}
		var filter store.APILifecycleFilter
		if query.Has("sourceId") {
			filter.SourceID, err = positiveID(query.Get("sourceId"))
			if err != nil {
				fail(w, http.StatusBadRequest, "请选择有效的运行时来源。")
				return
			}
		}
		filter.Service, err = s.publicLifecycleService(r.Context(), workspace.ID, query.Get("service"))
		if err != nil {
			if errors.Is(err, store.ErrInvalid) {
				fail(w, http.StatusBadRequest, "请选择目录中的服务代号。")
			} else {
				storeFailure(w, err)
			}
			return
		}
		result, err := s.store.APILifecycle(r.Context(), workspace.ID, user.ID, filter)
		switch {
		case errors.Is(err, store.ErrInvalid):
			fail(w, http.StatusBadRequest, "请核对服务别名与运行时来源，二者应属于同一服务。")
		case errors.Is(err, store.ErrAPILifecycleScope):
			fail(w, http.StatusUnprocessableEntity, "生命周期目录超过单次支持的50个服务或2000项接口与来源记录，请按服务或来源筛选。")
		case err != nil:
			storeFailure(w, err)
		default:
			if export {
				w.Header().Set("Content-Disposition", `attachment; filename="scarlet-api-lifecycle.json"`)
			}
			respond(w, http.StatusOK, publicLifecycle(result))
		}
	}
}

func (s *server) publicLifecycleService(ctx context.Context, ws int64, ref string) (string, error) {
	if ref == "" || publicServiceAlias(ref) {
		return ref, nil
	}
	fromScan := strings.HasPrefix(ref, "scan-")
	if !fromScan && !strings.HasPrefix(ref, "runtime-source-") {
		return "", store.ErrInvalid
	}
	prefix := "runtime-source-"
	if fromScan {
		prefix = "scan-"
	}
	number := strings.TrimPrefix(ref, prefix)
	id, err := positiveID(number)
	if err != nil {
		return "", store.ErrInvalid
	}
	return s.store.APILifecycleService(ctx, ws, id, fromScan)
}

func publicLifecycleOperation(op *store.APILifecycleOperation, route string) {
	if op == nil {
		return
	}
	if len(op.Paths) > 0 {
		op.Paths = []string{route}
	}
	for i := range op.Auth {
		op.Auth[i] = publicAuth(op.Auth[i])
	}
	op.SensitiveFields = publicFields(op.SensitiveFields)
}

func publicLifecycle(page store.APILifecycle) store.APILifecycle {
	// Stable workspace records support filtering after display. Service names
	// and route keys are only used as join keys in process.
	services := make(map[string]string)
	for _, source := range page.Sources {
		if services[source.Service] == "" {
			services[source.Service] = fmt.Sprintf("runtime-source-%d", source.ID)
		}
	}
	for _, comparison := range page.Comparisons {
		if services[comparison.Service] == "" {
			services[comparison.Service] = fmt.Sprintf("scan-%d", comparison.ScanID)
		}
	}
	serviceRef := func(name string) string {
		if publicServiceAlias(name) {
			return name
		}
		return services[name]
	}
	for i, service := range page.Services {
		page.Services[i] = serviceRef(service)
	}
	for i := range page.Sources {
		source := &page.Sources[i]
		source.Service = serviceRef(source.Service)
		source.Name = fmt.Sprintf("source-%d", source.ID)
		source.Kind = publicCode(source.Kind, "gateway", "otlp")
		if source.FindingsWarning != "" {
			source.FindingsWarning = publicCode(source.FindingsWarning, "scope_limited", "evaluation_failed")
		}
	}
	type routeKey struct{ service, method, route string }
	routes := map[routeKey]string{}
	projectRoute := func(service, method, raw string, op *store.APILifecycleOperation) string {
		key := routeKey{service, method, raw}
		if ref, ok := routes[key]; ok {
			return ref
		}
		var assetID int64
		if op != nil && len(op.AssetIDs) > 0 {
			assetID = op.AssetIDs[0]
		}
		ref := publicRoute(raw, assetID, len(routes)+1)
		routes[key] = ref
		return ref
	}
	for i := range page.Items {
		item := &page.Items[i]
		ref := projectRoute(item.Service, item.Method, item.RouteKey, &item.APILifecycleOperation)
		item.Service = serviceRef(item.Service)
		item.Method = publicMethod(item.Method)
		item.Route, item.RouteKey = ref, ref
		publicLifecycleOperation(&item.APILifecycleOperation, ref)
		for j := range item.Sources {
			source := &item.Sources[j]
			source.Name = fmt.Sprintf("source-%d", source.ID)
			source.Kind = publicCode(source.Kind, "gateway", "otlp")
		}
	}
	for i := range page.Comparisons {
		c := &page.Comparisons[i]
		for j := range c.Changes {
			change := &c.Changes[j]
			op := change.After
			if op == nil {
				op = change.Before
			}
			ref := projectRoute(c.Service, change.Method, change.RouteKey, op)
			change.Route, change.RouteKey = ref, ref
			change.Method = publicMethod(change.Method)
			publicLifecycleOperation(change.Before, ref)
			publicLifecycleOperation(change.After, ref)
		}
		c.Service = serviceRef(c.Service)
	}
	return page
}
