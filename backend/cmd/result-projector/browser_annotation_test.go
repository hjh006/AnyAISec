package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBrowserAnnotationLocalProjection(t *testing.T) {
	const marker = "PRIVATE-PAGE-METADATA"
	const raw = `{"version":1,"page":{"origin":"https://PRIVATE-PAGE-METADATA.invalid","path":"/PRIVATE-PAGE-METADATA","title":"PRIVATE-PAGE-METADATA"},"fields":[{"name":"email","label":"PRIVATE-PAGE-METADATA","category":"PRIVATE-PAGE-METADATA","elementKind":"input","locator":"input:visible-field(7)","note":"PRIVATE-PAGE-METADATA"},{"name":"PRIVATE-PAGE-METADATA","elementKind":"label","locator":"label:visible-field(11)"}]}`
	projected, err := projectBrowserAnnotation(strings.NewReader(raw), 11, 19, "")
	if err != nil || !projected.Valid() || projected.Fields[0].Slot != 7 || projected.Fields[0].Category != "email" || projected.Fields[1].Slot != 11 || projected.Fields[1].Category != "unknown" {
		t.Fatalf("invalid projection %v %v", projected, err)
	}
	wire, err := json.Marshal(projected)
	if err != nil || strings.Contains(string(wire), marker) || strings.Contains(string(wire), "visible-field") {
		t.Fatal("local browser metadata escaped projection")
	}
	replayed, err := projectBrowserAnnotation(strings.NewReader(raw), 11, 19, projected.PageRef)
	if err != nil || replayed.PageRef != projected.PageRef {
		t.Fatal("retry changed page reference")
	}
	for _, invalid := range []string{strings.Replace(raw, "visible-field(7)", marker, 1), strings.Replace(raw, "visible-field(11)", "visible-field(7)", 1), strings.Replace(raw, `"elementKind":"input"`, `"elementKind":"`+marker+`"`, 1), strings.Repeat("x", 96<<10+1)} {
		if _, err = projectBrowserAnnotation(strings.NewReader(invalid), 11, 19, ""); err == nil || strings.Contains(err.Error(), marker) {
			t.Fatal("invalid input did not fail privately")
		}
	}
}
