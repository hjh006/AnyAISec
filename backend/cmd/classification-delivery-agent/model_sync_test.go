package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestCustomerModelActivationAndWithdrawal(t *testing.T) {
	key := bytes.Repeat([]byte("m"), 32)
	node := strings.Repeat("a", 64)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	model, _, err := classificationml.Train([]classificationml.Example{

		{Text: "invoice order amount product catalog", Category: "business", Split: "train"},
		{Text: "product stock inventory quantity", Category: "business", Split: "train"},
		{Text: "invoice billing order revenue", Category: "business", Split: "train"},
		{Text: "customer email contact personal", Category: "personal", Split: "train"},
		{Text: "email phone person name", Category: "personal", Split: "train"},
		{Text: "customer phone address personal", Category: "personal", Split: "train"},
		{Text: "customer email personal address", Category: "personal", Split: "evaluation"},
		{Text: "product invoice stock order", Category: "business", Split: "evaluation"},
	}, .7)
	if err != nil {
		t.Fatal(err)
	}
	digest := classificationml.ModelRef(key, model)
	raw, _ := json.Marshal(model)
	if err := os.WriteFile(filepath.Join(dir, digest+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var withdraw, refuse, invalidate, wrongPermit atomic.Bool
	var failures atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Scarlet-Node-Protocol") != "results-v2" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("protocol")
			w.WriteHeader(401)
			return
		}
		if withdraw.Load() {
			w.WriteHeader(204)
			return
		}
		switch r.URL.Path {
		case "/api/v1/classification-delivery-agent/models/desired":
			_ = json.NewEncoder(w).Encode(store.ModelAdoption{AssignmentID: 5, Generation: 2, ModelDigest: digest, NodeRef: node, Challenge: "test", IssuedAt: time.Now().UnixMicro(), Status: "requested"})
		case "/api/v1/classification-delivery-agent/models/receipts":
			var a store.ModelAdoption
			if json.NewDecoder(r.Body).Decode(&a) != nil || a.ModelDigest != digest || a.NodeRef != node || a.AssignmentID != 5 {
				t.Error("wrong activation receipt")
				w.WriteHeader(422)
				return
			}
			_, _, readErr := classificationml.LoadActive(dir, key, node, time.Now())
			switch a.Status {
			case "prepared":
				if a.Challenge != "test" || (!refuse.Load() && readErr == nil) {
					t.Error("staged model should wait for server permission")
				}
				a.Status = "authorized"
				a.Challenge = "activation"
				if invalidate.Load() {
					if e := os.Remove(filepath.Join(dir, ".pending-model.json")); e != nil {
						t.Error(e)
					}
				}
				if wrongPermit.Load() {
					a.Generation++
				}
				_ = json.NewEncoder(w).Encode(a)
				return
			case "failed":
				if readErr == nil || a.Challenge != "activation" {
					t.Error("unverified failure")
				}
				failures.Add(1)
			case "adopted":
				if readErr != nil || a.Challenge != "activation" {
					t.Error("adoption submitted before local activation")
				}
				calls.Add(1)
				if refuse.Load() {
					w.WriteHeader(409)
					return
				}
			default:
				t.Error("bad state")
				w.WriteHeader(422)
				return
			}
			w.WriteHeader(204)
		default:
			t.Error("unexpected path")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg := configuration{Platform: srv.URL, Token: "fixture-token"}
	if _, e := syncModel(t.Context(), cfg, srv.Client(), dir, node, key); e != nil || calls.Load() != 1 {
		t.Fatal(e)
	}
	if _, _, e := classificationml.LoadActive(dir, key, node, time.Now()); e != nil {
		t.Fatal(e)
	}
	out, e := classificationml.PredictActive(dir, key, node, []string{"customer personal phone", "unseen"})
	if e != nil || out.ModelDigest != digest || strings.Join(out.Categories, ",") != "personal,unknown" {
		t.Fatal("prediction", e)
	}
	refuse.Store(true)
	if _, e = syncModel(t.Context(), cfg, srv.Client(), dir, node, key); e == nil {
		t.Fatal("receipt refused")
	}
	if _, e = classificationml.PredictActive(dir, key, node, []string{"customer personal phone"}); e == nil {
		t.Fatal("model remained after receipt rejection")
	}
	refuse.Store(false)
	wrongPermit.Store(true)
	if ok, e := syncModel(t.Context(), cfg, srv.Client(), dir, node, key); e == nil || ok || calls.Load() != 2 {
		t.Fatal("permit mismatch")
	}
	wrongPermit.Store(false)
	invalidate.Store(true)
	if ok, e := syncModel(t.Context(), cfg, srv.Client(), dir, node, key); e == nil || ok || failures.Load() != 1 || calls.Load() != 2 {
		t.Fatal("failed readback became active")
	}
	invalidate.Store(false)
	if _, e = syncModel(t.Context(), cfg, srv.Client(), dir, node, key); e != nil {
		t.Fatal(e)
	}
	withdraw.Store(true)
	if _, e := syncModel(t.Context(), cfg, srv.Client(), dir, node, key); e != nil {
		t.Fatal(e)
	}
	if _, _, e := classificationml.LoadActive(dir, key, node, time.Now()); e == nil {
		t.Fatal("model remained after withdrawal")
	}
}
