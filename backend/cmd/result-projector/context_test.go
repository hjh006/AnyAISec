package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestReviewedContextIsLocalAndAggregateOnly(t *testing.T) {
	const good = `{"samples":[{"application":"local-folder","operation":"tool","category":"business","text":"private sample","expected":"clear"}]}`
	key := strings.Repeat("b", 64)
	v, e := projectContext(strings.NewReader(good), key)
	body, _ := json.Marshal(v)
	if e != nil || bytes.Contains(body, []byte("local-folder")) || bytes.Contains(body, []byte("private sample")) || bytes.Contains(body, []byte(key)) || !bytes.Contains(body, []byte("applicationRef")) {
		t.Fatal("context result boundary")
	}
	for _, s := range []string{good + good, strings.Replace(good, "tool", "anything", 1), strings.Replace(good, `"text"`, `"Text"`, 1), strings.Replace(good, `"text"`, `"text":"duplicate","text"`, 1), strings.Replace(good, "clear", "unknown", 1), strings.Repeat(" ", 1<<20) + good} {
		if v, e = projectContext(strings.NewReader(s), key); e == nil || v != nil || strings.Contains(e.Error(), "private sample") {
			t.Fatal("unexpected accepted corpus")
		}
	}
	if v, e = projectContext(strings.NewReader(good), ""); e == nil || v != nil {
		t.Fatal("key not required")
	}
}
