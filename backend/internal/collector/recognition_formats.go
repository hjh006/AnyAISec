package collector

import (
	"math"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

type formatPolicy struct {
	code, name, family, grade, pattern, criterion string
	automatic                                     bool
}

// Low-specificity formats deliberately produce review candidates only. Even
// a mathematically valid identifier is not evidence of a real person or account.
var formatPolicies = append([]formatPolicy{
	{"cn_mobile_grouped", "分段手机号码", "身份与联系", personal, `^(\+86[ -]?)?1[3-9][0-9][ -][0-9]{4}[ -][0-9]{4}$`, "按 3、4、4 分段，去掉分隔符后复核大陆手机号格式。", true},
	{"cn_landline", "国内固定电话", "身份与联系", personal, `^(0[1-9][0-9]{1,2}-[0-9]{7,8}|\(0[1-9][0-9]{1,2}\)[0-9]{7,8})(-[0-9]{1,6})?$`, "区号与本地号码分段，可含分机号。", false},
	{"international_phone", "国际电话号码", "身份与联系", personal, `^\+[1-9][0-9]{7,14}$`, "以加号开头的国际号码候选，排除重复的大陆手机格式。", false},
	{"passport_cn", "普通护照号码候选", "身份与联系", sensitive, `^[EeGg][A-Za-z0-9][0-9]{7}$`, "按常见护照号结构匹配，需结合证件字段核对。", false},
	{"cn_postcode", "中国邮政编码候选", "身份与联系", personal, `^(邮编|邮政编码)[：: ]?[0-9]{6}$`, "仅接受带邮编标签的六位数字，排除独立流水号。", false},
	{"iban", "国际银行账户号码", "金融与支付", sensitive, `^[A-Za-z]{2}[0-9]{2}([ ]?[A-Za-z0-9]{4}){2,7}[ ]?[A-Za-z0-9]{0,3}$`, "去空格、检查长度与校验位，再执行 MOD 97 校验。", true},
	{"card_grouped", "分段银行卡号", "金融与支付", sensitive, `^[1-9][0-9]{3}([ -][0-9]{4}){3}([ -][0-9]{1,3})?$`, "去掉分组空格或短线，再执行银行卡 Luhn 校验。", true},
	{"swift_bic", "银行 SWIFT / BIC 候选", "金融与支付", internal, `^(BIC|SWIFT)[：: ]+[A-Z]{6}[A-Z0-9]{2}([A-Z0-9]{3})?$`, "标识前缀加 8 位或 11 位机构代码。", false},
	{"uscc", "统一社会信用代码", "经营与财务", internal, `^[1-9A-HJ-NPQRTUWXY][0-9A-HJ-NPQRTUWXY][0-9]{6}[0-9A-HJ-NPQRTUWXY]{10}$`, "检查 18 位字符集与行政区划位结构，按 31 进制加权校验。", true},
	{"invoice_label", "发票号码格式", "经营与财务", internal, `^发票号码[：: ]?([0-9]{8}|[0-9]{20})$`, "要求发票号码标签，排除相同位数的订单编号。", false},
	{"ipv4", "IPv4 地址", "账号与设备", personal, `^([0-9]{1,3}\.){3}[0-9]{1,3}$`, "用地址解析器复核四段范围，网络地址是否指向个人需复核。", false},
	{"ipv6", "IPv6 地址", "账号与设备", personal, `^[A-Fa-f0-9:]{2,39}$`, "复核完整或压缩 IPv6 地址，排除时间和普通十六进制串。", false},
	{"mac", "网卡硬件地址", "账号与设备", personal, `^([0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}$`, "六组十六进制字节，要求分隔符一致，排除全零和广播地址。", false},
	{"imei", "移动设备串号", "账号与设备", personal, `^[0-9]{15}$`, "15 位数字并通过 Luhn 校验，仅提示设备标识可能性。", false},
	{"plate_cn", "机动车号牌", "位置与出行", personal, `^[京津沪渝冀豫云辽黑湘皖鲁新苏浙赣鄂桂甘晋蒙陕吉闽贵粤青藏川宁琼][A-HJ-NP-Z][A-HJ-NP-Z0-9]{5,6}$`, "识别省份简称与普通或新能源号牌结构。", false},
	{"vin", "车辆识别代号格式", "位置与出行", personal, `^[A-HJ-NPR-Z0-9]{8}[0-9X][A-HJ-NPR-Z0-9]{4}[0-9]{4}$`, "17 位车架号结构，排除纯数字与易混字母。", false},
	{"geo_pair", "经纬度数值对", "位置与出行", sensitive, `^-?[0-9]{1,3}\.[0-9]{4,10} *[,，] *-?[0-9]{1,3}\.[0-9]{4,10}$`, "检查两个有精度的小数及经纬度范围，坐标归属需复核。", false},
	{"jwt", "签名令牌结构", "身份鉴别与密钥", restricted, `^eyJ[A-Za-z0-9_-]{6,}\.eyJ[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{16,}$`, "三段式编码结构，仅识别形态，不读取载荷或验证签名。", false},
	{"pem_private", "私钥文件标记", "身份鉴别与密钥", restricted, `^-----BEGIN (RSA |EC |OPENSSH |ENCRYPTED |DSA )?PRIVATE KEY-----$`, "匹配私钥头部标记，不提取密钥材料，不匹配公开证书。", true},
	{"bcrypt", "口令哈希格式", "身份鉴别与密钥", restricted, `^\$2[aby]\$(0[4-9]|[12][0-9]|3[01])\$[./a-zA-Z0-9]{53}$`, "核对 bcrypt 格式前缀、参数范围与编码长度。", true},
	{"argon2", "Argon2 口令哈希", "身份鉴别与密钥", restricted, `^\$argon2(id|i|d)\$v=[0-9]{2}\$m=[0-9]+,t=[0-9]+,p=[0-9]+\$[A-Za-z0-9+/]{8,}\$[A-Za-z0-9+/]{16,}$`, "识别参数和两段编码结构，不对摘要进行还原。", true},
	{"bank_label", "收款账户标签", "金融与支付", sensitive, `^(收款账号|开户账号|结算账户)[：: ]+[0-9]{10,25}$`, "要求明确的账户标签，需核对主体和开户用途。", false},
	{"masked_mobile", "掩码手机号", "身份与联系", personal, `^1[3-9][0-9]\*{4}[0-9]{4}$`, "识别保留前三位和后四位的手机号，掩码不代表已完成匿名化。", false},
	{"masked_document", "掩码身份证件", "身份与联系", personal, `^[1-9][0-9]{5}\*{8}[0-9]{3}[0-9Xx]$`, "检查地区段、掩码长度与末四位，隐去的部分无法校验。", false},
	{"masked_card", "掩码支付卡", "金融与支付", personal, `^([1-9][0-9]{3}\*{8,11}|[1-9][0-9]{5}\*{6,9})[0-9]{4}$`, "检查支付卡常见遮挡结构，保留头尾数字，仅作为线索。", false},
	{"masked_mail", "掩码电子邮箱", "身份与联系", personal, `^[A-Za-z0-9._-]{1,16}\*{2,}[A-Za-z0-9._-]{0,8}@[A-Za-z0-9.-]+\.[A-Za-z]{2,20}$`, "检查部分遮挡的用户名和邮件域名。", false},
	{"phone_extension", "分机与内线", "身份与联系", internal, `^(分机号|内线号码|分机号码)[：: ]+[0-9]{3,6}$`, "需要明确的内线或分机标签，忽略独立短号。", false},
	{"wireless_label", "无线网络标识", "通信与数字服务", internal, `^(?i:ssid|wifi名称|无线网络名称)[：:= ]+[A-Za-z0-9_-]{2,32}$`, "仅识别带无线网络名称标签的标识。", false},
	{"imsi_label", "移动用户标识格式", "通信与数字服务", personal, `^(?i:IMSI)[：:= ]+[0-9]{14,15}$`, "要求移动用户标识标签，排除普通长数字。", false},
	{"iccid_label", "移动卡序列号格式", "通信与数字服务", personal, `^(?i:ICCID)[：:= ]+89[0-9]{16,18}$`, "要求卡标识标签与 89 前缀，仅识别常见数字结构。", false},
	{"device_uuid", "设备 UUID 标识", "账号与设备", personal, `^(?i:android_id|device_id|idfa|oaid|gaid|设备标识)[：:= ]+[a-fA-F0-9]{8}-[a-fA-F0-9]{4}(-[a-fA-F0-9]{4}){2}-[a-fA-F0-9]{12}$`, "限定设备和广告标识字段中的 UUID 结构，排除普通对象主键。", false},
	{"ip_range", "网络地址段", "研发与信息系统", restricted, `^[0-9a-fA-F.:]{2,45}/[0-9]{1,3}$`, "使用网络前缀解析器核对地址与掩码位数，需确认网络归属。", false},
	{"db_userinfo", "含身份信息的数据库连接串", "身份鉴别与密钥", restricted, `^(?i:postgres|postgresql|mysql|mongodb|redis|amqp)://[^:@/[:space:]]{1,64}:[^@/[:space:]]{1,96}@[A-Za-z0-9_.-]{1,100}(:[0-9]{1,5})?(/[A-Za-z0-9_.-]*)?$`, "检查常见连接串是否同时包含用户、口令位置与目标主机，仅统计命中。", false},
	{"auth_header", "认证请求头", "身份鉴别与密钥", restricted, `^(?i:authorization)[：: ]+(?i:bearer|basic) +[A-Za-z0-9_.~+/-]{12,200}={0,2}$`, "要求认证头名称、方案和非空令牌结构，需排除文档占位符。", false},
	{"otp_label", "带标签的一次性验证码", "身份鉴别与密钥", restricted, `^(动态验证码|短信验证码|一次性验证码|验证码为|验证码是|OTP)[：: =]*[0-9]{4,8}$`, "要求明确验证标签，不匹配独立短数字。", false},
	{"license_label", "驾驶证档案号格式", "身份与联系", sensitive, `^(驾驶证档案编号|驾驶证档案号)[：: ]+[0-9]{12}$`, "检查带驾驶证档案标签的十二位编号，不能验证证件有效性。", false},
	{"health_record_label", "就诊与病案编号格式", "生物特征与医疗", sensitive, `^(病案号|病历号|门诊号|住院号|就诊号|患者编号)[：: ]+[A-Za-z0-9-]{4,24}$`, "要求就诊或病案标签与受限长度的字母数字编号。", false},
	{"health_metric_label", "血压记录格式", "生物特征与医疗", sensitive, `^(血压|收缩压/舒张压|BP)[：: ]+[0-9]{2,3}/[0-9]{2,3} *(?i:mmHg)$`, "要求血压标签、两段数字和单位，只识别记录形态。", false},
	{"payroll_label", "薪酬明细格式", "人力与教育", sensitive, `^(实发工资|应发工资|工资总额|年终奖金|税后工资)[：: ]+[¥￥]?[0-9]{1,10}(\.[0-9]{1,2})?元?$`, "匹配薪酬标签和金额，需结合个人明细或汇总范围判断。", false},
	{"waybill_label", "运单与快递编号格式", "物流与跨境贸易", personal, `^(快递单号|运单号码|运单号|物流单号)[：: ]+[A-Za-z0-9-]{8,32}$`, "要求运单标签，排除无上下文的流水号。", false},
	{"contract_label", "合同编号格式", "经营与财务", internal, `^(合同编号|合同号|协议编号)[：: ]+[A-Za-z0-9_/-]{5,48}$`, "要求合同或协议标签与业务编号。", false},
	{"policy_label", "保险凭证编号格式", "金融与支付", sensitive, `^(保险单号|保单号|保单号码|理赔号)[：: ]+[A-Za-z0-9-]{6,32}$`, "匹配明确的保险标签，仍需区分个人与机构主体。", false},
}, labeledFormats()...)

var formatPatterns = func() map[string]*regexp.Regexp {
	m := make(map[string]*regexp.Regexp, len(formatPolicies))
	for _, f := range formatPolicies {
		m[f.code] = regexp.MustCompile(f.pattern)
	}
	return m
}()

var noGroups = strings.NewReplacer(" ", "", "-", "")

func validCoordinates(value string) bool {
	a, b, ok := strings.Cut(strings.ReplaceAll(value, "，", ","), ",")
	x, ex := strconv.ParseFloat(strings.TrimSpace(a), 64)
	y, ey := strconv.ParseFloat(strings.TrimSpace(b), 64)
	return ok && ex == nil && ey == nil && math.Abs(x) <= 180 && math.Abs(y) <= 180 && (math.Abs(x) <= 90 || math.Abs(y) <= 90)
}

func matchRecognitionFormat(code, value string) bool {
	re, ok := formatPatterns[code]
	if !ok || len(value) > 256 {
		return false
	}
	if strings.HasPrefix(code, "inline_") {
		return matchLabeledFormat(code, value)
	}
	if !re.MatchString(value) {
		return false
	}
	switch code {
	case "cn_mobile_grouped":
		return dataformat.Matches("phone", noGroups.Replace(value))
	case "international_phone":
		return !dataformat.Matches("phone", value)
	case "card_grouped":
		return dataformat.Matches("financial_account", noGroups.Replace(value))
	case "uscc":
		const alphabet = "0123456789ABCDEFGHJKLMNPQRTUWXY"
		total, weight := 0, 1
		for i := 0; i < 17; i++ {
			n := strings.IndexByte(alphabet, value[i])
			if n < 0 {
				return false
			}
			total += n * weight
			weight = weight * 3 % 31
		}
		return value[2:8] != "000000" && value[17] == alphabet[(31-total%31)%31]
	case "iban":
		number := strings.ToUpper(strings.ReplaceAll(value, " ", ""))
		if len(number) < 15 || len(number) > 34 || number[2:4] < "02" || number[2:4] > "98" {
			return false
		}
		rem := 0
		for _, c := range number[4:] + number[:4] {
			if c >= 'A' {
				rem = (rem*100 + int(c-'A') + 10) % 97
			} else {
				rem = (rem*10 + int(c-'0')) % 97
			}
		}
		return rem == 1
	case "ip_range":
		_, err := netip.ParsePrefix(value)
		return err == nil
	case "ipv4", "ipv6":
		addr, err := netip.ParseAddr(value)
		return err == nil && (code == "ipv4" && addr.Is4() || code == "ipv6" && addr.Is6() && !addr.IsUnspecified())
	case "mac":
		octets := strings.Split(strings.ToLower(value), value[2:3])
		return len(octets) == 6 && strings.Join(octets, "") != "000000000000" && strings.Join(octets, "") != "ffffffffffff"
	case "imei":
		return dataformat.ValidLuhn(value)
	case "vin":
		return strings.ContainsAny(value, "ABCDEFGHJKLMNPRSTUVWXYZ")
	case "geo_pair":
		return validCoordinates(value)
	}
	return true
}
