package aiagentinventory

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/telemetryref"
)

// The slash distinguishes projected results from every legacy manual source ID.
var manualSourcePattern = regexp.MustCompile(`^manual/[0-9a-f]{40}$`)

type ManualManifest struct {
	SourceID   string    `json:"sourceId"`
	ObservedAt time.Time `json:"observedAt"`
	Assets     []Asset   `json:"assets"`
}

func ValidManualSourceRef(id string) bool { return manualSourcePattern.MatchString(id) }

func platformClass(value string) string {
	switch value = strings.ToLower(value); value {
	case "dify", "coze", "kubernetes", "langchain", "langgraph", "crewai", "autogen":
		return value
	default:
		return "other"
	}
}

func ValidManualResult(source string, observedAt time.Time, assets []Asset) bool {
	if !ValidManualSourceRef(source) || observedAt.IsZero() || assets == nil || len(assets) > 100 {
		return false
	}
	seen := make(map[string]bool, len(assets))
	for _, a := range assets {
		if !assetPattern.MatchString(a.ID) || a.Name != a.ID || seen[a.ID] || a.Platform != platformClass(a.Platform) ||
			a.Environment != environmentClass(a.Environment) || a.Owner != "" && a.Owner != "configured" ||
			a.ApplicationID != "" && !referencePattern.MatchString(a.ApplicationID) {
			return false
		}
		seen[a.ID] = true
	}
	return true
}

// ProjectManualInventory runs beside the original inventory and never transmits it.
func ProjectManualInventory(in io.Reader, key []byte, apps []string) (ManualManifest, error) {
	const maxBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(in, maxBytes+1))
	if err != nil || len(data) > maxBytes || len(key) != 32 {
		return ManualManifest{}, errors.New("manual inventory requires a 32-byte privacy key and at most 1 MiB of input")
	}
	var input ManualManifest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || strings.TrimSpace(input.SourceID) == "" ||
		input.Assets == nil || len(input.Assets) > 100 {
		return ManualManifest{}, errors.New("invalid manual inventory manifest")
	}
	// Fail on accidental double projection so retrying the same input keeps its identity.
	if ValidManualSourceRef(input.SourceID) {
		return ManualManifest{}, errors.New("inventory is already projected")
	}
	result := ManualManifest{
		SourceID:   "manual/" + telemetryref.Alias(key, "inventory-manual-source-v1", input.SourceID, 20),
		ObservedAt: input.ObservedAt.UTC(), Assets: make([]Asset, 0, len(input.Assets)),
	}
	for _, a := range input.Assets {
		if strings.TrimSpace(a.ID) == "" {
			return ManualManifest{}, errors.New("manual inventory requires a stable ID for every asset")
		}
		id := "agent-" + telemetryref.Alias(key, "inventory-manual-asset-v1:"+result.SourceID, a.ID, 20)
		projected := Asset{ID: id, Name: id, Platform: platformClass(a.Platform), Environment: environmentClass(a.Environment)}
		if a.Owner != "" {
			projected.Owner = "configured"
		}
		if a.ApplicationID != "" && slices.Contains(apps, a.ApplicationID) {
			projected.ApplicationID = a.ApplicationID
		}
		result.Assets = append(result.Assets, projected)
	}
	if !ValidManualResult(result.SourceID, result.ObservedAt, result.Assets) {
		return ManualManifest{}, errors.New("invalid, duplicate, or excessive inventory assets")
	}
	return result, nil
}
