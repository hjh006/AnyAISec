package collector

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestRecognitionCatalogContract(t *testing.T) {
	policies, rules := RecognitionPolicies(), BuiltinDiscoveryRules()
	if len(policies) != len(rules) || len(rules) < 300 {
		t.Fatalf("incomplete catalog: %d policies, %d rules", len(policies), len(rules))
	}
	refs := slices.Clone(rules)
	families := map[string]bool{}
	aliases, formats, automatic := 0, 0, 0
	for i, p := range policies {
		r := rules[i]
		families[p.Family] = true
		if !ValidDiscoveryRuleRef(r) || ValidateDiscoveryRule(r) != nil || p.Name == "" || p.Family == "" || p.Criterion == "" || p.Key != r.Key || p.Name != r.Name || p.Target != r.Target || !IsRecognitionCategory(p.Category) {
			t.Errorf("invalid policy %s", p.Key)
		}
		if p.Automatic {
			automatic++
			if r.Target != "content" {
				t.Errorf("metadata authorized as content %s", r.Key)
			}
		}
		if p.Target == "content" {
			formats++
		}
		if !slices.Contains([]string{"business", "personal", "sensitive_personal"}, p.DataCategory) || !slices.Contains([]string{"internal", "confidential"}, p.BusinessLevel) || p.DataCategory == "sensitive_personal" && p.BusinessLevel != "confidential" {
			t.Errorf("missing grade for %s", p.Key)
		}
		refs[i].Expression, refs[i].Name = "", ""
		for _, alias := range p.Aliases {
			aliases++
			if strings.HasPrefix(p.Key, "builtin.field.") {
				hits := RecognizeMetadata(alias)
				if len(hits) != 1 || hits[0].Key != p.Key {
					t.Errorf("ambiguous field %s %q: %v", p.Key, alias, hits)
				}
			}
			if !discoveryMatch(r, alias) {
				t.Errorf("%s can't recognize %q", r.Key, alias)
			}
		}
	}
	if len(families) < 21 || aliases < 2400 || formats < 89 || automatic < 11 {
		t.Fatal("catalog coverage regressed")
	}
	t.Logf("%d policies, %d families, %d aliases, %d formats, %d auto-applicable", len(policies), len(families), aliases, formats, automatic)
	got, err := ResolveLocalDiscoveryRules(refs, "")
	if err != nil || !slices.EqualFunc(got, rules, func(a, b DiscoveryRule) bool { return a.Key == b.Key && a.Expression == b.Expression }) {
		t.Fatalf("agent could not recover detectors: %v", err)
	}
	refs[6].Version++
	if _, err = ResolveLocalDiscoveryRules(refs, ""); err == nil {
		t.Fatal("agent accepted unknown built-in version")
	}
	policies[4].Aliases[0] = "changed"
	if RecognitionPolicies()[4].Aliases[0] == "changed" {
		t.Fatal("caller mutated global catalog")
	}
}

func TestRecognitionBilingualSignalsAndProjection(t *testing.T) {
	for name, expected := range map[string]string{
		"clientPassportNo": "passport", "PAYMENT_ACCOUNT": "payment_account", "manager_salary": "salary", "供应商采购单价": "procurement",
		"employment.medicalRecord": "medical_record", "患者门诊病历": "medical_record", "员工银行卡号": "bank_card", "medical.deviceFingerprint": "device",
		"RAG_document_chunk": "knowledge", "prod.dbPassword": "connection", "buyer.contactPhone": "telephone", "财务报表": "financial_report", "route.locationHistory": "trajectory",
		"客户手机号码状态": "", "持卡人银行卡是否有效": "", "邮箱掩码": "", "监管手机号标志": "", "联系邮箱_status": "",
		"员工婚姻状态": "marriage", "仓库库存数量": "inventory", "person_blood_type": "vital_signs",
		"email_verified_at": "", "mobilePhoneStatus": "", "total_salary_count": "", "passwordResetTime": "", "has_access_token": "", "hotel": "", "id": "", "name": "", "amount": "", "key": "", "创建时间": "", "手机号验证状态": "", "密码更新时间": "", "是否采集人脸特征": "", "不含银行卡号": "",
	} {
		got := RecognizeMetadata(name)
		if expected == "" && len(got) > 0 || expected != "" && !slices.ContainsFunc(got, func(p RecognitionPolicy) bool { return p.Category == expected }) {
			t.Errorf("unexpected match: %q => %v", name, got)
		}
	}
	field := DiscoveryField{Name: "pseudonymous_field", Type: "text", Comment: "客户的门诊病历"}
	discoveryFieldHits(&field, BuiltinDiscoveryRules(), nil)
	if len(field.Hits) != 1 || field.Hits[0].RuleKey != "builtin.field.medical_record" || field.Hits[0].Method != "metadata" {
		t.Fatalf("unexpected hits: %+v", field.Hits)
	}
	cfg := DiscoveryConfig{Database: "fixture", Provider: "mysql"}
	result, err := ProjectDiscovery(cfg, DiscoveryResult{Tables: []DiscoveryTable{{Database: "fixture", Schema: "fixture", Name: "private-source", Fields: []DiscoveryField{field}}}}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	if bytes.Contains(raw, []byte(field.Comment)) || bytes.Contains(raw, []byte(field.Name)) || !bytes.Contains(raw, []byte("builtin.field.medical_record")) {
		t.Fatal("expected signals only")
	}
	result.Tables[0].Fields[0].Hits[0].Method = "bounded_customer_sample"
	if ValidateProjectedDiscovery(cfg, result) == nil {
		t.Fatal("metadata impersonated content")
	}
}

func TestRecognitionFormatsAndFileBoundaries(t *testing.T) {
	pairs := map[string][2]string{
		"inline_birthdate":           {"出生日期：2000年2月29日", "生日=2001-02-29"},
		"inline_staff_id":            {"员工编号：HR-1907", "部门编号：HR-1907"},
		"inline_student_id":          {"学号=ST20260102", "student_id=123"},
		"inline_balance":             {"账户余额：￥7,400.15元", "账户余额：7.865"},
		"inline_flight":              {"航班号=CA1234", "航班号=AA00000"},
		"inline_cn_person":           {"姓名=李明", "姓名=王经理"},
		"inline_cn_address":          {"家庭住址：北京市海淀区文三路18号", "家庭住址=北京市"},
		"inline_marital_values":      {"婚姻状况：已婚", "婚姻状况=01"},
		"inline_degree_values":       {"education_level=硕士研究生", "学位=无"},
		"inline_school_values":       {"毕业院校: 示例大学", "毕业院校: 北京"},
		"inline_organization_values": {"公司名称=示例科技有限公司", "单位=公司"},
		"inline_bank_values":         {"开户银行=示例银行南城支行", "开户行=已更新"},
		"inline_blood_values":        {"血型=AB型", "血型=ABCD"},
		"inline_diagnosis_values":    {`diagnosis":"急性支气管炎`, "诊断=尚未就诊"},
		"inline_medical_codes":       {"诊断编码：A12.3", "疾病编码=1234"},
		"inline_medical_org":         {"就诊医院=海市示例医院", "就诊医院=例行检查"},
		"inline_medication_values":   {"药品名称=示例药注射液", "用药名称=未用药"},
		"inline_logistic_status":     {"物流状态=已签收", "物流状态=1"},
		"inline_payment_method":      {"支付渠道=银行转账", "支付方式=30"},
		"inline_currency_values":     {"币种: CNY", "币种: ABCD"},
		"inline_domain_values":       {"域名：demo.example", "域名=256"},
		"inline_url_values":          {"回调地址: https://demo.invalid/test", "回调地址: 本地"},
		"inline_object_store":        {"对象地址=s3://test-bucket/example", "对象地址=没有对象"},
		"inline_inference_role":      {"对话角色: assistant", "角色: assistant"},
		"masked_mobile":              {"138****0000", "138***0000"},
		"masked_document":            {"110105********002X", "110105******002X"},
		"masked_card":                {"411111******1111", "411111**1111"},
		"masked_mail":                {"d***o@example.invalid", "d***o@example"},
		"phone_extension":            {"分机号 1234", "编号 1234"},
		"wireless_label":             {"SSID=example_guest", "name=example_guest"},
		"imsi_label":                 {"IMSI=460000000000001", "ID=460000000000001"},
		"iccid_label":                {"ICCID: 89000000000000000001", "ICCID: 81000000000000000001"},
		"device_uuid":                {"device_id=12345678-abcd-1234-8765-010203040506", "order_id=12345678-abcd-1234-8765-010203040506"},
		"ip_range":                   {"192.0.2.0/24", "192.0.2.0/37"},
		"db_userinfo":                {"postgresql://demo:example@db.invalid:5432/demo", "postgresql://db.invalid:5432/demo"},
		"auth_header":                {"Authorization: Bearer SYNTHETIC_VALUE_ONLY", "Authorization: Bearer"},
		"otp_label":                  {"短信验证码：000000", "编号：000000"},
		"license_label":              {"驾驶证档案号 123456789012", "档案号 123456789012"},
		"health_record_label":        {"病案号：DEMO0001", "编号：DEMO0001"},
		"health_metric_label":        {"血压：120/80 mmHg", "指标：120/80"},
		"payroll_label":              {"实发工资：￥1234.50元", "合计：1234.50元"},
		"waybill_label":              {"快递单号：DEMO12345678", "订单号：DEMO12345678"},
		"contract_label":             {"合同编号：DEMO/2026/01", "编号：DEMO/2026/01"},
		"policy_label":               {"保单号：DEMO0000001", "单号：DEMO0000001"},
		"cn_mobile_grouped":          {"138 0013 8000", "120 0013 8000"},
		"cn_landline":                {"010-12345678", "01012345678"},
		"international_phone":        {"+442079460123", "+8613800138000"},
		"passport_cn":                {"EA1234567", "A1234567"},
		"cn_postcode":                {"邮编：518000", "518000"},
		"iban":                       {"DE89 3704 0044 0532 0130 00", "DE88 3704 0044 0532 0130 00"},
		"card_grouped":               {"4111-1111-1111-1111", "4111-1111-1111-1112"},
		"swift_bic":                  {"SWIFT: ABCDGB2L", "ABCDGB2L"},
		"uscc":                       {"91350100M000100Y43", "91350100M000100Y44"},
		"invoice_label":              {"发票号码：12345678", "12345678"},
		"ipv4":                       {"192.0.2.1", "256.0.2.1"},
		"ipv6":                       {"2001:db8::1", "2001::db8::1"},
		"mac":                        {"02:12:34:56:78:ab", "02:12:34-56:78:ab"},
		"imei":                       {"490154203237518", "490154203237519"},
		"plate_cn":                   {"粤B12345", "粤B123"},
		"vin":                        {"1HGCM82633A004352", "11010119900301000"},
		"geo_pair":                   {"114.12345, 22.12345", "100.12345, 100.12345"},
		"jwt":                        {"eyJaaaaaaa.eyJbbbbbbb.cccccccccccccccc", "not.a.token"},
		"pem_private":                {"-----BEGIN PRIVATE KEY-----", "-----BEGIN CERTIFICATE-----"},
		"bcrypt":                     {"$2b$12$" + strings.Repeat("a", 53), "$2b$00$" + strings.Repeat("a", 53)},
		"argon2":                     {"$argon2id$v=19$m=1,t=1,p=1$aaaaaaaaaa$bbbbbbbbbbbbbbbb", "$argon2id$v=19$"},
		"bank_label":                 {"收款账号 123456789000", "123456789000"},
	}
	for _, p := range formatPolicies {
		pair, ok := pairs[p.code]
		if !ok {
			t.Errorf("no cases for %s", p.code)
			continue
		}
		rule := recognition.rules[recognition.keys["builtin.format."+p.code]]
		pos, neg := true, false
		out, err := CalibrateDiscoveryRule(RuleCalibrationInput{Rule: rule, Samples: []RuleCalibrationSample{{Value: pair[0], Expected: &pos}, {Value: pair[1], Expected: &neg}, {Value: strings.Repeat("x", 257)}}})
		if err != nil || out.TruePositive != 1 || out.TrueNegative != 1 || out.Scanned != 2 || !out.Outcomes[2].Skipped {
			t.Errorf("%s: %v, %v", p.code, out, err)
		}
		if !fileRuleMatches(prepareDiscoveryRule(rule), "测试 "+pair[0]+" 测试") {
			t.Errorf("file input missed %s", p.code)
		}
	}
}

func TestRecognitionBoundaries(t *testing.T) {
	for name, count := range map[string]int{"customerIdCardNo": 1, "student_id_number": 1, "员工姓名及联系电话": 2, "就诊记录及出院小结": 2, "员工编号与紧急联系人电话": 2} {
		if hits := RecognizeMetadata(name); len(hits) != count {
			t.Errorf("%q produced %v", name, hits)
		}
	}
	for key, values := range map[string][]string{
		"email":       {"d***o@example.invalid", "test..name@example.test", ".partial@example.test", "local@domain..test", "a@-invalid.test"},
		"phone":       {"138001380001", "x13800138000", "1***13800138000"},
		"format.ipv4": {"192.0.2.1.2", "999.0.2.1"},
	} {
		r := prepareDiscoveryRule(recognition.rules[recognition.keys["builtin."+key]])
		for _, v := range values {
			if discoveryMatch(r, v) || fileRuleMatches(r, "内容 "+v+" 结束") {
				t.Errorf("partial %s hit on %s", key, v)
			}
		}
	}
	for key, value := range map[string]string{"format.invoice_label": "发票号码：12345678901234567890", "email": "服务 user.name+tag@somewhere.example.test."} {
		if !fileRuleMatches(recognition.rules[recognition.keys["builtin."+key]], value+" 结束") {
			t.Errorf("file missed %s", key)
		}
	}
}

func BenchmarkRecognitionField(b *testing.B) {
	rules := BuiltinDiscoveryRules()
	for i := range rules {
		rules[i] = prepareDiscoveryRule(rules[i])
	}
	for b.Loop() {
		f := DiscoveryField{Name: "customer_payment_account", Comment: "第三方支付账号", Type: "varchar"}
		discoveryFieldHits(&f, rules, []string{"no-match", "4111 1111 1111 1111", "192.0.2.1"})
	}
}
