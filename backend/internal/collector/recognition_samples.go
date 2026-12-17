package collector

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// A column profile is a distribution, never a classification based on one
// ambiguous scalar. Only counts survive collection. The small distinct set,
// sample prefixes and actual labels never enter DiscoveryResult.
type columnProfile struct {
	code, name, family, grade, expression, criterion string
}

var columnProfiles = []columnProfile{
	{"cn_person", "中文姓名分布", "身份与联系", personal, `^([赵钱孙李周吴郑王冯陈褚卫蒋沈韩杨朱秦尤许何吕施张孔曹严华金魏陶姜戚谢邹喻柏窦章云苏潘葛范彭鲁韦昌马苗方俞任袁柳唐罗薛伍余米贝姚孟顾尹萧江童颜郭黄林徐邓梁宋胡杜叶高曾程蔡丁毛崔董廖肖贾陆汪戴田邱钟龙邵黎熊段石谭赖郝付龚夏万郁侯白傅雷易于卢贺邢向武文柴应兰汤毕费翟樊祝游翁阎缪申齐刘代蒙佟]|欧阳|司马|上官|诸葛|慕容|夏侯)[\p{Han}]{1,2}$`, "常见单姓或复姓加一至二字，排除常见地名、机构和业务短语。"},
	{"cn_address", "详细地址分布", "身份与联系", personal, `^[\p{Han}]{2,10}(省|市|自治区)[\p{Han}]{1,14}(区|县|市|镇|旗)[\p{Han}A-Za-z0-9-]{2,42}(路|街|道|巷|村|弄|号|栋|室|单元|大厦|小区)[\p{Han}A-Za-z0-9 -]{0,32}$`, "地区层级与街道、楼栋等详细位置同时出现。"},
	{"marital_values", "婚姻状况分布", "身份与联系", personal, `^(未婚|已婚|离异|离婚|再婚|丧偶|初婚|复婚|已婚有子女|已婚未育|已婚已育)$`, "识别明确的婚姻状况词，不采纳数字枚举。"},
	{"degree_values", "学历与学位分布", "人力与教育", personal, `^(小学|初中|高中|中专|专科|大专|大学专科|大学本科|本科|学士|学士学位|硕士|硕士研究生|博士|博士研究生|研究生|博士后)$`, "比对学历和学位词表，忽略单个学历名称。"},
	{"school_values", "教育机构名称分布", "人力与教育", internal, `^[\p{Han}（）]{2,28}(大学|学院|附属中学|中学|小学|幼儿园|中等专业学校|职业技术学校)([\p{Han}]{1,6}校区)?$`, "包含教育机构全称或校区名称。"},
	{"organization_values", "企业全称分布", "经营与财务", internal, `^[\p{Han}A-Za-z0-9（）()·]{2,50}(有限责任公司|有限公司|股份公司|集团公司|合伙企业|合作社|律师事务所)([\p{Han}]{1,12}分公司|（有限合伙）)?$`, "依据完整机构名称、企业组织形式和分公司后缀。"},
	{"bank_values", "金融机构及开户行分布", "金融与支付", internal, `^[\p{Han}]{2,20}(银行|农村信用合作社)(股份有限公司)?([\p{Han}]{1,25}(支行|分行|营业部|办事处))?$`, "识别银行和营业网点名称，无法单独证明账户归属。"},
	{"blood_values", "血型分布", "生物特征与医疗", sensitive, `^(A|B|AB|O)(型血|型|[+-]|型Rh[阳阴]性)$`, "要求血型附加型别或 Rh 标识，排除单个英文字母。"},
	{"diagnosis_values", "诊疗术语分布", "生物特征与医疗", sensitive, `^(急性|慢性|原发性|继发性|过敏性|轻度|中度|重度|病毒性|细菌性|[12一二]型)?(高血压|糖尿病|冠心病|肺炎|上呼吸道感染|支气管炎|哮喘|肾功能不全|胃炎|肝炎|肾炎|脑梗死|心肌梗死|心力衰竭|心律失常|贫血|甲状腺功能亢进|甲状腺功能减退|白血病|淋巴瘤|肺癌|肝癌|乳腺癌|胃癌|抑郁症|焦虑症|结核病|湿疹|鼻炎|咽炎|皮炎|偏头痛|骨质疏松|脂肪肝|高脂血症|痛风)$`, "多条记录符合诊疗术语词表，需区分疾病目录与个人病历。"},
	{"medical_codes", "疾病编码结构分布", "生物特征与医疗", sensitive, `^[A-TV-Z][0-9]{2}\.[0-9]{1,4}([xX][0-9]{1,3})?$`, "多行符合字母、两位数字与小数分段结构，需核对是否为疾病编码。"},
	{"medical_org", "医疗机构名称分布", "生物特征与医疗", internal, `^[\p{Han}（）]{2,36}(医院|妇幼保健院|卫生院|诊所|社区卫生服务中心|疾病预防控制中心|医疗中心)([\p{Han}]{1,8}院区)?$`, "识别医院、诊所及医疗服务机构全称。"},
	{"medication_values", "药品剂型分布", "生物特征与医疗", sensitive, `^[\p{Han}A-Z0-9]{3,28}(注射液|胶囊|缓释片|分散片|肠溶片|口服液|滴眼液|软膏|颗粒剂|混悬液|吸入剂|片剂|注射用粉针剂)([0-9.]+(mg|g|ml|mL))?$`, "按药品名称、剂型和规格组合识别，药品目录需人工区分。"},
	{"logistic_status", "物流签收状态分布", "物流与跨境贸易", internal, `^(已揽收|已发货|运输中|派送中|已签收|已拒收|已退回|待揽收|已妥投|转运中|快件异常|清关中|已入库|已出库)$`, "对照物流和履约状态词表。"},
	{"payment_method", "支付渠道分布", "金融与支付", internal, `^(支付宝|微信支付|银联支付|云闪付|银行转账|网银支付|现金支付|信用卡支付|借记卡支付|银行卡支付|对公转账|货到付款|余额支付|数字人民币)$`, "匹配交易渠道名称，不将支付方式视为交易账户。"},
	{"currency_values", "结算币种分布", "经营与财务", internal, `^(CNY|USD|EUR|HKD|JPY|GBP|CHF|AUD|CAD|SGD|KRW|RUB|THB|NZD|TWD|MOP|人民币|美元|欧元|港币|日元|英镑|新加坡元|澳大利亚元)$`, "对照常用币种代码和中文币名。"},
	{"domain_values", "域名及主机名分布", "研发与信息系统", internal, `^([a-zA-Z0-9][a-zA-Z0-9-]{0,62}\.){1,8}(com|cn|org|net|gov|edu|io|dev|cloud|ai|tech|internal|local|test|invalid|example)$`, "多条独立域名或主机名，排除纯数字地址。"},
	{"url_values", "网络资源路径分布", "研发与信息系统", internal, `^https?://[a-z0-9A-Z.-]+\.[A-Za-z]{2,32}(:[0-9]{1,5})?(/[^\s]*)?$`, "网址由协议、主机和可选路径组成，不保存路径或查询参数。"},
	{"object_store", "对象存储位置分布", "研发与信息系统", restricted, `^(s3|oss|cos|gs|obs|az|abfs)://[A-Za-z0-9_.-]{3,80}/[^\s]+$`, "匹配常用对象存储协议、存储桶与对象路径。"},
	{"inference_role", "对话角色分布", "人工智能与知识库", internal, `^(system|developer|user|assistant|tool|function)$`, "识别多种模型消息角色，单个用户角色词不作为证据。"},
}

var profilePatterns = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for _, p := range columnProfiles {
		out[p.code] = regexp.MustCompile(p.expression)
	}
	return out
}()

func matchProfileValue(code, value string) bool {
	re := profilePatterns[code]
	if re == nil || len(value) > 256 || !re.MatchString(value) {
		return false
	}
	if code == "cn_person" {
		for _, suffix := range []string{"省", "市", "县", "区", "村", "镇", "路", "街", "号", "元", "员", "局", "部", "行", "公司", "学校", "医院", "经理", "主任", "先生", "女士", "老师", "总监", "工号", "客户", "状态", "数据", "编号", "名称", "记录", "类型", "产品", "订单", "金额", "时间", "中心"} {
			if strings.HasSuffix(value, suffix) {
				return false
			}
		}
	}
	return true
}

func profileMeetsThreshold(count, scanned int64) bool {
	return count >= 3 && scanned >= count && count*5 >= scanned*3
}

func profileHit(rule DiscoveryRule, values []string, method string) (DiscoveryHit, bool) {
	h := DiscoveryHit{RuleKey: rule.Key, RuleVersion: rule.Version, Category: rule.Category, Method: method, Basis: "distribution"}
	distinct := make([]string, 0, 3)
	for _, value := range values {
		v := strings.TrimSpace(value)
		if v == "" || !utf8.ValidString(v) {
			continue
		}
		h.ScannedCount++
		// A truncated prefix cannot be evidence of a complete scalar.
		if len(value) > 256 || !matchProfileValue(rule.Category, v) {
			continue
		}
		h.MatchCount++
		if len(distinct) < 3 && !slices.Contains(distinct, v) {
			distinct = append(distinct, v)
		}
	}
	return h, len(distinct) >= 3 && profileMeetsThreshold(h.MatchCount, h.ScannedCount)
}

// Bound text to the existing customer-side prefix. Retain one extra rune
// only to distinguish a complete identifier from a truncated one.
func boundedValue(s string) string {
	if len(s) <= 256 {
		return s
	}
	n := 0
	for offset := range s {
		if n == 257 {
			return s[:offset]
		}
		n++
	}
	return s
}

func mergeValueBasis(basis, next string) string {
	if basis == "" || basis == next {
		return next
	}
	return "mixed"
}

// Sample matches count rows, not tokens. A repeated phone number and two
// different numbers inside one note both count as one matching row.
func sampleFieldContent(field *DiscoveryField, rules []DiscoveryRule, values []string) {
	if values == nil {
		return
	}
	values = values[:min(len(values), 200)]
	type sample struct {
		raw, value string
		canContain bool
		end        int
	}
	rows := make([]sample, 0, len(values))
	profileValues := make([]string, 0, len(values))
	for _, raw := range values {
		raw = boundedValue(raw)
		if !utf8.ValidString(raw) || strings.TrimSpace(raw) == "" {
			continue
		}
		normalized := normalizeSample(raw)
		value := strings.TrimSpace(normalized)
		end := len(value)
		if utf8.RuneCountInString(raw) > 256 {
			// The last rune belongs to the look-ahead. Do not trim the end.
			value = strings.TrimLeft(normalized, " \t\n\r")
			_, size := utf8.DecodeLastRuneInString(value)
			end = len(value) - size
		}
		profileValues = append(profileValues, normalized)
		rows = append(rows, sample{raw, value, strings.IndexAny(value, " \t\r\n:：,，=\"'<>;；()[]【】{}|/。") >= 0 || len(value) != utf8.RuneCountInString(value), end})
	}
	n := int64(len(rows))
	field.Sampled = &n
	if n == 0 {
		return
	}
	for _, rule := range rules {
		if rule.Target != "content" {
			continue
		}
		if strings.HasPrefix(rule.Key, "builtin.profile.") {
			if h, ok := profileHit(rule, profileValues, "bounded_customer_sample"); ok {
				field.Hits = append(field.Hits, h)
			}
			continue
		}
		builtin := strings.HasPrefix(rule.Key, "builtin.")
		h := DiscoveryHit{RuleKey: rule.Key, RuleVersion: rule.Version, Category: rule.Category, Method: "bounded_customer_sample"}
		for _, row := range rows {
			if !builtin {
				// Keep the custom rule's original scalar semantics and byte limit.
				if len(row.raw) <= 256 {
					h.ScannedCount++
					if discoveryMatch(rule, row.raw) {
						h.MatchCount++
					}
				}
				continue
			}
			h.ScannedCount++
			if row.end == len(row.value) && discoveryMatch(rule, row.value) {
				h.MatchCount++
				h.Basis = mergeValueBasis(h.Basis, "cell")
			} else if row.canContain && embeddedValueMatches(rule, row.value, row.end) {
				h.MatchCount++
				h.Basis = mergeValueBasis(h.Basis, "fragment")
			}
		}
		if h.MatchCount == 0 {
			continue
		}
		// Never sum two observations of the same rows. On equal counts
		// prefer the local pass: it excludes empty strings from the sample
		// and distinguishes whole values from fragments. PostgreSQL's
		// count(column) includes blanks, unlike the other connectors.
		if i := slices.IndexFunc(field.Hits, func(old DiscoveryHit) bool { return old.RuleKey == rule.Key }); i >= 0 {
			old := field.Hits[i]
			if h.MatchCount > old.MatchCount || h.MatchCount == old.MatchCount && old.Method == "source_aggregate" {
				field.Hits[i] = h
			}
		} else {
			field.Hits = append(field.Hits, h)
		}
	}
}

func metadataBasis(name, comment bool) string {
	switch {
	case name && comment:
		return "name_comment"
	case name:
		return "name"
	case comment:
		return "comment"
	}
	return ""
}

func objectSignals(rules []DiscoveryRule, name, comment string) []DiscoveryHit {
	byName, byComment := metadataIndexes(name), metadataIndexes(comment)
	if len(byName)+len(byComment) == 0 {
		return nil
	}
	var hits []DiscoveryHit
	for _, rule := range rules {
		if !strings.HasPrefix(rule.Key, "builtin.field.") {
			continue
		}
		basis := metadataBasis(fieldPolicyMatches(byName, rule.Key), fieldPolicyMatches(byComment, rule.Key))
		if basis != "" {
			hits = append(hits, DiscoveryHit{RuleKey: rule.Key, RuleVersion: rule.Version, Category: rule.Category, Method: "metadata", Basis: "table_" + basis, MatchCount: 1, ScannedCount: 1})
		}
	}
	return hits
}

// ValidHitBasis also protects historical projections, including snapshots
// from agents that did not distinguish a field name from its comment.
func ValidHitBasis(h DiscoveryHit) bool {
	if strings.HasPrefix(h.RuleKey, "builtin.profile.") {
		return (h.Method == "bounded_customer_sample" || h.Method == "bounded_local_file") && h.Basis == "distribution" && profileMeetsThreshold(h.MatchCount, h.ScannedCount)
	}
	if h.Basis == "" {
		return true
	}
	if !strings.HasPrefix(h.RuleKey, "builtin.") {
		return false
	}
	switch h.Method {
	case "metadata":
		return strings.HasPrefix(h.RuleKey, "builtin.field.") && slices.Contains([]string{"name", "comment", "name_comment", "table_name", "table_comment", "table_name_comment", "file_name", "header", "json_key"}, h.Basis)
	case "bounded_customer_sample", "bounded_local_file":
		return slices.Contains([]string{"cell", "fragment", "mixed"}, h.Basis)
	}
	return false
}

// Recognition links are intentionally explicit. Two policies in the same
// business family need not describe the same thing. The second flag permits
// automatic application ONLY with a matching same-column label and >=3/60%.
type signalLink struct {
	field  string
	paired bool
}

var contentLinks = map[string]signalLink{
	"email": {"mailbox", false}, "phone": {"telephone", false}, "national_id": {"national_id", false}, "financial_account": {"bank_card", false},
	"cn_mobile_grouped": {"telephone", false}, "cn_landline": {"telephone", true}, "international_phone": {"telephone", true},
	"passport_cn": {"passport", true}, "iban": {"bank_account", false}, "card_grouped": {"bank_card", false}, "uscc": {"company_identity", false},
	"ipv4": {"ip_address", true}, "ipv6": {"ip_address", true}, "mac": {"mac_address", true}, "imei": {"mobile_equipment", true},
	"plate_cn": {"license_plate", true}, "jwt": {"access_token", false}, "pem_private": {"private_key", false}, "bank_label": {"bank_account", false},
	"masked_mobile": {"telephone", false}, "masked_mail": {"mailbox", false}, "masked_document": {"national_id", false}, "masked_card": {"bank_card", false},
	"imsi_label": {"subscriber", false}, "iccid_label": {"subscriber", false}, "otp_label": {"otp", false},
	"health_record_label": {"patient_id", false}, "health_metric_label": {"vital_signs", false}, "payroll_label": {"salary", false},
	"waybill_label": {"delivery", false}, "policy_label": {"insurance", false},
	"cn_person": {"personal_name", true}, "cn_address": {"home_address", true}, "marital_values": {"marriage", true},
	"degree_values": {"education", true}, "organization_values": {"company_name", true}, "blood_values": {"vital_signs", true},
	"diagnosis_values": {"diagnosis", true}, "medical_codes": {"diagnosis", true}, "medication_values": {"prescription", true},
	"domain_values": {"host", true},
}

// CorroboratedHits is evaluated at ingestion from validated observations.
// An agent cannot declare corroboration, use a different field's label,
// substitute a custom rule, or turn an asset/table name into a column label.
func CorroboratedHits(hits []DiscoveryHit) map[string]bool {
	var fields map[string]bool
	for _, h := range hits {
		if !slices.Contains([]string{"name", "comment", "name_comment", "json_key", "header"}, h.Basis) {
			continue
		}
		if p, ok := MatchBuiltinHit(h); ok && p.Target == "metadata" {
			if fields == nil {
				fields = make(map[string]bool)
			}
			fields[p.Category] = true
		}
	}
	if len(fields) == 0 {
		return nil
	}
	var out map[string]bool
	for _, h := range hits {
		link, ok := contentLinks[h.Category]
		if !ok || !fields[link.field] {
			continue
		}
		if p, valid := MatchBuiltinHit(h); valid && p.Target == "content" {
			if out == nil {
				out = make(map[string]bool)
			}
			out[p.Key] = true
		}
	}
	return out
}

func CanApplyHit(p RecognitionPolicy, h DiscoveryHit, corroborated bool) bool {
	if p.Target != "content" {
		return false
	}
	return p.Automatic || p.PairedField != "" && corroborated && profileMeetsThreshold(h.MatchCount, h.ScannedCount)
}

// Preserve the 16-column read budget on wide tables. Reserve capacity for
// opaque columns and spread both selections over the source ordinal range.
// A field omitted from the budget must never be reported as a zero-hit scan.
func sampleColumns(fields []DiscoveryField, eligible []int) []int {
	const limit = 16
	if len(eligible) <= limit {
		return eligible
	}
	var known, opaque []int
	for _, i := range eligible {
		f := fields[i]
		if f.Sensitivity != "" || len(metadataIndexes(f.Name))+len(metadataIndexes(f.Comment)) > 0 {
			known = append(known, i)
		} else {
			opaque = append(opaque, i)
		}
	}
	selected := make([]int, 0, limit)
	spread := func(group []int, n int) {
		if n == 0 {
			return
		}
		if n == 1 {
			selected = append(selected, group[len(group)/2])
			return
		}
		for i := range n {
			selected = append(selected, group[i*(len(group)-1)/(n-1)])
		}
	}
	n := min(len(known), limit-min(len(opaque), 4))
	spread(known, n)
	spread(opaque, limit-n)
	slices.Sort(selected)
	return selected
}
