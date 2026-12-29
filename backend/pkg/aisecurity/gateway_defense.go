package aisecurity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
)

const GatewayDenialHeader = "X-Scarlet-Denial"

type gatewayDefenseKey struct{}
type gatewayDenialKey struct{}
type gatewayDefenseState struct {
	bound atomic.Pointer[gatewayDefenseScope]
}
type gatewayDefenseScope struct {
	requestKey                   string
	credential, revision, repair int64
	catalog                      string
}

func withGatewayDefense(ctx context.Context) context.Context {
	return context.WithValue(ctx, gatewayDefenseKey{}, new(gatewayDefenseState))
}
func bindGatewayDefense(ctx context.Context, r gatewayResolved) error {
	s, _ := ctx.Value(gatewayDefenseKey{}).(*gatewayDefenseState)
	if s == nil {
		return nil
	}
	current := gatewayDefenseScope{r.SpearRequestKey, r.CredentialID, r.ConfigRevision, r.RepairRevision, r.CatalogDigest}
	if !s.bound.CompareAndSwap(nil, &current) && *s.bound.Load() != current {
		return errors.New("gateway defense scope changed")
	}
	return nil
}

func defenseScope(ctx context.Context) gatewayDefenseScope {
	s, _ := ctx.Value(gatewayDefenseKey{}).(*gatewayDefenseState)
	if s != nil {
		if v := s.bound.Load(); v != nil {
			return *v
		}
	}
	return gatewayDefenseScope{}
}

// Denials before reservation have no admission record. Bind the narrow result
// to the identity already resolved for this call, without exporting the bearer,
// its hash, the catalog digest or any content. This proof still requires the
// authenticated gateway service. It is never accepted on an observer endpoint.
func GatewayDenialProof(hash, workspace, catalog string, id, revision int64, r Result) string {
	return gatewayDenialProof(hash, workspace, catalog, id, revision, r, "")
}

// GatewayDenialRequestProof binds a denial to a stable opaque request reference.
// Different gateway nodes receiving the same credential and request ID produce
// the same reference, even when the receipt ID and observation time change.
func GatewayDenialRequestProof(hash, workspace, catalog string, id, revision int64, r Result, requestID string) string {
	if !validID(requestID) || len(requestID) < 16 || r.Stage != "decision" {
		return ""
	}
	payload, _ := json.Marshal([]any{"scarlet/denial/request/v2", workspace, id, requestID})
	mac := hmac.New(sha256.New, []byte(hash))
	mac.Write(payload)
	return gatewayDenialProof(hash, workspace, catalog, id, revision, r, hex.EncodeToString(mac.Sum(nil)))
}

// A dedicated binding receives a per-revision pseudonymization key from the
// trusted control plane. Rotation must not turn a retry into a new vote.
func GatewayBindingDenialProof(hash, workspace, catalog string, id, revision int64, r Result, requestID, key string) string {
	if !digest.MatchString(key) || !validID(requestID) || len(requestID) < 16 || r.Stage != "decision" {
		return ""
	}
	payload, _ := json.Marshal([]any{"scarlet/denial/request/v3", workspace, requestID})
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(payload)
	return gatewayDenialProof(hash, workspace, catalog, id, revision, r, "b"+hex.EncodeToString(mac.Sum(nil)))
}

func gatewayDenialProof(hash, workspace, catalog string, id, revision int64, r Result, ref string) string {
	if id <= 0 || revision <= 0 || !digest.MatchString(hash) || !digest.MatchString(catalog) || !r.GatewayKind() || r.Decision != "deny" || r.Execution.Attempted {
		return ""
	}
	prefix := strconv.FormatInt(id, 10) + "." + strconv.FormatInt(revision, 10)
	version := "scarlet/denial/v1"
	if ref != "" {
		version = "scarlet/denial/v2"
		if len(ref) == 65 {
			version = "scarlet/denial/v3"
		}
		prefix += "." + ref
	}
	payload, _ := json.Marshal([]any{version, workspace, catalog, prefix, r})
	mac := hmac.New(sha256.New, []byte(hash))
	mac.Write(payload)
	return prefix + "." + hex.EncodeToString(mac.Sum(nil))
}

func GatewayDenialIdentity(proof string) (id, revision int64, ok bool) {
	if len(proof) > 171 {
		return
	}
	parts := strings.Split(proof, ".")
	if (len(parts) != 3 && len(parts) != 4) || !(digest.MatchString(parts[2]) || len(parts) == 4 && len(parts[2]) == 65 && parts[2][0] == 'b' && digest.MatchString(parts[2][1:])) || (len(parts) == 4 && !digest.MatchString(parts[3])) {
		return
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	revision, err = strconv.ParseInt(parts[1], 10, 64)
	return id, revision, err == nil && id > 0 && revision > 0
}

// VerifyGatewayDenial accepts legacy signatures for AIDR only. Only a v2 or v3
// signature authenticates a request reference for automatic isolation.
func VerifyGatewayDenial(hash, workspace, catalog, proof string, r Result) (string, bool) {
	id, rev, ok := GatewayDenialIdentity(proof)
	if !ok {
		return "", false
	}
	var ref string
	if parts := strings.Split(proof, "."); len(parts) == 4 {
		if r.Stage != "decision" {
			return "", false
		}
		ref = parts[2]
	}
	expected := gatewayDenialProof(hash, workspace, catalog, id, rev, r, ref)
	if expected == "" || !hmac.Equal([]byte(expected), []byte(proof)) {
		return "", false
	}
	return ref, true
}

func withGatewayDenial(ctx context.Context, slug string, a AuditRecord, r Result) context.Context {
	b := defenseScope(ctx)
	if b.catalog != "" && b.catalog == a.Decision.CatalogDigest {
		hash, _ := ctx.Value(gatewayCredentialHashKey{}).(string)
		proof := GatewayDenialRequestProof(hash, slug, b.catalog, b.credential, b.revision, r, a.RequestID)
		if b.requestKey != "" {
			proof = GatewayBindingDenialProof(hash, slug, b.catalog, b.credential, b.revision, r, a.RequestID, b.requestKey)
		}
		if proof == "" {
			proof = GatewayDenialProof(hash, slug, b.catalog, b.credential, b.revision, r)
		}
		if proof != "" {
			return context.WithValue(ctx, gatewayDenialKey{}, proof)
		}
	}
	return ctx
}

// An additional, explicitly scoped text pass. It runs on the already approved
// and assembled request (including selected RAG text) after external route
// restrictions. It cannot grant route access or change an original denial.
func repairModelInput(body []byte, model Model) ([]byte, bool, error) {
	if model.ResponseFormat != "openai_chat" {
		return nil, false, errors.New("unsupported text repair format")
	}
	model.RedactTextCategories = redactableCategories
	masked, err := maskedModelInput(string(body), model)
	if err != nil {
		return nil, false, err
	}
	if masked != "" {
		body = []byte(masked)
	}
	_, _, texts, err := parseModelPayload(string(body), model)
	if err != nil || !repairChecked(texts) {
		return nil, false, errors.New("input repair unverified")
	}
	return body, masked != "", nil
}
func repairChecked(texts []string) bool {
	for _, v := range embeddedTextCategories(texts) {
		for _, c := range redactableCategories {
			if c == v {
				return false
			}
		}
	}
	return true
}

func repairModelOutput(body []byte, model Model) ([]byte, bool, error) {
	if model.ResponseFormat != "openai_chat" {
		return nil, false, errors.New("unsupported text repair format")
	}
	model.RedactTextCategories = redactableCategories
	masked, changed, err := maskedModelOutput(body, model)
	var result struct {
		Output string `json:"output"`
	}
	if err != nil || json.Unmarshal(masked, &result) != nil || !repairChecked([]string{result.Output}) {
		return nil, false, errors.New("output repair unverified")
	}
	return masked, changed, nil
}
