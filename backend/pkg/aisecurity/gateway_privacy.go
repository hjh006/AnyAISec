package aisecurity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

// A stable workspace key stays on customer nodes. All nodes in the workspace
// must share it to preserve cross-node replay and fallback bindings.
func (c *GatewayController) privateRef(domain, value string) string {
	if value == "" {
		return ""
	}
	mac := hmac.New(sha256.New, c.options.PrivacyKey)
	for _, part := range []string{"scarlet-workspace-ref-v1", c.options.WorkspaceSlug, domain} {
		mac.Write([]byte(part))
		mac.Write([]byte{0})
	}
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func opaqueNonce(value string) bool {
	if len(value) != 32 {
		return false
	}
	for _, ch := range value {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func (c *GatewayController) requestRef(value string) string {
	if opaqueNonce(value) {
		return value
	}
	return c.privateRef("request", value)
}

func (c *GatewayController) boundDigest(value, approvalID string) string {
	// Approval is a commitment to a particular, expiring, random-nonce request.
	if approvalID != "" {
		return value
	}
	return c.privateRef("request-digest", value)
}

func (c *GatewayController) privateTaskBinding(b gatewaygovernance.TaskContext, approvalID string) gatewaygovernance.TaskContext {
	b.TaskStepID = c.requestRef(b.TaskStepID)
	b.TaskStepDigest = c.boundDigest(b.TaskStepDigest, approvalID)
	return b
}

func (c *GatewayController) privatePins(domain string, values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = c.privateRef(domain, v)
	}
	return out
}

// Task checks run before content inspection. Resolve all caller-selected labels
// against the trusted local catalog before even checking a prospective grant.
func (c *GatewayController) selection(ctx context.Context, r Request, catalogDigest, rootModelID, approvalDigest string) (int, []int, error) {
	cfg, err := c.options.Catalog(ctx)
	invalid := errors.New("unknown gateway scope")
	if err != nil || ConfigDigest(cfg) != catalogDigest || r.TaskID != "" && !opaqueNonce(r.TaskID) {
		return 0, nil, invalid
	}
	if !slices.ContainsFunc(cfg.Applications, func(a Application) bool { return a.ID == r.ApplicationID }) ||
		!slices.ContainsFunc(cfg.Principals, func(p Principal) bool { return p.ID == r.PrincipalID }) ||
		rootModelID != "" && (r.Kind != "model" || !slices.ContainsFunc(cfg.Models, func(m Model) bool { return m.ID == rootModelID })) {
		return 0, nil, invalid
	}
	if r.ApprovalID != "" {
		n, e := strconv.ParseInt(r.ApprovalID, 10, 64)
		if r.Kind != "tool" || e != nil || n < 1 || strconv.FormatInt(n, 10) != r.ApprovalID || !opaqueNonce(r.RequestID) {
			return 0, nil, invalid
		}
		// An approval selection forwards the exact nonce and commitment.
		// Verify both locally before submitting them for live revalidation.
		if !slices.ContainsFunc(cfg.Approvals, func(a Approval) bool {
			return a.ID == r.ApprovalID && !a.Revoked && a.CatalogDigest == catalogDigest &&
				a.RequestDigest == approvalDigest && a.ApplicationID == r.ApplicationID &&
				a.PrincipalID == r.PrincipalID && a.ToolID == r.ToolID && a.Action == r.Action && a.Target == r.Target
		}) {
			return 0, nil, invalid
		}
	}
	target := 0
	switch r.Kind {
	case "model":
		if !slices.ContainsFunc(cfg.Models, func(m Model) bool { return m.ID == r.ModelID }) || r.ToolID != "" || r.Action != "" || r.Target != "" {
			return 0, nil, invalid
		}
	case "tool":
		for _, t := range cfg.Tools {
			if t.ID == r.ToolID && slices.Contains(t.Actions, r.Action) {
				target = slices.Index(t.Targets, r.Target) + 1
				break
			}
		}
		if target == 0 || r.ModelID != "" {
			return 0, nil, invalid
		}
	case "rag", "discovery":
		if r.ModelID != "" || r.ToolID != "" || r.Target != "" || r.Action != "" {
			return 0, nil, invalid
		}
	default:
		return 0, nil, invalid
	}
	if len(r.DocumentIDs) > 64 {
		return 0, nil, invalid
	}
	var refs []int
	for _, id := range r.DocumentIDs {
		i := slices.IndexFunc(cfg.Documents, func(d Document) bool { return d.ID == id })
		if i < 0 || slices.Contains(refs, i+1) || r.TaskID != "" && !digest.MatchString(cfg.Documents[i].IntegrityDigest) {
			return 0, nil, invalid
		}
		refs = append(refs, i+1)
	}
	return target, refs, nil
}

// Content-bearing internal connections resolve once and dial the checked IP.
// TLS still authenticates the configured hostname; HTTP redirects are disabled.
func dialCustomerNetwork(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errors.New("invalid customer endpoint")
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, errors.New("customer endpoint unavailable")
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsPrivate() && !ip.IsLoopback() {
			continue
		}
		conn, e := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if e == nil {
			return conn, nil
		}
	}
	return nil, errors.New("customer-network endpoint required")
}

// Only an approved, pinned private IP is treated as customer-local. DNS
// names go through the stricter external policy, including on fallback.
func (p BifrostProfile) customerLocal() bool {
	u, err := url.Parse(p.BaseURL)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && (ip.IsLoopback() || p.PrivateEndpointApproved && ip.IsPrivate())
}

type gatewayDataClassKey struct{}

func externalTextAllowed(ctx context.Context, approved []string, body []byte, model Model, r Request, d Decision, now time.Time) bool {
	class, _ := ctx.Value(gatewayDataClassKey{}).(string)
	if !slices.Contains(approved, class) || class != "public" && class != "redacted" || class == "redacted" && r.redactedModelInput == "" {
		return false
	}
	if !currentDataHandling(model.Handling, now) || model.Handling.RetentionHours != 0 || model.Handling.TrainingUse != "prohibited" ||
		len(r.DocumentIDs) > 0 || len(r.sourceEvidence) > 0 || len(r.mediaDigests) > 0 {
		return false
	}
	for _, category := range d.Categories {
		if !slices.Contains(model.RedactTextCategories, category) {
			return false
		}
	}
	_, media, texts, err := parseModelPayload(string(body), model)
	if err != nil || len(media) > 0 {
		return false
	}
	profile := InspectionPolicy{Version: InspectionVersion, BuiltinPacks: []string{"credential-v1", "cn-business-v1"}}
	var originals []string
	for i, value := range texts {
		if r.redactedModelInput != "" && strings.HasPrefix(strings.TrimSpace(value), "[REDACTED ") {
			// A leading node-generated marker resembles the start of a JSON
			// array to the inspector. Verify its origin before omitting the
			// fixed marker from inspection. The provider still gets the mask.
			if originals == nil {
				originalWire, err := modelRequestBody(r.Input, model)
				if err != nil {
					return false
				}
				_, _, originals, err = parseModelPayload(string(originalWire), model)
				if err != nil || len(originals) != len(texts) {
					return false
				}
			}
			if strings.Contains(originals[i], "[REDACTED ") || maskModelText(originals[i], model.RedactTextCategories) != value {
				return false
			}
			for _, category := range model.RedactTextCategories {
				value = strings.ReplaceAll(value, redactionMarker(category), " ")
			}
		}
		categories, code := inspect(value, len(body), nil, &profile)
		if code != "" || len(categories) > 0 {
			return false
		}
	}
	return true
}

// CatalogTaskSource binds a source observation to its approved catalog
// revision. The returned reference contains no fingerprint of customer data.
func CatalogTaskSource(d Document, catalogDigest string) (SourceEvidence, bool) {
	if !d.Enabled || !digest.MatchString(d.IntegrityDigest) {
		return SourceEvidence{}, false
	}
	return SourceEvidence{DocumentID: d.ID, Version: d.Version, ACLVersion: d.ACLVersion,
		ContentDigest: hash([]string{"scarlet-task-source-reference-v1", catalogDigest, d.ID})}, true
}

func taskSourcePins(cfg Config, catalogDigest string, localPins []string) ([]string, error) {
	wire := make([]string, 0, len(localPins))
	for _, d := range cfg.Documents {
		ref, ok := CatalogTaskSource(d, catalogDigest)
		if !ok {
			continue
		}
		actual := ref
		actual.ContentDigest = d.IntegrityDigest
		if slices.Contains(localPins, sourceEvidenceDigest(actual)) {
			wire = append(wire, sourceEvidenceDigest(ref))
		}
	}
	if len(wire) != len(localPins) {
		return nil, errors.New("unverified task source")
	}
	slices.Sort(wire)
	return wire, nil
}

func (c *GatewayController) localTaskSources(ctx context.Context, g *gatewaygovernance.TaskGrant, catalogDigest string) error {
	if len(g.Sources) == 0 {
		return nil
	}
	cfg, err := c.options.Catalog(ctx)
	if err != nil || ConfigDigest(cfg) != catalogDigest {
		return errors.New("task source catalog changed")
	}
	for i, src := range g.Sources {
		matched := false
		for _, d := range cfg.Documents {
			ref, ok := CatalogTaskSource(d, catalogDigest)
			if ok && ref == src {
				g.Sources[i].ContentDigest = d.IntegrityDigest
				matched = true
				break
			}
		}
		if !matched {
			return errors.New("unknown task source reference")
		}
	}
	return nil
}
