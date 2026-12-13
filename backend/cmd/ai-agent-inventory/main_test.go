package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
)

func TestInventoryUploadRequiresReceiptForSubmittedSnapshot(t *testing.T) {
	const input = `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"namespace":"private-scope","uid":"private-uid","name":"private-name","labels":{"scarletplume.io/ai-agent":"true"},"annotations":{"scarletplume.io/environment":"private-environment","scarletplume.io/owner":"private-owner","scarletplume.io/application-id":"private-app"}}}]}`
	for _, kind := range []string{"missing", "unrelated", "confirmed"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil || bytes.Contains(raw, []byte("private-")) || r.URL.Path != aiagentinventory.KubernetesPath {
					t.Error("collector transmitted unexpected data")
				}
				var result aiagentinventory.KubernetesObservation
				if json.Unmarshal(raw, &result) != nil || !aiagentinventory.ValidKubernetesObservation(result) {
					t.Error("invalid projected result")
				}
				if kind != "missing" {
					if kind == "unrelated" {
						result.DeploymentCount++
					}
					receipt, err := aiagentinventory.ResultReceipt(result)
					if err != nil {
						t.Error(err)
					}
					w.Header().Set(aiagentinventory.ResultReceiptHeader, receipt)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()
			var out bytes.Buffer
			err := run(strings.NewReader(input), &out, "private-scope", server.URL, "spaik_"+strings.Repeat("A", 43), true, []byte(strings.Repeat("k", 32)), nil)
			if (err == nil) != (kind == "confirmed") || strings.Contains(out.String(), "private-") || err != nil && out.Len() > 0 {
				t.Fatal("collector accepted an unrelated response or exposed customer text")
			}
		})
	}
}
