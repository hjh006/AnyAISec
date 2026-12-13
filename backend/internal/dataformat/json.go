package dataformat

import (
	"encoding/json"
	"strings"
	"unicode"
)

// UniqueJSONKeys checks a single bounded JSON value. Match the case folding
// used by encoding/json so object keys cannot alias the same struct field.
func UniqueJSONKeys(d *json.Decoder) bool { return uniqueValue(d, 64) }

func uniqueValue(d *json.Decoder, depth int) bool {
	if depth <= 0 {
		return false
	}
	t, e := d.Token()
	if e != nil {
		return false
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if delim == '{' {
			key, e := d.Token()
			name, ok := key.(string)
			if e != nil || !ok {
				return false
			}
			fold := strings.Map(func(r rune) rune {
				min := r
				for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
					if next < min {
						min = next
					}
				}
				return min
			}, name)
			if seen[fold] {
				return false
			}
			seen[fold] = true
		}
		if !uniqueValue(d, depth-1) {
			return false
		}
	}
	_, e = d.Token()
	return e == nil
}
