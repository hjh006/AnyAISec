package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/apisecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

var errIncompleteContract = errors.New("runtime contract must be a complete, unambiguous supported OpenAPI 3.0 or 3.1 JSON document")

type contractObject map[string]json.RawMessage

// The general scan intentionally skips unsupported operation members. A contract
// used to decide that an operation is absent must instead decline the entire input.
func projectRuntimeContract(input io.Reader, secret string) (runtimesecurity.GatewayContractResult, error) {
	return projectContract(input, secret, false)
}

func projectContract(input io.Reader, secret string, review bool) (runtimesecurity.GatewayContractResult, error) {
	var empty runtimesecurity.GatewayContractResult
	key, err := runtimesecurity.TelemetryPrivacyKey(secret, "")
	if err != nil {
		return empty, err
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(body) > limit || !utf8.Valid(body) || !uniqueContractJSON(json.NewDecoder(bytes.NewReader(body)), 0) {
		return empty, errIncompleteContract
	}
	scan, err := apisecurity.Analyze(body)
	if err != nil || scan.UnresolvedReferences != 0 {
		return empty, errIncompleteContract
	}
	var root contractObject
	if json.Unmarshal(body, &root) != nil {
		return empty, errIncompleteContract
	}
	for k := range root {
		switch k {
		case "openapi", "info", "jsonSchemaDialect", "servers", "paths", "components", "security", "tags", "externalDocs":
		default:
			return empty, errIncompleteContract
		}
	}
	var info struct {
		Title   string
		Version string
	}
	if json.Unmarshal(root["info"], &info) != nil || strings.TrimSpace(info.Title) == "" || strings.TrimSpace(info.Version) == "" {
		return empty, errIncompleteContract
	}
	prefix, ok := contractPrefix(root["servers"], "")
	if !ok {
		return empty, errIncompleteContract
	}
	var paths map[string]contractObject
	if json.Unmarshal(root["paths"], &paths) != nil || len(paths) > apisecurity.MaxOperations {
		return empty, errIncompleteContract
	}
	result := runtimesecurity.GatewayContractResult{Complete: true, Operations: make([]runtimesecurity.GatewayContractOperation, 0, len(scan.Operations))}
	var inspector *contractInspector
	if review {
		inspector, err = newContractInspector(key, body, scan, info.Version)
		if err != nil {
			return empty, err
		}
		result.Review = inspector.review
	}
	seenPaths := map[string]bool{}
	seenOperations := map[runtimesecurity.GatewayContractOperation]bool{}
	for path, item := range paths {
		pathKey := runtimesecurity.RouteKey(path)
		if !strings.HasPrefix(path, "/") || seenPaths[pathKey] {
			return empty, errIncompleteContract
		}
		seenPaths[pathKey] = true
		pathPrefix, ok := contractPrefix(item["servers"], prefix)
		if !ok {
			return empty, errIncompleteContract
		}
		before := len(result.Operations)
		for k, raw := range item {
			switch k {
			case "summary", "description", "parameters", "servers":
				continue
			case "get", "post", "put", "patch", "delete", "head", "options", "trace":
			default:
				return empty, errIncompleteContract
			}
			var op contractObject
			if json.Unmarshal(raw, &op) != nil || op == nil {
				return empty, errIncompleteContract
			}
			for field := range op {
				switch field {
				case "tags", "summary", "description", "externalDocs", "operationId", "parameters", "requestBody", "responses", "deprecated", "security", "servers":
				default:
					return empty, errIncompleteContract
				}
			}
			var responses contractObject
			if err := json.Unmarshal(op["responses"], &responses); err != nil || len(responses) == 0 {
				return empty, errIncompleteContract
			}
			for status, response := range responses {
				if status != "default" && !(len(status) == 3 && status[0] >= '1' && status[0] <= '5' && (status[1:] == "XX" || status[1] >= '0' && status[1] <= '9' && status[2] >= '0' && status[2] <= '9')) {
					return empty, errIncompleteContract
				}
				var defined contractObject
				if json.Unmarshal(response, &defined) != nil || defined == nil {
					return empty, errIncompleteContract
				}
			}
			var deprecated bool
			if d, exists := op["deprecated"]; exists {
				if !bytes.Equal(d, []byte("true")) && !bytes.Equal(d, []byte("false")) {
					return empty, errIncompleteContract
				}
				deprecated = bytes.Equal(d, []byte("true"))
			}
			b, ok := contractPrefix(op["servers"], pathPrefix)
			if !ok {
				return empty, errIncompleteContract
			}
			keyRef, ref := runtimesecurity.GatewayContractRefs(key, b+path)
			if ref == "" {
				return empty, errIncompleteContract
			}
			result.KeyRef = keyRef
			operation := runtimesecurity.GatewayContractOperation{Method: strings.ToUpper(k), RouteRef: ref}
			if seenOperations[operation] {
				return empty, errIncompleteContract
			}
			seenOperations[operation] = true
			operation.Deprecated = deprecated
			if review && !inspector.inspect(path, k, operation) {
				return empty, errIncompleteContract
			}
			result.Operations = append(result.Operations, operation)
		}
		// An empty Path Item is legal for a restricted view, but cannot establish absence.
		if len(result.Operations) == before {
			return empty, errIncompleteContract
		}
	}
	if len(result.Operations) != len(scan.Operations) || len(result.Operations) == 0 || len(result.Operations) > apisecurity.MaxOperations {
		return empty, errIncompleteContract
	}
	slices.SortFunc(result.Operations, func(a, b runtimesecurity.GatewayContractOperation) int {
		if byMethod := cmp.Compare(a.Method, b.Method); byMethod != 0 {
			return byMethod
		}
		return cmp.Compare(a.RouteRef, b.RouteRef)
	})
	return result, nil
}

// Multiple origins may represent the same contract. Different effective base
// paths or template variables require an explicit contract for the observed listener.
func contractPrefix(raw json.RawMessage, inherited string) (string, bool) {
	if raw == nil {
		return inherited, true
	}
	var servers []contractObject
	if json.Unmarshal(raw, &servers) != nil || len(servers) == 0 || len(servers) > 32 {
		return "", false
	}
	var prefix string
	for i, server := range servers {
		var address string
		for field := range server {
			if field != "url" && field != "description" && field != "variables" {
				return "", false
			}
		}
		if json.Unmarshal(server["url"], &address) != nil || address == "" {
			return "", false
		}
		u, err := url.Parse(address)
		if err != nil || strings.ContainsAny(address, "{}?#%") || u.User != nil || u.Opaque != "" {
			return "", false
		}
		if !((u.Scheme == "" && u.Host == "" && strings.HasPrefix(u.Path, "/")) || (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "") {
			return "", false
		}
		p := strings.TrimSuffix(u.Path, "/")
		if i > 0 && prefix != p {
			return "", false
		}
		prefix = p
	}
	return prefix, true
}

func uniqueContractJSON(d *json.Decoder, depth int) bool {
	if depth > 64 {
		return false
	}
	t, err := d.Token()
	if err != nil {
		return false
	}
	switch t {
	case json.Delim('{'):
		keys := map[string]bool{}
		for d.More() {
			token, err := d.Token()
			key, ok := token.(string)
			if err != nil || !ok || keys[key] || !uniqueContractJSON(d, depth+1) {
				return false
			}
			keys[key] = true
		}
		t, err = d.Token()
		return err == nil && t == json.Delim('}')
	case json.Delim('['):
		for d.More() {
			if !uniqueContractJSON(d, depth+1) {
				return false
			}
		}
		t, err = d.Token()
		return err == nil && t == json.Delim(']')
	default:
		return true
	}
}
