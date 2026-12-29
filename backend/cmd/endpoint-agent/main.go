// endpoint-agent mediates explicitly requested Windows operations and reports
// native observations. Enterprise installation is explicit, uses fixed native
// control targets and never installs a driver or reads a user's desktop as SYSTEM.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/endpointguard"
	"github.com/hjh006/scarlet-plume/backend/internal/endpointnative"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() (resultErr error) {
	origin := flag.String("url", "", "fixed HTTPS platform origin")
	local := flag.Bool("local", false, "allow loopback HTTP only")
	fixture := flag.String("acceptance-fixture", "", "registered test terminal only: email (must block) or plain (runs the requested controlled operation)")
	mode := flag.String("mode", "heartbeat", "heartbeat, skill-baseline, sync, watch, usb, print, clipboard, replay, session-plan, session-watch, session-replay, session-stop or session-copy")
	aiDiscovery := flag.Bool("ai-discovery", false, "one-shot inventory of supported AI process names and local Skill markers")
	aiDiscoveryHome := flag.String("ai-discovery-home", "", "explicit authorized absolute user home for AI discovery")
	aiAssets := flag.Bool("ai-discovery-assets", false, "include authorized additional Skill roots, agent profiles, IDE extensions and model cache metadata")
	aiModelSettings := flag.Bool("ai-discovery-model-settings", false, "also read bounded local default model settings with separate authorization")
	aiDiscoverySummary := flag.Bool("ai-discovery-summary", false, "print result references after the platform confirms the AI discovery report")
	aiErrorCode := flag.Bool("ai-discovery-error-code", false, "print only a fixed error code on discovery failure for the desktop app")
	aiPreview := flag.Bool("ai-discovery-preview", false, "preview a sanitized AI discovery locally using temporary references without sending anything")
	aiSkillFingerprints := flag.Bool("ai-discovery-skill-fingerprints", false, "include device-scoped version references for authorized bounded Skill markers")
	policyID := flag.Int64("policy", 0, "exact approved policy ID")
	state := flag.String("state-dir", "", "dedicated private journal/outbox directory")
	op := flag.String("operation-id", "", "unique local operation ID; never reuse for a different action")
	from := flag.String("from-root", "", "explicit authorized source root")
	source := flag.String("source", "", "relative bounded source file")
	to := flag.String("usb-root", "", "explicit removable-volume destination root")
	destination := flag.String("destination", "", "relative non-overwriting USB destination")
	printer := flag.String("printer", "", "explicit installed Windows printer")
	enterpriseTemplatePath := flag.String("config", "", "explicit enterprise JSON template for provision")
	expectedExecutableHash := flag.String("expected-sha256", "", "independently approved lowercase executable SHA256 required for service installation")
	var baseline skillBaselineOptions
	flag.StringVar(&baseline.catalog, "catalog", "", "current trusted published catalog file for offline Skill baseline")
	flag.StringVar(&baseline.request.CatalogDigest, "catalog-digest", "", "independently obtained digest of that published catalog")
	flag.StringVar(&baseline.request.ApplicationID, "application", "", "exact managed application ID")
	flag.StringVar(&baseline.request.SkillID, "skill", "", "registered runtime:skill identifier")
	flag.StringVar(&baseline.request.Version, "skill-version", "", "exact signed Skill version")
	flag.StringVar(&baseline.archive, "package", "", "approved immutable Skill ZIP for offline comparison")
	flag.BoolVar(&baseline.aliasStdin, "skill-alias-stdin", false, "read the private local installation alias as one line from standard input")
	flag.Parse()
	if *fixture != "" && (!slices.Contains([]string{"usb", "print", "clipboard"}, *mode) || *source != "" || *from != "" || !slices.Contains([]string{"email", "plain"}, *fixture) || *aiDiscovery) {
		return errors.New("acceptance uses only generated test inputs with usb, print or clipboard")
	}
	if *aiErrorCode {
		if !*aiDiscovery || *mode != "heartbeat" || *aiPreview {
			return errors.New("setup")
		}
		defer func() {
			if resultErr != nil {
				resultErr = errors.New(discoveryErrorCode(resultErr))
			}
		}()
	}
	if flag.NArg() != 0 {
		return errors.New("unexpected endpoint arguments")
	}
	if *mode == "skill-baseline" {
		allowed := true
		flag.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "mode", "catalog", "catalog-digest", "application", "skill", "skill-version", "package", "skill-alias-stdin":
			default:
				allowed = false
			}
		})
		if !allowed {
			return errors.New("skill baseline is a separate offline operation")
		}
		return writeSkillBaseline(baseline, os.Stdin, os.Stdout)
	}
	if baseline != (skillBaselineOptions{}) {
		return errors.New("skill baseline options require -mode skill-baseline")
	}
	if *aiDiscoveryHome != "" && (!*aiDiscovery || !filepath.IsAbs(*aiDiscoveryHome)) {
		return errors.New("AI discovery home requires -ai-discovery and an absolute path")
	}
	if *aiDiscoverySummary && !*aiDiscovery {
		return errors.New("AI discovery summary requires -ai-discovery")
	}
	if *aiSkillFingerprints && !*aiDiscovery {
		return errors.New("skill fingerprints require -ai-discovery")
	}
	if *aiAssets && !*aiDiscovery || *aiModelSettings && !*aiAssets {
		return errors.New("asset discovery requires -ai-discovery and model settings also require -ai-discovery-assets")
	}
	if *aiDiscovery && *mode != "heartbeat" {
		return errors.New("AI discovery is a separate one-shot operation")
	}
	discoveryOptions := aiendpointdiscovery.Options{
		SkillFingerprints: *aiSkillFingerprints, Assets: *aiAssets, ModelSettings: *aiModelSettings,
	}
	if *aiPreview {
		if !*aiDiscovery || *origin != "" || *aiDiscoverySummary || *local {
			return errors.New("offline AI preview requires -ai-discovery without -url, -local or -ai-discovery-summary")
		}
		return previewDiscovery(os.Stdout, aiendpointdiscovery.CollectWithOptions(*aiDiscoveryHome, discoveryOptions))
	}
	if *mode == "provision" || *mode == "service-install" || *mode == "service-run" || *mode == "service-remove" || strings.HasPrefix(*mode, "native-") {
		dir, err := enterpriseDirectory()
		if err != nil {
			return err
		}
		switch *mode {
		case "provision":
			return provisionEnterprise(*enterpriseTemplatePath, dir)
		case "service-install":
			return installEnterpriseService(dir, *expectedExecutableHash)
		case "service-run":
			return runEnterpriseService(dir)
		case "service-remove":
			return removeEnterpriseService(dir)
		default:
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
			defer cancel()
			return enterpriseNative(ctx, dir, *mode)
		}
	}
	c, err := newEndpointClient(*origin, *local)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if *aiDiscovery {
		report, err := c.discoveryResult(aiendpointdiscovery.CollectWithOptions(*aiDiscoveryHome, discoveryOptions))
		if err != nil {
			return err
		}
		if err = c.reportDiscovery(ctx, report); err != nil {
			return err
		}
		if *aiDiscoverySummary {
			return writeDiscoverySummary(os.Stdout, report, false)
		}
		return nil
	}
	if strings.HasPrefix(*mode, "session-") {
		binding, err := configureClipboardSession(c)
		if err != nil {
			return err
		}
		if *mode == "session-plan" {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"deviceRef": c.device, "sessionRef": binding.sessionRef, "configDigest": binding.configDigest, "capabilities": c.nativeCapabilities(), "prePasteBlocking": false, "windowsRuntimeAcceptance": "pending"})
		}
		if *state == "" {
			return errors.New("dedicated private per-user state directory required")
		}
		if err := os.MkdirAll(*state, 0700); err != nil {
			return errors.New("session state unavailable")
		}
		if *mode != "session-copy" {
			root, err := os.OpenRoot(*state)
			if err != nil {
				return errors.New("session state unavailable")
			}
			defer root.Close()
			return runClipboardSession(ctx, c, root, binding, *mode)
		}
		// Application integrations call this exact mediated write path. Its
		// preflight denial is separate from the reactive clipboard observer.
		*mode = "clipboard"
	}
	if *mode == "heartbeat" {
		return c.heartbeat(ctx)
	}
	if *state == "" {
		return errors.New("provide a dedicated private state directory")
	}
	if err := os.MkdirAll(*state, 0700); err != nil {
		return errors.New("state directory unavailable")
	}
	root, err := os.OpenRoot(*state)
	if err != nil {
		return errors.New("state directory unavailable")
	}
	defer root.Close()
	if *mode == "replay" {
		return replay(ctx, c, root)
	}
	if runtime.GOOS != "windows" {
		return errors.New("native operations require Windows; use heartbeat or replay only on this OS")
	}
	if err := c.heartbeat(ctx); err != nil {
		return err
	}
	if *mode == "watch" {
		return watch(ctx, c, root)
	}
	p, err := c.policy(ctx, *policyID)
	if err != nil {
		return err
	}
	if *mode == "sync" {
		return c.receipt(ctx, p)
	}
	if p.Channel != *mode || len(*op) < 1 || len(*op) > 128 || strings.ContainsAny(*op, "\r\n\x00") {
		return errors.New("matching channel policy and unique operation ID required")
	}
	if err := c.receipt(ctx, p); err != nil {
		return err
	}
	var raw []byte
	if *fixture != "" {
		if p.Mode != "block_sensitive" || !slices.Contains(p.Categories, "email") || endpointBuildVersion() == "" {
			return errors.New("a versioned test terminal and approved email protection policy are required")
		}
		raw = acceptanceSample(*fixture)
	} else {
		if !filepath.IsLocal(*source) {
			return errors.New("provide an explicit authorized root and relative source file")
		}
		in, err := os.OpenRoot(*from)
		if err != nil {
			return errors.New("source unavailable")
		}
		defer in.Close()
		f, err := in.Open(*source)
		if err != nil {
			return errors.New("source unavailable")
		}
		defer f.Close()
		stat, err := f.Stat()
		if err != nil || !stat.Mode().IsRegular() {
			return errors.New("source must be a bounded regular file")
		}
		raw, err = io.ReadAll(io.LimitReader(f, 1<<20+1))
		if err != nil || len(raw) > 1<<20 {
			return errors.New("source exceeds one MiB; operation not started")
		}
	}
	defer clear(raw)
	operationRef := c.ref("operation", *op)
	// O_EXCL intent survives crashes: an uncertain print/clipboard action is
	// never silently retried. Journal files contain metadata only.
	intent, err := root.OpenFile(operationRef+".intent", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("operation ID already attempted or journal unavailable; inspect its evidence before any new operation")
	}
	_, err = intent.WriteString("endpoint-intent-v1\n")
	if err == nil {
		err = intent.Sync()
	}
	closeErr := intent.Close()
	if err != nil || closeErr != nil {
		return errors.New("durable operation intent unavailable")
	}
	jobRef := ""
	audit := func(fact datasafety.Context) error {
		if *fixture != "" {
			fact.Endpoint.Fixture = *fixture
			fact.Endpoint.OSVersion = endpointBuildVersion()
		}
		fact.FileDigest = c.ref("content", string(raw))
		fact.ObjectRef = c.ref("target", *mode+"\x00"+*to+"\x00"+*destination+"\x00"+*printer+"\x00"+jobRef)
		if err := deliver(ctx, c, root, c.event(operationRef, fact)); err != nil {
			return err
		}
		if fact.Endpoint.Stage == "observed" {
			// Re-read the authorization after the synchronous audit. A revoked
			// policy or an unreachable controller may not start a new action.
			return c.confirmAction(ctx, p)
		}
		return nil
	}
	action := func(data []byte) error {
		if *fixture == "email" {
			return errors.New("protected fixture must not reach a native action")
		}
		switch *mode {
		case "usb":
			return endpointnative.CopyUSB(*to, *destination, data)
		case "print":
			var e error
			jobRef, e = endpointnative.PrintText(*printer, data)
			return e
		case "clipboard":
			return endpointnative.WriteClipboard(data)
		}
		return errors.New("unsupported endpoint operation")
	}
	format := sourceFileFormat(*source)
	if *fixture != "" {
		format = "txt"
	}
	fact, err := endpointguard.Run(c.guardPolicy(p), endpointguard.Identity{DeviceRef: c.device, SubjectRef: c.subject, OperationRef: operationRef}, format, raw, audit, action)
	if fact.Endpoint != nil {
		fmt.Printf("endpoint operation %s; stage %s; original content retained locally only\n", fact.Enforcement, fact.Endpoint.Stage)
	}
	return err
}

// Preserve the source format for every channel. A JSON file can carry sensitive
// scalars in Unicode escapes even when the submitted bytes contain no '@'.
func sourceFileFormat(source string) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(source)), ".")
}

// Derive the same references the previous controller used, including for
// native observation rules and queued events from an older agent.
func (c *endpointClient) projectEvent(event store.SecurityEventInput) (store.SecurityEventInput, error) {
	if event.DataContext == nil || event.DataContext.Kind != "endpoint" || event.DataContext.DeviceRef != c.device {
		return store.SecurityEventInput{}, errors.New("invalid source-bound endpoint event")
	}
	return store.ProjectExternalEvent(event, store.EventCredentialKey(c.token), "source", c.now())
}

func deliver(ctx context.Context, c *endpointClient, root *os.Root, event store.SecurityEventInput) error {
	event, err := c.projectEvent(event)
	if err != nil {
		return errors.New("invalid endpoint evidence")
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return errors.New("evidence encoding failed")
	}
	name := c.ref("outbox", event.EventID) + ".json"
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("evidence journal unavailable")
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.New("evidence journal write incomplete")
	}
	if err := c.request(ctx, "POST", "/api/v1/operations/security-events", event, nil); err != nil {
		return err
	}
	if root.Remove(name) != nil {
		return errors.New("event accepted; local evidence pending cleanup")
	}
	return nil
}
func replay(ctx context.Context, c *endpointClient, root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return errors.New("outbox unavailable")
	}
	defer dir.Close()
	delivered := 0
	for {
		entries, readErr := dir.ReadDir(256)
		if readErr != nil && readErr != io.EOF {
			return errors.New("outbox unavailable")
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			delivered++
			if delivered > 1000 {
				return errors.New("outbox batch limit reached; rerun replay for remaining entries")
			}
			f, err := root.Open(entry.Name())
			if err != nil {
				return errors.New("outbox entry unavailable")
			}
			raw, err := io.ReadAll(io.LimitReader(f, 16<<10+1))
			f.Close()
			var event store.SecurityEventInput
			if err != nil || len(raw) > 16<<10 || json.Unmarshal(raw, &event) != nil || entry.Name() != c.ref("outbox", event.EventID)+".json" {
				return errors.New("invalid source-bound outbox entry")
			}
			event, err = c.projectEvent(event)
			if err != nil {
				return errors.New("invalid source-bound outbox entry")
			}
			event.EndpointReplay = event.DataContext != nil && event.DataContext.Endpoint != nil
			if c.request(ctx, "POST", "/api/v1/operations/security-events", event, nil) != nil {
				return errors.New("outbox delivery pending")
			}
			if root.Remove(entry.Name()) != nil {
				return errors.New("accepted entry cleanup pending")
			}
		}
		if readErr == io.EOF {
			break
		}
	}

	return nil
}
func watch(ctx context.Context, c *endpointClient, root *os.Root) error {
	// Native sequence counters are local to one observer run. A fresh stream
	// identity prevents a restart or another printer queue from reusing an
	// already accepted event ID with a different timestamp or target.
	stream := rand.Text()
	watchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	heartbeats := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				if err := c.heartbeat(watchCtx); err != nil {
					heartbeats <- err
					cancel()
					return
				}
			}
		}
	}()
	err := endpointnative.Watch(watchCtx, func(o endpointnative.Observation) error {
		fact := datasafety.Context{Kind: "endpoint", Channel: o.Channel, Operation: "change", Enforcement: "observed", Capture: "partial", Categories: []string{}, DeviceRef: c.device, SubjectRef: c.subject}
		if o.Complete {
			classified, _, e := datasafety.InspectText(strings.NewReader(string(o.Text)))
			if e == nil {
				fact.Categories = classified.Categories
			}
		}
		if o.RawTarget != "" {
			fact.ObjectRef = c.ref("observed-object", o.RawTarget)
		}
		ref := c.observationRef(stream, o.Channel, o.Kind, o.Sequence, o.RawTarget)
		executor := map[string]string{"usb": "windows_usb_volume", "print": "windows_print_spool", "clipboard": "windows_clipboard_listener"}[o.Channel]
		fact.Endpoint = &datasafety.EndpointEvidence{Version: 1, Scope: "observation", Stage: "observed", Executor: executor, OperationRef: ref}
		if o.Kind == "observer_unavailable" {
			fact.Enforcement = "unknown"
			fact.Capture = "unknown"
		}
		event := c.event(ref, fact)
		event.Rule = "endpoint:" + o.Kind
		return deliver(watchCtx, c, root, event)
	})
	select {
	case e := <-heartbeats:
		return e
	default:
		return err
	}
}

func acceptanceSample(kind string) []byte {
	switch kind {
	case "email":
		return []byte("Scarlet test contact fixture@example.test\n")
	case "plain":
		return []byte("Scarlet endpoint acceptance sample\n")
	}
	return nil
}

// Compare every decision input, even if an incorrectly configured upstream
// reuses the same digest for two different policy bodies.
func (c *endpointClient) confirmAction(ctx context.Context, p activePolicy) error {
	fresh, e := c.policy(ctx, p.ID)
	if e != nil || fresh.Digest != p.Digest || fresh.Revision != p.Revision || fresh.Channel != p.Channel || fresh.Mode != p.Mode ||
		fresh.Executor != p.Executor || fresh.Scope != p.Scope || fresh.DeviceRef != p.DeviceRef || !slices.Equal(fresh.Categories, p.Categories) ||
		!fresh.ExpiresAt.Equal(p.ExpiresAt) || !fresh.ExpiresAt.After(c.now()) || p.ApprovedAt == nil || !fresh.ApprovedAt.Equal(*p.ApprovedAt) {
		return endpointguard.ErrPolicy
	}
	return nil
}
