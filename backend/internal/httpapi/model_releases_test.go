package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func checkClassificationReleases(t *testing.T, call func(string, string, any, string, int) *httptest.ResponseRecorder, handler http.Handler, base string, p store.ClassificationPublication, own, review, foreign string) {
	path := base + "/model-releases"
	ref := func(n int) string { return fmt.Sprintf("%064x", n) }
	input := store.ModelReleaseInput{PublicationID: p.ID, Projection: classificationml.Projection{
		Algorithm: classificationml.ReleaseAlgorithm, FamilyRef: ref(1), VersionRef: ref(2), EvaluationDigest: ref(3), ModelDigest: ref(4), TrainCount: 24, Confusion: [][]int{{6, 2, 0, 1}, {1, 8, 0, 0}, {0, 0, 3, 1}},
	}}
	call("POST", path, input, review, 403)
	call("POST", path, input, foreign, 404)
	call("POST", path, map[string]any{"projection": map[string]any{"examples": []string{"private-sample"}}}, own, 400)
	call("GET", path+"?before=-1", nil, own, 400)
	v1 := contractDecode[store.ModelRelease](t, call("POST", path, input, own, 201))
	if v1.Status != "pending" || v1.SnapshotDigest != p.SnapshotDigest || v1.Metrics[0].FN != 3 || v1.Metrics[0].FP != 1 || v1.Metrics[0].Abstained != 1 {
		t.Fatal("missing publication/metrics")
	}
	if retry := contractDecode[store.ModelRelease](t, call("POST", path, input, own, 201)); retry.ID != v1.ID {
		t.Fatal("duplicate model version")
	}
	input.Projection.ModelDigest = ref(5)
	call("POST", path, input, own, 409)
	input.Projection.VersionRef = ref(6)
	input.Projection.Confusion = [][]int{{9, 0, 0, 0}, {0, 9, 0, 0}, {0, 0, 4, 0}}
	v2 := contractDecode[store.ModelRelease](t, call("POST", path, input, own, 201))
	if v2.Metrics[0].FN != 0 || v2.Metrics[0].FP != 0 || v2.Projection.EvaluationDigest != v1.Projection.EvaluationDigest {
		t.Fatal("release comparison")
	}
	endpoint := func(v store.ModelRelease, action string) string { return fmt.Sprintf("%s/%d/%s", path, v.ID, action) }
	for _, v := range []store.ModelRelease{v1, v2} {
		body := store.ModelReviewInput{Decision: "approved", ModelDigest: v.Projection.ModelDigest}
		call("POST", endpoint(v, "review"), body, own, 403)
		call("POST", endpoint(v, "review"), body, review, 200)
		call("POST", endpoint(v, "review"), body, review, 200)
		body.Decision = "rejected"
		call("POST", endpoint(v, "review"), body, review, 409)
	}
	issued := contractDecode[struct {
		Target store.ClassificationDeliveryTarget
		Token  string
	}](t, call("POST", base+"/delivery-targets", store.ClassificationDeliveryTargetInput{Name: "Model node", Endpoint: "https://recipient.invalid/hook", Enabled: true, MinSeverity: "high"}, own, 201))
	delivery := contractDecode[store.ClassificationDelivery](t, call("POST", fmt.Sprintf("%s/publications/%d/deliveries", base, p.ID), map[string]int64{"targetId": issued.Target.ID}, own, 201))
	machine := func(route string, body any, code int) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", route, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+issued.Token)
		r.Header.Set("X-Scarlet-Node-Protocol", "results-v2")
		w := httptest.NewRecorder()
		IngestOnly(handler).ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s got%d want%d %.200s", route, w.Code, code, w.Body.String())
		}
		return w
	}
	roll := func(v store.ModelRelease, action string, gen int64) store.ModelRolloutInput {
		return store.ModelRolloutInput{Action: action, ExpectedGeneration: gen, NodeRef: ref(45), DeliveryID: delivery.ID, ModelDigest: v.Projection.ModelDigest}
	}
	call("POST", endpoint(v1, "rollouts"), roll(v1, "adopt", 0), own, 404)
	lease := ref(100)
	claim := contractDecode[store.ClassificationDeliveryClaim](t, machine(classificationDeliveryClaimPath, map[string]string{"leaseId": lease}, 200))
	if delivery.ID != claim.ID {
		t.Fatal("wrong delivery")
	}
	machine(classificationDeliveryReceiptPath, store.ClassificationDeliveryReceipt{DeliveryID: claim.ID, LeaseID: lease, Status: "accepted", PayloadDigest: claim.PayloadDigest}, 200)
	call("POST", endpoint(v1, "rollouts"), roll(v1, "adopt", 0), review, 403)
	call("POST", endpoint(v1, "rollouts"), roll(v1, "rollback", 0), own, 422)
	desired := map[string]string{"nodeRef": ref(45)}
	var old store.ModelAdoption
	for i, v := range []store.ModelRelease{v1, v2, v1} {
		action := "adopt"
		if i == 2 {
			action = "rollback"
		}
		in := roll(v, action, int64(i))
		next := contractDecode[store.ModelRollout](t, call("POST", endpoint(v, "rollouts"), in, own, 201))
		if next.Confirmed || next.Status != "requested" || next.Generation != int64(i+1) {
			t.Fatal("publication delivery mistaken for adoption")
		}
		call("POST", endpoint(v, "rollouts"), in, own, 201)
		if old.AssignmentID > 0 {
			machine(modelAdoptedPath, old, 409)
		}
		machine(modelDesiredPath, map[string]string{"nodeRef": ref(46)}, 204)
		receipt := contractDecode[store.ModelAdoption](t, machine(modelDesiredPath, desired, 200))
		receipt.Status = "adopted"
		if receipt.ModelDigest != v.Projection.ModelDigest || receipt.AssignmentID != next.ID {
			t.Fatal("unbound adoption")
		}
		bad := receipt
		bad.IssuedAt++
		machine(modelAdoptedPath, bad, 409)
		machine(modelAdoptedPath, receipt, 409)
		receipt.Status = "prepared"
		grant := contractDecode[store.ModelAdoption](t, machine(modelAdoptedPath, receipt, 200))
		if grant.Status != "authorized" || grant.Challenge == receipt.Challenge || grant.Challenge == "" || grant.IssuedAt != receipt.IssuedAt {
			t.Fatal("missing independent permission")
		}
		if retry := contractDecode[store.ModelAdoption](t, machine(modelAdoptedPath, receipt, 200)); retry != grant {
			t.Fatal("ambiguous retry")
		}
		pending := contractDecode[store.ModelRegistry](t, call("GET", path, nil, review, 200)).Rollouts[0]
		if pending.Confirmed || pending.Status != "requested" || pending.ReceivedAt != nil || pending.ReceiptDigest != "" {
			t.Fatal("preparation mistaken for adoption")
		}
		receipt = grant
		machine(modelAdoptedPath, receipt, 400)
		receipt.Status = "adopted"
		bad = receipt
		bad.Generation++
		machine(modelAdoptedPath, bad, 409)
		machine(modelAdoptedPath, receipt, 204)
		machine(modelAdoptedPath, receipt, 204)
		old = receipt
		receipt.Status = "failed"
		machine(modelAdoptedPath, receipt, 409)
	}
	state := contractDecode[store.ModelRegistry](t, call("GET", path, nil, review, 200))
	if len(state.Releases) != 2 || len(state.Rollouts) != 3 || state.Rollouts[0].ReleaseID != v1.ID || !state.Rollouts[0].Confirmed || state.Rollouts[1].Confirmed || state.Rollouts[0].Action != "rollback" || state.Releases[1].Revision != 1 {
		t.Fatal("lost lineage or stale node")
	}
	call("POST", endpoint(v1, "review"), store.ModelReviewInput{Revision: 1, Decision: "revoked", ModelDigest: v1.Projection.ModelDigest}, review, 200)
	machine(modelDesiredPath, desired, 204)
	machine(modelAdoptedPath, old, 409)
	state = contractDecode[store.ModelRegistry](t, call("GET", path, nil, own, 200))
	if state.Rollouts[0].Authorized || state.Rollouts[0].Confirmed || state.Rollouts[0].Status != "adopted" || len(state.Releases[1].Reviews) != 2 {
		t.Fatal("withdrawal rewrote original evidence")
	}
	for _, bad := range []string{"private-sample", issued.Token, "recipient.invalid"} {
		if raw, _ := json.Marshal(state); strings.Contains(string(raw), bad) {
			t.Fatal("model response contains private data")
		}
	}
	checkModelExecutables(t, handler, call, path, own, review, issued.Token, ref(45), p.ID, delivery.ID, 3)
}
