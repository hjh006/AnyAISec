package classificationstandards

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// Guides are read-only annotations for the library. Keep them outside Standard:
// examples and unconfirmed excerpts must never enter Select, automatic grading,
// publication digests, or the snapshots of previously reviewed assets.
//
//go:embed guides/*.json decisions/*.json fields/*.json
var guidanceFiles embed.FS

const GuidesAsOf = "2026-12-14"

type Guide struct {
	ID          string             `json:"id"`
	Material    string             `json:"material,omitempty"`
	FieldGroups []FieldGroup       `json:"fieldGroups,omitempty"`
	Categories  []CategoryExample  `json:"categories"`
	Checks      []ReviewCheck      `json:"checks"`
	LevelNotes  map[string]string  `json:"levelNotes"`
	RuleNotes   map[string]string  `json:"ruleNotes"`
	Decisions   []Decision         `json:"decisions,omitempty"`
	Related     []string           `json:"related,omitempty"`
	Sources     []GuideSource      `json:"sources,omitempty"`
	Excerpts    []ReferenceExcerpt `json:"excerpts,omitempty"`
	Limitation  string             `json:"limitation,omitempty"`
}

type CategoryExample struct {
	Name     string   `json:"name"`
	Examples []string `json:"examples"`
	Boundary string   `json:"boundary"`
}
type ReviewCheck struct {
	Title     string `json:"title"`
	Condition string `json:"condition"`
	Action    string `json:"action"`
	Evidence  string `json:"evidence"`
}
type GuideSource struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}
type ReferenceExcerpt struct {
	Clause    string `json:"clause"`
	Title     string `json:"title"`
	Criterion string `json:"criterion"`
	Evidence  string `json:"evidence"`
}

var readGuides = sync.OnceValues(func() (map[string]Guide, error) {
	catalog, err := List()
	if err != nil {
		return nil, err
	}
	entries, err := guidanceFiles.ReadDir("guides")
	if err != nil {
		return nil, err
	}
	var guides []Guide
	for _, entry := range entries {
		b, err := guidanceFiles.ReadFile("guides/" + entry.Name())
		if err != nil {
			return nil, err
		}
		var group []Guide
		decoder := json.NewDecoder(bytes.NewReader(b))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&group); err != nil {
			return nil, fmt.Errorf("read %s: %w", entry.Name(), err)
		}
		if decoder.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("unexpected content after %s", entry.Name())
		}
		guides = append(guides, group...)
	}
	index, err := indexGuides(catalog, guides)
	if err != nil {
		return nil, err
	}
	decisions, err := readTables[Decision]("decisions", index)
	if err != nil {
		return nil, err
	}
	fields, err := readTables[FieldGroup]("fields", index)
	if err != nil {
		return nil, err
	}
	for _, s := range catalog {
		g := index[s.ID]
		if len(g.Decisions) != 0 || len(g.FieldGroups) != 0 {
			return nil, fmt.Errorf("unexpected inline table in guide %s", s.ID)
		}
		g.Decisions, g.FieldGroups = decisions[s.ID], fields[s.ID]
		if err := validateDecisions(s, g); err != nil {
			return nil, fmt.Errorf("decision table %s: %w", s.ID, err)
		}
		if err := validateFields(s, g); err != nil {
			return nil, fmt.Errorf("field guide %s: %w", s.ID, err)
		}
		index[s.ID] = g
	}
	return index, nil
})

// Guides returns the immutable annotations indexed by the exact standard version.
func Guides() (map[string]Guide, error) { return readGuides() }

func filled(values ...string) bool {
	return len(values) > 0 && !slices.ContainsFunc(values, func(s string) bool { return strings.TrimSpace(s) == "" })
}
func indexGuides(catalog []Standard, guides []Guide) (map[string]Guide, error) {
	standards := make(map[string]Standard, len(catalog))
	for _, s := range catalog {
		standards[s.ID] = s
	}
	out := make(map[string]Guide, len(guides))
	for _, g := range guides {
		s, ok := standards[g.ID]
		if !ok || out[g.ID].ID != "" {
			return nil, fmt.Errorf("invalid or duplicate guide %q", g.ID)
		}
		if len(g.Categories) < 3 || len(g.Checks) < 2 || len(g.LevelNotes) != len(s.Levels) || len(g.RuleNotes) != len(s.Rules) {
			return nil, fmt.Errorf("incomplete guide %q", g.ID)
		}
		for _, l := range s.Levels {
			if !filled(g.LevelNotes[l.Code]) {
				return nil, fmt.Errorf("missing grade note %s/%s", g.ID, l.Code)
			}
		}
		for _, r := range s.Rules {
			if !filled(g.RuleNotes[r.ID]) {
				return nil, fmt.Errorf("missing rule note %s/%s", g.ID, r.ID)
			}
		}
		if (len(s.Rules) == 0 || len(g.Excerpts) > 0) && !filled(g.Limitation) || (len(g.Excerpts) > 0 && len(g.Sources) == 0) {
			return nil, fmt.Errorf("missing source or limitation for %s", g.ID)
		}
		for _, e := range g.Excerpts {
			if !filled(e.Clause, e.Title, e.Criterion, e.Evidence) {
				return nil, fmt.Errorf("incomplete reference excerpt %s", g.ID)
			}
		}
		for _, c := range g.Categories {
			if !filled(c.Name, c.Boundary) || len(c.Examples) < 2 || !filled(c.Examples...) {
				return nil, fmt.Errorf("incomplete category %s/%s", g.ID, c.Name)
			}
		}
		for _, c := range g.Checks {
			if !filled(c.Title, c.Condition, c.Action, c.Evidence) {
				return nil, fmt.Errorf("incomplete review check %s/%s", g.ID, c.Title)
			}
		}
		for i, related := range g.Related {
			if related == g.ID || standards[related].ID == "" || slices.Contains(g.Related[:i], related) {
				return nil, fmt.Errorf("invalid related standard %s/%s", g.ID, related)
			}
		}
		for _, source := range g.Sources {
			u, err := url.Parse(source.URL)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || !filled(source.Label) {
				return nil, fmt.Errorf("invalid guide source %s", g.ID)
			}
		}
		out[g.ID] = g
	}
	for _, s := range catalog {
		if _, ok := out[s.ID]; !ok {
			return nil, fmt.Errorf("no guide for %s", s.ID)
		}
	}
	return out, nil
}
