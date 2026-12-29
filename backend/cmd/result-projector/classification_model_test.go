package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
)

func TestCustomerPrivateModelPredictor(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	key := bytes.Repeat([]byte("u"), 32)
	secret, node := hex.EncodeToString(key), strings.Repeat("c", 64)
	examples := []classificationml.Example{
		{Text: "invoice order amount product catalog", Category: "business", Split: "train"},
		{Text: "product stock inventory quantity", Category: "business", Split: "train"},
		{Text: "invoice billing order revenue", Category: "business", Split: "train"},
		{Text: "customer email contact personal", Category: "personal", Split: "train"},
		{Text: "email phone person name", Category: "personal", Split: "train"},
		{Text: "customer phone address personal", Category: "personal", Split: "train"},
		{Text: "customer email personal address", Category: "personal", Split: "evaluation"},
		{Text: "product invoice stock order", Category: "business", Split: "evaluation"},
	}
	raw, _ := json.Marshal(map[string]any{"family": "local-id", "version": "private-id", "examples": examples})
	v, e := projectClassificationModel(bytes.NewReader(raw), dir, secret)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = projectClassificationModel(bytes.NewReader(raw), dir, secret); e != nil {
		t.Fatal("immutable retry", e)
	}
	p := v.(classificationml.Projection)
	a := classificationml.ActiveModel{NodeRef: node, Digest: p.ModelDigest, Generation: 2, Assignment: 100, CheckedAt: time.Now().UTC()}
	if e = classificationml.StageActive(dir, key, a); e != nil {
		t.Fatal(e)
	}
	const standard = `{"texts":["customer email personal","privatevalue"]}`
	predict := func(s string) (any, error) {
		return projectClassificationPrediction(strings.NewReader(s), dir, secret, node)
	}
	if _, e = predict(standard); e == nil {
		t.Fatal("unconfirmed prediction")
	}
	bad := a
	bad.Generation++
	if classificationml.ConfirmActive(dir, key, bad) == nil {
		t.Fatal("different grant")
	}
	if e = classificationml.ConfirmActive(dir, key, a); e != nil {
		t.Fatal(e)
	}
	res, e := predict(standard)
	if e != nil {
		t.Fatal(e)
	}
	b := res.(classificationml.BatchPrediction)
	if b.ModelDigest != p.ModelDigest || b.Generation != 2 || b.Assignment != 100 || strings.Join(b.Categories, ",") != "personal,unknown" {
		t.Fatal("mismatch")
	}
	out, _ := json.Marshal(b)
	for _, s := range []string{"email", "customer", "privatevalue", "local-id", "private-id", "tokens", "scores", secret, node} {
		if bytes.Contains(out, []byte(s)) {
			t.Fatal("private feature leak")
		}
	}
	for _, s := range []string{`{"texts":[]}`, `{"texts":["a"],"texts":["b"]}`, `{"texts":["a"],"extra":true}`, `{"Texts":["a"]}`, `{"texts":["a",""]}`, `{"texts":["` + strings.Repeat("a", 1001) + `"]}`, standard + standard} {
		if v, e := predict(s); v != nil || e == nil {
			t.Fatal("accepted invalid prediction input")
		}
	}
	if e = classificationml.Withdraw(dir); e != nil {
		t.Fatal(e)
	}
	if _, e = predict(standard); e == nil {
		t.Fatal("withdrawn prediction")
	}
}
