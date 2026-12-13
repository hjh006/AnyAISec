package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectionOnlyEmitsCounts(t *testing.T) {
	const marker = "stand-in-private-value"
	for _, test := range []struct {
		kind, body       string
		checked, matched int64
	}{
		{"openapi_scan", `{"openapi":"3.1.0","info":{"title":"stand-in-private-value"},"paths":{"/stand-in-private-value":{"get":{"security":[],"responses":{"200":{"content":{"application/json":{"schema":{"properties":{"email":{"type":"string","example":"stand-in-private-value"}}}}}}}}}}}`, 1, 1},
		{"rule_calibration", `{"rule":{"key":"fixture.email","version":1,"name":"Email fixture","kind":"regexp","target":"content","category":"email","expression":"@","dictionary":[],"status":"draft"},"samples":[{"value":"stand-in-private-value@example.invalid","expected":true},{"value":"no-match","expected":false}]}`, 2, 1},
		{"classification_training", `{"examples":[{"text":"stand-in-private-value product order","category":"business","split":"train"},{"text":"shop quantity","category":"business","split":"train"},{"text":"stock order","category":"business","split":"train"},{"text":"contact email","category":"personal","split":"train"},{"text":"person email","category":"personal","split":"train"},{"text":"customer contact","category":"personal","split":"train"},{"text":"order product quantity","category":"business","split":"evaluation"},{"text":"email person customer","category":"personal","split":"evaluation"}]}`, 6, 0},
	} {
		result, err := project(test.kind, strings.NewReader(test.body))
		if err != nil {
			t.Fatalf("%s: %s", test.kind, err)
		}
		raw, err := json.Marshal(result)
		if err != nil || !result.Result.Valid() || result.Result.CheckedCount != test.checked || result.Result.MatchedCount != test.matched || strings.Contains(string(raw), marker) {
			t.Fatalf("%s invalid projection", test.kind)
		}
		_, err = project(test.kind, strings.NewReader("{"+marker+"}"))
		if err == nil || strings.Contains(err.Error(), marker) {
			t.Fatalf("%s unsafe parse error", test.kind)
		}
	}
}
