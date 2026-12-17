package collector

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const RecognitionVersion = "scarlet-local-v3"

// RecognitionPolicy describes a detector. Only versioned rule references and
// bounded counts are needed outside the collector, never a matched value.
type RecognitionPolicy struct {
	PairedField   string   `json:"pairedField,omitempty"`
	Key           string   `json:"key"`
	Version       int      `json:"version"`
	Name          string   `json:"name"`
	Family        string   `json:"family"`
	Target        string   `json:"target"`
	Category      string   `json:"category"`
	DataCategory  string   `json:"dataCategory"`
	BusinessLevel string   `json:"businessLevel"`
	Automatic     bool     `json:"automatic"`
	Aliases       []string `json:"aliases,omitempty"`
	Criterion     string   `json:"criterion"`
}

type recognitionIndex struct {
	rules    []DiscoveryRule
	policies []RecognitionPolicy
	keys     map[string]int
	terms    map[string]int
	han      map[rune][]string
	maxWords int
}

func (idx *recognitionIndex) add(rule DiscoveryRule, family, grade, criterion string, automatic bool) {
	p := RecognitionPolicy{Key: rule.Key, Version: rule.Version, Name: rule.Name, Family: family,
		Target: rule.Target, Category: rule.Category, DataCategory: grade, BusinessLevel: "internal",
		Automatic: automatic, Criterion: criterion}
	if grade == restricted {
		p.DataCategory = "business"
	}
	if grade == sensitive || grade == restricted {
		p.BusinessLevel = "confidential"
	}
	n := len(idx.policies)
	if _, ok := idx.keys[p.Key]; ok {
		panic("duplicate recognition policy: " + p.Key)
	}
	idx.keys[p.Key] = n
	if p.Target == "metadata" {
		p.Aliases = strings.Split(rule.Expression, ",")
		if strings.HasPrefix(p.Key, "builtin.field.") {
			for _, alias := range p.Aliases {
				words := postgresNameWords(alias)
				term := strings.Join(words, "")
				idx.maxWords = max(idx.maxWords, len(words))
				if previous, ok := idx.terms[term]; ok {
					if previous != n {
						panic("ambiguous recognition alias: " + alias)
					}
					continue
				}
				idx.terms[term] = n
				if first, _ := utf8.DecodeRuneInString(term); unicode.Is(unicode.Han, first) {
					idx.han[first] = append(idx.han[first], term)
				}
			}
		}
	}
	idx.rules = append(idx.rules, rule)
	idx.policies = append(idx.policies, p)
}

func newRecognitionIndex() recognitionIndex {
	idx := recognitionIndex{keys: map[string]int{}, terms: map[string]int{}, han: map[rune][]string{}}
	for _, rule := range coreDiscoveryRules() {
		switch rule.Category {
		case "email", "phone":
			idx.add(rule, "身份与联系", personal, "完整值匹配联系格式，不能证明地址或号码归属。", true)
		case "national_id":
			idx.add(rule, "身份与联系", sensitive, "核对 18 位号码结构与加权校验位。", true)
		case "financial_account":
			idx.add(rule, "金融与支付", sensitive, "核对卡号长度与 Luhn 校验位，排除重复数字。", true)
		default:
			idx.add(rule, "身份与联系", personal, "兼容早期宽匹配，仅供核对，不单独用于定级。", false)
		}
	}
	for _, f := range formatPolicies {
		r := DiscoveryRule{Key: "builtin.format." + f.code, Version: 1, Name: f.name, Category: f.code, Target: "content", Kind: "regexp", Expression: f.pattern}
		idx.add(r, f.family, f.grade, f.criterion, f.automatic)
	}
	for _, f := range columnProfiles {
		r := DiscoveryRule{Key: "builtin.profile." + f.code, Version: 1, Name: f.name, Category: f.code, Target: "content", Kind: "regexp", Expression: f.expression}
		idx.add(r, f.family, f.grade, f.criterion+" 至少 3 个不同值命中，且命中率达到 60%。", false)
	}
	for _, family := range fieldFamilies {
		for _, f := range family.policies {
			r := DiscoveryRule{Key: "builtin.field." + f.code, Version: 1, Name: f.name, Category: f.code, Target: "metadata", Kind: "keyword", Expression: f.terms}
			idx.add(r, family.name, f.grade, "拆分驼峰与分隔符，匹配中英文名称或注释，排除常见状态、计数与时间字段。", false)
		}
	}
	for i, p := range idx.policies {
		if link, ok := contentLinks[p.Category]; ok && link.paired && p.Target == "content" && !p.Automatic {
			n, known := idx.keys["builtin.field."+link.field]
			if !known {
				panic("unknown supporting field " + link.field)
			}
			idx.policies[i].PairedField = idx.policies[n].Name
		}
	}
	return idx
}

var recognition = newRecognitionIndex()

// Only fixed, shipped codes may be projected to reports or to a model. In
// particular, a workspace's custom category string is not a trusted signal.
func IsRecognitionCategory(category string) bool {
	for _, prefix := range []string{"builtin.field.", "builtin.format.", "builtin.profile.", "builtin."} {
		if i, ok := recognition.keys[prefix+category]; ok && recognition.policies[i].Category == category {
			return true
		}
	}
	return category == "personal_information" || category == "address" || category == "credential"
}

func BuiltinDiscoveryRules() []DiscoveryRule {
	// Callers prepare the rules or append workspace rules in place.
	return slices.Clone(recognition.rules)
}

func RecognitionPolicies() []RecognitionPolicy {
	out := slices.Clone(recognition.policies)
	for i := range out {
		out[i].Aliases = slices.Clone(out[i].Aliases)
	}
	return out
}

func RecognitionPolicyFor(key string, version int, category string) (RecognitionPolicy, bool) {
	i, ok := recognition.keys[key]
	if !ok {
		return RecognitionPolicy{}, false
	}
	p := recognition.policies[i]
	if p.Version != version || p.Category != category {
		return RecognitionPolicy{}, false
	}
	p.Aliases = nil
	return p, true
}

// MatchBuiltinHit keeps a customer label (even one named like a built-in)
// and a metadata-only match from being promoted to a content observation.
func MatchBuiltinHit(h DiscoveryHit) (RecognitionPolicy, bool) {
	p, ok := RecognitionPolicyFor(h.RuleKey, h.RuleVersion, h.Category)
	if !ok || !ValidHitBasis(h) || h.MatchCount <= 0 || h.ScannedCount < h.MatchCount || h.ScannedCount > 200 {
		return RecognitionPolicy{}, false
	}
	switch h.Method {
	case "metadata":
		ok = p.Target == "metadata" && h.ScannedCount == 1
	case "bounded_customer_sample", "bounded_local_file":
		ok = p.Target == "content"
	case "source_aggregate":
		ok = p.Target == "content" && p.Key == "builtin."+p.Category
	default:
		ok = false
	}
	return p, ok
}

// The metadata index is shared by customer-side collection, calibration and
// locally registered assets. Suffixes must start at actual word boundaries:
// "tel" must not match "hotel". Chinese descriptions may omit separators.
func metadataIndexes(text string) map[int]bool {
	words := postgresNameWords(text)
	if len(words) == 0 {
		return nil
	}
	switch words[0] {
	case "is", "has", "can", "allow", "enable", "disable", "verify", "validate", "check", "count":
		return nil
	}
	normalized := strings.Join(words, "")
	for _, ignore := range []string{"是否", "不含", "未采集", "示例", "验证状态", "校验结果", "已验证", "启用状态", "更新时间", "修改时间", "创建时间", "过期时间", "变更时间", "个数", "次数", "长度", "格式", "脱敏标志", "是否为空", "校验标记", "计数", "状态码"} {
		if strings.Contains(normalized, ignore) {
			return nil
		}
	}
	// Prefer a complete concept over fragments such as "card_no" in
	// "id_card_no". Only explicit aliases may include a status suffix.
	if id, ok := recognition.terms[normalized]; ok {
		return map[int]bool{id: true}
	}
	var found map[int]bool
	var suffix string
	longest := ""
	for i := len(words) - 1; i >= 0 && i >= len(words)-recognition.maxWords; i-- {
		suffix = words[i] + suffix
		if _, ok := recognition.terms[suffix]; ok {
			longest = suffix
		}
	}
	if longest != "" {
		found = map[int]bool{recognition.terms[longest]: true}
	}
	switch words[len(words)-1] {
	case "count", "total", "size", "status", "state", "flag", "valid", "verified", "enabled", "disabled", "timestamp", "time", "at", "length", "attempts", "required", "exists", "present", "mask", "masked", "type", "format", "changed", "updated", "expired":
		return found
	}
	for _, end := range []string{"数量", "状态", "掩码", "标记", "标志", "是否有效", "有效性", "校验", "校验码", "验证结果", "更新时间戳", "字段长度", "统计数"} {
		if strings.HasSuffix(normalized, end) && !strings.HasSuffix(normalized, "库存数量") && !strings.HasSuffix(normalized, "婚姻状态") {
			return found
		}
	}
	// Chinese labels may contain multiple concepts without a delimiter.
	// Consume the longest match at each position and continue after it.
	remaining := normalized[:len(normalized)-len(longest)]
	for len(remaining) > 0 {
		r, size := utf8.DecodeRuneInString(remaining)
		best := ""
		for _, term := range recognition.han[r] {
			if len(term) > len(best) && strings.HasPrefix(remaining, term) {
				best = term
			}
		}
		if best != "" {
			if found == nil {
				found = make(map[int]bool)
			}
			found[recognition.terms[best]] = true
			size = len(best)
		}
		remaining = remaining[size:]
	}
	return found
}

// RecognizeMetadata returns public signal definitions in stable catalog order.
// Neither the input nor a substring of it is included in the result.
func RecognizeMetadata(text string) []RecognitionPolicy {
	found := metadataIndexes(text)
	var out []RecognitionPolicy
	for i, p := range recognition.policies {
		if found[i] {
			p.Aliases = nil
			out = append(out, p)
		}
	}
	return out
}

func fieldPolicyMatches(ids map[int]bool, key string) bool {
	i, ok := recognition.keys[key]
	return ok && ids[i]
}
