package aisecurity

import (
	"fmt"
	"slices"
	"strings"
)

// AutomaticGatewayProfiles derives matching, content-free environment names
// for the controller and the customer gateway. No URL or key is provisioned.
// Kind, region and endpoint remain separate even with the same provider.
func AutomaticGatewayProfiles(c Config, revision int64) ([]BifrostProfile, map[string]int, error) {
	if revision < 1 || ValidateConfig(c) != nil {
		return nil, nil, ErrConfig
	}
	profiles := []BifrostProfile{}
	group := map[string]int{}
	for _, m := range c.Models {
		if !m.Enabled {
			continue
		}
		upstream := m.UpstreamModel
		if upstream == "" {
			upstream = m.ID
		}
		if m.ResponseFormat != "openai_chat" || !validID(m.Provider) || !validBifrostModel(m.Provider, m.Region, upstream) {
			return nil, nil, ErrConfig
		}
		n, ok := group[m.EndpointRef]
		if !ok {
			n = len(profiles)
			if n >= 8 {
				return nil, nil, ErrConfig
			}
			prefix := fmt.Sprintf("SCARLET_GATEWAY_R%d_DEST_%d", revision, n+1)
			profiles = append(profiles, BifrostProfile{Provider: m.Provider, Region: m.Region, EndpointRef: "env:" + prefix + "_URL", APIKeyEnv: prefix + "_KEY", Port: 19080 + n})
			group[m.EndpointRef] = n
		}
		p := &profiles[n]
		if p.Provider != m.Provider || p.Region != m.Region {
			return nil, nil, ErrConfig
		}
		if !slices.Contains(p.Models, upstream) {
			p.Models = append(p.Models, upstream)
		}
	}
	if len(profiles) == 0 {
		return nil, nil, ErrConfig
	}
	return profiles, group, nil
}

func validBifrostModel(provider, region, model string) bool {
	if provider == "aws-bedrock" {
		return bedrockRegion.MatchString(region) && !strings.HasPrefix(region, "cn-") && len(model) <= 160 && bedrockFoundationID.MatchString(model)
	}
	return bifrostModelID.MatchString(model)
}
