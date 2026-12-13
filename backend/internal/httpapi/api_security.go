package httpapi

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/apisecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/browserannotation"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) apiSecurityRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/api-security/scans"
	mux.HandleFunc("GET "+base, s.workspace(false, s.listAPISecurity))
	mux.HandleFunc("POST "+base, s.workspace(true, customerNodeOnly))
	mux.HandleFunc("GET "+base+"/{scan}", s.workspace(false, s.readAPISecurity))
	mux.HandleFunc("GET "+base+"/{scan}/export", s.workspace(false, s.exportAPISecurity))
	s.apiLifecycleRoutes(mux)
}

func (s *server) listAPISecurity(w http.ResponseWriter, r *http.Request, _ store.User, workspace store.Workspace) {
	items, err := s.store.ListAPISecurityScans(r.Context(), workspace.ID)
	if err != nil {
		storeFailure(w, err)
		return
	}
	for i := range items {
		items[i] = publicScanSummary(items[i])
	}
	respond(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) loadAPISecurity(w http.ResponseWriter, r *http.Request, workspace store.Workspace) (store.APISecurityScan, bool) {
	id, err := strconv.ParseInt(r.PathValue("scan"), 10, 64)
	if err != nil || id < 1 {
		fail(w, http.StatusBadRequest, "API 扫描编号无效。")
		return store.APISecurityScan{}, false
	}
	scan, err := s.store.APISecurityScan(r.Context(), workspace.ID, id)
	if err != nil {
		storeFailure(w, err)
		return store.APISecurityScan{}, false
	}
	return publicScan(scan), true
}

func (s *server) readAPISecurity(w http.ResponseWriter, r *http.Request, _ store.User, workspace store.Workspace) {
	if scan, ok := s.loadAPISecurity(w, r, workspace); ok {
		respond(w, http.StatusOK, scan)
	}
}

func (s *server) exportAPISecurity(w http.ResponseWriter, r *http.Request, _ store.User, workspace store.Workspace) {
	if scan, ok := s.loadAPISecurity(w, r, workspace); ok {
		w.Header().Set("Content-Disposition", `attachment; filename="scarlet-api-security-`+strconv.FormatInt(scan.ID, 10)+`.json"`)
		respond(w, http.StatusOK, scan)
	}
}

var publicScanVersion = regexp.MustCompile(`^3\.[01]\.[0-9]{1,4}$`)

func publicScanSummary(scan store.APISecurityScanSummary) store.APISecurityScanSummary {
	if !publicServiceAlias(scan.Source) {
		scan.Source = fmt.Sprintf("scan-%d", scan.ID)
	}
	if !publicScanVersion.MatchString(scan.Version) {
		scan.Version = "unknown"
	}
	return scan
}

func publicServiceAlias(s string) bool {
	return collector.ValidCatalogAlias("source", s) || collector.ValidCatalogAlias("service", s)
}

func publicCode(raw string, allowed ...string) string {
	if slices.Contains(allowed, raw) {
		return raw
	}
	return "unknown"
}

func publicMethod(raw string) string {
	return publicCode(raw, "GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS", "HEAD", "TRACE", "CONNECT")
}

func publicAuth(raw string) string {
	return publicCode(raw, "required", "anonymous", "unspecified", "invalid")
}

func publicRoute(raw string, assetID int64, slot int) string {
	if strings.HasPrefix(raw, "/") && collector.ValidCatalogAlias("route", raw[1:]) {
		return raw
	}
	if assetID > 0 {
		return fmt.Sprintf("/asset-%d", assetID)
	}
	return fmt.Sprintf("/operation-%d", slot)
}

func publicFields(fields []apisecurity.SensitiveField) []apisecurity.SensitiveField {
	out := make([]apisecurity.SensitiveField, 0, len(fields))
	for i, field := range fields {
		name := fmt.Sprintf("field-%d", i+1)
		if collector.ValidCatalogAlias("field", field.Name) {
			name = field.Name
		}
		category := field.Category
		if !browserannotation.ValidCategory(category) {
			category = "unknown"
		}
		out = append(out, apisecurity.SensitiveField{Location: publicCode(field.Location, "request", "response", "parameter"), Name: name, Category: category})
	}
	return out
}

func publicScan(scan store.APISecurityScan) store.APISecurityScan {
	out := store.APISecurityScan{APISecurityScanSummary: publicScanSummary(scan.APISecurityScanSummary), Operations: make([]apisecurity.Operation, 0, len(scan.Operations))}
	for i, op := range scan.Operations {
		public := apisecurity.Operation{
			Method: publicMethod(op.Method), Path: publicRoute(op.Path, op.AssetID, i+1),
			Auth: publicAuth(op.Auth), Deprecated: op.Deprecated, AssetID: op.AssetID, CheckID: op.CheckID,
			SensitiveFields: publicFields(op.SensitiveFields), Findings: make([]apisecurity.Finding, 0, len(op.Findings)),
		}
		for _, finding := range op.Findings {
			public.Findings = append(public.Findings, apisecurity.CatalogFinding(finding.Code))
		}
		out.Operations = append(out.Operations, public)
	}
	return out
}
