package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
)

func TestClassificationTrainingLegacySummaryAndPrediction(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	const marker = "legacyprivateclassifier"
	model, evaluation, err := classificationml.Train([]classificationml.Example{
		{Text: marker + " invoice", Category: "business", Split: "train"},
		{Text: marker + " purchase", Category: "business", Split: "train"},
		{Text: marker + " total", Category: "business", Split: "train"},
		{Text: "phone caller", Category: "personal", Split: "train"},
		{Text: "phone contact", Category: "personal", Split: "train"},
		{Text: "phone customer", Category: "personal", Split: "train"},
		{Text: marker + " invoice total", Category: "business", Split: "evaluation"},
		{Text: "phone caller contact", Category: "personal", Split: "evaluation"},
	}, .55)
	if err != nil {
		t.Fatal(err)
	}
	var modelID int64
	digest := classificationml.Digest(model)
	err = f.pool.QueryRow(ctx, `INSERT INTO plume.classification_training_models(workspace_id,name,model,dataset,dataset_digest,model_digest,evaluation,created_by)
		VALUES($1,$2,$3,'[]',$4,$5,$6,$7) RETURNING id`, f.ws.ID, marker, model, strings.Repeat("a", 64), digest, evaluation, f.user.ID).Scan(&modelID)
	if err != nil {
		t.Fatal(err)
	}

	detail, err := f.repo.ClassificationTrainingModel(ctx, f.ws.ID, f.user.ID, modelID)
	if err != nil {
		t.Fatal(err)
	}
	items, err := f.repo.ClassificationTrainingModels(ctx, f.ws.ID, f.user.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("list: count=%d error=%v", len(items), err)
	}
	for _, m := range []ClassificationTrainingModel{detail, items[0]} {
		raw, err := json.Marshal(m)
		if err != nil || bytes.Contains(raw, []byte(marker)) || bytes.Contains(raw, []byte(f.user.Username)) ||
			m.Name != fmt.Sprintf("训练模型 #%d", modelID) || m.Actor != fmt.Sprintf("成员 #%d", f.user.ID) || m.ID != modelID || m.Algorithm != model.Algorithm || m.TrainCount != 6 || m.MinScore != .55 || m.ModelDigest != digest || m.Evaluation.Count != 2 {
			t.Fatal("legacy model view exposed a private label or dropped its statistics")
		}
	}
	asset, err := f.repo.CreateAsset(ctx, f.ws.ID, marker, "synthetic", "")
	if err != nil {
		t.Fatal(err)
	}
	prediction, err := f.repo.PredictClassificationModel(ctx, f.ws.ID, f.user.ID, modelID, asset.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if prediction.Category != "business" || len(prediction.Scores) != 2 || len(prediction.MatchedTokens) != 0 || prediction.ModelDigest != digest {
		t.Fatal("historical model no longer predicts a result without private tokens")
	}
	var snapshot []byte
	err = f.pool.QueryRow(ctx, "SELECT snapshot FROM plume.classification_training_predictions WHERE id=$1", prediction.ID).Scan(&snapshot)
	if err != nil || bytes.Contains(snapshot, []byte(marker)) {
		t.Fatal("frozen prediction contains the private training vocabulary")
	}
	_, err = f.repo.PredictClassificationModel(ctx, f.ws.ID, f.user.ID, modelID, asset.ID, 1)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale asset revision: %v", err)
	}
	var preserved bool
	err = f.pool.QueryRow(ctx, "SELECT name=$2 AND (model->'vocabulary') ? $2 FROM plume.classification_training_models WHERE id=$1", modelID, marker).Scan(&preserved)
	if err != nil || !preserved {
		t.Fatal("legacy model source changed")
	}
}
