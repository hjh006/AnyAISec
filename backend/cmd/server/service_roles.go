package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/hjh006/scarlet-plume/backend/internal/httpapi"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

type serviceStores struct {
	api, critical, worker *store.Store
	workloadTLS           *tls.Config
	role                  string
}

func poolLimit(key string, fallback int32) (int32, error) {
	if os.Getenv(key) == "" {
		return fallback, nil
	}
	v, e := strconv.ParseInt(os.Getenv(key), 10, 32)
	if e != nil || v < 1 || v > 512 {
		return 0, errors.New("invalid database pool limit: " + key)
	}
	return int32(v), nil
}

func runServices(ctx context.Context, st *store.Store, cfg *pgxpool.Config, addr, web, origin string, secure bool, cert, key string, workloadTLS *tls.Config, strict bool) error {
	role := envDefault("SCARLET_SERVICE_ROLE", "all")
	if cert != "" && workloadTLS == nil {
		role = "api"
	}
	if role != "all" && role != "api" && role != "worker" && role != "ingest" {
		return errors.New("SCARLET_SERVICE_ROLE must be all, api, ingest or worker")
	}
	// Workers and ingestion services do not serve bundled files.
	publishedWeb := web
	if role == "worker" || role == "ingest" {
		publishedWeb = ""
	}
	if os.Getenv("SCARLET_SERVER_SHA256") != "" || publishedWeb != "" && (strict || os.Getenv("SCARLET_REQUIRE_RUNTIME_ROLE") == "1" || os.Getenv("SCARLET_WEB_SHA256") != "") {
		if _, err := inspectRelease(publishedWeb); err != nil {
			return err
		}
	}
	ready := st.Ready
	if strict || os.Getenv("SCARLET_REQUIRE_RUNTIME_ROLE") == "1" {
		ready = func(ctx context.Context) error { return st.CheckServiceRole(ctx, role) }
		if e := ready(ctx); e != nil {
			return e
		}
	}
	services := serviceStores{api: st, role: role, workloadTLS: workloadTLS}
	open := func(label, setting string, max int32) (*pgxpool.Pool, error) {
		conf := cfg.Copy()
		n, e := poolLimit(setting, max)
		if e != nil {
			return nil, e
		}
		conf.MaxConns = n
		conf.MinConns = 0
		conf.MinIdleConns = 0
		conf.ConnConfig.RuntimeParams["application_name"] = "scarlet-plume-go-" + label
		p, e := pgxpool.NewWithConfig(ctx, conf)
		if e != nil {
			return nil, errors.New("could not open " + label + " connection pool")
		}
		if e = p.Ping(ctx); e != nil {
			p.Close()
			return nil, errors.New("could not verify " + label + " connection pool")
		}
		return p, nil
	}
	if role != "worker" {
		p, e := open("critical", "SCARLET_CRITICAL_MAX_CONNS", 4)
		if e != nil {
			return e
		}
		defer p.Close()
		services.critical = store.New(p)
	}
	if role == "worker" {
		services.worker = st
	}
	if role == "all" {
		p, e := open("worker", "SCARLET_WORKER_MAX_CONNS", 3)
		if e != nil {
			return e
		}
		defer p.Close()
		services.worker = store.New(p)
	}
	if role == "ingest" || role == "worker" {
		web = ""
	}
	return serve(services, ready, addr, web, origin, secure, cert, key)
}

func (v serviceStores) apiHandler(origin string, secure bool) (http.Handler, error) {
	if v.role == "worker" {
		return http.NotFoundHandler(), nil
	}
	ai, e := classificationManager()
	if e != nil {
		return nil, e
	}
	traffic, e := httpapi.NewTraffic(v.critical, os.Getenv("SCARLET_CONCURRENCY"), os.Getenv("SCARLET_CAPACITY_TOKEN"))
	if e != nil {
		return nil, e
	}
	traffic.Worker = v.worker
	h := httpapi.NewWithTraffic(v.api, origin, secure, nil, ai, traffic)
	if v.role == "ingest" {
		return httpapi.IngestOnly(h), nil
	}
	return h, nil
}

func configureTenant(ctx context.Context, st *store.Store, home string, r io.Reader) error {
	if e := st.Ready(ctx); e != nil {
		return errors.New("apply migrations before tenant-plan")
	}
	var spec store.TenantContract
	b, e := io.ReadAll(io.LimitReader(r, 4097))
	if e != nil || len(b) > 4096 {
		return errors.New("invalid tenant plan input")
	}
	var keys map[string]json.RawMessage
	if !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(b))) || json.Unmarshal(b, &keys) != nil || len(keys) != 9 {
		return errors.New("supply the complete tenant plan and expectedRevision")
	}
	for _, key := range []string{"expectedRevision", "suspended", "plan", "region", "workspaceLimit", "nodeLimit", "modelLimit", "observationLimit", "gatewayLimit"} {
		if len(keys[key]) == 0 || string(keys[key]) == "null" {
			return errors.New("tenant plan field missing: " + key)
		}
	}
	if json.Unmarshal(b, &spec) != nil {
		return errors.New("invalid tenant plan")
	}
	return st.ConfigureTenantPlan(ctx, home, spec.ExpectedRevision, spec.TenantPlan)
}
