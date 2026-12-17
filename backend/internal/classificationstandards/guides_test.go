package classificationstandards

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func TestGuidesCoverEveryCatalogVersion(t *testing.T) {
	if _, err := time.Parse(time.DateOnly, GuidesAsOf); err != nil {
		t.Fatal(err)
	}
	catalog, err := List()
	if err != nil {
		t.Fatal(err)
	}
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	if len(guides) != len(catalog) {
		t.Fatalf("got %d guides for %d catalog versions", len(guides), len(catalog))
	}
	for _, standard := range catalog {
		t.Run(standard.ID, func(t *testing.T) {
			g := guides[standard.ID]
			if g.ID != standard.ID || len(g.Categories) < 3 || len(g.Checks) < 2 {
				t.Fatal("missing version-specific examples or review checks")
			}
			if len(g.LevelNotes) != len(standard.Levels) || len(g.RuleNotes) != len(standard.Rules) {
				t.Fatal("note counts differ from the native levels or rules")
			}
			for _, level := range standard.Levels {
				if strings.TrimSpace(g.LevelNotes[level.Code]) == "" {
					t.Errorf("no guidance for native grade %s", level.Code)
				}
			}
			for _, rule := range standard.Rules {
				if strings.TrimSpace(g.RuleNotes[rule.ID]) == "" {
					t.Errorf("no guidance for rule %s", rule.ID)
				}
			}
			if (len(standard.Rules) == 0 || len(g.Excerpts) > 0) && strings.TrimSpace(g.Limitation) == "" {
				t.Error("uncertainty about available evidence must be visible")
			}
			if len(g.Excerpts) > 0 && len(g.Sources) == 0 {
				t.Error("unattributed reference excerpt")
			}
			categories := make(map[string]bool)
			for _, c := range g.Categories {
				if categories[c.Name] || len(c.Examples) < 2 || len(c.Examples) > 4 {
					t.Errorf("duplicate category or invalid example count for %q", c.Name)
				}
				categories[c.Name] = true
				seen := make(map[string]bool)
				for _, example := range c.Examples {
					if seen[example] {
						t.Errorf("repeated example %q in %s", example, c.Name)
					}
					seen[example] = true
				}
			}
			titles := make(map[string]bool)
			for _, check := range g.Checks {
				if titles[check.Title] {
					t.Errorf("duplicate check %q", check.Title)
				}
				titles[check.Title] = true
			}
			for _, related := range g.Related {
				if related == g.ID || guides[related].ID != related {
					t.Errorf("invalid related guide %q", related)
				}
			}
		})
	}
}

func TestGuidesStayOutsideDeterminations(t *testing.T) {
	// Compare with an independent decode, even if another test has warmed both caches.
	original, err := readCatalog()
	if err != nil {
		t.Fatal(err)
	}
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := List()
	if err != nil || !reflect.DeepEqual(catalog, original) {
		t.Fatalf("loading guidance changed the official catalog: %v", err)
	}
	for _, s := range original {
		g := guides[s.ID]
		if _, err := Select(s.ID, "", g.Checks[0].Title, "unknown"); !errors.Is(err, ErrSelection) {
			t.Errorf("%s accepted a review check as a rule: %v", s.ID, err)
		}
		for _, excerpt := range g.Excerpts {
			if _, err := Select(s.ID, "", excerpt.Clause, "unknown"); !errors.Is(err, ErrSelection) {
				t.Errorf("%s accepted reference excerpt %q as a rule: %v", s.ID, excerpt.Clause, err)
			}
		}
		evaluation, err := EvaluatePostgreSQL(collector.PostgreSQLTable{}, s.ID)
		if s.Status != "effective" {
			if !errors.Is(err, ErrSelection) {
				t.Errorf("%s became eligible for evaluation: %v", s.ID, err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(evaluation.Standard, s) || len(evaluation.Rules) != len(s.Rules) {
			t.Fatalf("%s evaluation no longer matches its catalog version: %v", s.ID, err)
		}
		if evaluation.AutoApplicable || evaluation.LevelCode != "" || evaluation.StatutoryCategory != "" {
			t.Errorf("%s guidance supplied a grade without evidence", s.ID)
		}
		for i, rule := range evaluation.Rules {
			if !reflect.DeepEqual(rule.Rule, s.Rules[i]) {
				t.Errorf("%s evaluated guidance instead of catalog rule %s", s.ID, s.Rules[i].ID)
			}
		}
	}
	ref, err := Select(DefaultID, "", "industry-business-classification", "unknown")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{catalog, ref} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"guide", "levelNotes", "ruleNotes", "categories", "checks", "related", "excerpts", "sources", "limitation", "decisions"} {
			if bytes.Contains(encoded, []byte(`"`+field+`":`)) {
				t.Errorf("%T contains guide field %q", value, field)
			}
		}
	}
}

func TestIndexGuidesValidation(t *testing.T) {
	catalog := []Standard{
		{ID: "current", Levels: []Level{{Code: "l1"}}, Rules: []Rule{{ID: "r1"}}},
		{ID: "reference"},
	}
	newGuide := func(id string) Guide {
		return Guide{
			ID: id,
			Categories: []CategoryExample{
				{Name: "设备", Examples: []string{"编号", "型号"}, Boundary: "基础属性"},
				{Name: "运行", Examples: []string{"时长", "负荷"}, Boundary: "实时状态"},
				{Name: "维护", Examples: []string{"工单", "日期"}, Boundary: "历史记录"},
			},
			Checks: []ReviewCheck{
				{Title: "归属", Condition: "跨厂", Action: "分别登记", Evidence: "设备清单"},
				{Title: "影响", Condition: "停机", Action: "复核范围", Evidence: "中断记录"},
			},
			Limitation: "仅供参考",
		}
	}
	valid := func() []Guide {
		g := newGuide("current")
		g.LevelNotes = map[string]string{"l1": "等级说明"}
		g.RuleNotes = map[string]string{"r1": "规则说明"}
		g.Related = []string{"reference"}
		g.Sources = []GuideSource{{Label: "参考资料", URL: "https://example.org/reference"}}
		g.Excerpts = []ReferenceExcerpt{{Clause: "1", Title: "范围", Criterion: "适用对象", Evidence: "确认单"}}
		return []Guide{g, newGuide("reference")}
	}
	guides := valid()
	out, err := indexGuides(catalog, guides)
	if err != nil || len(out) != 2 || !reflect.DeepEqual(out["current"], guides[0]) || !reflect.DeepEqual(out["reference"], guides[1]) {
		t.Fatalf("valid guide or reference rejected or changed: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func([]Guide)
	}{
		{"unknown version", func(g []Guide) { g[0].ID = "unknown" }},
		{"duplicate version", func(g []Guide) { g[1] = g[0] }},
		{"too few categories", func(g []Guide) { g[0].Categories = g[0].Categories[:2] }},
		{"too few checks", func(g []Guide) { g[0].Checks = g[0].Checks[:1] }},
		{"missing grade", func(g []Guide) { g[0].LevelNotes = nil }},
		{"extra rule", func(g []Guide) { g[0].RuleNotes["r2"] = "extra" }},
		{"wrong grade key", func(g []Guide) { g[0].LevelNotes = map[string]string{"l2": "wrong"} }},
		{"wrong rule key", func(g []Guide) { g[0].RuleNotes = map[string]string{"r2": "wrong"} }},
		{"blank grade note", func(g []Guide) { g[0].LevelNotes["l1"] = "　" }},
		{"blank rule note", func(g []Guide) { g[0].RuleNotes["r1"] = "\t" }},
		{"reference without limitation", func(g []Guide) { g[1].Limitation = "" }},
		{"excerpt without limitation", func(g []Guide) { g[0].Limitation = " " }},
		{"excerpt without source", func(g []Guide) { g[0].Sources = nil }},
		{"incomplete excerpt", func(g []Guide) { g[0].Excerpts[0].Criterion = "" }},
		{"missing category boundary", func(g []Guide) { g[0].Categories[2].Boundary = "" }},
		{"single example", func(g []Guide) { g[0].Categories[0].Examples = []string{"only"} }},
		{"blank example", func(g []Guide) { g[0].Categories[1].Examples[1] = " " }},
		{"missing evidence", func(g []Guide) { g[0].Checks[1].Evidence = "" }},
		{"self reference", func(g []Guide) { g[0].Related = []string{"current"} }},
		{"missing relation", func(g []Guide) { g[0].Related = []string{"unknown"} }},
		{"duplicate relation", func(g []Guide) { g[0].Related = []string{"reference", "reference"} }},
		{"blank source", func(g []Guide) { g[0].Sources[0].Label = "" }},
		{"invalid URL", func(g []Guide) { g[0].Sources[0].URL = "https://example.org/%" }},
		{"insecure source", func(g []Guide) { g[0].Sources[0].URL = "http://example.org/" }},
		{"missing host", func(g []Guide) { g[0].Sources[0].URL = "https:///path" }},
		{"userinfo", func(g []Guide) { g[0].Sources[0].URL = "https://user@example.org/" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := valid()
			tc.change(group)
			if got, err := indexGuides(catalog, group); err == nil || got != nil {
				t.Fatalf("invalid input yielded %d guides and error %v", len(got), err)
			}
		})
	}
	if got, err := indexGuides(catalog, guides[:1]); err == nil || got != nil {
		t.Fatalf("incomplete coverage yielded %d guides and error %v", len(got), err)
	}
}
