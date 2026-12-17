package classificationstandards

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestFieldGuideValidation(t *testing.T) {
	s := Standard{ID: "edition", Rules: []Rule{{ID: "classify"}}}
	valid := func() Guide {
		return Guide{
			ID: s.ID, Decisions: []Decision{{Object: "客户"}, {Object: "持仓"}},
			Categories: []CategoryExample{{Examples: []string{"资产数量", "position_qty"}}},
			FieldGroups: []FieldGroup{{
				Path: "用户 / 持仓", Basis: "附录 A", Origin: "example", Grading: "按所涉客户数", Evidence: "账户归属",
				Cases: []string{"客户"}, Items: []FieldItem{{
					Name: "资产数量", Aliases: []string{"position_qty"}, Identify: "账户名下的数量", Exclude: "不含市场总发行量",
					Grading: "按持有人去重", Cases: []string{"持仓"},
				}},
			}},
		}
	}
	if err := validateFields(s, valid()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Guide, *FieldGroup, *FieldItem)
	}{
		{"wrong edition", func(g *Guide, _ *FieldGroup, _ *FieldItem) { g.ID = "other" }},
		{"missing groups", func(g *Guide, _ *FieldGroup, _ *FieldItem) { g.FieldGroups = nil }},
		{"unsearchable example", func(g *Guide, _ *FieldGroup, _ *FieldItem) { g.Categories[0].Examples[0] = "缺失" }},
		{"missing source", func(_ *Guide, p *FieldGroup, _ *FieldItem) { p.Basis = "　" }},
		{"missing evidence", func(_ *Guide, p *FieldGroup, _ *FieldItem) { p.Evidence = "" }},
		{"empty group", func(_ *Guide, p *FieldGroup, _ *FieldItem) { p.Items = nil }},
		{"draft as formal", func(_ *Guide, p *FieldGroup, _ *FieldItem) { p.Origin = "draft" }},
		{"unknown provenance", func(_ *Guide, p *FieldGroup, _ *FieldItem) { p.Origin = "guess" }},
		{"missing identification", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Identify = "" }},
		{"missing exclusion", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Exclude = "" }},
		{"same exclusion", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Exclude = f.Identify }},
		{"duplicate scenario", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Scenario = f.Grading }},
		{"blank scenario", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Scenario = " " }},
		{"missing individual guidance", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Grading = " " }},
		{"unlinked", func(_ *Guide, p *FieldGroup, f *FieldItem) { p.Cases = nil; f.Cases = nil }},
		{"unknown field decision", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Cases = []string{"行情"} }},
		{"unknown group decision", func(_ *Guide, p *FieldGroup, _ *FieldItem) { p.Cases = []string{"行情"} }},
		{"duplicated decision", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Cases = []string{"持仓", "持仓"} }},
		{"duplicated field", func(_ *Guide, p *FieldGroup, f *FieldItem) { p.Items = append(p.Items, *f) }},
		{"duplicate alias", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Aliases = append(f.Aliases, f.Aliases[0]) }},
		{"alias same as name", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Aliases = append(f.Aliases, f.Name) }},
		{"blank alias", func(_ *Guide, _ *FieldGroup, f *FieldItem) { f.Aliases = append(f.Aliases, "\t") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := valid()
			tc.change(&g, &g.FieldGroups[0], &g.FieldGroups[0].Items[0])
			if validateFields(s, g) == nil {
				t.Fatal("invalid field accepted")
			}
		})
	}
	s.Rules = nil
	g := valid()
	g.Limitation = "报批稿"
	g.Sources = []GuideSource{{Label: "公示", URL: "https://example.org/draft"}}
	g.Material = "参考文本"
	if validateFields(s, g) == nil {
		t.Fatal("reference accepted as formal example")
	}
	g.FieldGroups[0].Origin = "draft"
	if err := validateFields(s, g); err != nil {
		t.Fatal(err)
	}
	g.Material = ""
	if validateFields(s, g) == nil {
		t.Fatal("reference without material status")
	}
}

func TestNumericAndImpactValidation(t *testing.T) {
	n := Threshold{Metric: "人数", Unit: "人", Value: 100000, UpperExclusive: 1000000, Op: ">="}
	if !n.valid() {
		t.Fatal("exclusive upper bound rejected")
	}
	for _, change := range []func(*Threshold){
		func(v *Threshold) { v.Op = ">" }, func(v *Threshold) { v.Op = "=" }, func(v *Threshold) { v.Metric = " " },
		func(v *Threshold) { v.Unit = "" }, func(v *Threshold) { v.Value = 0 }, func(v *Threshold) { v.Unit = "%" },
		func(v *Threshold) { v.UpperExclusive = v.Value }, func(v *Threshold) { v.UpperExclusive = 1 << 53 },
		func(v *Threshold) { v.UpperExclusive = 0; v.Value = 1 << 53 },
	} {
		bad := n
		change(&bad)
		if bad.valid() {
			t.Errorf("invalid threshold accepted %+v", bad)
		}
	}
	s := Standard{ID: "draft"}
	row := Decision{Kind: "复核", Object: "行业影响", Condition: "局部", Result: "核实影响", Clause: "表 1",
		Impact: &Impact{Target: "公众利益", Degrees: []string{"轻微", "一般"}, Review: "按草案对照"}}
	g := Guide{ID: s.ID, Excerpts: []ReferenceExcerpt{{Title: "影响"}}, Decisions: []Decision{row}}
	if err := validateDecisions(s, g); err != nil {
		t.Fatal(err)
	}
	for _, impact := range []*Impact{
		{Target: "组织", Degrees: []string{"轻微"}},
		{Target: "组织", Degrees: []string{"轻微", "轻微"}, Review: "核对"},
		{Target: "组织", Review: "核对"},
		{Target: "公众利益", Degrees: []string{"一般"}, Review: "核对"},
	} {
		next := row
		next.Object = "其他影响"
		next.Impact = impact
		g.Decisions = []Decision{row, next}
		if validateDecisions(s, g) == nil {
			t.Errorf("invalid or overlapping cell accepted %+v", impact)
		}
	}
	g.Decisions = []Decision{row}
	g.Decisions[0].Threshold = &Threshold{Value: 100}
	if validateDecisions(s, g) == nil {
		t.Fatal("unlabeled numeric condition accepted")
	}
}

func TestEightSupplementaryEditions(t *testing.T) {
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	for id, minItems := range map[string]int{
		"water-slt-864-2026": 200, "sjt-12043-2025": 173, "connected-vehicle-ydt-6617-2025": 93,
		"gat-2369-2026": 67, "geospatial-grading-2025": 84, "ydt-3802-2025": 90, "ydt-7344-2026": 96, "ydt-7441-2026": 49,
	} {
		s, err := lookup(id)
		if err != nil || s == nil {
			t.Fatalf("%s: %v", id, err)
		}
		g := guides[id]
		var count, examples int
		for _, grp := range g.FieldGroups {
			count += len(grp.Items)
			if strings.Contains(grp.Basis, "表 B.") {
				examples += len(grp.Items)
			}
		}
		if count < minItems || g.Material == "" || len(g.Sources) == 0 {
			t.Errorf("incomplete coverage for %s, fields=%d", id, count)
		}
		if id == "water-slt-864-2026" {
			continue
		}
		if id == "sjt-12043-2025" && examples != 131 {
			t.Errorf("expected 131 draft industry examples, got %d", examples)
		}
		if len(s.Levels)+len(s.Rules) != 0 || g.Limitation == "" {
			t.Errorf("unconfirmed rules for %s", id)
		}
		if _, err := Select(id, "l4", "impact", "important"); !errors.Is(err, ErrSelection) {
			t.Errorf("%s: reference assigned grade: %v", id, err)
		}
	}
}

func TestDecisionStepsRequireDistinctCompleteAlternatives(t *testing.T) {
	a, b, c, d := DecisionStep{"范围", "境内"}, DecisionStep{"范围", "境外"}, DecisionStep{"是否公开", "是"}, DecisionStep{"是否公开", "否"}
	if err := validatePaths([][]DecisionStep{{a, c}, {a, d}, {b}}); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][][]DecisionStep{
		nil,
		{{a}}, {{a}, {a}}, {{a}, {a, d}}, {{a, c}, {a, d}, {a}}, {{a}, {c}}, {{a}, {}}, {{a}, {{"范围", " "}}}, {{a, c}, {a, c}, {b}},
	} {
		if err := validatePaths(paths); err == nil {
			t.Fatalf("invalid paths accepted %v", paths)
		}
	}
}

func TestGeneralSubgradesRemainLocalToAnnexH(t *testing.T) {
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	var impacts, minima, factors, cells int
	for id, g := range guides {
		for _, d := range g.Decisions {
			if b := d.Subgrade; b != nil {
				if id != DefaultID || d.Level != "general" || d.RuleID != "ordinary-grading" || !b.valid() {
					t.Fatalf("%s: subgrade outside general data: %+v", id, d)
				}
				if b.Minimum {
					minima++
				} else {
					impacts++
				}
			}
			if id == DefaultID {
				if strings.HasPrefix(d.Object, "重要数据因素 · ") {
					factors++
				}
				if d.Impact != nil {
					cells += len(d.Impact.Degrees)
				}
			}
		}
	}
	if impacts != 5 || minima != 7 || factors != 18 || cells != 18 {
		t.Fatalf("incomplete general guidance: %d impact bands, %d minima, %d factors, %d cells", impacts, minima, factors, cells)
	}
	for _, b := range []GeneralSubgrade{
		{Four: 4}, {Four: 1, Three: 2}, {Minimum: true}, {Four: 5, Three: 3, Two: 2},
		{Four: 4, Three: 4, Two: 2}, {Four: 4, Three: 3, Two: 3}, {Four: 4, Minimum: true, Two: -1},
	} {
		if b.valid() {
			t.Errorf("invalid band: %+v", b)
		}
	}
	if _, err := Select(DefaultID, "4", "ordinary-grading", "general"); !errors.Is(err, ErrSelection) {
		t.Fatal("Annex H used as a native grade")
	}
	s := Standard{ID: DefaultID, Levels: []Level{{Code: "general"}}, Rules: []Rule{{ID: "ordinary-grading", LevelCodes: []string{"general"}}}}
	g := Guide{ID: s.ID, Decisions: []Decision{{
		Kind: "分级", Object: "示例", Clause: "H.4", Condition: "已排除重要和核心", Result: "复核下限", Level: "general", RuleID: "ordinary-grading",
		Subgrade: &GeneralSubgrade{Minimum: true, Four: 2},
	}}}
	if err := validateDecisions(s, g); err != nil {
		t.Fatal(err)
	}
	s.ID, g.ID = "different", "different"
	if validateDecisions(s, g) == nil {
		t.Fatal("another edition inherited Annex H references")
	}
}

func TestSensitiveAndFinancialUseSpecificClassifications(t *testing.T) {
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	sensitive := guides["gbt-45574-2025"]
	if len(sensitive.Categories) != 8 {
		t.Fatal("incomplete sensitive information taxonomy")
	}
	for _, pair := range [][3]string{
		{"基本体质信息", "与疾病或就诊有关", "sensitive-pi"},
		{"基本体质信息", "已确认均无关", ""},
		{"基本体质信息", "暂时无法确认", ""},
		{"定位精度与连续性", "仅网络地址测算的粗略位置", ""},
		{"定位精度与连续性", "终端精准定位，单点", "sensitive-pi"},
		{"辅助信息与账号组合", "能直接完成", "c3"},
		{"辅助信息与账号组合", "仍需其他独立条件", "c2"},
		{"金融服务中的影像与生物特征", "客户尽调或监管存证影像", "c2"},
		{"金融服务中的影像与生物特征", "用于用户鉴别的生物识别信息", "c3"},
	} {
		g := sensitive
		if pair[2] == "c2" || pair[2] == "c3" {
			g = guides["jrt-0171-2020"]
		}
		if !slices.ContainsFunc(g.Decisions, func(d Decision) bool {
			return d.Object == pair[0] && len(d.Steps) == 1 && d.Steps[0].Answer == pair[1] && d.Level == pair[2]
		}) {
			t.Errorf("incorrect conditional branch in %s: %v", g.ID, pair)
		}
	}
}

func TestBankAnnexAndHealthCategories(t *testing.T) {
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	grades := map[string]string{}
	for _, p := range guides["jrt-0197-2020"].FieldGroups {
		if p.Origin != "example" {
			continue
		}
		for _, item := range p.Items {
			grades[item.Name] = item.Grading
		}
	}
	if len(grades) != 303 {
		t.Fatalf("bank examples %d", len(grades))
	}
	for name, n := range map[string]string{"个人健康生理记录": "4", "鉴别辅助要素": "3", "单位基本概况": "1", "账户金额": "3", "国库管理记录": "2", "外部审计评估": "2"} {
		if !strings.Contains(grades[name], "最低参考 "+n+" 级") {
			t.Errorf("%s: %s", name, grades[name])
		}
	}
	health := guides["gbt-39725-2020"]
	if len(health.Categories) != 6 {
		t.Fatal("incomplete medical taxonomy")
	}
	for name, cat := range map[string]string{"检验样本单号": "个人属性数据", "检验结果": "健康状况数据", "检验报告": "医疗应用数据", "结算金额": "医疗支付数据", "医院名称": "卫生资源数据", "监测病例数": "公共卫生数据"} {
		found := slices.ContainsFunc(health.FieldGroups, func(p FieldGroup) bool {
			return strings.HasPrefix(p.Path, cat+" / ") && slices.ContainsFunc(p.Items, func(f FieldItem) bool { return f.Name == name })
		})
		if !found {
			t.Errorf("missing %s in %s", name, cat)
		}
	}
}

func TestWaterNativeMatrixAndAdvisoryFloors(t *testing.T) {
	const id = "water-slt-864-2026"
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	g := guides[id]
	if len(g.RuleNotes) != 7 || len(g.LevelNotes) != 5 {
		t.Fatal("incomplete water rules")
	}
	var matrix, geo int
	targets := map[string]string{}
	for _, r := range g.Decisions {
		if r.Impact != nil {
			matrix += len(r.Impact.Degrees)
			targets[r.Impact.Target] += r.Level
			if r.Object == "公共利益 · 严重危害" && (r.Impact.Review == "" || !strings.Contains(r.Exception, "表 2")) {
				t.Error("lost the cross-table review flag")
			}
		}
		if slices.Contains([]string{"数字正射影像图", "高程和表面模型", "三维模型", "水下地形"}, r.Object) && strings.Contains(r.Clause, "表 A.2") {
			geo++
			if r.Level != "" || r.Kind != "复核" {
				t.Errorf("illustrative floor became a binding level: %s", r.Object)
			}
		}
	}
	if matrix != 12 || geo != 21 || targets["国家安全、经济运行或社会秩序"] != "l4l4l5" || targets["公共利益"] != "l3l4l4" ||
		targets["个人合法权益"] != "l1l2l3" || targets["组织合法权益"] != "l1l2l3" {
		t.Fatalf("water matrix=%v geographic branches=%d", targets, geo)
	}
	if _, err := Select(id, "l4", "impact", "important"); err != nil {
		t.Fatal(err)
	}
	if _, err := Select(id, "l4", "impact", "general"); !errors.Is(err, ErrSelection) {
		t.Fatal("accepted incompatible statutory category")
	}
}

func TestFinancialInformationTaxonomy(t *testing.T) {
	guides, err := Guides()
	if err != nil {
		t.Fatal(err)
	}
	g := guides["cac-fin-info-2-2026"]
	paths := map[string]bool{}
	var practices int
	for _, p := range g.FieldGroups {
		// Delivery and filing records help apply sections 5 and 6. They
		// are separate from the 67 third-level examples in Annex A.
		if p.Path == "金融信息服务 / 交付与目录" {
			practices++
			if p.Origin != "practice" || len(p.Items) != 2 || !strings.Contains(p.Basis, "附录 B") {
				t.Errorf("misclassified delivery or filing records: %s", p.Basis)
			}
			continue
		}
		if paths[p.Path] || p.Origin != "example" || len(strings.Split(p.Path, " / ")) != 3 {
			t.Errorf("unexpected third-level entry %q", p.Path)
		}
		paths[p.Path] = true
	}
	if len(paths) != 67 || practices != 1 {
		t.Fatalf("annex A categories %d, practice groups %d", len(paths), practices)
	}
}
