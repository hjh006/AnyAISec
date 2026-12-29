package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationai"
	"github.com/hjh006/scarlet-plume/backend/internal/httpapi"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/workloadidentity"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,59}$`)

const readinessTimeout = 2 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

func envDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func run() error {
	mode := flag.String("mode", "serve", "serve, migrate, tenant-info, tenant-plan, release-info, check-runtime-role, check-release-database, project-history, compact-assessments, transfer-inventory, bootstrap, or add-reviewer")
	tenantHome := flag.String("tenant-workspace", "", "home workspace for tenant-info or tenant-plan")
	inventoryWorkspace := flag.String("inventory-workspace", "", "workspace slug for transfer-inventory")
	inventoryJob := flag.Int64("inventory-job", 0, "existing managed PostgreSQL job ID")
	inventoryRevision := flag.Int64("inventory-revision", 0, "expected connection revision")
	applyInventory := flag.Bool("apply-inventory", false, "replace a legacy connection with a customer-side inventory binding")
	historyWorkspace := flag.String("history-workspace", "", "one workspace slug for a history or compaction operation")
	applyHistory := flag.Bool("apply-history", false, "commit the selected history operation instead of previewing it")
	compactAfter := flag.Int64("compact-after", 0, "continue a compact-assessments page after this receipt ID")
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP listen address")
	web := flag.String("web", "", "path to built Vue dist (optional)")
	allowLoopback := flag.Bool("allow-insecure-loopback", false, "allow a localhost HTTP origin and plaintext PostgreSQL on literal loopback only")
	localDocker := flag.Bool("local-docker", false, "use the loopback-published Docker preview and its private database")
	localDockerHTTPS := flag.Bool("local-docker-https", false, "serve a loopback-published HTTPS companion with the local Docker database and no background workers")
	tlsCert := flag.String("tls-cert", "", "HTTPS server certificate")
	tlsKey := flag.String("tls-key", "", "HTTPS server private key")
	workloadCA := flag.String("workload-client-ca-file", "", "trusted workload client CA PEM for direct HTTPS on the API")
	flag.Parse()
	if *mode != "transfer-inventory" && (*inventoryWorkspace != "" || *inventoryJob != 0 || *inventoryRevision != 0 || *applyInventory) {
		return errors.New("inventory flags require transfer-inventory mode")
	}
	if *compactAfter < 0 || *mode != "compact-assessments" && *compactAfter != 0 {
		return errors.New("invalid compaction cursor")
	}
	if *tenantHome != "" && *mode != "tenant-plan" && *mode != "tenant-info" {
		return errors.New("tenant-workspace requires tenant-info or tenant-plan mode")
	}
	switch *mode {
	case "tenant-info", "tenant-plan":
		if !store.ExistingWorkspaceSlug(*tenantHome) || *applyHistory || *historyWorkspace != "" {
			return errors.New("tenant administration requires a home workspace")
		}

	case "compact-assessments":
		if !store.ExistingWorkspaceSlug(*historyWorkspace) {
			return errors.New("compact-assessments requires a workspace slug")
		}
	case "transfer-inventory":
		if !slugPattern.MatchString(*inventoryWorkspace) || *inventoryJob < 1 || *historyWorkspace != "" || *applyHistory || *applyInventory && *inventoryRevision < 1 {
			return errors.New("select one workspace, job and (to apply) revision for transfer-inventory")
		}
	case "project-history":
		if !slugPattern.MatchString(*historyWorkspace) {
			return errors.New("project-history requires a workspace slug")
		}
	case "release-info":
		if *applyHistory || *historyWorkspace != "" || flag.NArg() != 0 {
			return errors.New("release-info accepts only an optional -web directory")
		}
		return printReleaseInfo(*web)
	case "serve", "migrate", "bootstrap", "add-reviewer", "check-runtime-role", "check-release-database":
		if *applyHistory || *historyWorkspace != "" {
			return errors.New("history flags require project-history mode")
		}
	default:
		return errors.New("mode must be serve, migrate, tenant-info, tenant-plan, release-info, check-runtime-role, check-release-database, project-history, compact-assessments, transfer-inventory, bootstrap, or add-reviewer")
	}

	origin := envDefault("SCARLET_ORIGIN", "http://127.0.0.1:5173")
	var secure bool
	var err error
	var workloadTLS *tls.Config
	if *workloadCA != "" {
		role := envDefault("SCARLET_SERVICE_ROLE", "all")
		secure, err = validateOrigin(origin, *addr, false, false)
		if err != nil || !secure || *mode != "serve" || *localDocker || *localDockerHTTPS || *allowLoopback || *tlsCert == "" || *tlsKey == "" || (role != "api" && role != "all" && role != "ingest") {
			return errors.New("workload client CA requires direct HTTPS, a certificate and key on an API or ingest listener")
		}
		workloadTLS, err = workloadidentity.ClientTLS(*workloadCA)
		if err != nil {
			return err
		}
	} else if *localDockerHTTPS {
		if *mode != "serve" || *localDocker || *allowLoopback || *tlsCert == "" || *tlsKey == "" {
			return errors.New("local Docker HTTPS requires serve mode, a certificate and a key, and a separate listener")
		}
		if err := validateLocalDockerHTTPSOrigin(origin, *addr); err != nil {
			return err
		}
		secure = true
	} else if *tlsCert != "" || *tlsKey != "" {
		return errors.New("TLS files require a workload client CA or local Docker HTTPS companion mode")
	} else if *mode == "serve" || *localDocker {
		secure, err = validateOrigin(origin, *addr, *localDocker, *allowLoopback)
		if err != nil {
			return err
		}
	}

	dsn := os.Getenv("SCARLET_DB_DSN")
	var poolConfig *pgxpool.Config
	if *localDocker || *localDockerHTTPS {
		poolConfig, err = store.LocalDockerPostgresConfig(dsn)
	} else {
		poolConfig, err = store.PostgresConfig(dsn, *allowLoopback)
	}
	if err != nil {
		return err
	}
	poolConfig.ConnConfig.RuntimeParams["application_name"] = "scarlet-plume-go"
	poolConfig.MaxConns = 10
	if *mode == "serve" {
		if os.Getenv("SCARLET_SERVICE_ROLE") == "worker" && !*localDockerHTTPS {
			poolConfig.MaxConns, err = poolLimit("SCARLET_WORKER_MAX_CONNS", 3)
		} else {
			poolConfig.MaxConns, err = poolLimit("SCARLET_DB_MAX_CONNS", 10)
		}
		if err != nil {
			return err
		}
		if poolConfig.MinConns > poolConfig.MaxConns || poolConfig.MinIdleConns > poolConfig.MaxConns {
			return errors.New("database minimum exceeds pool budget")
		}
	}

	timeout := 30 * time.Second
	if *mode == "project-history" {
		timeout = 20 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return errors.New("could not open database connection pool")
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return errors.New("could not connect to PostgreSQL; check database access and TLS")
	}

	st := store.New(pool)
	switch *mode {
	case "tenant-info":
		if err := st.Ready(ctx); err != nil {
			return errors.New("apply migrations before tenant-info")
		}
		contract, err := st.TenantContract(ctx, *tenantHome)
		if err != nil {
			return errors.New("could not read contract for home workspace")
		}
		return json.NewEncoder(os.Stdout).Encode(contract)
	case "tenant-plan":
		return configureTenant(ctx, st, *tenantHome, os.Stdin)
	case "check-runtime-role":
		return st.CheckServiceRole(ctx, envDefault("SCARLET_SERVICE_ROLE", "all"))
	case "check-release-database":
		report, err := st.CheckReleaseDatabase(ctx, envDefault("SCARLET_SERVICE_ROLE", "all"), os.Getenv("SCARLET_RELEASE_NONCE"))
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	case "compact-assessments":
		if err := st.Ready(ctx); err != nil {
			return errors.New("apply migrations before compact-assessments")
		}
		result, err := st.CompactAssessments(ctx, *historyWorkspace, *compactAfter, *applyHistory)
		if err != nil {
			return errors.New("assessment page not committed, check workspace and migration state")
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "transfer-inventory":
		if err := st.Ready(ctx); err != nil {
			return errors.New("apply migrations before transfer-inventory")
		}
		request := store.InventoryTransferRequest{Revision: *inventoryRevision, Apply: *applyInventory}
		if request.Apply {
			request.TokenDigest = os.Getenv("SCARLET_INVENTORY_TOKEN_DIGEST")
		}
		plan, err := st.TransferInventoryLocal(ctx, *inventoryWorkspace, *inventoryJob, request)
		if err != nil {
			return errors.New("inventory transfer not confirmed. Check authorization, lease, revision, token digest and audit chain")
		}
		return json.NewEncoder(os.Stdout).Encode(plan)
	case "project-history":
		if err := st.Ready(ctx); err != nil {
			return errors.New("apply migrations before project-history")
		}
		result, err := st.ProjectHistory(ctx, *historyWorkspace, *applyHistory)
		if err != nil {
			return err
		}
		if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
			return errors.New("could not print history counts")
		}
		return nil
	case "migrate":
		if err := st.Migrate(ctx); err != nil {
			return errors.New("could not apply Scarlet Plume database migrations")
		}
		slog.Info("Scarlet Plume database migrated")
		return nil
	case "bootstrap":
		return bootstrap(ctx, st)
	case "add-reviewer":
		return addReviewer(ctx, st)
	default:
		// Database source credentials stay on the customer's collection agent.
		return runServices(ctx, st, poolConfig, *addr, *web, origin, secure, *tlsCert, *tlsKey, workloadTLS, (secure || !*allowLoopback) && !*localDocker && !*localDockerHTTPS)
	}
}

func bootstrap(ctx context.Context, st *store.Store) error {
	username := strings.TrimSpace(os.Getenv("SCARLET_BOOTSTRAP_USER"))
	slug := os.Getenv("SCARLET_BOOTSTRAP_WORKSPACE")
	name := strings.TrimSpace(os.Getenv("SCARLET_BOOTSTRAP_WORKSPACE_NAME"))
	if username == "" || utf8.RuneCountInString(username) > 80 || strings.IndexFunc(username, unicode.IsControl) >= 0 ||
		!slugPattern.MatchString(slug) || name == "" || utf8.RuneCountInString(name) > 100 ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("provide valid SCARLET_BOOTSTRAP_USER, SCARLET_BOOTSTRAP_WORKSPACE, and SCARLET_BOOTSTRAP_WORKSPACE_NAME")
	}
	hash, err := httpapi.HashPassword(os.Getenv("SCARLET_BOOTSTRAP_PASSWORD"))
	if err != nil {
		return err
	}
	if err := st.Bootstrap(ctx, username, hash, slug, name); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errors.New("workspace already has a different owner")
		}
		return errors.New("could not initialize the workspace; apply migrations first")
	}
	slog.Info("workspace owner initialized")
	return nil
}

func addReviewer(ctx context.Context, st *store.Store) error {
	username := strings.TrimSpace(os.Getenv("SCARLET_REVIEWER_USER"))
	slug := os.Getenv("SCARLET_BOOTSTRAP_WORKSPACE")
	if username == "" || utf8.RuneCountInString(username) > 80 || strings.IndexFunc(username, unicode.IsControl) >= 0 ||
		!slugPattern.MatchString(slug) {
		return errors.New("provide a valid SCARLET_REVIEWER_USER and SCARLET_BOOTSTRAP_WORKSPACE")
	}
	hash, err := httpapi.HashPassword(os.Getenv("SCARLET_REVIEWER_PASSWORD"))
	if err != nil {
		return err
	}
	if err := st.ProvisionReviewer(ctx, slug, username, hash); err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			return errors.New("choose a separate username for the reviewer")
		case errors.Is(err, store.ErrNotFound):
			return errors.New("workspace not found; bootstrap it first")
		default:
			return errors.New("could not provision reviewer")
		}
	}
	slog.Info("workspace reviewer provisioned")
	return nil
}

func validateOrigin(origin, addr string, localDocker, allowLoopback bool) (bool, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" {
		return false, errors.New("SCARLET_ORIGIN must be a single HTTPS origin or a literal loopback development origin")
	}
	// Keep localhost canonical: browsers lowercase DNS names in Origin headers,
	// while the configured origin is also used for an exact CSRF comparison.
	localhost := u.Hostname() == "localhost" && (localDocker || allowLoopback)
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback(u.Hostname()) && !localhost) {
		return false, errors.New("HTTP origins require literal loopback, or canonical localhost with an explicit development flag")
	}
	if u.Scheme == "http" && localhost && u.Host != "localhost" {
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 || u.Host != "localhost:"+strconv.Itoa(port) {
			return false, errors.New("localhost origin requires a canonical TCP port")
		}
	}
	if localDocker && (u.Scheme != "http" || u.Hostname() != "127.0.0.1" && !localhost) {
		return false, errors.New("local Docker requires an HTTP origin on 127.0.0.1 or canonical localhost")
	}
	if u.Scheme == "http" {
		host, _, err := net.SplitHostPort(addr)
		if err != nil || (!loopback(host) && !(localDocker && addr == "0.0.0.0:8080")) {
			return false, errors.New("development HTTP may listen only on loopback or the Compose container port")
		}
	}
	return u.Scheme == "https", nil
}

func validateLocalDockerHTTPSOrigin(origin, addr string) error {
	secure, err := validateOrigin(origin, addr, false, false)
	if err != nil || !secure || addr != "0.0.0.0:8080" {
		return errors.New("local Docker HTTPS requires a loopback HTTPS origin and the Compose container port")
	}
	u, _ := url.Parse(origin)
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 || u.Host != "127.0.0.1:"+strconv.Itoa(port) {
		return errors.New("local Docker HTTPS requires a canonical 127.0.0.1 origin with an explicit port")
	}
	return nil
}

func classificationManager() (*classificationai.Manager, error) {
	var err error
	aiKey := os.Getenv("SCARLET_CLASSIFICATION_AI_KEY")
	if aiKey == "" {
		aiKey = os.Getenv("SCARLET_MANAGED_PG_KEY")
	}
	var ai *classificationai.Manager
	if path := os.Getenv("SCARLET_CLASSIFICATION_AI_CA_FILE"); path != "" {
		certificate, readErr := os.Open(path)
		if readErr != nil {
			return nil, errors.New("could not read configured classification AI CA certificate")
		}
		pem, readErr := io.ReadAll(io.LimitReader(certificate, (1<<20)+1))
		_ = certificate.Close()
		if readErr != nil || len(pem) > 1<<20 {
			return nil, errors.New("invalid classification AI CA certificate file")
		}
		roots, rootErr := x509.SystemCertPool()
		if rootErr != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid classification AI CA certificates")
		}
		ai, err = classificationai.NewWithRootCAs(aiKey, os.Getenv("SCARLET_CLASSIFICATION_AI_HOSTS"), roots)
	} else {
		ai, err = classificationai.New(aiKey, os.Getenv("SCARLET_CLASSIFICATION_AI_HOSTS"))
	}
	if err != nil {
		return nil, errors.New("could not configure classification AI; check its encryption key and allowed hosts")
	}

	return ai, nil
}

func serve(services serviceStores, checkDatabase func(context.Context) error, addr, web, origin string, secure bool, tlsCert, tlsKey string) error {
	shutdown, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A successful pool ping alone does not mean workers can safely write.
	ready := sharedReadiness(shutdown, checkDatabase)
	startup, cancel := context.WithTimeout(shutdown, readinessTimeout)
	err := ready(startup)
	cancel()
	if err != nil {
		return errors.New("database is not ready; check access and apply required migrations before serving")
	}
	api, err := services.apiHandler(origin, secure)
	if err != nil {
		return err
	}
	handler, err := newHandler(api, web, ready)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	if st := services.worker; st != nil {
		if err := startSpearEDR(shutdown, st, os.Getenv("SCARLET_SPEAR_EDR_CONFIG")); err != nil {
			return err
		}
		go runGatewayResultMaintenance(shutdown, st)
		go runDiscoveryWorker(shutdown, st)
		go runAIMonitorWorker(shutdown, st)
		go runVerificationWorker(shutdown, st)
		go verifySchedule(shutdown, st.RunDueTracewing)
		go scheduleWorker(shutdown, st.RunDueSpear, 5*time.Second, "Spear of Judgment")
		go runAssessmentWorker(shutdown, st)
		go runOperationsReportWorker(shutdown, st)
	}
	slog.Info("Scarlet Plume service starting", "role", services.role, "local_https_companion", tlsCert != "" && services.workloadTLS == nil, "workload_mtls", services.workloadTLS != nil)
	listen := server.ListenAndServe
	if tlsCert != "" {
		server.TLSConfig = services.workloadTLS
		if server.TLSConfig == nil {
			server.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		listen = func() error { return server.ListenAndServeTLS(tlsCert, tlsKey) }
	}
	if err := serveUntilShutdown(shutdown, server, listen, 8*time.Second); err != nil {
		return errors.New("API listener failed; check the bind address and TLS configuration")
	}
	return nil
}

func serveUntilShutdown(ctx context.Context, server *http.Server, listen func() error, grace time.Duration) error {
	// The default HTTP logger includes peer addresses, TLS details and panic values.
	server.ErrorLog = log.New(io.Discard, "", 0)
	listenerDone := make(chan error, 1)
	go func() { listenerDone <- listen() }()
	var err error
	select {
	case err = <-listenerDone:
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		if err := server.Shutdown(drain); err != nil {
			_ = server.Close()
			return err
		}
		err = <-listenerDone
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func newHandler(api http.Handler, web string, checkDatabase func(context.Context) error) (http.Handler, error) {
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("/scim/v2/", api)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
		defer cancel()
		if err := checkDatabase(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if web != "" {
		info, err := os.Stat(web + "/index.html")
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("build web/dist before serving the Vue application")
		}
		files := http.FileServer(http.Dir(web))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; img-src 'self' data:")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "no-referrer")
			files.ServeHTTP(w, r)
		})
	}
	return mux, nil
}
