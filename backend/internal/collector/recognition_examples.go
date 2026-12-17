package collector

// RecognitionExample contains only shipped synthetic strings. There is no
// request parameter or business-data source for the interactive examples.
type RecognitionExample struct {
	Title   string             `json:"title"`
	Field   string             `json:"field"`
	Comment string             `json:"comment"`
	Samples []string           `json:"samples"`
	Hint    string             `json:"hint"`
	Checks  []RecognitionCheck `json:"checks"`
}

type RecognitionCheck struct {
	Name        bool               `json:"name"`
	Comment     bool               `json:"comment"`
	Rows        int                `json:"rows"`
	MatchedRows []bool             `json:"matchedRows"`
	Matches     []RecognitionMatch `json:"matches"`
}

type RecognitionMatch struct {
	Key          string `json:"key"`
	Basis        string `json:"basis"`
	MatchCount   int64  `json:"matchCount"`
	ScannedCount int64  `json:"scannedCount"`
	Corroborated bool   `json:"corroborated,omitempty"`
	Automatic    bool   `json:"automatic,omitempty"`
}

func RecognitionExamples() []RecognitionExample {
	examples := []RecognitionExample{
		{Title: "医疗 · 无明确字段名", Field: "f2", Comment: "诊断结果",
			Samples: []string{"高血压", "肺炎", "慢性胃炎", "待补充"},
			Hint:    "关闭字段注释，观察同样的 3 条命中如何从可自动写入变为仅供复核。"},
		{Title: "人事 · 学历分布", Field: "education_level", Comment: "基本资料",
			Samples: []string{"本科", "硕士研究生", "博士研究生", "本科"},
			Hint:    "只看前 2 条时，不足 3 个不同值。增加样本后，学历分布可以和字段名相互印证。"},
		{Title: "客服 · 正文中的邮箱", Field: "memo", Comment: "工单备注",
			Samples: []string{"请回信 qa@example.invalid", "工单已处理", "联系 qa@example.invalid 或 info@example.invalid", "无备注"},
			Hint:    "即使字段名没有提示，也能从正文中提取有效邮箱。同一条记录包含两个邮箱只计一次。"},
		{Title: "病历 · 混合文本", Field: "x3", Comment: "原始备注",
			Samples: []string{"姓名＝李明，诊断结果＝肺炎", "已安排复查", "出生日期：2000-02-29", "生日：2001-02-29"},
			Hint:    "同一段文字里的标签和值只算一条线索。最后一条日期无效，不计入出生日期命中。"},
		{Title: "物流 · 已掩码的手机号", Field: "mobile_phone", Comment: "收件人手机号",
			Samples: []string{"138****0001", "136****0002", "139****0003", "未留号码"},
			Hint:    "掩码与完整号码分开识别。即使字段名、注释与掩码一致，也不能按完整号码直接写入。"},
		{Title: "对照 · 验证状态", Field: "is_email_verified", Comment: "邮箱验证状态",
			Samples: []string{"true", "false", "true", "false"},
			Hint:    "状态字段包含邮箱字样，但样本只是布尔值。兼容旧版的宽泛提示不参与定级。"},
	}
	rules := BuiltinDiscoveryRules()
	for i := range rules {
		rules[i] = prepareDiscoveryRule(rules[i])
	}
	for i := range examples {
		e := &examples[i]
		for _, n := range []int{0, 2, len(e.Samples)} {
			for mask := range 4 {
				check := RecognitionCheck{Name: mask&1 != 0, Comment: mask&2 != 0, Rows: n, MatchedRows: make([]bool, n), Matches: []RecognitionMatch{}}
				field := DiscoveryField{Type: "text"}
				if check.Name {
					field.Name = e.Field
				}
				if check.Comment {
					field.Comment = e.Comment
				}
				var values []string
				if n > 0 {
					values = e.Samples[:n]
				}
				discoveryFieldHits(&field, rules, values)
				support := CorroboratedHits(field.Hits)
				for _, hit := range field.Hits {
					p, ok := MatchBuiltinHit(hit)
					if !ok || p.Key == "builtin.metadata.personal" {
						continue
					}
					if p.Target == "content" {
						// Only for these fixed demonstration rows. Live discovery
						// projects aggregate counts without per-row identifiers.
						rule := rules[recognition.keys[p.Key]]
						for row, value := range values {
							if fileRuleMatches(rule, normalizeSample(value)) {
								check.MatchedRows[row] = true
							}
						}
					}
					check.Matches = append(check.Matches, RecognitionMatch{
						Key: p.Key, Basis: hit.Basis, MatchCount: hit.MatchCount, ScannedCount: hit.ScannedCount,
						Corroborated: support[p.Key], Automatic: CanApplyHit(p, hit, support[p.Key]),
					})
				}
				e.Checks = append(e.Checks, check)
			}
		}
	}
	return examples
}
