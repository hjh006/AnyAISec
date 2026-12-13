package aiagentinventory

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestReadDeploymentsRejectsPartialOrOutOfScopeLists(t *testing.T) {
	const base = `{"kind":"DeploymentList","apiVersion":"apps/v1","metadata":{},"items":[
		{"metadata":{"namespace":"pilot","uid":"u1","name":"agent","labels":{"scarletplume.io/ai-agent":"true"},"annotations":{"scarletplume.io/environment":"test"}}}
	]}`
	now := time.Now().UTC()
	key := []byte(strings.Repeat("k", 32))
	ok, err := ReadDeployments(strings.NewReader(base), "pilot", now, key, nil)
	if err != nil || ok.DeploymentCount != 1 || len(ok.Assets) != 1 {
		t.Fatalf("valid native deployment list: %+v, %v", ok, err)
	}
	for name, body := range map[string]string{
		"server pagination":   strings.Replace(base, `"metadata":{}`, `"metadata":{"continue":"opaque"}`, 1),
		"foreign namespace":   strings.Replace(base, `"namespace":"pilot"`, `"namespace":"other"`, 1),
		"resource kind":       strings.Replace(base, "DeploymentList", "SecretList", 1),
		"missing environment": strings.Replace(base, `"scarletplume.io/environment":"test"`, `"unrelated":"test"`, 1),
		"trailing data":       base + "{}",
		"duplicate namespace": strings.Replace(base, `"namespace":"pilot"`, `"Namespace":"not-approved","namespace":"pilot"`, 1),
		"duplicate items":     strings.Replace(base, `"items":`, `"items":[],"items":`, 1),
		"malformed UTF-8":     strings.Replace(base, "pilot", "pil\xfft", 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ReadDeployments(strings.NewReader(body), "pilot", now, key, nil)
			if err == nil {
				t.Fatal("invalid manifest was accepted")
			}
		})
	}
}

func TestDeploymentProjectionNeverReleasesNamesOrAnnotations(t *testing.T) {
	const manifest = `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"namespace":"private-namespace","uid":"private-uid","name":"private-name","labels":{"scarletplume.io/ai-agent":"true"},"annotations":{"scarletplume.io/owner":"private-person","scarletplume.io/environment":"private-team","scarletplume.io/application-id":"private-app"}}}]}`
	now := time.Now().UTC()
	project := func(key string) KubernetesObservation {
		result, err := ReadDeployments(strings.NewReader(manifest), "private-namespace", now, []byte(strings.Repeat(key, 32)), nil)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	a, same, other := project("a"), project("a"), project("b")
	data, err := json.Marshal(a)
	if err != nil || strings.Contains(string(data), "private-") || len(a.Assets) != 1 || a.Assets[0].Owner != "configured" || a.Assets[0].Environment != "other" || a.Assets[0].ApplicationID != "" {
		t.Fatal("unexpected inventory projection")
	}
	if a.Namespace == other.Namespace || a.Assets[0].ID == other.Assets[0].ID || a.Namespace != same.Namespace || a.Assets[0].ID != same.Assets[0].ID {
		t.Fatal("inventory references should be stable only within the same key scope")
	}
	if _, err := ReadDeployments(strings.NewReader(manifest), "private-namespace", now, nil, nil); err == nil {
		t.Fatal("missing customer-side key accepted")
	}
}

func TestValidApplicationIDsOffline(t *testing.T) {
	ids := make([]string, 100)
	for i := range ids {
		ids[i] = "app-v2:" + strconv.Itoa(i)
	}
	if !ValidApplicationIDs(nil) || !ValidApplicationIDs(ids) {
		t.Fatal("empty and 100 approved applications are allowed")
	}
	for _, invalid := range [][]string{append(ids, "extra"), {""}, {"app", "app"}, {"app name"}, {"path/name"}, {strings.Repeat("a", 81)}} {
		if ValidApplicationIDs(invalid) {
			t.Fatal("invalid application allowlist accepted")
		}
	}
}
