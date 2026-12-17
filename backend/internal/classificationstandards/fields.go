package classificationstandards

import (
	"fmt"
	"slices"
)

// FieldGroup keeps related guidance together. Cases name decision objects in
// the same version, including all branches for each object. An alias is a
// search hint, never evidence that a column contains a particular type.
type FieldGroup struct {
	Path     string      `json:"path"`
	Basis    string      `json:"basis"`
	Origin   string      `json:"origin"`
	Grading  string      `json:"grading"`
	Evidence string      `json:"evidence"`
	Items    []FieldItem `json:"items"`
	Cases    []string    `json:"cases,omitempty"`
}

type FieldItem struct {
	Name     string   `json:"name"`
	Aliases  []string `json:"aliases"`
	Identify string   `json:"identify"`
	Exclude  string   `json:"exclude"`
	Grading  string   `json:"grading"`
	Scenario string   `json:"scenario,omitempty"`
	// Cases selects the most relevant objects for this item. Keep the
	// remaining group branches available for combinations and exceptions.
	Cases []string `json:"cases,omitempty"`
}

func validateFields(s Standard, g Guide) error {
	if g.ID != s.ID || len(g.FieldGroups) == 0 {
		return fmt.Errorf("missing version-specific fields")
	}
	if len(s.Rules) == 0 && (!filled(g.Material, g.Limitation) || len(g.Sources) == 0) {
		return fmt.Errorf("missing material or limitations for reference")
	}
	objects := make(map[string]bool)
	for _, decision := range g.Decisions {
		objects[decision.Object] = true
	}
	checkCases := func(names []string) error {
		for j, name := range names {
			if !objects[name] || slices.Contains(names[:j], name) {
				return fmt.Errorf("unknown or repeated decision %q", name)
			}
		}
		return nil
	}
	seen := make(map[[2]string]bool)
	names := make(map[string]bool)
	for i, group := range g.FieldGroups {
		if !filled(group.Path, group.Basis, group.Grading, group.Evidence) || len(group.Items) == 0 {
			return fmt.Errorf("incomplete group %d", i)
		}
		switch group.Origin {
		case "clause", "example":
			if len(s.Rules) == 0 {
				return fmt.Errorf("unconfirmed source presented as catalog rule %d", i)
			}
		case "draft", "reference", "scope":
			if len(s.Rules) > 0 {
				return fmt.Errorf("reference mixed into formal fields at %d", i)
			}
		case "practice":
		default:
			return fmt.Errorf("unknown origin %q", group.Origin)
		}
		if err := checkCases(group.Cases); err != nil {
			return fmt.Errorf("%s: %w", group.Path, err)
		}
		for _, item := range group.Items {
			key := [2]string{group.Path, item.Name}
			if seen[key] || !filled(item.Name, item.Identify, item.Exclude, item.Grading) || item.Identify == item.Exclude ||
				len(item.Aliases) == 0 || len(item.Cases)+len(group.Cases) == 0 {
				return fmt.Errorf("duplicate or incomplete field %q in %s", item.Name, group.Path)
			}
			seen[key] = true
			names[item.Name] = true
			if err := checkCases(item.Cases); err != nil {
				return fmt.Errorf("%s/%s: %w", group.Path, item.Name, err)
			}
			if item.Scenario != "" && (!filled(item.Scenario) || item.Scenario == item.Grading || item.Scenario == item.Identify) {
				return fmt.Errorf("empty or repeated example for %s/%s", group.Path, item.Name)
			}
			for j, alias := range item.Aliases {
				if !filled(alias) || alias == item.Name || slices.Contains(item.Aliases[:j], alias) {
					return fmt.Errorf("blank or repeated alias for %s/%s", group.Path, item.Name)
				}
				names[alias] = true
			}
		}
	}
	for _, category := range g.Categories {
		for _, example := range category.Examples {
			if !names[example] {
				return fmt.Errorf("no field or alias for example %q", example)
			}
		}
	}
	return nil
}
