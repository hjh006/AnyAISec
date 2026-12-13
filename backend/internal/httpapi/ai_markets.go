package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/governanceops"
)

func (s *server) aiMarkets(w http.ResponseWriter, r *http.Request, _ store.User, _ store.Workspace) {
	if _, err := exactQuery(r); err != nil {
		operationsFailure(w, err)
		return
	}
	catalog, _ := governanceops.Markets(nil, time.Now().UTC())
	respond(w, http.StatusOK, catalog)
}

func (s *server) aiMarketReadiness(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	q, err := exactQuery(r, "markets")
	if err != nil || len(q.Get("markets")) == 0 || len(q.Get("markets")) > 3*249-1 {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	result, err := s.store.AIMarketReadiness(r.Context(), ws.ID, u.ID, strings.Split(q.Get("markets"), ","))
	if err != nil {
		operationsFailure(w, err)
		return
	}
	respond(w, http.StatusOK, result)
}
