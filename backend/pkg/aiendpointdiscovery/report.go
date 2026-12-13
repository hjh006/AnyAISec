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

var toolNames = map[string]string{
	"codex": "Codex", "claude": "Claude", "cursor": "Cursor", "windsurf": "Windsurf",
	"opencode": "OpenCode", "gemini": "Gemini CLI", "openclaw": "OpenClaw",
}

func ToolName(id string) string { return toolNames[id] }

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
}

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

var errInvalidReport = errors.New("invalid AI discovery report")

// ValidLocalSkillName checks a customer-side installation directory alias.
func ValidLocalSkillName(name string) bool { return len(name) <= 64 && skillName.MatchString(name) }

func validStatus(status string) bool {
	return status == Complete || status == Partial || status == Unavailable
}

func knownRuntime(runtime string) bool {
	for _, root := range skillRoots {
		if root.runtime == runtime {
			return true
		}
	}
	return false
}

func (r Report) Validate() error {
	if len(r.DeviceRef) != 64 || strings.ToLower(r.DeviceRef) != r.DeviceRef || r.ObservedAt.IsZero() ||
		!validStatus(r.ProcessScan) || len(r.Tools) > len(toolNames) ||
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
		if ToolName(tool) == "" || tools[tool] {
			return errInvalidReport
		}
		tools[tool] = true
	}
	scanStatuses := make(map[string]string, len(r.SkillScans))
	for _, scan := range r.SkillScans {
		if !knownRuntime(scan.Runtime) || !validStatus(scan.Status) || scanStatuses[scan.Runtime] != "" {
			return errInvalidReport
		}
		scanStatuses[scan.Runtime] = scan.Status
	}
	skills := make(map[[2]string]bool, len(r.Skills))
	for _, skill := range r.Skills {
		status := scanStatuses[skill.Runtime]
		key := [2]string{skill.Runtime, skill.Name}
		if !ValidLocalSkillName(skill.Name) || status == "" || status == Unavailable || skills[key] {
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
	return baselineDigest.MatchString(deviceRef) && knownRuntime(runtime) && ValidSkillRef(skillRef)
}

func (b SkillBaseline) Validate() error {
	if !ValidSkillBaselineKey(b.DeviceRef, b.Runtime, b.SkillRef) || !baselineDigest.MatchString(b.ExpectedMarkerRef) ||
		!baselineDigest.MatchString(b.StatementRef) || !baselineDigest.MatchString(b.CatalogDigest) {
		return errInvalidReport
	}
	return nil
}
