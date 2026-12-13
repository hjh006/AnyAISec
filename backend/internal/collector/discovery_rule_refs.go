package collector

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

const MaxLocalRuleBytes = 1 << 20

var localRuleKey = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,79}@[1-9][0-9]{0,18}$`)
var ruleCode = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,79}$`)

func ValidDiscoveryRuleRef(rule DiscoveryRule) bool {
	return ruleCode.MatchString(rule.Key) && ruleCode.MatchString(rule.Category) && rule.Version > 0 &&
		slices.Contains([]string{"keyword", "regexp", "dictionary"}, rule.Kind) &&
		slices.Contains([]string{"metadata", "content"}, rule.Target)
}

// ResolveLocalDiscoveryRules materializes detector parameters only in the
// customer process. An unresolved version fails the scan before collection.
func ResolveLocalDiscoveryRules(refs []DiscoveryRule, config string) ([]DiscoveryRule, error) {
	bad := errors.New("客户侧规则定义缺失或版本无效")
	definitions := map[string]struct {
		Expression string   `json:"expression"`
		Dictionary []string `json:"dictionary"`
	}{}
	if config != "" {
		d := json.NewDecoder(strings.NewReader(config))
		d.DisallowUnknownFields()
		if len(config) > MaxLocalRuleBytes || !utf8.ValidString(config) || !json.Valid([]byte(config)) ||
			!dataformat.UniqueJSONKeys(json.NewDecoder(strings.NewReader(config))) || d.Decode(&definitions) != nil || definitions == nil {
			return nil, bad
		}
		for key, rule := range definitions {
			if !localRuleKey.MatchString(key) || strings.HasPrefix(key, "builtin.") ||
				(strings.TrimSpace(rule.Expression) != "") == (len(rule.Dictionary) > 0) ||
				len(rule.Expression) > 2048 || len(rule.Dictionary) > 1000 {
				return nil, bad
			}
			for _, entry := range rule.Dictionary {
				if !validText(entry, 256) {
					return nil, bad
				}
			}
		}
	}
	builtins := BuiltinDiscoveryRules()
	rules := slices.Clone(refs)
	seen := make(map[string]bool, len(refs))
	for i, ref := range refs {
		if !ValidDiscoveryRuleRef(ref) || seen[ref.Key] {
			return nil, bad
		}
		seen[ref.Key] = true
		index := slices.IndexFunc(builtins, func(r DiscoveryRule) bool {
			return r.Key == ref.Key && r.Version == ref.Version && r.Category == ref.Category && r.Kind == ref.Kind && r.Target == ref.Target
		})
		if index >= 0 {
			rules[i] = builtins[index]
			continue
		}
		local, ok := definitions[fmt.Sprintf("%s@%d", ref.Key, ref.Version)]
		if !ok {
			return nil, bad
		}
		ref.Name = ref.Key
		ref.Expression, ref.Dictionary = local.Expression, local.Dictionary
		if ValidateDiscoveryRule(ref) != nil {
			return nil, bad
		}
		rules[i] = ref
	}
	return rules, nil
}
