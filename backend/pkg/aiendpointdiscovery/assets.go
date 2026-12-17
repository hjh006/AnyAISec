package aiendpointdiscovery

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
)

const (
	MaxAgents      = 128
	MaxModels      = 128
	MaxReportBytes = 128 << 10
)

// Assets is absent on older clients and on devices without expanded consent.
// An empty inventory is meaningful only in conjunction with source coverage.
type Assets struct {
	Scans  []AssetScan `json:"scans"`
	Agents []Agent     `json:"agents"`
	Models []Model     `json:"models"`
}

type AssetScan struct {
	Source string `json:"source"`
	Status string `json:"status"`
}

type Agent struct {
	ID     string `json:"id"`
	Source string `json:"source"`
}

type Model struct {
	Ref          string `json:"ref"`
	Source       string `json:"source"`
	Family       string `json:"family"`
	Variant      string `json:"variant,omitempty"`
	Kind         string `json:"kind"`
	Format       string `json:"format"`
	Parameters   string `json:"parameters"`
	Quantization string `json:"quantization"`
	Provider     string `json:"provider,omitempty"`
	Agent        string `json:"agent,omitempty"`
	// Kept out of JSON even when the caller directly marshals a local report.
	localDigest string
}

var modelRefPattern = regexp.MustCompile(`^model-[0-9a-f]{32}$`)

func (m *Model) identify(localID string) {
	sum := sha256.Sum256([]byte(strings.Join([]string{m.Source, m.Agent, localID}, "\x00")))
	m.localDigest = hex.EncodeToString(sum[:])
}

// Project replaces the non-exportable local digests with device-specific
// aliases. No ordering derived from private file names survives projection.
func (a *Assets) Project(alias func(string) string) *Assets {
	if a == nil {
		return nil
	}
	out := a.Canonical()
	for i := range out.Models {
		m := &out.Models[i]
		if m.localDigest != "" {
			m.Ref = "model-" + alias(m.localDigest)
			m.localDigest = ""
		}
	}
	slices.SortFunc(out.Models, func(x, y Model) int { return cmp.Compare(x.Ref, y.Ref) })
	return out
}

// Canonical makes replays insensitive to collection order and does not mutate
// the caller's observation.
func (a *Assets) Canonical() *Assets {
	if a == nil {
		return nil
	}
	out := &Assets{
		Scans: slices.Clone(a.Scans), Agents: slices.Clone(a.Agents), Models: slices.Clone(a.Models),
	}
	slices.SortFunc(out.Scans, func(x, y AssetScan) int { return cmp.Compare(x.Source, y.Source) })
	slices.SortFunc(out.Agents, func(x, y Agent) int {
		if x.Source != y.Source {
			return cmp.Compare(x.Source, y.Source)
		}
		return cmp.Compare(x.ID, y.ID)
	})
	slices.SortFunc(out.Models, func(x, y Model) int { return cmp.Compare(x.Ref, y.Ref) })
	return out
}

func (a *Assets) valid(wire bool) bool {
	if len(a.Scans) < 1 || len(a.Scans) > len(assetSources) || a.Agents == nil || a.Models == nil ||
		len(a.Agents) > MaxAgents || len(a.Models) > MaxModels {
		return false
	}
	scans := map[string]string{}
	for _, s := range a.Scans {
		if !slices.Contains(assetSources, s.Source) || !validStatus(s.Status) || scans[s.Source] != "" {
			return false
		}
		scans[s.Source] = s.Status
	}
	covered := func(src string) bool { return scans[src] == Complete || scans[src] == Partial }
	agents := map[Agent]bool{}
	for _, agent := range a.Agents {
		if !covered(agent.Source) || agents[agent] || ToolName(agent.ID) == "" {
			return false
		}
		if agent.Source == "profile" {
			if !knownProfile(agent.ID) {
				return false
			}
		} else if extensionRoots[agent.Source] == "" || !extensionIDs[agent.ID] {
			return false
		}
		agents[agent] = true
	}
	seen := map[string]bool{}
	configured := map[string]bool{}
	for _, m := range a.Models {
		if !covered(m.Source) || !validClassification(m) {
			return false
		}
		key := m.Ref
		if !wire && m.Ref == "" && baselineDigest.MatchString(m.localDigest) {
			key = m.localDigest
		} else if !modelRefPattern.MatchString(m.Ref) || m.localDigest != "" {
			return false
		}
		if seen[key] {
			return false
		}
		seen[key] = true
		if m.Source != "settings" && (m.Agent != "" || m.Provider != "") {
			return false
		}
		switch m.Source {
		case "ollama":
			if m.Format != "manifest" {
				return false
			}
		case "lmstudio":
			if m.Format != "gguf" && m.Format != "safetensors" {
				return false
			}
		case "huggingface", "modelscope":
			if m.Format != "cache" {
				return false
			}
		case "settings":
			if m.Format != "config" || !validSettingsAgent(m.Agent) || configured[m.Agent] || !providerLabels[m.Provider] {
				return false
			}
			configured[m.Agent] = true
		default:
			return false
		}
	}
	return true
}
