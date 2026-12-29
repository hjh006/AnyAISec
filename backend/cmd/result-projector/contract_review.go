package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/apisecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

type contractInspector struct {
	root      map[string]any
	key       []byte
	remaining int
	scan      map[string]apisecurity.Operation
	review    *runtimesecurity.ContractScan
}

func (c *contractInspector) digest(domain string, v any) string {
	h := hmac.New(sha256.New, c.key)
	h.Write([]byte("contract/" + domain + "/v1\x00"))
	if json.NewEncoder(h).Encode(v) != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func newContractInspector(key, body []byte, scan apisecurity.Scan, version string) (*contractInspector, error) {
	c := &contractInspector{key: key, remaining: 250000, scan: map[string]apisecurity.Operation{}}
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if d.Decode(&c.root) != nil {
		return nil, errIncompleteContract
	}
	for _, op := range scan.Operations {
		c.scan[op.Method+" "+op.Path] = op
	}
	c.review = &runtimesecurity.ContractScan{Engine: runtimesecurity.ContractEngine, VersionRef: c.digest("version", version), Digest: c.digest("document", c.root), Operations: map[string]runtimesecurity.OperationScan{}}
	return c, nil
}

// Include only dependencies reachable from an operation. Never resolve a
// network or filesystem reference. Cycles are keyed once by JSON pointer.
func (c *contractInspector) dependencies(value any, seen map[string]any, depth int) bool {
	c.remaining--
	if depth > 96 || c.remaining < 0 {
		return false
	}
	switch node := value.(type) {
	case []any:
		for _, child := range node {
			if !c.dependencies(child, seen, depth+1) {
				return false
			}
		}
	case map[string]any:
		for key, child := range node {
			if key != "$ref" {
				if !c.dependencies(child, seen, depth+1) {
					return false
				}
				continue
			}
			path, ok := child.(string)
			if !ok || !strings.HasPrefix(path, "#/") {
				return false
			}
			if _, ok = seen[path]; ok {
				continue
			}
			pointer, err := url.PathUnescape(path[2:])
			if err != nil {
				return false
			}
			var current any = c.root
			for _, part := range strings.Split(pointer, "/") {
				m, ok := current.(map[string]any)
				if !ok {
					return false
				}
				current, ok = m[strings.NewReplacer("~1", "/", "~0", "~").Replace(part)]
				if !ok {
					return false
				}
			}
			seen[path] = current
			if !c.dependencies(current, seen, depth+1) {
				return false
			}
		}
	}
	return true
}

func (c *contractInspector) inspect(path, method string, op runtimesecurity.GatewayContractOperation) bool {
	source, ok := c.scan[op.Method+" "+path]
	if !ok {
		return false
	}
	paths, _ := c.root["paths"].(map[string]any)
	item, _ := paths[path].(map[string]any)
	operation, _ := item[method].(map[string]any)
	security, present := operation["security"]
	if !present {
		security = c.root["security"]
	}
	definitions := map[string]any{}
	components, _ := c.root["components"].(map[string]any)
	schemes, _ := components["securitySchemes"].(map[string]any)
	list, _ := security.([]any)
	for _, entry := range list {
		names, _ := entry.(map[string]any)
		for name := range names {
			definitions[name] = schemes[name]
		}
	}
	data := []any{op.Method, op.RouteRef, item["parameters"], operation, security, definitions}
	refs := map[string]any{}
	if !c.dependencies(data, refs, 0) {
		return false
	}
	result := runtimesecurity.OperationScan{Auth: source.Auth, Sensitive: len(source.SensitiveFields), Rules: []string{}, Digest: c.digest("operation", append(data, refs))}
	for _, f := range source.Findings {
		result.Rules = append(result.Rules, f.Code)
	}
	slices.Sort(result.Rules)
	c.review.Operations[op.Method+":"+op.RouteRef] = result
	return true
}
