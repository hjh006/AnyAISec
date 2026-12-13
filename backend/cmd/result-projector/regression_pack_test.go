package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestLocalRegressionRecipeIsPrivateStableAndUsable(t *testing.T) {
	const marker = "private-recipe-fixture"
	const fixed = "authorization"
	key := strings.Repeat("3a", 32)
	p := store.BaselineAISecurityRegressionPack()
	p.PackID, p.Version, p.Digest = marker, marker, ""
	p.RiskTags = []string{fixed, marker}
	p.Cases[0].ID, p.Cases[0].Name, p.Cases[0].RiskTags = marker, marker, []string{marker}
	src, err := store.ValidateAISecurityRegressionPack(p, false)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(src.Pack)
	result, err := projectRegressionPack(bytes.NewReader(input), key)
	if err != nil {
		t.Fatal(err)
	}
	projected, _ := json.Marshal(result)
	if bytes.Contains(projected, []byte(marker)) || result.Digest == src.Pack.Digest || result.Cases[0].Probe != p.Cases[0].Probe || result.Cases[0].ExpectedOutcome != p.Cases[0].ExpectedOutcome ||
		result.PackID == result.Version || result.Cases[0].ID == result.Cases[0].Name || result.RiskTags[0] != fixed || result.Cases[1].Name != p.Cases[1].Name {
		t.Fatal("original fields, conflicting domains or altered recipe behavior")
	}
	if _, err = store.ValidateAISecurityRegressionPack(result, true); err != nil {
		t.Fatal(err)
	}
	retry, err := projectRegressionPack(bytes.NewReader(projected), key)
	if err != nil || retry.Digest != result.Digest {
		t.Fatal("re-projecting with the same client key changed the result", err)
	}
	other, err := projectRegressionPack(bytes.NewReader(input), strings.Repeat("6d", 32))
	if err != nil || other.PackID == result.PackID || other.Cases[0].Name == result.Cases[0].Name {
		t.Fatal("customer keys shared a private label", err)
	}
	bound := src.Pack
	bound.Version = "changed-without-updating-digest"
	raw, _ := json.Marshal(bound)
	for _, bad := range [][]byte{raw, append(bytes.Clone(input), input...), []byte(`{"packId":"first","packId":"second"}`)} {
		if _, err = projectRegressionPack(bytes.NewReader(bad), key); err == nil || strings.Contains(err.Error(), marker) {
			t.Fatal("invalid input or private error text")
		}
	}
	if _, err = projectRegressionPack(bytes.NewReader(input), ""); err == nil {
		t.Fatal("missing privacy key accepted")
	}
}
