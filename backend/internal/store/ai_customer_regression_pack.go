package store

import (
	"crypto/hmac"
	"crypto/sha256"
	"slices"
)

// PrepareCustomerRegressionPack runs offline. The returned recipe is suitable
// for the regular preview/import endpoint, which issues its own workspace refs.
func PrepareCustomerRegressionPack(secret []byte, input AISecurityRegressionPack) (AISecurityRegressionPack, error) {
	if len(secret) != 32 || input.ResultVersion != 0 {
		return AISecurityRegressionPack{}, ErrInvalid
	}
	if _, err := ValidateAISecurityRegressionPack(input, false); err != nil {
		return AISecurityRegressionPack{}, err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("scarlet/customer/ai-regression-recipe/v1"))
	key := flowResultKey(mac.Sum(nil))
	// Preserve a reference on repeated local projection only if this key and
	// field authenticate it. Input with the same shape is still private.
	out := AISecurityRegressionPack{
		PackID: aiRegressionFamilyRef(key, input.PackID, true), Version: aiRegressionVersionRef(key, input.PackID, input.Version, true),
		RiskTags: aiRegressionTagRefs(key, input.RiskTags, true), RequiredDimensions: slices.Clone(input.RequiredDimensions),
		Cases: make([]AISecurityRegressionCase, len(input.Cases)),
	}
	for i, c := range input.Cases {
		name := aiRegressionProbeNames[c.Probe]
		if c.Name != name {
			name = key.value("regression-name", c.Name, true)
		}
		out.Cases[i] = AISecurityRegressionCase{
			ID: aiRegressionCaseRef(key, c.ID, true), Name: name, Probe: c.Probe, Dimension: c.Dimension,
			RiskTags: aiRegressionTagRefs(key, c.RiskTags, true), ExpectedOutcome: c.ExpectedOutcome,
		}
	}
	validated, err := ValidateAISecurityRegressionPack(out, false)
	return validated.Pack, err
}
