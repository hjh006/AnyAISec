package aisecurity

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

type GatewayControllerOptions struct {
	// LocalAudit durably records the projected result before output can be
	// released. A failure must not discard an outstanding settlement.
	LocalAudit func(AuditRecord) error
	// ResultJournal is the base path of the process-exclusive replay journal.
	ResultJournal string
	NodeID        string // raw identity stays in this process; only the workspace HMAC is transmitted
	URL           string
	Token         string
	PrivacyKey    []byte
	WorkspaceSlug string
	Profile       BifrostProfile
	Profiles      []BifrostProfile
	Catalog       func(context.Context) (Config, error)
	AllowLoopback bool
}

type GatewayController struct {
	pending      *gatewayResultQueue
	resultSlots  chan struct{}
	options      GatewayControllerOptions
	client       *http.Client
	mu           sync.Mutex
	reservations map[string]gatewayReservation
	capabilities []string
}
type gatewayReservation struct {
	ID, Digest, WireDigest string
	Revision               int64
}

func NewGatewayController(o GatewayControllerOptions) (*GatewayController, error) {
	if o.NodeID != "" && !validID(o.NodeID) {
		return nil, errors.New("invalid controller node identifier")
	}
	if !validTarget(o.URL, o.AllowLoopback) || len(o.Token) < 32 || len(o.Token) > 512 || strings.ContainsAny(o.Token, "\r\n") || !validID(o.WorkspaceSlug) || o.Catalog == nil {
		return nil, errors.New("invalid fixed gateway controller")
	}
	if len(o.PrivacyKey) == 0 && o.AllowLoopback {
		o.PrivacyKey = make([]byte, 32)
		if _, err := rand.Read(o.PrivacyKey); err != nil {
			return nil, err
		}
	}
	if len(o.PrivacyKey) != 32 {
		return nil, errors.New("customer workspace privacy key required")
	}
	o.PrivacyKey = bytes.Clone(o.PrivacyKey)
	c := &GatewayController{options: o, client: &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DisableCompression: true, ResponseHeaderTimeout: 3 * time.Second, MaxResponseHeaderBytes: 16384}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, reservations: map[string]gatewayReservation{}}
	if o.ResultJournal != "" {
		scope := hash([]string{strings.TrimRight(o.URL, "/"), o.WorkspaceSlug})
		var err error
		c.pending, err = openGatewayResultQueue(o.ResultJournal + ".results-" + scope[:16])
		if err != nil {
			return nil, errors.New("private pending result directory unavailable")
		}
		c.resultSlots = make(chan struct{}, maxGatewayPendingResults)
		for range c.pending.size() {
			c.resultSlots <- struct{}{}
		}

	}
	return c, nil
}

func (c *GatewayController) request(ctx context.Context, operation string, raw []byte, nonce string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.options.URL, "/")+"/api/v1/internal/ai-gateway/"+operation, bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("invalid gateway controller origin")
	}
	request.Header.Set("Authorization", "Bearer "+c.options.Token)
	if c.options.NodeID != "" {
		request.Header.Set("X-Scarlet-Node-Ref", c.privateRef("node", c.options.NodeID))
	}
	if operation == "results" {
		request.Header.Set("X-Scarlet-Workspace", c.options.WorkspaceSlug)
		if proof, _ := ctx.Value(gatewayDenialKey{}).(string); proof != "" {
			request.Header.Set(GatewayDenialHeader, proof)
		}
	}
	if nonce != "" {
		request.Header.Set(receipt.GatewayNonceHeader, nonce)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Scarlet-Node-Protocol", "results-v1")
	return c.client.Do(request)
}

func (c *GatewayController) post(ctx context.Context, operation string, input, output any) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return errors.New("gateway controller request invalid")
	}
	response, err := c.request(ctx, operation, raw, "")
	if err != nil {
		return errors.New("gateway controller result unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 || response.Header.Get("Content-Encoding") != "" {
		return errors.New("gateway controller rejected request: HTTP " + strconv.Itoa(response.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil || len(body) > 2<<20 {
		return errors.New("gateway controller result incomplete")
	}
	if strictJSON(bytes.NewReader(body), output) != nil {
		return errors.New("gateway controller result invalid")
	}
	return nil
}

// Only result ingestion is idempotently retried. Model calls, authorization
// and task transitions never pass through this retry path.
func (c *GatewayController) postConfirmed(ctx context.Context, operation, ref string, input any) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return errors.New("invalid gateway report")
	}
	delay, err := c.confirmAttempt(ctx, operation, ref, raw)
	if err == nil || delay == 0 || operation != "results" {
		return err
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	_, err = c.confirmAttempt(ctx, operation, ref, raw)
	return err
}

func (c *GatewayController) confirmAttempt(ctx context.Context, operation, ref string, raw []byte) (time.Duration, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return 0, errors.New("gateway receipt challenge unavailable")
	}
	nonce := hex.EncodeToString(random[:])
	const retry = 150 * time.Millisecond
	resp, err := c.request(ctx, operation, raw, nonce)
	if err != nil {
		unavailable := errors.New("gateway controller unavailable")
		var networkError *net.OpError
		if errors.As(err, &networkError) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return retry, unavailable
		}
		return 0, unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		rejected := errors.New("gateway controller rejected report: HTTP " + strconv.Itoa(resp.StatusCode))
		switch resp.StatusCode {
		case http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusGatewayTimeout:
			delay, ok := receipt.RetryDelay(resp, retry, time.Duration(1<<63-1))
			if !ok {
				return 0, &deferredGatewayReport{error: rejected}
			}
			if delay > 2*time.Second {
				return 0, &deferredGatewayReport{error: rejected, delay: delay}
			}
			return delay, rejected
		case http.StatusBadRequest, http.StatusConflict, http.StatusGone, http.StatusUnprocessableEntity, http.StatusRequestEntityTooLarge:
			return 0, &deferredGatewayReport{error: rejected}
		}
		return 0, rejected
	}
	invalid := errors.New("invalid gateway controller acknowledgement")
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || resp.Header.Get("Content-Encoding") != "" ||
		len(resp.Header.Values(receipt.GatewayBindingHeader)) != 1 || resp.Header.Get(receipt.GatewayBindingHeader) != receipt.GatewayBinding(nonce, ref) {
		return 0, invalid
	}
	const limit = 1024
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return retry, errors.New("gateway acknowledgement interrupted")
	}
	if len(body) > limit {
		return 0, invalid
	}
	if operation == "results" {
		if receipt.ValidSource(body) {
			return 0, nil
		}
	} else {
		var ack map[string]bool
		if strictJSON(bytes.NewReader(body), &ack) == nil && len(ack) == 1 && ack["accepted"] {
			return 0, nil
		}
	}
	return 0, invalid
}

type gatewayResolved struct {
	SpearRequestKey string              `json:"spearRequestKey,omitempty"`
	RepairRevision  int64               `json:"repairRevision,omitempty"`
	RequireTask     bool                `json:"requireTask,omitempty"`
	CredentialID    int64               `json:"credentialId"`
	ConfigRevision  int64               `json:"configRevision"`
	ToolIDs         []string            `json:"toolIds"`
	ModelIDs        []string            `json:"modelIds,omitempty"`
	CatalogDigest   string              `json:"catalogDigest"`
	Fallbacks       map[string][]string `json:"fallbacks"`
	OpenModelIDs    []string            `json:"openModelIds"`
	Identity
}

func (c *GatewayController) resolve(ctx context.Context, hash string, modelDiscovery bool) (gatewayResolved, error) {
	var resolved gatewayResolved
	if !digest.MatchString(hash) {
		return resolved, errors.New("invalid credential digest")
	}
	err := c.post(ctx, "resolve", struct {
		WorkspaceSlug  string `json:"workspaceSlug"`
		TokenHash      string `json:"tokenHash"`
		ModelDiscovery bool   `json:"modelDiscovery,omitempty"`
	}{c.options.WorkspaceSlug, hash, modelDiscovery}, &resolved)
	if err != nil || resolved.CredentialID <= 0 || resolved.ConfigRevision <= 0 || !validID(resolved.ApplicationID) || !validID(resolved.PrincipalID) {
		return gatewayResolved{}, errors.New("gateway credential unknown or unavailable")
	}
	return resolved, nil
}

func (c *GatewayController) Authenticate(ctx context.Context, hash string) (Identity, error) {
	resolved, err := c.resolve(ctx, hash, false)
	if err != nil {
		return Identity{}, err
	}
	// ponytail: workspace-wide revision deliberately suppresses unrelated in-flight
	// calls too; per-resource revisions can narrow this when availability requires it.
	callID, _ := ctx.Value(gatewayCallIDKey{}).(string)
	c.mu.Lock()
	reservation, exists := c.reservations[callID]
	c.mu.Unlock()
	if live, ok := ctx.Value(gatewayLiveRevisionKey{}).(*int64); ok {
		c.mu.Lock()
		if *live == 0 {
			*live = resolved.ConfigRevision
		}
		changed := *live != resolved.ConfigRevision
		c.mu.Unlock()
		if changed {
			return Identity{}, errors.New("gateway governance scope changed")
		}
	}
	if exists && reservation.Revision != resolved.ConfigRevision {
		return Identity{}, errors.New("gateway governance scope changed")
	}
	if err := bindGatewayDefense(ctx, resolved); err != nil {
		return Identity{}, err
	}
	return resolved.Identity, nil
}

func (c *GatewayController) DiscoverTools(ctx context.Context, identity Identity, tokenHash, catalogDigest string) ([]string, error) {
	resolved, err := c.resolve(ctx, tokenHash, false)
	if err != nil || resolved.Identity != identity || resolved.CatalogDigest != catalogDigest || !ids(resolved.ToolIDs) {
		return nil, errors.New("gateway live tool scope unavailable")
	}
	if resolved.RequireTask {
		if task, _ := ctx.Value(gatewayTaskSelectionKey{}).(string); task == "" {
			return nil, errors.New("task required for discovery")
		}
	}
	return append([]string{}, resolved.ToolIDs...), nil
}

func (c *GatewayController) DiscoverModels(ctx context.Context, identity Identity, tokenHash, catalogDigest string) ([]string, error) {
	resolved, err := c.resolve(ctx, tokenHash, true)
	if err != nil || resolved.Identity != identity || resolved.CatalogDigest != catalogDigest || resolved.ModelIDs == nil || !ids(resolved.ModelIDs) {
		return nil, errors.New("gateway live model scope unavailable")
	}
	if resolved.RequireTask {
		if task, _ := ctx.Value(gatewayTaskSelectionKey{}).(string); task == "" {
			return nil, errGatewayModelListTaskRequired
		}
	}
	return resolved.ModelIDs, nil
}

func (c *GatewayController) Heartbeat(ctx context.Context, nodeID, status string, failures int) error {
	if c.options.NodeID != "" && nodeID != c.options.NodeID || !validID(nodeID) || status != "healthy" && status != "degraded" || failures < 0 || failures > 1000000 {
		return errors.New("invalid gateway heartbeat")
	}
	ref := c.privateRef("node", nodeID)
	return c.postConfirmed(ctx, "heartbeat", ref, struct {
		WorkspaceSlug string   `json:"workspaceSlug"`
		ID            string   `json:"id"`
		Status        string   `json:"status"`
		Failures      int      `json:"failures"`
		Capabilities  []string `json:"capabilities"`
		Version       string   `json:"version"`
	}{c.options.WorkspaceSlug, ref, status, failures, c.capabilities, "scarlet-gateway-v4"})
}

func (c *GatewayController) BeforeExecute(ctx context.Context, fact GatewayAuthorization) error {
	callID, _ := ctx.Value(gatewayCallIDKey{}).(string)
	if callID == "" {
		return errors.New("gateway call context missing")
	}
	// The exported SDK entry point can be used without the HTTP runtime.
	// Validate fields which cross the wire unchanged before reserving a slot.
	if !digest.MatchString(fact.TokenHash) || !digest.MatchString(fact.RequestDigest) ||
		fact.PreviousReservationID != "" && !ValidResultID(fact.PreviousReservationID) ||
		fact.MediaInspectionVersion != "" && fact.MediaInspectionVersion != MediaInspectionVersion ||
		fact.LeaseProtocolVersion != "" && fact.LeaseProtocolVersion != gatewaygovernance.TaskLeaseProtocolVersion ||
		fact.LeaseChainDigest != "" && !digest.MatchString(fact.LeaseChainDigest) ||
		fact.TaskStepDigest != "" && !digest.MatchString(fact.TaskStepDigest) {
		return errors.New("invalid gateway authorization references")
	}
	c.mu.Lock()
	full := len(c.reservations) >= 10000
	c.mu.Unlock()
	if full {
		return errors.New("gateway reservation reconciliation required")
	}
	// Reserve durable capacity before asking the platform to authorize execution.
	// Recovered files already occupy slots, even after a node restart.
	keepSlot := false
	if c.pending != nil {
		select {
		case c.resultSlots <- struct{}{}:
		default:
			return errors.New("gateway pending result capacity reached")
		}
		defer func() {
			if !keepSlot {
				<-c.resultSlots
			}
		}()
	}
	var grant struct {
		gatewaygovernance.TaskContext
		ApprovalID             string   `json:"approvalId,omitempty"`
		SourceDigests          []string `json:"sourceDigests,omitempty"`
		ProjectionBytes        int64    `json:"projectionBytes,omitempty"`
		MediaBytes             int64    `json:"mediaBytes,omitempty"`
		MediaDigests           []string `json:"mediaDigests,omitempty"`
		MediaInspectionVersion string   `json:"mediaInspectionVersion,omitempty"`
		Identity
		Region                string   `json:"region"`
		ResponseFormat        string   `json:"responseFormat"`
		RequestID             string   `json:"requestId"`
		RequestDigest         string   `json:"requestDigest"`
		CatalogDigest         string   `json:"catalogDigest"`
		Kind                  string   `json:"kind"`
		CredentialID          int64    `json:"credentialId"`
		ReservationID         string   `json:"reservationId"`
		ConfigRevision        int64    `json:"configRevision"`
		ModelID               string   `json:"modelId"`
		ProviderID            string   `json:"providerId"`
		Provider              string   `json:"provider"`
		UpstreamModel         string   `json:"upstreamModel"`
		EndpointRef           string   `json:"endpointRef"`
		SecretRef             string   `json:"secretRef"`
		MaxCostMicros         int64    `json:"maxCostMicros"`
		MaxTokens             int64    `json:"maxTokens"`
		Replayed              bool     `json:"replayed"`
		FallbackModelIDs      []string `json:"fallbackModelIds"`
		ParentRequestID       string   `json:"parentRequestId,omitempty"`
		RootModelID           string   `json:"rootModelId,omitempty"`
		PreviousReservationID string   `json:"previousReservationId,omitempty"`
		Attempt               int      `json:"attempt,omitempty"`
	}
	localDigest := fact.RequestDigest
	if fact.TaskID != "" && len(fact.SourceDigests) > 0 {
		cfg, err := c.options.Catalog(ctx)
		if err != nil || ConfigDigest(cfg) != fact.CatalogDigest {
			return errors.New("task source catalog changed")
		}
		fact.SourceDigests, err = taskSourcePins(cfg, fact.CatalogDigest, fact.SourceDigests)
		if err != nil {
			return err
		}
	} else {
		fact.SourceDigests = c.privatePins("source", fact.SourceDigests)
	}
	ref, _, err := c.selection(ctx, Request{
		ApplicationID: fact.ApplicationID, PrincipalID: fact.PrincipalID, Kind: fact.Kind,
		RequestID: fact.RequestID, ApprovalID: fact.ApprovalID, TaskID: fact.TaskID,
		ModelID: fact.ModelID, ToolID: fact.ToolID, Action: fact.Action, Target: fact.Target,
	}, fact.CatalogDigest, fact.RootModelID, fact.RequestDigest)
	if err != nil {
		return err
	}
	fact.TargetRef, fact.Target = ref, ""
	fact.RequestID = c.requestRef(fact.RequestID)
	fact.ParentRequestID = c.requestRef(fact.ParentRequestID)
	fact.RequestDigest = c.boundDigest(fact.RequestDigest, fact.ApprovalID)
	fact.TaskContext = c.privateTaskBinding(fact.TaskContext, fact.ApprovalID)
	fact.MediaDigests = c.privatePins("media", fact.MediaDigests)
	input := struct {
		WorkspaceSlug  string `json:"workspaceSlug"`
		RepairRevision int64  `json:"repairRevision,omitempty"`
		GatewayAuthorization
	}{c.options.WorkspaceSlug, defenseScope(ctx).repair, fact}
	if c.post(ctx, "authorize", input, &grant) != nil {
		return errors.New("gateway authorization unavailable")
	}
	// A repeated authorization must never attach an old reservation to this
	// attempt: its denial audit must not refund a possibly executed old call.
	if grant.Replayed {
		return errors.New("gateway authorization replayed")
	}
	if !ValidResultID(grant.ReservationID) || grant.RequestDigest != fact.RequestDigest || grant.ConfigRevision <= 0 {
		return errors.New("gateway reservation binding invalid")
	}
	if chain, ok := ctx.Value(gatewayFallbackKey{}).(*gatewayFallbackChain); ok {
		chain.PreviousReservationID = grant.ReservationID
	}
	c.mu.Lock()
	c.reservations[callID] = gatewayReservation{ID: grant.ReservationID, Digest: localDigest, WireDigest: fact.RequestDigest, Revision: grant.ConfigRevision}
	keepSlot = true
	c.mu.Unlock()
	if !slices.Equal(grant.SourceDigests, fact.SourceDigests) || grant.TaskContext != fact.TaskContext || grant.ApprovalID != fact.ApprovalID || grant.Identity != fact.Identity || grant.Kind != fact.Kind || grant.RequestID != fact.RequestID || grant.CatalogDigest != fact.CatalogDigest || grant.ModelID != fact.ModelID {
		return errors.New("gateway authorization scope mismatch")
	}
	if fact.Kind == "model" {
		catalog, err := c.options.Catalog(ctx)
		if err != nil || ConfigDigest(catalog) != fact.CatalogDigest {
			return errors.New("gateway catalog changed")
		}
		var model Model
		for _, v := range catalog.Models {
			if v.ID == fact.ModelID {
				model = v
			}
		}
		actual := model.UpstreamModel
		if actual == "" {
			actual = model.ID
		}
		p := c.options.Profile
		if len(c.options.Profiles) > 0 {
			p = BifrostProfile{}
			for _, profile := range c.options.Profiles {
				if profile.Provider == model.Provider && profile.Region == model.Region && profile.EndpointRef == grant.EndpointRef {
					p = profile
					break
				}
			}
		}
		if grant.ProviderID == "" || grant.Provider != model.Provider || grant.Provider != p.Provider || grant.Region != model.Region || grant.Region != p.Region || grant.UpstreamModel != actual || grant.ResponseFormat != model.ResponseFormat || grant.EndpointRef != p.EndpointRef || grant.SecretRef != "env:"+p.APIKeyEnv {
			return errors.New("gateway fixed provider scope mismatch")
		}
	}
	return nil
}

func (c *GatewayController) Audit(ctx context.Context, a AuditRecord) error {
	if c.options.LocalAudit != nil {
		if err := c.options.LocalAudit(a); err != nil {
			if a.Stage != "completed" {
				return err
			}
			// The caller withholds output when we return the local error.
			// Preserve actual execution/usage, including unknown outcomes.
			a.Execution.OutputReleased = false
			return errors.Join(err, c.reportAudit(ctx, a, true))
		}
	}
	return c.reportAudit(ctx, a, false)
}
func (c *GatewayController) reportAudit(ctx context.Context, a AuditRecord, reservedOnly bool) error {
	terminal := a.Stage == "completed" || a.Stage == "decision" && a.Decision.Outcome != "allow"
	if !terminal {
		return nil
	}
	callID, _ := ctx.Value(gatewayCallIDKey{}).(string)
	c.mu.Lock()
	reservation, ok := c.reservations[callID]
	c.mu.Unlock()
	// No execution receipt can be claimed for an unreserved call.
	if !ok && (reservedOnly || a.Execution.Attempted || a.Decision.Outcome == "allow") {
		return nil
	}
	result, err := ProjectResult(a)
	if err != nil {
		return err
	}
	report := ResultEnvelope{Version: 1, Result: result}
	if ok {
		if reservation.Digest != a.Decision.RequestDigest {
			return errors.New("gateway settlement binding mismatch")
		}
		report.ReservationID = reservation.ID
		report.Binding = reservation.WireDigest
	}
	// Persist the terminal projection and its remote reservation binding before
	// the network call. An acknowledgement can be lost after the receiver commits.
	if ok && c.pending != nil {
		if err := c.pending.put(report, callID); err != nil {
			return err
		}
		return c.deliverPendingResult(ctx, callID, report)
	}
	if !ok {
		ctx = withGatewayDenial(ctx, c.options.WorkspaceSlug, a, result)
	}
	if err := c.postConfirmed(ctx, "results", result.EventID, report); err != nil {
		return err
	}
	c.forgetConfirmedReservation(callID, report.ReservationID)
	return nil
}

type deferredGatewayReport struct {
	error
	delay time.Duration
}

func (c *GatewayController) forgetConfirmedReservation(callID, id string) {
	if callID == "" || id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reservations[callID].ID == id {
		delete(c.reservations, callID)
	}
}

func (c *GatewayController) deliverPendingResult(ctx context.Context, callID string, report ResultEnvelope) error {
	err := c.postConfirmed(ctx, "results", report.Result.EventID, report)
	var next time.Time
	if err != nil {
		next = time.Now().Add(time.Minute)
		var deferred *deferredGatewayReport
		if errors.As(err, &deferred) {
			if deferred.delay == 0 {
				next = time.Time{}
			} else {
				next = time.Now().Add(max(time.Minute, deferred.delay))
			}
		}
	}
	if saveErr := c.pending.finish(report.Result.EventID, err == nil, next); saveErr != nil {
		return saveErr
	}
	if err == nil {
		<-c.resultSlots
		c.forgetConfirmedReservation(callID, report.ReservationID)
	}
	return err
}

// RecoverPendingResults replays at most one bounded batch of terminal receipts.
// No provider, authorization, task transition or tool is called in this path.
func (c *GatewayController) RecoverPendingResults(ctx context.Context) (int, error) {
	if c.pending == nil {
		return 0, nil
	}
	confirmed := 0
	var firstErr error
	for range 16 {
		if err := ctx.Err(); err != nil {
			return confirmed, err
		}
		event, call, ok := c.pending.next(time.Now())
		if !ok {
			break
		}
		report, err := c.pending.read(event)
		if err != nil {
			if saveErr := c.pending.finish(event, false, time.Time{}); saveErr != nil {
				return confirmed, saveErr
			}
		} else {
			err = c.deliverPendingResult(ctx, call, report)
		}
		if err == nil {
			confirmed++
		} else if firstErr == nil {
			firstErr = err
		}
	}
	return confirmed, firstErr
}

func (c *GatewayController) Close() error {
	c.client.CloseIdleConnections()
	if c.pending != nil {
		return c.pending.close()
	}
	return nil
}

func (c *GatewayController) FallbackModels(ctx context.Context, rootModel string) ([]string, error) {
	token, _ := ctx.Value(gatewayCredentialHashKey{}).(string)
	resolved, err := c.resolve(ctx, token, false)
	if err != nil {
		return nil, err
	}
	if open, ok := ctx.Value(gatewayOpenModelsKey{}).(map[string]bool); ok {
		for _, id := range resolved.OpenModelIDs {
			open[id] = true
		}
	}
	return append([]string(nil), resolved.Fallbacks[rootModel]...), nil
}
func (c *GatewayController) SetCapabilities(media, sources bool) {
	c.capabilities = []string{"streaming_strict_hold", "governed_fallback", "task_scope_and_kill"}
	if sources {
		c.capabilities = append(c.capabilities, "source_document_binding")
	}
	if media {
		c.capabilities = append(c.capabilities, "multimodal_projection")
	}
}
