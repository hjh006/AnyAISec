package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

// The scoped contract runner builds these from this checkout. No model, text,
// user credential, or external receiver is required outside the local fixture.
func checkModelExecutables(t *testing.T, handler http.Handler, call func(string, string, any, string, int) *httptest.ResponseRecorder,
	path, owner, reviewer, token, node string, publication, delivery, generation int64) {
	t.Helper()
	if contractBinaries() == "" {
		return
	}
	private := t.TempDir()
	if err := os.Chmod(private, 0700); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(IngestOnly(handler))
	defer srv.Close()
	run := func(name string, want bool, input any, args ...string) []byte {
		t.Helper()
		env := []string{"SCARLET_CLASSIFICATION_NODE_REF=" + node, "SCARLET_CLASSIFICATION_MODEL_KEY_HEX=" + strings.Repeat("15", 32)}
		if name == "classification-delivery-agent" {
			env = append(env, "SCARLET_CLASSIFICATION_DELIVERY_TOKEN="+token)
		}
		var data []byte
		if input != nil {
			var err error
			if data, err = json.Marshal(input); err != nil {
				t.Fatal("fixture input")
			}
		}
		raw := runCustomerTool(t, name, env, data, want, args...)
		for _, privateValue := range []string{token, "customer phone", "fixture-private-name", "never-share-this"} {
			if bytes.Contains(raw, []byte(privateValue)) {
				t.Fatal("private field in projected output")
			}
		}
		return raw
	}
	project := func(kind string, input any, want bool) []byte {
		t.Helper()
		return run("result-projector", want, input, "-kind", kind, "-model-dir", private)
	}
	sync := func() {
		t.Helper()
		run("classification-delivery-agent", true, nil, "-model-dir", private, "-once", "-allow-insecure-loopback", "-url", srv.URL)
	}
	query := map[string]any{"texts": []string{"customer phone email personal", "never-share-this"}}
	project("classification_prediction", query, false)
	samples := []classificationml.Example{
		{Text: "invoice order amount product catalog", Category: "business", Split: "train"},
		{Text: "product stock inventory quantity", Category: "business", Split: "train"},
		{Text: "invoice billing order revenue", Category: "business", Split: "train"},
		{Text: "customer email contact personal", Category: "personal", Split: "train"},
		{Text: "email phone person name", Category: "personal", Split: "train"},
		{Text: "customer phone address personal", Category: "personal", Split: "train"},
		{Text: "customer email personal address", Category: "personal", Split: "evaluation"},
		{Text: "product invoice stock order", Category: "business", Split: "evaluation"},
	}
	var versions []store.ModelRelease
	for i := 1; i <= 2; i++ {
		payload := map[string]any{"family": "fixture-private-name", "version": fmt.Sprint(i), "examples": samples, "minScore": .65}
		var projection classificationml.Projection
		if err := json.Unmarshal(project("classification_model", payload, true), &projection); err != nil {
			t.Fatal("invalid local result")
		}
		input := store.ModelReleaseInput{PublicationID: publication, Projection: projection}
		v := contractDecode[store.ModelRelease](t, call("POST", path, input, owner, 201))
		call("POST", fmt.Sprintf("%s/%d/review", path, v.ID), store.ModelReviewInput{Decision: "approved", ModelDigest: projection.ModelDigest}, reviewer, 200)
		versions = append(versions, v)
		samples[0].Text = "invoice stock revenue report"
	}
	if versions[0].Projection.EvaluationDigest != versions[1].Projection.EvaluationDigest ||
		versions[0].Projection.ModelDigest == versions[1].Projection.ModelDigest {
		t.Fatal("evaluation or model drift")
	}
	for index, v := range []store.ModelRelease{versions[0], versions[1], versions[0]} {
		action := "adopt"
		if index == 2 {
			action = "rollback"
		}
		input := store.ModelRolloutInput{Action: action, ExpectedGeneration: generation, NodeRef: node, DeliveryID: delivery, ModelDigest: v.Projection.ModelDigest}
		assignment := contractDecode[store.ModelRollout](t, call("POST", fmt.Sprintf("%s/%d/rollouts", path, v.ID), input, owner, 201))
		generation++
		for range 2 {
			sync()
			var result classificationml.BatchPrediction
			if e := json.Unmarshal(project("classification_prediction", query, true), &result); e != nil ||
				result.ModelDigest != input.ModelDigest || result.Generation != generation || result.Assignment != assignment.ID ||
				strings.Join(result.Categories, ",") != "personal,unknown" {
				t.Fatal("prediction failed or used a different local model")
			}
			r := contractDecode[store.ModelRegistry](t, call("GET", path, nil, reviewer, 200)).Rollouts[0]
			if r.ID != result.Assignment || r.ModelDigest != result.ModelDigest || r.Generation != result.Generation || r.Status != "adopted" || !r.Confirmed || r.LastOutcome != "adopted" {
				t.Fatal("platform and live model disagree")
			}
		}
	}
	v := versions[0]
	call("POST", fmt.Sprintf("%s/%d/review", path, v.ID), store.ModelReviewInput{Decision: "revoked", Revision: 1, ModelDigest: v.Projection.ModelDigest}, reviewer, 200)
	sync()
	project("classification_prediction", query, false)
	t.Log("local model rollout, refresh, rollback and withdrawal verified against both binaries")
}
