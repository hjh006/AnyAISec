package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestRuntimeContractProjectionSharesParameterIndependentEpoch(t *testing.T) {
	const key = "customer-only-privacy-key-00000000001"
	const input = `{"openapi":"3.1.0","info":{"title":"private-company","version":"private-version"},"servers":[{"url":"https://private.example.invalid/v1"}],"paths":{"/private-customers/{user}":{"get":{"responses":{"200":{"description":"private info"}},"deprecated":true},"post":{"responses":{"201":{"description":"private content"}}}}}}`
	result, err := projectRuntimeContract(strings.NewReader(input), key)
	if err != nil || !result.Complete || len(result.Operations) != 2 {
		t.Fatal("missing complete bounded contract", err)
	}
	wire, _ := json.Marshal(result)
	for _, v := range []string{"private-", "private.", key, "{user}", "/v1", "description", "example.invalid"} {
		if bytes.Contains(wire, []byte(v)) {
			t.Fatal("contract original disclosed")
		}
	}
	keyRef, routeRef := runtimesecurity.GatewayContractRefs([]byte(key), "/v1/private-customers/{id}")
	if result.KeyRef != keyRef || result.Operations[0].Method != "GET" || !result.Operations[0].Deprecated || result.Operations[1].Method != "POST" || result.Operations[1].Deprecated {
		t.Fatal("lost order, epoch, method or explicit deprecation")
	}
	for _, op := range result.Operations {
		if op.RouteRef != routeRef {
			t.Fatal("different parameter labels broke the same operation")
		}
	}
	if changed, err := projectRuntimeContract(strings.NewReader(input), key+"2"); err != nil || changed.KeyRef == keyRef || changed.Operations[0].RouteRef == routeRef {
		t.Fatal("different privacy keys produced comparable operations")
	}
	retry, err := projectRuntimeContract(strings.NewReader(strings.ReplaceAll(input, "{user}", "{different}")), key)
	again, _ := json.Marshal(retry)
	if err != nil || !bytes.Equal(wire, again) {
		t.Fatal("equivalent projection changed")
	}
}

func TestRuntimeContractRejectsPartialOrAmbiguousInputs(t *testing.T) {
	const key = "customer-only-privacy-key-00000000001"
	const okOp = `{"get":{"responses":{"200":{"description":"ok"}}}}`
	document := func(paths string) string {
		return `{"openapi":"3.0.3","info":{"title":"private","version":"v1"},"paths":{` + paths + `}}`
	}
	baseline := document(`"/orders":` + okOp)
	var pathList []string
	for i := 0; i < 201; i++ {
		pathList = append(pathList, fmt.Sprintf(`"/test%d":%s`, i, okOp))
	}
	for name, in := range map[string]string{
		"duplicate":             document(`"/orders":` + okOp + `,"/orders":` + okOp),
		"parameter collisions":  document(`"/{a}":` + okOp + `,"/{b}":` + okOp),
		"restricted empty path": document(`"/orders":` + okOp + `,"/private":{}`),
		"unknown verb":          document(`"/orders":` + okOp + `,"/private":{"connect":{}}`),
		"uppercase verb":        strings.Replace(baseline, `"get"`, `"GET"`, 1),
		"missing response":      document(`"/orders":{"get":{}}`),
		"bad deprecation":       strings.Replace(baseline, `"responses"`, `"deprecated":null,"responses"`, 1),
		"unresolved path":       document(`"/orders":` + okOp + `,"/private":{"$ref":"external.json#/private"}`),
		"webhook":               strings.Replace(baseline, `"paths"`, `"webhooks":{},"paths"`, 1),
		"ambiguous URL casing":  strings.Replace(baseline, `"paths"`, `"servers":[{"url":"/one","URL":"/two"}],"paths"`, 1),
		"variable prefix":       strings.Replace(baseline, `"paths"`, `"servers":[{"url":"/{version}"}],"paths"`, 1),
		"distinct prefixes":     strings.Replace(baseline, `"paths"`, `"servers":[{"url":"/v1"},{"url":"/v2"}],"paths"`, 1),
		"too many operations":   document(strings.Join(pathList, ",")),
		"oversized":             strings.Repeat(" ", (1<<20)+1),
	} {
		t.Run(name, func(t *testing.T) {
			out, err := projectRuntimeContract(strings.NewReader(in), key)
			if err == nil || out.KeyRef != "" || len(out.Operations) != 0 || strings.Contains(err.Error(), "private") {
				t.Fatal("partial input produced a result or private error")
			}
		})
	}
	if _, err := projectRuntimeContract(strings.NewReader(baseline), "short"); err == nil {
		t.Fatal("accepted missing customer key")
	}
}

func TestVersionedContractReviewPrivateDependencies(t *testing.T) {
	const secret = "domain-secret-id-001000000000000000"
	const input = `{"openapi":"3.1.0","info":{"title":"private-company","version":"internal-release"},"paths":{"/private-route":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"$ref":"#/components/schemas/Account"}}}}}}},"/another":{"post":{"responses":{"204":{"description":"ok"}}}}},"components":{"schemas":{"Account":{"type":"object","properties":{"password":{"type":"string","format":"password","example":"private-example"}}}}}}`
	project := func(body, key string) runtimesecurity.GatewayContractResult {
		t.Helper()
		got, err := projectContract(strings.NewReader(body), key, true)
		if err != nil || got.Review == nil || len(got.Review.Operations) != 2 {
			t.Fatal(err)
		}
		wire, _ := json.Marshal(got)
		for _, raw := range []string{"private-", "password", "Account", "internal-release", secret, "/another", "components"} {
			if bytes.Contains(wire, []byte(raw)) {
				t.Fatalf("raw input %s", raw)
			}
		}
		return got
	}
	first := project(input, secret)
	second := project(strings.Replace(input, "\"format\":\"password\"", "\"format\":\"password\",\"minLength\":12", 1), secret)
	if first.Review.Digest == second.Review.Digest || first.Review.VersionRef != second.Review.VersionRef {
		t.Fatal("document/version separation")
	}
	for id, old := range first.Review.Operations {
		next := second.Review.Operations[id]
		if (old.Digest != next.Digest) != strings.HasPrefix(id, "GET:") {
			t.Fatal("wrong operation dependency diff")
		}
		if strings.HasPrefix(id, "GET:") && (old.Sensitive != 1 || len(old.Rules) < 2) {
			t.Fatal("missing rule results")
		}
	}
	if project(input, secret+"2").Review.Digest == first.Review.Digest {
		t.Fatal("unkeyed digest")
	}
	if _, e := projectContract(strings.NewReader(strings.Replace(input, "#/components/schemas/Account", "https://invalid.example/schema", 1)), secret, true); e == nil {
		t.Fatal("external ref allowed")
	}
}
