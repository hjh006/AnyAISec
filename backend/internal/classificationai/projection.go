package classificationai

import (
	"slices"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

// Unlike a rule match, a subject area alone is too ambiguous to classify.
// Expose only fixed vocabulary, never a substring, identifier or custom label.
var topicTerms = map[string][]string{
	"customer_service":        {"客户", "客服", "会员", "customer", "client", "member"},
	"patient_care":            {"患者", "医院", "门诊", "就诊", "医疗", "病人", "patient", "clinic", "hospital"},
	"banking":                 {"银行", "金融", "贷款", "授信", "借款", "bank", "loan", "credit"},
	"payments":                {"支付", "收款", "转账", "付款", "payment", "remittance"},
	"workforce":               {"员工", "招聘", "人力资源", "职工", "人事", "employee", "staff", "hr"},
	"education":               {"学生", "学籍", "教学", "学校", "考试", "student", "exam", "school"},
	"transport":               {"行程", "车辆", "乘客", "物流", "运输", "vehicle", "shipment", "passenger"},
	"identity":                {"身份", "实名", "证件", "认证", "identity", "authentication"},
	"operations":              {"工厂", "设备", "生产", "仓库", "库存", "采购", "inventory", "factory", "warehouse"},
	"artificial_intelligence": {"大模型", "知识库", "智能体", "推理", "训练", "llm", "rag", "embedding"},
	"technology":              {"系统", "研发", "日志", "网络", "配置", "security", "config", "network", "audit"},
	"sales":                   {"订单", "销售", "交易", "商品", "合同", "contract", "order", "sales", "transaction"},
}

func (m *Metadata) AddTopics(name string) {
	words := strings.FieldsFunc(strings.ToLower(name), func(c rune) bool { return c < 'a' || c > 'z' })
	for topic, terms := range topicTerms {
		for _, term := range terms {
			if term[0] >= 128 && strings.Contains(name, term) || slices.Contains(words, term) {
				m.Topics = append(m.Topics, topic)
				break
			}
		}
	}
	slices.Sort(m.Topics)
	m.Topics = slices.Compact(m.Topics)
}

func (m *Metadata) AddField(name, dataType string) {
	field := MetadataField{Name: "field-" + strconv.Itoa(len(m.Fields)+1)}
	if c := collector.MetadataSensitivity(name, dataType); c != "" {
		field.Categories = []string{c}
	}
	for _, p := range collector.RecognizeMetadata(name) {
		if len(field.Categories) < 9 && !slices.Contains(field.Categories, p.Category) {
			field.Categories = append(field.Categories, p.Category)
		}
	}
	m.Fields = append(m.Fields, field)
	m.AddTopics(name)
}

// SampleEvidence preserves enough context to distinguish one incidental
// fragment from a consistent column while withholding counts and values.
type SampleEvidence struct {
	Signal       string `json:"signal"`
	Source       string `json:"source"`
	Frequency    string `json:"frequency"`
	Corroborated bool   `json:"corroborated,omitempty"`
}

func (m *Metadata) AddSampleEvidence(h collector.DiscoveryHit, corroborated bool) {
	p, ok := collector.MatchBuiltinHit(h)
	if !ok || p.Target != "content" || !slices.Contains(m.Signals, p.Category) || len(m.Evidence) >= 20 {
		return
	}
	e := SampleEvidence{Signal: p.Category, Source: "cell", Corroborated: corroborated}
	switch h.Basis {
	case "mixed", "fragment", "distribution":
		e.Source = h.Basis
	}
	if h.Method == "source_aggregate" {
		e.Source = "aggregate"
	}
	switch {
	case h.MatchCount < 3:
		e.Frequency = "few"
	case h.MatchCount == h.ScannedCount:
		e.Frequency = "all"
	case h.MatchCount*5 >= h.ScannedCount*3:
		e.Frequency = "frequent"
	default:
		e.Frequency = "occasional"
	}
	if !slices.Contains(m.Evidence, e) {
		m.Evidence = append(m.Evidence, e)
	}
}
