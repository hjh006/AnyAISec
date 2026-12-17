package collector

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRecognitionProfileContract(t *testing.T) {
	profiles := map[string][]string{
		"cn_person":           {"张明华", "刘安", "欧阳乐", "订单编号"},
		"cn_address":          {"北京市海淀区示例路12号", "深圳市南山区示例街9号", "南京市鼓楼区示例巷1号", "北京市"},
		"marital_values":      {"已婚", "未婚", "丧偶", "1"},
		"degree_values":       {"本科", "硕士研究生", "博士", "学生"},
		"school_values":       {"东区实验小学", "西区实验中学", "南区示例大学", "教育记录"},
		"organization_values": {"示例甲有限公司", "示例乙有限责任公司", "示例丙股份公司", "甲方"},
		"bank_values":         {"示例甲银行", "示例乙银行上海分行", "示例丙银行广州支行", "银行"},
		"blood_values":        {"A型", "O型血", "AB+", "A"},
		"diagnosis_values":    {"高血压", "慢性胃炎", "肺炎", "123"},
		"medical_codes":       {"A00.0", "B01.1", "C12.9", "A.000"},
		"medical_org":         {"示例甲医院", "示例乙卫生院", "示例丙诊所", "医院"},
		"medication_values":   {"示例甲胶囊", "示例乙注射液", "示例丙缓释片", "药品名"},
		"logistic_status":     {"已揽收", "运输中", "已签收", "是"},
		"payment_method":      {"支付宝", "银联支付", "现金支付", "无"},
		"currency_values":     {"CNY", "USD", "EUR", "123"},
		"domain_values":       {"one.test", "two.test", "three.test", "10.0.0.1"},
		"url_values":          {"https://one.example/page", "https://two.example/a", "https://three.example", "not a url"},
		"object_store":        {"s3://demo/a", "oss://demo/b", "gs://demo/c", "/root"},
		"inference_role":      {"user", "assistant", "tool", "hello"},
	}
	if len(profiles) != len(columnProfiles) {
		t.Fatal("add examples for new distribution rules")
	}
	for _, p := range columnProfiles {
		r := recognition.rules[recognition.keys["builtin.profile."+p.code]]
		vs := profiles[p.code]
		h, ok := profileHit(r, append(slices.Clone(vs), "invalid", "", " "), "bounded_customer_sample")
		if !ok || h.MatchCount != 3 || h.ScannedCount != 5 || !ValidHitBasis(h) {
			t.Errorf("threshold %s: %+v", p.code, h)
		}
		for _, values := range [][]string{vs[:2], {vs[0], vs[0], vs[0], vs[1]}, append(slices.Clone(vs), "invalid", "invalid")} {
			if _, ok = profileHit(r, values, "bounded_customer_sample"); ok {
				t.Errorf("weak evidence for %s", p.code)
			}
		}
		h.MatchCount = 2
		if _, ok := MatchBuiltinHit(h); ok {
			t.Errorf("under-threshold profile accepted: %s", p.code)
		}
	}
}

func TestRecognitionRawFragmentsAndSameColumn(t *testing.T) {
	rules := BuiltinDiscoveryRules()
	for i := range rules {
		rules[i] = prepareDiscoveryRule(rules[i])
	}
	look := func(name, comment string, values ...string) DiscoveryField {
		f := DiscoveryField{Name: name, Comment: comment, Type: "text"}
		discoveryFieldHits(&f, rules, values)
		return f
	}
	hit := func(f DiscoveryField, key string) DiscoveryHit {
		t.Helper()
		for _, h := range f.Hits {
			if h.RuleKey == key {
				return h
			}
		}
		t.Fatalf("missing %s %v", key, f.Hits)
		return DiscoveryHit{}
	}
	f := look("v1", "", "回拨 13800138000、13800138000", "联系 qa@example.test", "13800138000", "", "  ", "普通工单", strings.Repeat(" ", 244)+"1380013800012", "138****8000")
	h := hit(f, "builtin.phone")
	if h.MatchCount != 2 || h.ScannedCount != 6 || h.Basis != "mixed" || f.Sampled == nil || *f.Sampled != 6 {
		t.Fatalf("sample denominator or deduplication: %v", h)
	}
	if h = hit(f, "builtin.email"); h.MatchCount != 1 || h.Basis != "fragment" {
		t.Fatalf("embedded mail: %v", h)
	}
	if h = hit(f, "builtin.format.masked_mobile"); h.MatchCount != 1 {
		t.Fatalf("masked number: %v", h)
	}
	tail := look("v2", "", strings.Repeat("长", 248)+"13800138000", "说明 "+strings.Repeat("x", 280)+" qa@example.test")
	if len(tail.Hits) > 0 {
		t.Fatal("matched outside bounded prefix", tail.Hits)
	}
	long := look("v3", "", strings.Repeat("中", 220)+" 13800138000 "+strings.Repeat("中", 120))
	if hit(long, "builtin.phone").Basis != "fragment" {
		t.Fatal("truncated by bytes instead of characters")
	}
	for _, tc := range []struct {
		name, comment string
		applies       bool
	}{
		{"x1", "", false}, {"x1", "诊断结果", true}, {"diagnosis", "", true}, {"diagnosis", "诊断结果", true}, {"v2", "客户姓名", false},
	} {
		f = look(tc.name, tc.comment, "高血压", "肺炎", "慢性胃炎", "未知")
		h = hit(f, "builtin.profile.diagnosis_values")
		p, ok := MatchBuiltinHit(h)
		if !ok || CanApplyHit(p, h, CorroboratedHits(f.Hits)[p.Key]) != tc.applies {
			t.Fatalf("wrong linked grade %q %q", tc.name, tc.comment)
		}
	}
	// A matching table title alone must never anchor a column.
	f = look("x1", "", "高血压", "肺炎", "慢性胃炎", "未知")
	f.Hits = append(f.Hits, objectSignals(rules, "患者诊断结果", "")...)
	if len(CorroboratedHits(f.Hits)) != 0 {
		t.Fatal("table label used as same-column evidence")
	}
}

func TestRecognitionPostgresAggregateAndLocalSampleDoNotDoubleCount(t *testing.T) {
	rules := BuiltinDiscoveryRules()
	for i := range rules {
		rules[i] = prepareDiscoveryRule(rules[i])
	}
	for _, tc := range []struct {
		source, want, scanned int64
		method, basis         string
	}{
		{1, 2, 3, "bounded_customer_sample", "mixed"},
		{2, 2, 3, "bounded_customer_sample", "mixed"},
		{3, 3, 5, "source_aggregate", ""},
	} {
		f := DiscoveryField{Hits: []DiscoveryHit{{RuleKey: "builtin.email", RuleVersion: 1, Category: "email", Method: "source_aggregate", MatchCount: tc.source, ScannedCount: 5}}}
		sampleFieldContent(&f, rules, []string{"one@example.invalid", "send to two@example.invalid", "", " \n", "other"})
		var hits []DiscoveryHit
		for _, h := range f.Hits {
			if h.RuleKey == "builtin.email" {
				hits = append(hits, h)
			}
		}
		if len(hits) != 1 || hits[0].Method != tc.method || hits[0].Basis != tc.basis || hits[0].MatchCount != tc.want || hits[0].ScannedCount != tc.scanned || f.Sampled == nil || *f.Sampled != 3 {
			t.Errorf("source count %d: got %+v", tc.source, hits)
		}
	}
}

func TestRecognitionLocalFileMultisourceProjection(t *testing.T) {
	root := t.TempDir()
	for name, value := range map[string]string{
		"保单编号.csv":   "学历,备注\n本科,测试\n硕士研究生,通知 QA-FIXTURE@example.invalid\n博士研究生,示例\n",
		"demo.jsonl": "{\"详细地址\":\"北京市海淀区示例路12号\",\"secretLabel\":\"internalTest\"}\n{\"详细地址\":\"深圳市南山区示例街9号\"}\n{\"详细地址\":\"南京市鼓楼区示例巷1号\"}",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := DiscoveryConfig{Provider: "local_files", Database: "fixture", Scopes: []string{"."}, Rules: BuiltinDiscoveryRules()}
	key := bytes.Repeat([]byte("a"), 32)
	options := FileScanOptions{DigestKey: key, Cache: &FileScanCache{}}
	for i := range 2 {
		raw, err := DiscoverLocalFiles(t.Context(), cfg, root, options)
		if err != nil || i == 1 && raw.ReusedFiles != 2 {
			t.Fatalf("scan %d: %v, %d", i, err, raw.ReusedFiles)
		}
		out, err := ProjectDiscovery(cfg, raw, key)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(out)
		for _, v := range []string{"详细地址", "示例路", "本科", "硕士研究生", "保单编号", "secretLabel", "internalTest", "example.invalid", root} {
			if bytes.Contains(data, []byte(v)) {
				t.Fatalf("raw file metadata/content leaked: %q", v)
			}
		}
		seen := map[string]bool{}
		for _, f := range out.Files {
			for _, h := range f.Context {
				seen[h.Basis] = true
			}
			for _, field := range f.Fields {
				support := CorroboratedHits(field.Hits)
				for _, h := range field.Hits {
					seen[h.Basis] = true
					if h.Basis == "distribution" && (!support[h.RuleKey] || h.MatchCount != 3 || h.ScannedCount != 3) {
						t.Fatalf("incorrect file distribution: %v", h)
					}
				}
			}
		}
		for _, basis := range []string{"header", "file_name", "json_key", "fragment", "distribution"} {
			if !seen[basis] {
				t.Errorf("missing %s", basis)
			}
		}
	}
}
func BenchmarkRecognitionSampleColumn(b *testing.B) {
	rules := BuiltinDiscoveryRules()
	for i := range rules {
		rules[i] = prepareDiscoveryRule(rules[i])
	}
	values := make([]string, 200)
	for i := range values {
		values[i] = "合成工单记录，编号 10002。用户表示已完成资料核对，将于下个工作日处理。如有疑问请联系 qa-sample@example.invalid，或拨打 13800138000。"
	}
	b.ReportAllocs()
	for b.Loop() {
		f := DiscoveryField{}
		sampleFieldContent(&f, rules, values)
	}
}
func TestRecognitionSampleBudgetSpansOpaqueAndLabelledColumns(t *testing.T) {
	fields := make([]DiscoveryField, 80)
	indices := make([]int, len(fields))
	for i := range fields {
		fields[i].Name = "v"
		indices[i] = i
	}
	fields[74].Comment = "联系邮箱"
	fields[79].Name = "passport_no"
	columns := sampleColumns(fields, indices)
	if len(columns) != 16 || !slices.Contains(columns, 74) || !slices.Contains(columns, 79) || !slices.Contains(columns, 0) || !slices.Contains(columns, 78) {
		t.Fatal(columns)
	}
	for i := 0; i < 60; i++ {
		fields[i].Comment = "手机号码"
	}
	columns = sampleColumns(fields, indices[1:])
	if len(columns) != 16 || slices.Contains(columns, 0) || !slices.Contains(columns, 79) || !slices.Contains(columns, 78) || len(slices.Compact(columns)) != 16 {
		t.Fatal(columns)
	}
	if got := sampleColumns(fields, []int{1, 15, 65}); !slices.Equal(got, []int{1, 15, 65}) {
		t.Fatal(got)
	}
}
func TestRecognitionLabeledNotesStayInsideTheirBoundaries(t *testing.T) {
	rules := BuiltinDiscoveryRules()
	rules = append(rules, DiscoveryRule{Key: "company.dictionary", Version: 1, Kind: "dictionary", Target: "content", Category: "codes", Dictionary: []string{"13800138000"}})
	for i := range rules {
		rules[i] = prepareDiscoveryRule(rules[i])
	}
	f := DiscoveryField{Name: "memo", Type: "text"}
	discoveryFieldHits(&f, rules, []string{
		"记录：姓名＝张三，诊断结果＝肺炎；出生日期=2000-02-29。",
		`{"full_name":"赵小明","diagnosis":"急性支气管炎","dob":"1990/5/9"}`,
		"姓名＝张三先生；诊断结果＝肺炎调查报告；出生日期=2001-02-29。",
		"姓名：李四；姓名：张三；诊断结果=胃炎；账户余额：4.567",
		"联系：１３８００１３８０００；收件人：ａｂ＠ｅｘａｍｐｌｅ．ｔｅｓｔ",
		"１３８００１３８０００",
		strings.Repeat(" ", 245) + "１３８００１３８０００１",
	})
	if len(CorroboratedHits(f.Hits)) > 0 {
		t.Fatal("note treated as independent field evidence")
	}
	expected := map[string]int64{"inline_cn_person": 3, "inline_birthdate": 2, "inline_diagnosis_values": 3, "phone": 2, "email": 1}
	for _, h := range f.Hits {
		if want, ok := expected[h.Category]; ok {
			if h.MatchCount != want || h.ScannedCount != 7 {
				t.Errorf("wrong count for %s: %v", h.Category, h)
			}
			delete(expected, h.Category)
		}
		if strings.HasPrefix(h.Category, "inline_") {
			p, ok := MatchBuiltinHit(h)
			if !ok || CanApplyHit(p, h, true) {
				t.Errorf("inline label promoted to automatic evidence: %+v", p)
			}
		}
		if h.Category == "inline_balance" || h.RuleKey == "company.dictionary" {
			t.Errorf("matched incomplete token or altered an exact rule: %v", h)
		}
	}
	if len(expected) > 0 {
		t.Errorf("missing detections %v, got %v", expected, f.Hits)
	}
}

func TestRecognitionLongFilePrefixAndCSVDataRow(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("联系人　姓名＝李明，回拨１３８００１３８０００。"+strings.Repeat("文", 1500)+" fixture@example.invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.txt"), []byte(strings.Repeat(" ", 4085)+"138001380001"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.csv"), []byte("姓名=张三,出生日期=2000年1月1日\n"), 0600); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte("k"), 32)
	cfg := DiscoveryConfig{Provider: "local_files", Database: "demo", Scopes: []string{"."}, Rules: BuiltinDiscoveryRules()}
	raw, err := DiscoverLocalFiles(t.Context(), cfg, root, FileScanOptions{DigestKey: key})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ProjectDiscovery(cfg, raw, key)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, f := range out.Files {
		if f.MediaType == "txt" && (f.Coverage.Status != "partial" || f.Coverage.BytesScanned > 4096 || !slices.Contains(f.Coverage.Warnings, "unit_size_limit")) {
			t.Errorf("missing limit %v", f.Coverage)
		}
		for _, v := range f.Fields {
			for _, h := range v.Hits {
				counts[h.Category] += h.MatchCount
			}
		}
	}
	if counts["inline_cn_person"] != 2 || counts["inline_birthdate"] != 1 || counts["phone"] != 1 || counts["email"] != 0 {
		t.Errorf("unexpected prefix or header: %v", counts)
	}
	b, _ := json.Marshal(out)
	for _, x := range []string{"李明", "张三", "１３８", "13800138", "example.invalid", "2000年"} {
		if bytes.Contains(b, []byte(x)) {
			t.Fatalf("projected raw value %q", x)
		}
	}
}
func TestRecognitionExamplesUseRealGates(t *testing.T) {
	cases := RecognitionExamples()
	if len(cases) != 6 {
		t.Fatal("example count", len(cases))
	}
	for i, ex := range cases {
		if len(ex.Checks) != 12 {
			t.Fatal("combination coverage", ex.Title)
		}
		for _, check := range ex.Checks {
			if len(check.MatchedRows) != check.Rows {
				t.Fatal("wrong example length")
			}
			if i == 0 && check.Rows == 4 && !slices.Equal(check.MatchedRows, []bool{true, true, true, false}) {
				t.Fatal("profile row markers", check)
			}
			if i == 3 && check.Rows == 4 && !slices.Equal(check.MatchedRows, []bool{true, false, true, false}) {
				t.Fatal("mixed note row markers", check)
			}
			applied := false
			for _, h := range check.Matches {
				applied = applied || h.Automatic
				if h.Key == "builtin.metadata.personal" || h.Automatic && check.Rows == 0 {
					t.Fatal("unusable match", h)
				}
			}
			want := i == 0 && check.Comment && check.Rows == 4 || i == 1 && check.Name && check.Rows == 4 || i == 2 && check.Rows > 0
			if applied != want || i == 5 && len(check.Matches) > 0 {
				t.Errorf("%s unexpected grade %+v", ex.Title, check)
			}
			if check.Name && check.Comment && check.Rows == 4 {
				t.Log(ex.Title, check.Matches)
			}
		}
	}
}
