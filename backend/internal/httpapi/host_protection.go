package httpapi

import (
	"net/http"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

const hostProtectionSnapshotsPath = "/api/v1/operations/host-protection/node-snapshots"
const legacyHostProtectionSnapshotsPath = "/api/v1/operations/shirudo/node-snapshots"
const hostProtectionNodesPath = "/host-protection/nodes"
const legacyHostProtectionNodesPath = "/shirudo/nodes"

func (s *server) receiveHostProtectionSnapshot(w http.ResponseWriter, r *http.Request, digest string) {
	var input store.HostProtectionSnapshot
	if !readCustomerJSON(w, r, &input, 64<<10) {
		return
	}
	for _, e := range input.Exposures {
		if _, _, err := store.ProjectHostReferences(e.Advisory, e.UpatchID, nil, ""); err != nil {
			operationsFailure(w, err)
			return
		}
	}
	out, err := s.store.ReceiveHostProtectionSnapshot(r.Context(), digest, input)
	if err != nil {
		operationsFailure(w, err)
		return
	}
	if r.Header.Get("X-Scarlet-Receipt") == "bound-v1" {
		respond(w, http.StatusOK, map[string]any{
			"receivedAt": out.ReceivedAt, "replayed": out.Replayed, "nodeRef": input.NodeRef,
			"observedAt": input.ObservedAt.UTC().Truncate(time.Microsecond), "fleetStatus": input.Fleet.Status,
		})
		return
	}
	respond(w, http.StatusOK, out)
}

func (s *server) hostProtectionNodes(w http.ResponseWriter, r *http.Request, user store.User, ws store.Workspace) {
	items, hasMore, err := s.store.ListHostProtectionNodes(r.Context(), ws.ID, user.ID)
	if err != nil {
		operationsFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, map[string]any{"items": items, "hasMore": hasMore})
}
