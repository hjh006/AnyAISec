package store

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestCatalogApprovalBindsArgumentsWithoutCopyingThem(t *testing.T) {
	const marker = "synthetic-customer-value"
	tool := aisecurity.Tool{ID: "tool", Targets: []string{marker + "-target"}, AllowedArguments: map[string][]string{"record": {marker, "different"}}}
	now := time.Now().UTC()
	r := aisecurity.Request{Kind: "tool", RequestID: "1ae8a388461cb8e384d58da1de889867", ToolID: tool.ID, Target: tool.Targets[0], Arguments: map[string]string{"record": marker}, IssuedAt: now, ExpiresAt: now.Add(time.Minute)}
	ref, err := approvalReference(tool, r)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(ref)
	if err != nil || bytes.Contains(raw, []byte(marker)) {
		t.Fatal("reference contained customer data")
	}
	recovered, err := decodeApproval(raw, tool)
	if err != nil || aisecurity.RequestDigest(r) != aisecurity.RequestDigest(recovered) {
		t.Fatal("approval binding lost")
	}
	ref.ArgumentRefs[0].Value++
	modified, err := ref.request(tool)
	if err != nil || aisecurity.RequestDigest(r) == aisecurity.RequestDigest(modified) {
		t.Fatal("different argument shared a binding")
	}
	ref.ArgumentRefs = append(ref.ArgumentRefs, ref.ArgumentRefs[0])
	if _, err = ref.request(tool); err == nil {
		t.Fatal("ambiguous argument selection accepted")
	}
}
