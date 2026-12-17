package aiobserve

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

// Inspect values under declared argument and return-value roots only, never
// arbitrary telemetry labels, schemas, function names or resource metadata.
// Sorting avoids a different sample on a retry when a map has many entries.
func (c *content) toolValues(v any, output bool, depth int) {
	if depth > 8 || len(c.in)+len(c.out) >= 12 {
		c.limited = true
		return
	}
	switch x := v.(type) {
	case string:
		if depth == 0 {
			raw := strings.TrimSpace(x)
			if len(raw) <= 32768 && (strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[")) {
				data := []byte(raw)
				d := json.NewDecoder(bytes.NewReader(data))
				d.UseNumber()
				var parsed any
				if json.Valid(data) && dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(data))) && d.Decode(&parsed) == nil {
					c.toolValues(parsed, output, 1)
					return
				}
			}
		}
		c.add(x, output)
	case json.Number:
		c.add(x.String(), output)
	case []any:
		for i, value := range x {
			if i >= 32 || len(c.in)+len(c.out) >= 12 {
				c.limited = true
				break
			}
			c.toolValues(value, output, depth+1)
		}
	case map[string]any:
		if len(x) > 256 {
			c.limited = true
			return
		}
		for i, key := range slices.Sorted(maps.Keys(x)) {
			if i >= 48 || len(c.in)+len(c.out) >= 12 {
				c.limited = true
				break
			}
			switch strings.ToLower(key) {
			case "schema", "parameters_schema", "embedding", "embeddings", "image_url", "audio", "file_data", "binary", "base64":
				c.limited = true
				continue
			}
			c.toolValues(x[key], output, depth+1)
		}
	}
}

func (c *content) collectField(key string, v any, output bool) {
	switch key {
	case "arguments", "gen_ai.tool.call.arguments", "gen_ai.tool.call.result", "tool.parameters":
		c.toolValues(v, output, 0)
	default:
		c.collect(v, output, 0)
	}
}

// For routine messages the 257th rune is a boundary look-ahead for the
// scalar recognizer. Context and credential checks stop before that rune.
func localRisks(e *Event, values []string) {
	for _, raw := range values {
		if len(raw) > 256 && utf8.RuneCountInString(raw) > 256 {
			_, n := utf8.DecodeLastRuneInString(raw)
			raw = raw[:len(raw)-n]
		}
		if dataformat.ContainsCredential(raw) {
			if !slices.Contains(e.Categories, "credential") {
				e.Categories = append(e.Categories, "credential")
			}
			e.Signal = "secret"
		}
		if aisecurity.ContextRiskSample(raw) {
			e.ContextRisk = true
		}
	}
}
