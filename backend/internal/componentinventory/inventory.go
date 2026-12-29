// Package componentinventory defines the signed, result-only projection of
// a local component inventory. No package names or scanner output cross it.
package componentinventory

import (
	"cmp"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"time"
)

const (
	Version         = "scarlet-components-v1"
	MaxComponents   = 512
	MaxDependencies = 2048
	MaxBytes        = 512 << 10
	MaxAge          = 7 * 24 * time.Hour
)

type Subject struct {
	Kind           string `json:"kind"`
	TargetRef      string `json:"targetRef"`
	CatalogDigest  string `json:"catalogDigest"`
	ExpectedDigest string `json:"expectedDigest"`
}
type Component struct {
	Ref          string   `json:"ref"`
	Family       string   `json:"family"`
	Kind         string   `json:"kind"`
	Integrity    string   `json:"integrity,omitempty"`
	Severity     string   `json:"severity"`
	Findings     int      `json:"findings"`
	Dependencies []string `json:"dependencies"`
}
type Inventory struct {
	Version        string      `json:"version"`
	Subject        Subject     `json:"subject"`
	ObservedAt     time.Time   `json:"observedAt"`
	ObservedDigest string      `json:"observedDigest"`
	KeyRef         string      `json:"keyRef"`
	Coverage       string      `json:"coverage"`
	Components     []Component `json:"components"`
	Signature      string      `json:"signature"`
}

var validHash = regexp.MustCompile("^[0-9a-f]{64}$")
var validRef = regexp.MustCompile("^~[a-zA-Z0-9_-]{38}$")
var componentKinds = []string{"application", "framework", "library", "container", "platform", "operating-system", "device", "device-driver", "firmware", "file", "machine-learning-model", "data", "cryptographic-asset", "other"}
var levels = []string{"none", "unknown", "info", "low", "medium", "high", "critical"}

func (s Subject) valid() bool {
	return slices.Contains([]string{"model", "tool", "skill"}, s.Kind) && validRef.MatchString(s.TargetRef) && validHash.MatchString(s.CatalogDigest) && validHash.MatchString(s.ExpectedDigest)
}
func (i Inventory) message() []byte {
	i.Signature = ""
	b, _ := json.Marshal(i)
	return append([]byte("scarlet/ai/component-inventory/v1\x00"), b...)
}
func (i Inventory) Digest() string { d := sha256.Sum256(i.message()); return hex.EncodeToString(d[:]) }
func (i Inventory) Verify(pub ed25519.PublicKey) bool {
	sig, err := hex.DecodeString(i.Signature)
	return err == nil && len(sig) == ed25519.SignatureSize && hex.EncodeToString(sig) == i.Signature && len(pub) == ed25519.PublicKeySize && i.Valid() && ed25519.Verify(pub, i.message(), sig)
}
func (i Inventory) Valid() bool {
	if i.Version != Version || !i.Subject.valid() || i.ObservedAt.IsZero() || i.ObservedAt.Location() != time.UTC || i.ObservedAt.Nanosecond()%1000 != 0 ||
		!validHash.MatchString(i.ObservedDigest) || !validHash.MatchString(i.KeyRef) || !slices.Contains([]string{"inventory_only", "reviewed"}, i.Coverage) || len(i.Components) == 0 || len(i.Components) > MaxComponents {
		return false
	}
	prev := ""
	ids := map[string]bool{}
	count := 0
	for _, c := range i.Components {
		if !validHash.MatchString(c.Ref) || c.Ref <= prev || !validHash.MatchString(c.Family) || !slices.Contains(componentKinds, c.Kind) || c.Integrity != "" && !validHash.MatchString(c.Integrity) ||
			c.Findings < 0 || c.Findings > 10000 || !slices.Contains(levels, c.Severity) || c.Dependencies == nil {
			return false
		}
		if i.Coverage == "inventory_only" && (c.Findings != 0 || c.Severity != "unknown") || i.Coverage == "reviewed" && ((c.Findings == 0) != (c.Severity == "none")) {
			return false
		}
		prev = c.Ref
		ids[c.Ref] = true
		count += len(c.Dependencies)
		if count > MaxDependencies {
			return false
		}
	}
	for _, c := range i.Components {
		last := ""
		for _, d := range c.Dependencies {
			if !ids[d] || d == c.Ref || last >= d {
				return false
			}
			last = d
		}
	}
	return true
}

type Summary struct {
	Components int  `json:"components"`
	Edges      int  `json:"edges"`
	Unpinned   int  `json:"unpinned"`
	Unassessed int  `json:"unassessed"`
	High       int  `json:"high"`
	Critical   int  `json:"critical"`
	Findings   int  `json:"findings"`
	Matched    bool `json:"matched"`
}

func (i Inventory) Summary() Summary {
	s := Summary{Matched: i.Subject.ExpectedDigest == i.ObservedDigest, Components: len(i.Components)}
	for _, c := range i.Components {
		s.Findings += c.Findings
		s.Edges += len(c.Dependencies)
		if c.Integrity == "" {
			s.Unpinned++
		}
		switch c.Severity {
		case "high":
			s.High++
		case "critical":
			s.Critical++
		case "unknown":
			s.Unassessed++
		}
	}
	return s
}

type Change struct {
	Ref    string `json:"ref"`
	Family string `json:"family"`
	Change string `json:"change"`
}
type Comparison struct {
	Status          string   `json:"status"`
	Previous        int64    `json:"previous,omitempty"`
	ChangedVersions int      `json:"changedVersions"`
	Changes         []Change `json:"changes"`
}

func (i Inventory) Compare(id int64, old Inventory) Comparison {
	out := Comparison{Status: "initial", Changes: []Change{}, Previous: id}
	if id == 0 {
		return out
	}
	if i.KeyRef != old.KeyRef || i.Subject.TargetRef != old.Subject.TargetRef || i.Subject.Kind != old.Subject.Kind {
		out.Status = "incomparable"
		return out
	}
	out.Status = "compared"
	seen := map[string]Component{}
	families := map[string]bool{}
	versions := map[string]bool{}
	for _, c := range old.Components {
		seen[c.Ref] = c
		families[c.Family] = true
	}
	for _, c := range i.Components {
		p, ok := seen[c.Ref]
		delete(seen, c.Ref)
		add := func(kind string) { out.Changes = append(out.Changes, Change{c.Ref, c.Family, kind}) }
		if !ok {
			add("added")
			if families[c.Family] {
				versions[c.Family] = true
			}
			continue
		}
		if c.Integrity != p.Integrity {
			add("integrity")
		}
		if c.Severity != p.Severity || c.Findings != p.Findings {
			add("assessment")
		}
		if !slices.Equal(c.Dependencies, p.Dependencies) {
			add("dependencies")
		}
	}
	current := map[string]bool{}
	for _, c := range i.Components {
		current[c.Family] = true
	}
	for _, p := range seen {
		out.Changes = append(out.Changes, Change{p.Ref, p.Family, "removed"})
		if current[p.Family] {
			versions[p.Family] = true
		}
	}
	out.ChangedVersions = len(versions)
	slices.SortFunc(out.Changes, func(a, b Change) int { return cmp.Or(cmp.Compare(a.Ref, b.Ref), cmp.Compare(a.Change, b.Change)) })
	return out
}
