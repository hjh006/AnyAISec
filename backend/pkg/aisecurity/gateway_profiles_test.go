package aisecurity

import (
	"fmt"
	"strings"
	"testing"
)

func TestAutomaticProfileScope(t *testing.T) {
	c := DefaultConfig()
	model := Model{ID: "one", EndpointRef: "local-adapter", Enabled: true, Provider: "private", Region: "CN", ResponseFormat: "openai_chat"}
	c.Models = []Model{model}
	model.ID = "two"
	model.UpstreamModel = "upstream-v2"
	c.Models = append(c.Models, model)
	model.ID = "three"
	model.EndpointRef = "other"
	c.Models = append(c.Models, model)
	profiles, idx, err := AutomaticGatewayProfiles(c, 8)
	if err != nil || len(profiles) != 2 || len(profiles[0].Models) != 2 || profiles[0].Models[0] != "one" || profiles[0].Models[1] != "upstream-v2" || profiles[0].EndpointRef != "env:SCARLET_GATEWAY_R8_DEST_1_URL" || profiles[0].APIKeyEnv != "SCARLET_GATEWAY_R8_DEST_1_KEY" {
		t.Fatal("incorrect grouping", err)
	}
	targets := map[string]Target{}
	for ref, n := range idx {
		p := profiles[n]
		if p.PrivateEndpointApproved || len(p.ExternalTextClasses) > 0 || p.BaseURL != "" || !strings.HasPrefix(BifrostRuntimeURL(p), "http://127.0.0.1:") {
			t.Fatal("unapproved settings")
		}
		targets[ref] = Target{URL: BifrostRuntimeURL(p)}
		p.BaseURL = "https://provider.invalid/v1"
		if ValidateBifrostProfile(p, false) != nil {
			t.Fatal("profile rejected")
		}
	}
	if err = ValidateBifrostCatalogProfiles(profiles, c, targets); err != nil {
		t.Fatal(err)
	}
	c.Models[1].Region = "US"
	if _, _, err = AutomaticGatewayProfiles(c, 8); err == nil {
		t.Fatal("mixed jurisdictions at one endpoint")
	}
	c.Models[1].Region = "CN"
	c.Models[0].ResponseFormat = ""
	if _, _, err = AutomaticGatewayProfiles(c, 8); err == nil {
		t.Fatal("guessed protocol")
	}
	c.Models[0].ResponseFormat = "openai_chat"
	for i := 0; i < 7; i++ {
		model.ID = fmt.Sprintf("model-%d", i)
		model.EndpointRef = model.ID
		c.Models = append(c.Models, model)
	}
	if _, _, err = AutomaticGatewayProfiles(c, 8); err == nil {
		t.Fatal("too many destinations")
	}
}
