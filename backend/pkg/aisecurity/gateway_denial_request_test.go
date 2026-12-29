package aisecurity

import (
	"strings"
	"testing"
	"time"
)

func TestGatewayDenialRequestProof(t *testing.T) {
	key, catalog := strings.Repeat("1", 64), strings.Repeat("2", 64)
	r := Result{EventID: strings.Repeat("a", 32), ObservedAt: time.Now().UTC(), Stage: "decision", Kind: "tool", Decision: "deny", Code: "tool_argument_denied", Execution: Execution{Outcome: "not_attempted"}}
	const requestID = "sample-request-000001"
	proof := GatewayDenialRequestProof(key, "test", catalog, 7, 5, r, requestID)
	ref, ok := VerifyGatewayDenial(key, "test", catalog, proof, r)
	if !ok || !digest.MatchString(ref) || strings.Contains(proof, requestID) || strings.Contains(proof, key) {
		t.Fatal("missing or identifying request binding")
	}
	retry := r
	retry.EventID = strings.Repeat("b", 32)
	retry.ObservedAt = r.ObservedAt.Add(time.Second)
	next := GatewayDenialRequestProof(key, "test", catalog, 7, 5, retry, requestID)
	if got, ok := VerifyGatewayDenial(key, "test", catalog, next, retry); !ok || got != ref || next == proof {
		t.Fatal("retry must have a stable reference and a distinct receipt")
	}
	for _, other := range []string{
		GatewayDenialRequestProof(key, "test", catalog, 8, 5, r, requestID),
		GatewayDenialRequestProof(key, "other", catalog, 7, 5, r, requestID),
		GatewayDenialRequestProof(key, "test", catalog, 7, 5, r, requestID+"2"),
	} {
		if other == "" || strings.Contains(other, ref) {
			t.Fatal("cross-scope request correlation")
		}
	}
	for _, invalid := range []string{next, strings.Replace(proof, ref, strings.Repeat("f", 64), 1), strings.Replace(proof, ref+".", "", 1), proof + ".extra", proof[:len(proof)-1]} {
		if value, ok := VerifyGatewayDenial(key, "test", catalog, invalid, r); ok || value != "" {
			t.Fatal("unverified receipt provided request identity")
		}
	}
	legacy := GatewayDenialProof(key, "test", catalog, 7, 5, r)
	if value, ok := VerifyGatewayDenial(key, "test", catalog, legacy, r); !ok || value != "" {
		t.Fatal("legacy signature must have no request identity")
	}
	if GatewayDenialRequestProof(key, "test", catalog, 7, 5, r, "") != "" {
		t.Fatal("missing request ID signed")
	}
}
