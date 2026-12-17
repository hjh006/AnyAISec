// Package aiendpointdiscovery inventories a bounded set of local AI process
// names and Skill markers without transferring process arguments or file content.
package aiendpointdiscovery

import (
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	Complete    = "complete"
	Partial     = "partial"
	Unavailable = "unavailable"
	MaxSkills   = 256
)

type Report struct {
	DeviceRef   string      `json:"deviceRef"`
	OS          string      `json:"os"`
	ObservedAt  time.Time   `json:"observedAt"`
	ProcessScan string      `json:"processScan"`
	SkillScans  []SkillScan `json:"skillScans"`
	Tools       []string    `json:"tools"`
	Skills      []Skill     `json:"skills"`
	Assets      *Assets     `json:"assets,omitempty"`
}

type SkillScan struct {
	Runtime string `json:"runtime"`
	Status  string `json:"status"`
}

type Skill struct {
	Runtime      string `json:"runtime"`
	Name         string `json:"name"`
	MarkerDigest string `json:"markerDigest,omitempty"`
}

// The first six roots are covered by the original discovery enrollment.
// Additional personal roots require asset inventory permission. No path
// components are taken from client settings, workspace files or the network.
// See https://github.com/vercel-labs/skills/blob/main/docs/agents.md
var skillRoots = []struct {
	runtime    string
	components []string
}{
	{"agents", []string{".agents", "skills"}},
	{"claude", []string{".claude", "skills"}},
	{"codex", []string{".codex", "skills"}},
	{"cursor", []string{".cursor", "skills"}},
	{"gemini", []string{".gemini", "skills"}},
	{"opencode", []string{".config", "opencode", "skills"}},
	{"openclaw", []string{".openclaw", "skills"}},
	{"copilot", []string{".copilot", "skills"}},
	{"windsurf", []string{".codeium", "windsurf", "skills"}},
	{"antigravity", []string{".gemini", "config", "skills"}},
	{"kiro", []string{".kiro", "skills"}},
	{"qwen", []string{".qwen", "skills"}},
	{"qoder", []string{".qoder", "skills"}},
	{"qoder-cn", []string{".qoder-cn", "skills"}},
	{"trae", []string{".trae", "skills"}},
	{"trae-cn", []string{".trae-cn", "skills"}},
	{"codebuddy", []string{".codebuddy", "skills"}},
	{"tongyi-lingma", []string{".lingma", "skills"}},
	{"continue", []string{".continue", "skills"}},
	{"roo-code", []string{".roo", "skills"}},
	{"kilocode", []string{".kilo", "skills"}},
	{"augment", []string{".augment", "skills"}},
	{"tabnine", []string{".tabnine", "agent", "skills"}},
	{"factory", []string{".factory", "skills"}},
	{"goose", []string{".config", "goose", "skills"}},
	{"hermes", []string{".hermes", "skills"}},
	{"openhands", []string{".openhands", "skills"}},
	{"deepagents", []string{".deepagents", "agent", "skills"}},
	{"mistral-vibe", []string{".vibe", "skills"}},
	{"iflow", []string{".iflow", "skills"}},
	{"junie", []string{".junie", "skills"}},
	{"minimax", []string{".minimax", "skills"}},
}

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var installationAlias = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}\p{M}]*(?:-[\p{L}\p{N}][\p{L}\p{N}\p{M}]*)*$`)

var errInvalidReport = errors.New("invalid AI discovery report")

// ValidLocalSkillName checks a customer-side installation directory alias.
func ValidLocalSkillName(name string) bool { return len(name) <= 64 && skillName.MatchString(name) }

// ValidInstallationAlias allows international, locally installed aliases.
// Signed registry identifiers and the wire protocol retain stricter grammars.
func ValidInstallationAlias(name string) bool {
	return len(name) <= 64 && installationAlias.MatchString(name)
}

func validStatus(status string) bool {
	return status == Complete || status == Partial || status == Unavailable
}

// ValidSkillRuntime is shared by discovery and signed Skill baselines.
func ValidSkillRuntime(runtime string) bool {
	for _, root := range skillRoots {
		if root.runtime == runtime {
			return true
		}
	}
	return false
}

func (r Report) Validate() error {
	if r.Assets != nil && !r.Assets.valid(false) {
		return errInvalidReport
	}
	if len(r.DeviceRef) != 64 || strings.ToLower(r.DeviceRef) != r.DeviceRef || r.ObservedAt.IsZero() ||
		!validStatus(r.ProcessScan) || len(r.Tools) > len(toolCatalog) ||
		len(r.Skills) > MaxSkills || len(r.SkillScans) > len(skillRoots) ||
		r.ProcessScan == Unavailable && len(r.Tools) > 0 {
		return errInvalidReport
	}
	if _, err := hex.DecodeString(r.DeviceRef); err != nil {
		return errInvalidReport
	}
	switch r.OS {
	case "windows", "darwin", "linux":
	case "other":
		if r.ProcessScan != Unavailable {
			return errInvalidReport
		}
	default:
		return errInvalidReport
	}
	tools := make(map[string]bool, len(r.Tools))
	for _, tool := range r.Tools {
		if toolCatalog[tool].executables(r.OS) == "" || tools[tool] {
			return errInvalidReport
		}
		tools[tool] = true
	}
	scanStatuses := make(map[string]string, len(r.SkillScans))
	for _, scan := range r.SkillScans {
		if !ValidSkillRuntime(scan.Runtime) || !validStatus(scan.Status) || scanStatuses[scan.Runtime] != "" {
			return errInvalidReport
		}
		scanStatuses[scan.Runtime] = scan.Status
	}
	skills := make(map[[2]string]bool, len(r.Skills))
	for _, skill := range r.Skills {
		status := scanStatuses[skill.Runtime]
		key := [2]string{skill.Runtime, skill.Name}
		if !validAlias(skill.Name, r.Assets != nil) || status == "" || status == Unavailable || skills[key] {
			return errInvalidReport
		}
		if skill.MarkerDigest != "" {
			if len(skill.MarkerDigest) != 64 || strings.ToLower(skill.MarkerDigest) != skill.MarkerDigest {
				return errInvalidReport
			}
			if _, err := hex.DecodeString(skill.MarkerDigest); err != nil {
				return errInvalidReport
			}
		}
		skills[key] = true
	}
	return nil
}

// ValidSkillRef recognizes the fixed-width customer-side result identifier.
func ValidSkillRef(name string) bool {
	const prefix = "skill-"
	suffix, ok := strings.CutPrefix(name, prefix)
	if !ok || len(suffix) != 32 || suffix != strings.ToLower(suffix) {
		return false
	}
	_, err := hex.DecodeString(suffix)
	return err == nil
}

// ValidateResult accepts only the private projection used by the reporting API.
// Validate also accepts local directory names so collection never needs a key.
func (r Report) ValidateResult() error {
	if err := r.Validate(); err != nil {
		return err
	}
	if r.Assets != nil && !r.Assets.valid(true) {
		return errInvalidReport
	}
	for _, skill := range r.Skills {
		if !ValidSkillRef(skill.Name) {
			return errInvalidReport
		}
	}
	return nil
}

type ResultReceipt struct {
	Version    int       `json:"version"`
	DeviceRef  string    `json:"deviceRef"`
	ObservedAt time.Time `json:"observedAt"`
	ReceivedAt time.Time `json:"receivedAt"`
	Replayed   bool      `json:"replayed"`
}

// SkillBaseline carries only the projection of a separately approved package.
type SkillBaseline struct {
	DeviceRef         string `json:"deviceRef"`
	Runtime           string `json:"runtime"`
	SkillRef          string `json:"skillRef"`
	ExpectedMarkerRef string `json:"expectedMarkerRef"`
	StatementRef      string `json:"statementRef"`
	CatalogDigest     string `json:"catalogDigest"`
}

var baselineDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidSkillBaselineKey(deviceRef, runtime, skillRef string) bool {
	return baselineDigest.MatchString(deviceRef) && ValidSkillRuntime(runtime) && ValidSkillRef(skillRef)
}

func (b SkillBaseline) Validate() error {
	if !ValidSkillBaselineKey(b.DeviceRef, b.Runtime, b.SkillRef) || !baselineDigest.MatchString(b.ExpectedMarkerRef) ||
		!baselineDigest.MatchString(b.StatementRef) || !baselineDigest.MatchString(b.CatalogDigest) {
		return errInvalidReport
	}
	return nil
}
