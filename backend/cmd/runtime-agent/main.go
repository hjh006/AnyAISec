package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

const telemetryPath = runtimesecurity.GatewayResultsPath

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "HTTP proxy listen address")
	upstreamOrigin := flag.String("upstream", "", "fixed upstream HTTP or HTTPS origin")
	platformOrigin := flag.String("url", "", "Scarlet Plume origin, defaults to SCARLET_RUNTIME_URL")
	local := flag.Bool("local", false, "allow plaintext telemetry to the local Docker app or loopback")
	inspectJSON := flag.Bool("inspect-json", false, "inspect bounded authorized JSON bodies at the proxy; emit field statistics only")
	aiEgressEnabled := flag.Bool("ai-egress", false, "enforce explicit source-side policy before configured AI POST JSON requests")
	dataPolicyPath := flag.String("data-policy", "", "local JSON data policy; required together with -ai-egress")
	controlsEnabled := flag.Bool("controls", false, "apply explicitly approved, time-limited runtime controls from the platform")
	certPath := flag.String("tls-cert", "", "PEM certificate chain for the HTTPS listener")
	keyPath := flag.String("tls-key", "", "PEM private key for the HTTPS listener")
	clientCA := flag.String("tls-client-ca", "", "require a client certificate signed by this PEM CA")
	upstreamCA := flag.String("upstream-ca", "", "PEM CA bundle for the HTTPS upstream")
	var templates []routeTemplate
	flag.Func("route", "trusted route template, repeatable", func(pattern string) error {
		return addRoute(&templates, pattern)
	})
	flag.Parse()
	if flag.NArg() != 0 || len(templates) == 0 {
		exit(errors.New("provide at least one -route and no positional arguments"))
	}
	upstream, err := parseOrigin(*upstreamOrigin)
	if err != nil {
		exit(errors.New("-upstream must be a fixed HTTP or HTTPS origin without a path, query or credentials"))
	}
	platform := *platformOrigin
	if platform == "" {
		platform = os.Getenv("SCARLET_RUNTIME_URL")
	}
	endpoint, err := receiverEndpoint(platform, *local)
	if err != nil {
		exit(err)
	}
	token := os.Getenv("SCARLET_RUNTIME_GATEWAY_TOKEN")
	if !runtimesecurity.ValidSourceToken(token) {
		exit(errors.New("set a runtime source token in SCARLET_RUNTIME_GATEWAY_TOKEN"))
	}

	privacyKey, err := runtimesecurity.TelemetryPrivacyKey(os.Getenv("SCARLET_OTLP_PRIVACY_KEY"), token)
	if err != nil {
		exit(err)
	}
	telemetry := newObserver(endpoint, token, privacyKey)
	defer telemetry.client.CloseIdleConnections()
	upstreamTransport := directTransport()
	defer upstreamTransport.CloseIdleConnections()
	listenerTLS, err := listenerTLSConfig(*certPath, *keyPath, *clientCA)
	if err != nil {
		exit(err)
	}
	if err := configureUpstreamTLS(upstreamTransport, upstream, *upstreamCA); err != nil {
		exit(err)
	}
	handler := proxyHandlerWithInspection(upstream, upstreamTransport, templates, telemetry, *inspectJSON)
	if *aiEgressEnabled != (*dataPolicyPath != "") {
		exit(errors.New("-ai-egress and -data-policy are required together"))
	}
	if *aiEgressEnabled {
		policy, err := loadDataPolicy(*dataPolicyPath)
		if err != nil {
			exit(err)
		}
		egress, err := newAIEgress(upstream, platform, os.Getenv("SCARLET_OPERATIONS_TOKEN"), *local, policy, templates, privacyKey)
		if err != nil {
			exit(err)
		}
		defer egress.client.CloseIdleConnections()
		handler = egress.wrap(proxyHandlerWithResponsePolicy(upstream, upstreamTransport, templates, telemetry, *inspectJSON, rejectAIEgressRedirect))
	}
	var controls *runtimeControls
	if *controlsEnabled {
		controls, err = newRuntimeControls(platform, token, *local, templates, telemetry)
		if err != nil {
			exit(err)
		}
		handler = controls.wrap(handler)
	}
	server := &http.Server{
		Addr:              *listen,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
		TLSConfig:         listenerTLS,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if controls != nil {
		go controls.run(ctx)
	}
	serve := func() error {
		return telemetry.listener.Serve(ctx, server, telemetry.client, endpoint, token, "gateway")
	}
	if err := serveWithObserver(ctx, server, serve, telemetry, 5*time.Second); err != nil {
		exit(err)
	}
}

func serveWithObserver(ctx context.Context, server *http.Server, serve func() error, telemetry *observer, grace time.Duration) error {
	// A stop signal ends admission. The sender stays alive while outstanding
	// handlers produce their final observations and the receiver acknowledges them.
	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		telemetry.run(workerCtx)
	}()
	serverErr := make(chan error, 1)
	go func() { serverErr <- serve() }()
	var err error
	select {
	case err = <-serverErr:
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if server.Shutdown(shutdown) != nil {
		_ = server.Close()
	}
	close(telemetry.draining)
	select {
	case <-workerDone:
	case <-shutdown.Done():
		stopWorker()
		<-workerDone
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("runtime proxy listener unavailable")
	}
	return nil
}

func exit(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func parseOrigin(origin string) (*url.URL, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(origin, "#") ||
		u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("invalid HTTP origin")
	}
	return u, nil
}

func receiverEndpoint(origin string, local bool) (string, error) {
	u, err := parseOrigin(origin)
	if err != nil || u.Scheme == "http" && (!local || !localReceiver(u.Hostname())) {
		return "", errors.New("set -url or SCARLET_RUNTIME_URL to a HTTPS origin, or a local app origin with -local")
	}
	u.Path = telemetryPath
	return u.String(), nil
}

func localReceiver(host string) bool {
	return host == "app" || host == "localhost" || net.ParseIP(host).IsLoopback()
}

func directTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return transport
}

type observationKey struct{}

type requestObservation struct {
	method             string
	route              string
	status             int
	sent               bool
	requestCapture     *bodyCapture
	responseCapture    *bodyCapture
	warnings           []string
	securitySignals    []runtimesecurity.SecuritySignal
	inspectedLocations []string
	queryInspected     bool
	queryFields        []runtimesecurity.DataField
}

func proxyHandler(upstream *url.URL, transport http.RoundTripper, routes []routeTemplate, telemetry *observer) http.Handler {
	return proxyHandlerWithInspection(upstream, transport, routes, telemetry, false)
}

func proxyHandlerWithInspection(upstream *url.URL, transport http.RoundTripper, routes []routeTemplate, telemetry *observer, inspectJSON bool) http.Handler {
	return proxyHandlerWithResponsePolicy(upstream, transport, routes, telemetry, inspectJSON, nil)
}

func proxyHandlerWithResponsePolicy(upstream *url.URL, transport http.RoundTripper, routes []routeTemplate, telemetry *observer, inspectJSON bool, responsePolicy func(*http.Response) error) http.Handler {
	record := func(request *http.Request, status int) {
		if request == nil {
			return
		}
		observation, _ := request.Context().Value(observationKey{}).(*requestObservation)
		if observation == nil || observation.sent {
			return
		}
		observation.status = status
		if !inspectJSON || status == http.StatusSwitchingProtocols {
			telemetry.enqueue(observationEvent{Method: observation.method, Route: observation.route, Status: status, ObservedAt: time.Now().UTC()})
			observation.sent = true
		}
	}
	proxy := &httputil.ReverseProxy{
		Rewrite:   func(r *httputil.ProxyRequest) { r.SetURL(upstream) },
		Transport: transport,
		ErrorLog:  log.New(io.Discard, "", 0),
		ModifyResponse: func(response *http.Response) error {
			if responsePolicy != nil {
				if err := responsePolicy(response); err != nil {
					return err
				}
			}
			record(response.Request, response.StatusCode)
			if inspectJSON && response.StatusCode != http.StatusSwitchingProtocols && response.Request != nil {
				if observation, _ := response.Request.Context().Value(observationKey{}).(*requestObservation); observation != nil {
					response.Body, observation.responseCapture = wrapCaptureBody(response.Body, response.Header, response.ContentLength, &observation.warnings)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			record(r, http.StatusBadGateway)
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodPut, http.MethodPost, http.MethodDelete,
			http.MethodOptions, http.MethodHead, http.MethodPatch, http.MethodTrace:
			if route := matchRoute(routes, r.URL.EscapedPath()); route != "" {
				metadata := &requestObservation{method: r.Method, route: route}
				if inspectJSON {
					if len(r.URL.RawQuery) <= runtimesecurity.MaxJSONCaptureBytes {
						captureQueryStatistics(metadata, r.URL.RawQuery)
						metadata.securitySignals = runtimesecurity.InspectSecurity([]byte(r.URL.RawQuery))
						if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
							metadata.inspectedLocations = append(metadata.inspectedLocations, "request")
						}
					}
					r.Body, metadata.requestCapture = wrapCaptureBody(r.Body, r.Header, r.ContentLength, &metadata.warnings)
				}
				r = r.WithContext(context.WithValue(r.Context(), observationKey{}, metadata))
				defer func() {
					if metadata.status == 0 || metadata.sent {
						return
					}
					fields, warnings := captureBodyStatistics(metadata)
					telemetry.enqueue(observationEvent{Transport: upstream.Scheme, TransportHop: "proxy_upstream", Method: metadata.method, Route: metadata.route, Status: metadata.status, ObservedAt: time.Now().UTC(), DataFields: fields, CaptureWarnings: warnings, SecuritySignals: metadata.securitySignals, InspectedLocations: metadata.inspectedLocations})
				}()
			}
		}
		proxy.ServeHTTP(w, r)
	})
}
