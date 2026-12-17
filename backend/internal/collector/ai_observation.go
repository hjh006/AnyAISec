package collector

import (
	"strings"
	"sync"
)

// Unlike a database column, unrelated messages cannot corroborate one
// another. Only value-based detectors run here, never metadata or profiles.
var observationRules = sync.OnceValue(func() []DiscoveryRule {
	var rules []DiscoveryRule
	for _, r := range recognition.rules {
		if r.Target == "content" && !strings.HasPrefix(r.Key, "builtin.profile.") {
			rules = append(rules, prepareDiscoveryRule(r))
		}
	}
	return rules
})

// RecognizeMessageSamples performs the same bounded scalar checks as discovery.
// The caller gets detector definitions only, never fragments or sample values.
func RecognizeMessageSamples(values []string) []RecognitionPolicy {
	var f DiscoveryField
	sampleFieldContent(&f, observationRules(), values)
	var matches []RecognitionPolicy
	for _, hit := range f.Hits {
		if p, ok := MatchBuiltinHit(hit); ok {
			matches = append(matches, p)
		}
	}
	return matches
}
