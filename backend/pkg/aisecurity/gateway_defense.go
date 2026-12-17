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
	current := gatewayDefenseScope{r.CredentialID, r.ConfigRevision, r.RepairRevision, r.CatalogDigest}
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
	if id <= 0 || revision <= 0 || !digest.MatchString(hash) || !digest.MatchString(catalog) || !r.GatewayKind() || r.Decision != "deny" || r.Execution.Attempted {
		return ""
	}
	prefix := strconv.FormatInt(id, 10) + "." + strconv.FormatInt(revision, 10)
	payload, _ := json.Marshal([]any{"scarlet/denial/v1", workspace, catalog, prefix, r})
	mac := hmac.New(sha256.New, []byte(hash))
	mac.Write(payload)
	return prefix + "." + hex.EncodeToString(mac.Sum(nil))
}

func GatewayDenialIdentity(proof string) (id, revision int64, ok bool) {
	if len(proof) > 105 {
		return
	}
	parts := strings.Split(proof, ".")
	if len(parts) != 3 || !digest.MatchString(parts[2]) {
		return
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	revision, err = strconv.ParseInt(parts[1], 10, 64)
	return id, revision, err == nil && id > 0 && revision > 0
}

func withGatewayDenial(ctx context.Context, slug string, a AuditRecord, r Result) context.Context {
	b := defenseScope(ctx)
	if b.catalog != "" && b.catalog == a.Decision.CatalogDigest {
		hash, _ := ctx.Value(gatewayCredentialHashKey{}).(string)
		if proof := GatewayDenialProof(hash, slug, b.catalog, b.credential, b.revision, r); proof != "" {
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
