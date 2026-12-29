package classificationml

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProjectedModelsAndActiveTTL(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte("a"), 32)
	sample := trainingFixture()
	p, m, err := ProjectRelease(key, "private-family", "release one", sample, .66)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(sample)
	next, _, err := ProjectRelease(key, "private-family", "release two", sample, .86)
	if err != nil || next.ModelDigest == p.ModelDigest || next.EvaluationDigest != p.EvaluationDigest || next.VersionRef == p.VersionRef || next.FamilyRef != p.FamilyRef {
		t.Fatal("lineage mismatch", err)
	}
	raw, _ := json.Marshal(p)
	for _, original := range []string{"private-family", "release one", "invoice", "customer", "vocabulary", "example"} {
		if bytes.Contains(raw, []byte(original)) {
			t.Fatal("raw material")
		}
	}
	p.Confusion[0][0] = -1
	if _, ok := p.Metrics(); ok {
		t.Fatal("negative count")
	}
	raw, _ = json.Marshal(m)
	name := filepath.Join(dir, p.ModelDigest+".json")
	if err = os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	a := ActiveModel{NodeRef: strings.Repeat("c", 64), Digest: p.ModelDigest, Assignment: 1, Generation: 2, CheckedAt: time.Now().UTC()}
	if StageActive(dir, key, a) != nil || ConfirmActive(dir, key, a) != nil {
		t.Fatal("install failed")
	}
	current, _, err := LoadActive(dir, key, a.NodeRef, time.Now())
	if err != nil || current.Predict("customer personal phone").Category != "personal" {
		t.Fatal("installed model not usable")
	}
	if _, _, err = LoadActive(dir, key, a.NodeRef, a.CheckedAt.Add(AdoptionTTL)); err == nil {
		t.Fatal("expired activation")
	}
	if _, _, err = LoadActive(dir, key, strings.Repeat("d", 64), time.Now()); err == nil {
		t.Fatal("another node")
	}
	a.Generation = 1
	if StageActive(dir, key, a) == nil {
		t.Fatal("generation regressed")
	}
	if err = os.WriteFile(name, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = LoadActive(dir, key, a.NodeRef, time.Now()); err == nil {
		t.Fatal("model replacement undetected")
	}
}

func TestModelActivationLockAndMalformedArtifacts(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	w, e := LockDirectory(dir)
	if e != nil {
		t.Fatal(e)
	}
	if other, e := LockDirectory(dir); e == nil {
		other.Close()
		t.Fatal("concurrent ownership")
	}
	w.Close()
	w, e = LockDirectory(dir)
	if e != nil {
		t.Fatal("restart lock", e)
	}
	defer w.Close()
	m, _, e := Train(trainingFixture(), .67)
	if e != nil {
		t.Fatal(e)
	}
	key := bytes.Repeat([]byte("r"), 32)
	check := func() {
		digest := ModelRef(key, m)
		data, _ := json.Marshal(m)
		if e := os.WriteFile(filepath.Join(dir, digest+".json"), data, 0600); e != nil {
			t.Fatal(e)
		}
		if HasArtifact(dir, key, digest) {
			t.Fatal("inconsistent signed artifact")
		}
	}
	m.Classes[0].Total++
	check()
	m.Classes[0].Total--
	m.Vocabulary["phantom"] = true
	check()
	delete(m.Vocabulary, "phantom")
	m.TrainCount = 1
	check()
	m.TrainCount = 6
	data, _ := json.Marshal(m)
	body := append([]byte(`{"algorithm":"duplicate",`), data[1:]...)
	digest := ModelRef(key, m)
	if e := os.WriteFile(filepath.Join(dir, digest+".json"), body, 0600); e != nil {
		t.Fatal(e)
	}
	if HasArtifact(dir, key, digest) {
		t.Fatal("duplicate field accepted")
	}
}
