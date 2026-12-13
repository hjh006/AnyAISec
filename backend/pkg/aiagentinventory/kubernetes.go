// Package aiagentinventory projects only explicit Agent inventory metadata.
package aiagentinventory

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/hjh006/scarlet-plume/backend/internal/telemetryref"
)

const LegacyKubernetesPath = "/api/v1/ai-security/agent-inventory/kubernetes"
const KubernetesPath = LegacyKubernetesPath + "/results"
const KubernetesTokenPrefix = "spaik_"
const MaxDeploymentListBytes = 16 << 20

var namespacePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var scopePattern = regexp.MustCompile(`^ns-[0-9a-f]{40}$`)
var assetPattern = regexp.MustCompile(`^agent-[0-9a-f]{40}$`)
var referencePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,79}$`)

type Asset struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Platform      string `json:"platform"`
	Environment   string `json:"environment"`
	Owner         string `json:"owner,omitempty"`
	ApplicationID string `json:"applicationId,omitempty"`
}

type KubernetesObservation struct {
	Namespace       string    `json:"namespace"`
	ObservedAt      time.Time `json:"observedAt"`
	DeploymentCount int       `json:"deploymentCount"`
	Assets          []Asset   `json:"assets"`
}

func ValidApplicationIDs(ids []string) bool {
	if len(ids) > 100 {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !referencePattern.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func ValidNamespace(namespace string) bool { return namespacePattern.MatchString(namespace) }

const ResultReceiptHeader = "X-Scarlet-Inventory-Receipt"

// ResultReceipt binds a successful acknowledgement to this projected snapshot.
func ResultReceipt(result KubernetesObservation) (string, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return "", errors.New("invalid inventory result")
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// NamespaceRef binds registration and collection without revealing the cluster namespace.
func NamespaceRef(key []byte, namespace string) (string, error) {
	if len(key) != 32 || !ValidNamespace(namespace) {
		return "", errors.New("a valid local namespace and a 32-byte inventory privacy key are required")
	}
	return "ns-" + telemetryref.Alias(key, "inventory-namespace-v1", namespace, 20), nil
}

func ValidNamespaceRef(ref string) bool { return scopePattern.MatchString(ref) }

func ValidToken(token string) bool {
	encoded, ok := strings.CutPrefix(token, KubernetesTokenPrefix)
	if !ok || len(encoded) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	return err == nil && len(b) == 32
}

func environmentClass(value string) string {
	switch strings.ToLower(value) {
	case "prod", "production":
		return "production"
	case "stage", "staging":
		return "staging"
	case "dev", "development":
		return "development"
	case "test", "testing":
		return "test"
	default:
		return "other"
	}
}

// ValidKubernetesObservation also applies at ingestion, independently from the
// operator-side collector.
func ValidKubernetesObservation(observed KubernetesObservation) bool {
	if !ValidNamespaceRef(observed.Namespace) || observed.ObservedAt.IsZero() || observed.Assets == nil ||
		len(observed.Assets) > 100 || observed.DeploymentCount < len(observed.Assets) || observed.DeploymentCount > 1000 {
		return false
	}
	ids := make(map[string]bool, len(observed.Assets))
	for _, asset := range observed.Assets {
		if !assetPattern.MatchString(asset.ID) || asset.Name != asset.ID || asset.Platform != "kubernetes" ||
			asset.Environment != environmentClass(asset.Environment) || asset.ApplicationID != "" && !referencePattern.MatchString(asset.ApplicationID) ||
			asset.Owner != "" && asset.Owner != "configured" || ids[asset.ID] {
			return false
		}
		ids[asset.ID] = true
	}
	return true
}

func ReadDeployments(in io.Reader, namespace string, observedAt time.Time, key []byte, catalogAppIDs []string) (KubernetesObservation, error) {
	scope, err := NamespaceRef(key, namespace)
	if err != nil {
		return KubernetesObservation{}, err
	}
	var list struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Continue string `json:"continue"`
		} `json:"metadata"`
		Items []struct {
			APIVersion string `json:"apiVersion"`
			Kind       string `json:"kind"`
			Metadata   struct {
				UID         string            `json:"uid"`
				Name        string            `json:"name"`
				Namespace   string            `json:"namespace"`
				Labels      map[string]string `json:"labels"`
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
		} `json:"items"`
	}
	data, err := io.ReadAll(io.LimitReader(in, MaxDeploymentListBytes+1))
	if err != nil || len(data) > MaxDeploymentListBytes {
		return KubernetesObservation{}, errors.New("deployment list missing or exceeds 16 MiB")
	}
	if !utf8.Valid(data) || !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(data))) || json.Unmarshal(data, &list) != nil {
		return KubernetesObservation{}, errors.New("invalid deployment list JSON")
	}
	nativeList := list.APIVersion == "apps/v1" && list.Kind == "DeploymentList"
	if list.Items == nil || !nativeList && (list.APIVersion != "v1" || list.Kind != "List") ||
		list.Metadata.Continue != "" || len(list.Items) > 1000 || !ValidNamespace(namespace) {
		return KubernetesObservation{}, errors.New("expected a complete deployment list for one namespace, at most 1000 items")
	}
	out := KubernetesObservation{Namespace: scope, ObservedAt: observedAt, DeploymentCount: len(list.Items), Assets: []Asset{}}
	for _, item := range list.Items {
		m := item.Metadata
		kind := item.Kind == "Deployment" && item.APIVersion == "apps/v1"
		if m.Namespace != namespace || !kind && !(nativeList && item.Kind == "" && item.APIVersion == "") || m.UID == "" || m.Name == "" {
			return KubernetesObservation{}, errors.New("deployment list contains a different namespace or resource type")
		}
		if m.Labels["scarletplume.io/ai-agent"] == "true" {
			if m.Annotations["scarletplume.io/environment"] == "" {
				return KubernetesObservation{}, errors.New("missing deployment environment")
			}
			id := "agent-" + telemetryref.Alias(key, "inventory-deployment-v1:"+scope, m.UID, 20)
			asset := Asset{ID: id, Name: id, Platform: "kubernetes", Environment: environmentClass(m.Annotations["scarletplume.io/environment"])}
			if m.Annotations["scarletplume.io/owner"] != "" {
				asset.Owner = "configured"
			}
			// Only IDs explicitly provisioned by the operator may leave the cluster.
			if app := m.Annotations["scarletplume.io/application-id"]; app != "" && slices.Contains(catalogAppIDs, app) {
				asset.ApplicationID = app
			}
			out.Assets = append(out.Assets, asset)
		}
	}
	if !ValidKubernetesObservation(out) {
		return KubernetesObservation{}, errors.New("invalid or excessive opt-in Agent labels or annotations")
	}
	return out, nil
}
