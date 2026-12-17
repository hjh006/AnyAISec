package collector

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A note, transcript or embedded JSON payload may carry both a label and a
// value while the column itself is opaque. Such pairs are one observation,
// never two independent votes or a substitute for a column profile.
var textLabels = map[string]string{
	"cn_person":           `真实姓名|联系人姓名|收件人姓名|姓名|full[ _-]?name|real[ _-]?name`,
	"cn_address":          `详细地址|家庭住址|现居地址|收货地址|通讯地址|home[ _-]?address|shipping[ _-]?address`,
	"marital_values":      `婚姻状况|婚姻状态|婚姻情况|婚否|marital[ _-]?status`,
	"degree_values":       `最高学历|学历|学位|education[ _-]?level|degree`,
	"school_values":       `毕业学校|毕业院校|就读学校|学校名称|school[ _-]?name|university`,
	"organization_values": `公司全称|企业名称|公司名称|任职单位|用人单位|company[ _-]?name|employer`,
	"bank_values":         `开户银行|开户行|收款银行|银行名称|bank[ _-]?name|bank[ _-]?branch`,
	"blood_values":        `血型|blood[ _-]?(type|group)`,
	"diagnosis_values":    `诊断结果|初步诊断|出院诊断|临床诊断|诊断|疾病名称|diagnosis|disease[ _-]?name`,
	"medical_codes":       `诊断编码|疾病编码|ICD[ _-]?10|icd[ _-]?code`,
	"medical_org":         `就诊医院|医疗机构名称|医院名称|住院医院|hospital[ _-]?name`,
	"medication_values":   `药品名称|药品通用名|用药名称|处方药|medication|drug[ _-]?name`,
	"logistic_status":     `物流状态|运输状态|快递状态|签收状态|delivery[ _-]?status|shipping[ _-]?status`,
	"payment_method":      `支付方式|支付渠道|付款方式|payment[ _-]?(method|channel)`,
	"currency_values":     `币种|结算货币|交易币种|currency|currency[ _-]?code`,
	"domain_values":       `域名|主机名|服务域名|host[ _-]?name|domain`,
	"url_values":          `回调地址|回调链接|资源链接|请求地址|callback[ _-]?url|request[ _-]?url`,
	"object_store":        `存储路径|存储桶地址|对象地址|object[ _-]?uri|bucket[ _-]?path`,
	"inference_role":      `对话角色|消息角色|message[ _-]?role|chat[ _-]?role`,
}

func labeledFormats() []formatPolicy {
	// Require an explicit separator. Quoted JSON property names and values
	// use the same detector as prose and log fields.
	const delim = `["'”]?[ \t]*[:：=][ \t]*["'“]?`
	pair := func(label, value string) string {
		return `^(?i:` + label + `)` + delim + `(?P<value>` + value + `)$`
	}
	out := []formatPolicy{
		{"inline_birthdate", "正文中的出生日期", "身份与联系", personal, pair(`出生日期|出生年月日|生日|date[ _-]?of[ _-]?birth|birth[ _-]?date|dob`, `(18|19|20)[0-9]{2}([-/.][0-9]{1,2}[-/.][0-9]{1,2}|年[0-9]{1,2}月[0-9]{1,2}日|[0-9]{4})`), "比对出生日期标签及完整日历日期，排除不存在的日期。", false},
		{"inline_staff_id", "正文中的员工编号", "人力与教育", personal, pair(`员工编号|职员工号|员工工号|工号|employee[ _-]?(id|no)|staff[ _-]?id`, `[A-Za-z]{0,6}[-_]?[0-9]{4,12}`), "在明确的员工编号标签后检查字母前缀和编号。", false},
		{"inline_student_id", "正文中的学号", "人力与教育", personal, pair(`学生学号|学生编号|学号|student[ _-]?(id|no)`, `[A-Za-z]{0,4}[0-9]{6,20}`), "检查学号标签和编号，排除无标签的数字。", false},
		{"inline_balance", "正文中的账户余额", "金融与支付", sensitive, pair(`可用余额|账户余额|银行卡余额|存款余额|account[ _-]?balance|available[ _-]?balance`, `[¥￥$]?-?([0-9]{1,13}|[0-9]{1,3}(,[0-9]{3}){1,4})(\.[0-9]{1,2})?(元|CNY|USD|HKD)?`), "核对明确的账户余额标签与带符号、货币或小数的金额。需区分个人与企业账户。", false},
		{"inline_flight", "正文中的航班号", "位置与出行", internal, pair(`航班号|航班编号|乘坐航班|flight[ _-]?(no|number)`, `([A-Z][A-Z0-9]|[0-9][A-Z])[ -]?[0-9]{2,4}[A-Z]?`), "航空公司代码及航班编号需与航班标签同时出现，不能证明具体人员行程。", false},
	}
	for _, p := range columnProfiles {
		label, ok := textLabels[p.code]
		if !ok {
			continue
		}
		pattern := strings.TrimSuffix(strings.TrimPrefix(p.expression, "^"), "$")
		pattern = strings.ReplaceAll(pattern, `[^\s]`, `[^\s"'，,;；<>}\]]`)
		name := strings.TrimSuffix(p.name, "分布")
		out = append(out, formatPolicy{"inline_" + p.code, "正文中的" + name, p.family, p.grade,
			pair(label, pattern), "在一段文字内同时匹配明确的中英文标签和" + name + "，可识别带引号的键值对。", false})
	}
	return out
}

func matchLabeledFormat(code, value string) bool {
	re := formatPatterns[code]
	match := re.FindStringSubmatchIndex(value)
	if match == nil {
		return false
	}
	i := re.SubexpIndex("value") * 2
	token := value[match[i]:match[i+1]]
	profile := strings.TrimPrefix(code, "inline_")
	if _, ok := textLabels[profile]; ok {
		return matchProfileValue(profile, token)
	}
	if profile == "birthdate" {
		for _, layout := range []string{"2006-1-2", "2006/1/2", "2006.1.2", "2006年1月2日", "20060102"} {
			if _, err := time.Parse(layout, token); err == nil {
				return true
			}
		}
		return false
	}
	return true
}

func labeledTokenEnds(code, suffix string) bool {
	r, n := utf8.DecodeRuneInString(suffix)
	if suffix == "" || unicode.IsSpace(r) || strings.ContainsRune("，；。！？、;!?|)}]】”’\"'<>", r) {
		return true
	}
	if r == '.' || r == ',' {
		next, _ := utf8.DecodeRuneInString(suffix[n:])
		return !unicode.IsDigit(next) && !(r == '.' && code == "inline_domain_values" && unicode.IsLetter(next))
	}
	return false
}

// Normalize common input-method variants only for built-ins. Keep original
// input and byte limits for exact customer dictionaries and regular expressions.
func normalizeSample(value string) string {
	for _, c := range value {
		if c >= 0xff01 && c <= 0xff5e || c == 0x3000 {
			return strings.Map(func(r rune) rune {
				switch {
				case r == 0x3000:
					return ' '
				case r >= 0xff01 && r <= 0xff5e && r != '（' && r != '）':
					return r - 0xfee0
				}
				return r
			}, value)
		}
	}
	return value
}
