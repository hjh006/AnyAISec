package aisecurity

import (
	"errors"
	"net/http"
	"slices"
	"time"
)

var errGatewayModelListTaskRequired = errors.New("task required for model discovery")

// ChatModelScope returns the catalog's current, content-independent chat scope.
// Discovery does not preflight model, document, or task authorization for an input.
func ChatModelScope(c Config, identity Identity, now time.Time) (modelIDs []string, requireTask, allowed bool) {
	var app Application
	var principal Principal
	for _, entry := range c.Applications {
		if entry.ID == identity.ApplicationID {
			app = entry
			break
		}
	}
	for _, entry := range c.Principals {
		if entry.ID == identity.PrincipalID {
			principal = entry
			break
		}
	}
	if !app.Enabled || !principal.Enabled || !slices.Contains(app.PrincipalIDs, principal.ID) || !slices.Contains(principal.ApplicationIDs, app.ID) ||
		!authorizationCurrent(principal.AuthorizationExpiresAt, c.Policy.RequireAuthorizationLeases, now) {
		return nil, false, false
	}
	modelIDs = []string{}
	for _, doc := range c.Documents {
		if doc.Enabled && slices.Contains(app.DocumentIDs, doc.ID) && slices.Contains(doc.AllowedPrincipalIDs, principal.ID) &&
			!authorizationCurrent(doc.AuthorizationExpiresAt, c.Policy.RequireAuthorizationLeases, now) {
			return modelIDs, app.RequireTask, true
		}
	}
	for _, model := range c.Models {
		if model.Enabled && model.ResponseFormat == "openai_chat" && slices.Contains(app.ModelIDs, model.ID) && slices.Contains(model.AllowedApplicationIDs, app.ID) &&
			slices.Contains(c.Policy.AllowedModelRegions, model.Region) && c.Policy.AllowsDestination(model.Handling, now) &&
			modelScanAdmission(c.Policy.ArtifactProvenance, model, now).allowed() {
			modelIDs = append(modelIDs, model.ID)
		}
	}
	return modelIDs, app.RequireTask, true
}

func (g *gatewayHandler) listModels(w http.ResponseWriter, in *http.Request, identity Identity, credentialHash, taskID string) {
	ctx := in.Context()
	if g.discoverModels == nil && (g.runtime.options.Authenticate != nil || g.before != nil) {
		gatewayError(w, 503, "model_discovery_authorization_unavailable")
		return
	}
	catalog, err := g.runtime.options.Catalog(ctx)
	if err != nil || ValidateConfig(catalog) != nil {
		gatewayError(w, 503, "security_catalog_unavailable")
		return
	}
	catalogDigest := ConfigDigest(catalog)
	for _, app := range catalog.Applications {
		if app.ID == identity.ApplicationID && app.RequireTask && taskID == "" {
			gatewayError(w, 403, "task_required")
			return
		}
	}
	var liveIDs, taskModels []string
	if g.discoverModels != nil {
		liveIDs, err = g.discoverModels(ctx, identity, credentialHash, catalogDigest)
		if errors.Is(err, errGatewayModelListTaskRequired) {
			gatewayError(w, 403, "task_required")
			return
		}
		if err != nil || liveIDs == nil || !ids(liveIDs) {
			gatewayError(w, 503, "model_discovery_authorization_unavailable")
			return
		}
	}
	if taskID != "" {
		request := Request{TaskID: taskID, RequestID: "discovery-" + hash(taskID), Kind: "discovery", ApplicationID: identity.ApplicationID, PrincipalID: identity.PrincipalID}
		_, grant, err := g.runtime.task(ctx, request, Decision{CatalogDigest: catalogDigest}, "check", nil)
		if err != nil {
			gatewayError(w, 403, "task_discovery_denied")
			return
		}
		taskModels = grant.ModelIDs
	}
	current, err := g.runtime.options.Catalog(ctx)
	if err != nil || ctx.Err() != nil || ConfigDigest(current) != catalogDigest {
		gatewayError(w, 503, "security_catalog_unavailable")
		return
	}
	modelIDs, requireTask, allowed := ChatModelScope(current, identity, g.runtime.options.Now())
	if !allowed || requireTask && taskID == "" {
		gatewayError(w, 403, "model_discovery_denied")
		return
	}
	modelIDs = slices.DeleteFunc(modelIDs, func(id string) bool {
		return g.discoverModels != nil && !slices.Contains(liveIDs, id) || taskID != "" && !slices.Contains(taskModels, id)
	})
	modelIDsWithTargets := map[string]bool{}
	for _, model := range current.Models {
		if _, ok := g.runtime.options.Targets[model.EndpointRef]; ok && (model.Media == nil || g.runtime.options.MediaProcessor != nil) {
			modelIDsWithTargets[model.ID] = true
		}
	}
	slices.Sort(modelIDs)
	data := make([]map[string]any, 0, len(modelIDs))
	for _, id := range modelIDs {
		if modelIDsWithTargets[id] {
			data = append(data, map[string]any{"id": id, "object": "model", "created": 0, "owned_by": "scarlet"})
		}
	}
	respond(w, 200, map[string]any{"object": "list", "data": data})
}
