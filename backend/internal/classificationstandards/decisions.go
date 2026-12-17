package classificationstandards

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
)

// Decision represents a single branch of a provision in the library, never an
// evaluation result. Level is local to the linked version and rule, if any.
type Decision struct {
	Kind      string           `json:"kind"`
	Object    string           `json:"object"`
	Condition string           `json:"condition"`
	Result    string           `json:"result"`
	Clause    string           `json:"clause"`
	RuleID    string           `json:"ruleId,omitempty"`
	Level     string           `json:"level,omitempty"`
	Exception string           `json:"exception,omitempty"`
	Terms     []string         `json:"terms,omitempty"`
	Threshold *Threshold       `json:"threshold,omitempty"`
	Impact    *Impact          `json:"impact,omitempty"`
	Steps     []DecisionStep   `json:"steps,omitempty"`
	Subgrade  *GeneralSubgrade `json:"subgrade,omitempty"`
}

// Annex H offers three alternative ways of subdividing general data. These
// numbers never enter the catalog's native level or evaluation snapshot.
// A zero on a minimum row means no separate minimum in that scheme.
type GeneralSubgrade struct {
	Minimum bool `json:"minimum,omitempty"`
	Four    int  `json:"four"`
	Three   int  `json:"three,omitempty"`
	Two     int  `json:"two,omitempty"`
}

func (g GeneralSubgrade) valid() bool {
	return g.Four >= 1 && g.Four <= 4 && g.Three >= 0 && g.Three <= 3 && g.Two >= 0 && g.Two <= 2 &&
		(g.Minimum || (g.Three != 0 && g.Two != 0))
}

// A path through mutually exclusive conditions for one object. Every leaf is
// an existing decision, so the interactive reader cannot invent an outcome.
type DecisionStep struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

func validatePaths(paths [][]DecisionStep) error {
	if len(paths) == 0 {
		return fmt.Errorf("missing alternatives")
	}
	if len(paths[0]) == 0 {
		if len(paths) != 1 {
			return fmt.Errorf("ambiguous or overlapping answers")
		}
		return nil
	}
	next := map[string][][]DecisionStep{}
	for _, path := range paths {
		if len(path) == 0 || !filled(path[0].Question, path[0].Answer) || path[0].Question != paths[0][0].Question {
			return fmt.Errorf("incomplete or inconsistent question")
		}
		step := path[0]
		next[step.Answer] = append(next[step.Answer], path[1:])
	}
	if len(next) < 2 {
		return fmt.Errorf("question without alternatives")
	}
	for _, children := range next {
		if err := validatePaths(children); err != nil {
			return err
		}
	}
	return nil
}

// Impact identifies the cells covered by this decision in its own standard.
// Some provisions merge degrees or require review instead of assigning a level.
type Impact struct {
	Target  string   `json:"target"`
	Scope   string   `json:"scope,omitempty"`
	Degrees []string `json:"degrees"`
	Review  string   `json:"review,omitempty"`
}

// A threshold compares one quantity only. Its other conditions and exclusions
// are still required. It is not an instruction to the classification engine.
type Threshold struct {
	Metric         string `json:"metric"`
	Unit           string `json:"unit"`
	Op             string `json:"op"`
	Value          int64  `json:"value"`
	UpperExclusive int64  `json:"upperExclusive,omitempty"`
}

func (n Threshold) valid() bool {
	const maxSafeInteger = 1<<53 - 1 // exact range of a JavaScript Number
	if !filled(n.Metric, n.Unit) || !slices.Contains([]string{">", ">=", "<", "<="}, n.Op) {
		return false
	}
	limit := int64(maxSafeInteger)
	if n.Unit == "%" {
		limit = 100
	}
	if n.Value <= 0 || n.Value > limit {
		return false
	}
	return n.UpperExclusive == 0 || n.Op == ">=" && n.Value < n.UpperExclusive && n.UpperExclusive <= limit
}

func readTables[T any](dir string, guides map[string]Guide) (map[string][]T, error) {
	entries, err := guidanceFiles.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	tables := make(map[string][]T)
	for _, entry := range entries {
		data, err := guidanceFiles.ReadFile(dir + "/" + entry.Name())
		if err != nil {
			return nil, err
		}
		var group map[string][]T
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&group); err != nil {
			return nil, fmt.Errorf("read %s/%s: %w", dir, entry.Name(), err)
		}
		if decoder.Decode(new(any)) != io.EOF || len(group) == 0 {
			return nil, fmt.Errorf("invalid table in %s/%s", dir, entry.Name())
		}
		for id, rows := range group {
			if _, ok := guides[id]; !ok || tables[id] != nil || len(rows) == 0 {
				return nil, fmt.Errorf("unknown, duplicate or empty %s table %s", dir, id)
			}
			tables[id] = rows
		}
	}
	return tables, nil
}

func validateDecisions(s Standard, g Guide) error {
	if g.ID != s.ID {
		return fmt.Errorf("incorrect version %s", g.ID)
	}
	reference := len(s.Rules) == 0
	if reference && ((len(g.Excerpts) > 0) != (len(g.Decisions) > 0)) {
		return fmt.Errorf("reference rows must have excerpts")
	}
	seen := map[[4]string]bool{}
	cells := map[[3]string]bool{}
	covered := map[string]bool{}
	cases := map[string][][]DecisionStep{}
	for i, row := range g.Decisions {
		cases[row.Object] = append(cases[row.Object], row.Steps)
		if b := row.Subgrade; b != nil {
			if s.ID != DefaultID || row.RuleID != "ordinary-grading" || row.Kind != "分级" || row.Level != "general" ||
				row.Impact != nil || row.Threshold != nil || len(row.Steps) != 0 || !b.valid() {
				return fmt.Errorf("invalid general subgrade at %d", i)
			}
		}
		if m := row.Impact; m != nil {
			if row.Kind == "分类" || !filled(m.Target) || !filled(m.Degrees...) ||
				m.Scope != "" && !filled(m.Scope) || m.Review != "" && !filled(m.Review) || row.Level == "" && m.Review == "" {
				return fmt.Errorf("invalid impact at %d", i)
			}
			for _, degree := range m.Degrees {
				key := [3]string{m.Scope, m.Target, degree}
				if cells[key] {
					return fmt.Errorf("duplicate impact cell at %d: %v", i, key)
				}
				cells[key] = true
			}
		}
		if row.Threshold != nil && !row.Threshold.valid() {
			return fmt.Errorf("invalid numeric condition at %d", i)
		}
		if !filled(row.Object, row.Condition, row.Result, row.Clause) || (len(row.Terms) > 0 && !filled(row.Terms...)) ||
			(row.Kind != "分类" && row.Kind != "分级" && row.Kind != "复核") {
			return fmt.Errorf("invalid fields at %d", i)
		}
		key := [4]string{row.Kind, row.Object, row.Condition, row.Result}
		if seen[key] {
			return fmt.Errorf("duplicate row at %d: %s", i, row.Object)
		}
		seen[key] = true
		if reference {
			if row.RuleID != "" || row.Level != "" {
				return fmt.Errorf("reference cannot bind a rule or level at %d", i)
			}
			continue
		}
		r := slices.IndexFunc(s.Rules, func(r Rule) bool { return r.ID == row.RuleID })
		if r < 0 {
			return fmt.Errorf("unknown rule %q at %d", row.RuleID, i)
		}
		if row.Level != "" && (!slices.Contains(s.Rules[r].LevelCodes, row.Level) || !slices.ContainsFunc(s.Levels, func(l Level) bool { return l.Code == row.Level })) {
			return fmt.Errorf("incompatible level %s/%s at %d", row.RuleID, row.Level, i)
		}
		covered[row.RuleID] = true
	}
	for object, paths := range cases {
		if slices.ContainsFunc(paths, func(path []DecisionStep) bool { return len(path) != 0 }) {
			if err := validatePaths(paths); err != nil {
				return fmt.Errorf("%s: %w", object, err)
			}
		}
	}
	for _, r := range s.Rules {
		if !covered[r.ID] {
			return fmt.Errorf("rule without decisions %s", r.ID)
		}
	}
	return nil
}
