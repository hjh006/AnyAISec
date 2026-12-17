package classificationstandards

import (
	"errors"
	"slices"
	"testing"
)

func TestDecisionCoverageByCatalogVersion(t *testing.T) {
	catalog, err := List()
	if err != nil {
		t.Fatal(err)
	}
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	var rules, references, metadataOnly int
	for _, s := range catalog {
		g := guides[s.ID]
		if g.ID != s.ID {
			t.Fatalf("%s: received guide for %q", s.ID, g.ID)
		}
		if len(s.Rules) == 0 {
			if len(g.Excerpts) == 0 {
				metadataOnly++
				if len(g.Decisions) != 0 {
					t.Errorf("%s: decisions without rules or reference excerpts", s.ID)
				}
				continue
			}
			references++
			if len(g.Decisions) == 0 {
				t.Errorf("%s: missing reference decisions", s.ID)
			}
			for i, row := range g.Decisions {
				if row.RuleID != "" || row.Level != "" {
					t.Errorf("%s[%d]: reference carries rule %q or level %q", s.ID, i, row.RuleID, row.Level)
				}
				if _, err := Select(s.ID, "", row.Clause, "unknown"); !errors.Is(err, ErrSelection) {
					t.Errorf("%s[%d]: reference clause accepted for determination: %v", s.ID, i, err)
				}
			}
			continue
		}

		// Scope coverage to one version. Two standards can reuse a rule ID.
		byID := make(map[string]Rule, len(s.Rules))
		for _, rule := range s.Rules {
			byID[rule.ID] = rule
		}
		seen := make(map[string]bool)
		for i, row := range g.Decisions {
			rule, ok := byID[row.RuleID]
			if !ok {
				t.Errorf("%s[%d]: unknown rule %q", s.ID, i, row.RuleID)
				continue
			}
			if row.Level != "" && (!slices.Contains(rule.LevelCodes, row.Level) ||
				!slices.ContainsFunc(s.Levels, func(l Level) bool { return l.Code == row.Level })) {
				t.Errorf("%s[%d]: level %q not registered for rule %s", s.ID, i, row.Level, rule.ID)
			}
			seen[rule.ID] = true
		}
		for _, rule := range s.Rules {
			if !seen[rule.ID] {
				t.Errorf("%s: no decision for rule %s", s.ID, rule.ID)
			}
		}
		rules += len(seen)
	}
	// Baseline for the 2026-11-11 catalog with the 2026-12-14 guides.
	if rules != 161 || references != 12 || metadataOnly != 0 {
		t.Fatalf("covered rules=%d, reference versions=%d, metadata-only versions=%d", rules, references, metadataOnly)
	}
}

func TestValidateDecisionsRegisteredRules(t *testing.T) {
	s := Standard{
		ID:     "current",
		Levels: []Level{{Code: "low"}, {Code: "high"}},
		Rules:  []Rule{{ID: "classify"}, {ID: "grade", LevelCodes: []string{"high"}}},
	}
	valid := func() Guide {
		return Guide{ID: s.ID, Decisions: []Decision{
			{Kind: "分类", Object: "账单", Condition: "记录账期内费用", Result: "计费数据", Clause: "第1条", RuleID: "classify"},
			{Kind: "分级", Object: "账单", Condition: "涉及个人明细", Result: "高", Clause: "第2条", RuleID: "grade", Level: "high", Terms: []string{"月账单"}},
		}}
	}
	if err := validateDecisions(s, valid()); err != nil {
		t.Fatalf("valid decisions rejected: %v", err)
	}
	t.Run("rule points to absent native grade", func(t *testing.T) {
		missing := s
		missing.Levels = s.Levels[:1]
		if err := validateDecisions(missing, valid()); err == nil {
			t.Fatal("accepted a grade listed on the rule but missing from the standard")
		}
	})
	for _, tc := range []struct {
		name   string
		change func(*Guide)
	}{
		{"wrong version", func(g *Guide) { g.ID = "other" }},
		{"unknown rule", func(g *Guide) {
			g.Decisions = append(g.Decisions, Decision{Kind: "复核", Object: "交易", Condition: "涉及退款", Result: "复核金额", Clause: "第3条", RuleID: "other"})
		}},
		{"unbound grade", func(g *Guide) { g.Decisions[0].Level = "high" }},
		{"grade for another rule", func(g *Guide) { g.Decisions[1].Level = "low" }},
		{"unknown grade", func(g *Guide) { g.Decisions[1].Level = "other" }},
		{"unsupported kind", func(g *Guide) { g.Decisions[0].Kind = "说明" }},
		{"blank kind", func(g *Guide) { g.Decisions[0].Kind = "" }},
		{"blank object", func(g *Guide) { g.Decisions[0].Object = "　" }},
		{"blank condition", func(g *Guide) { g.Decisions[0].Condition = "\t" }},
		{"blank result", func(g *Guide) { g.Decisions[0].Result = "" }},
		{"blank clause", func(g *Guide) { g.Decisions[0].Clause = " " }},
		{"blank term", func(g *Guide) { g.Decisions[1].Terms = []string{"月账单", " "} }},
		{"duplicate row", func(g *Guide) { g.Decisions = append(g.Decisions, g.Decisions[1]) }},
		{"no decisions", func(g *Guide) { g.Decisions = nil }},
		{"missing rule despite enough rows", func(g *Guide) {
			g.Decisions[1] = g.Decisions[0]
			g.Decisions[1].Object = "欠费记录"
		}},
		{"reference mixed into registered rules", func(g *Guide) {
			g.Excerpts = []ReferenceExcerpt{{Clause: "报批稿第3条", Title: "退款", Criterion: "涉及退款", Evidence: "流水"}}
			g.Decisions = append(g.Decisions, Decision{Kind: "复核", Object: "交易", Condition: "涉及退款", Result: "复核金额", Clause: "报批稿第3条"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := valid()
			tc.change(&g)
			if err := validateDecisions(s, g); err == nil {
				t.Fatal("invalid registered decision accepted")
			}
		})
	}
}

func TestValidateDecisionsReferenceBoundary(t *testing.T) {
	s := Standard{ID: "reference"}
	row := Decision{Kind: "复核", Object: "观测资料", Condition: "存在加工产品", Result: "按加工程度区分", Clause: "第4条"}
	valid := func() Guide {
		return Guide{
			ID: s.ID, Limitation: "仅核到节选",
			Excerpts:  []ReferenceExcerpt{{Clause: row.Clause, Title: row.Object, Criterion: row.Result, Evidence: "加工记录"}},
			Sources:   []GuideSource{{Label: "公开节选", URL: "https://example.org/preview"}},
			Decisions: []Decision{row},
		}
	}
	if err := validateDecisions(s, valid()); err != nil {
		t.Fatalf("read-only reference rejected: %v", err)
	}
	if err := validateDecisions(s, Guide{ID: s.ID, Limitation: "仅有题录"}); err != nil {
		t.Fatalf("metadata-only guide rejected: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Guide)
	}{
		{"no excerpts", func(g *Guide) { g.Excerpts = nil }},
		{"excerpt without decisions", func(g *Guide) { g.Decisions = nil }},
		{"reference with rule ID", func(g *Guide) { g.Decisions[0].RuleID = "classify" }},
		{"reference with level", func(g *Guide) { g.Decisions[0].Level = "high" }},
		{"blank reference clause", func(g *Guide) { g.Decisions[0].Clause = "" }},
		{"duplicate reference", func(g *Guide) { g.Decisions = append(g.Decisions, row) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := valid()
			tc.change(&g)
			if err := validateDecisions(s, g); err == nil {
				t.Fatal("invalid reference decision accepted")
			}
		})
	}
}
