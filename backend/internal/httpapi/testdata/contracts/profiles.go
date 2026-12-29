// Contract overlay only. Test setup/migration uses the fixture owner. Requests
// through the real router use independent production-style service logins.
package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationai"
	"github.com/hjh006/scarlet-plume/backend/internal/managed"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

var contractAPI, contractIngest *store.Store

func openProfiles() func() {
	if os.Getenv("PLUME_CONTRACT_SCOPED") != "1" {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	open := func(role string) (*pgxpool.Pool, *store.Store) {
		cfg, e := pgxpool.ParseConfig(os.Getenv("PLUME_CONTRACT_DSN_" + role))
		if e != nil || cfg.ConnConfig.Host != "127.0.0.1" || cfg.ConnConfig.Database != "contracts" || cfg.ConnConfig.User != "drill_"+role {
			panic("invalid disposable contract login")
		}
		cfg.MaxConns = 8
		pool, e := pgxpool.NewWithConfig(ctx, cfg)
		if e != nil {
			panic("contract service pool unavailable")
		}
		st := store.New(pool)
		if e = st.CheckServiceRole(ctx, role); e != nil {
			panic("contract profile validation failed for " + role)
		}
		return pool, st
	}
	api, a := open("api")
	ingest, i := open("ingest")
	contractAPI, contractIngest = a, i
	return func() { api.Close(); ingest.Close() }
}

func NewWithTraffic(st *store.Store, origin string, secure bool, manager *managed.Manager, ai *classificationai.Manager, traffic Traffic) http.Handler {
	if st == nil || contractAPI == nil {
		return contractServer(st, origin, secure, manager, ai, traffic)
	}
	build := func(profile *store.Store) http.Handler {
		t := traffic
		t.critical = profile
		return contractServer(profile, origin, secure, manager, ai, t)
	}
	api, ingest := build(contractAPI), build(contractIngest)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Use the exact ingress allowlist. Do not fall back to a more
		// privileged router after authorization or a business rule fails.
		allowed := false
		IngestOnly(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { allowed = true })).ServeHTTP(httptest.NewRecorder(), r)
		if allowed {
			ingest.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	})
}
