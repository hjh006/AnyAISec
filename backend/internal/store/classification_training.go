package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/jackc/pgx/v5"
)

type ClassificationTrainingModel struct {
	ID            int64                       `json:"id"`
	Name          string                      `json:"name"`
	Algorithm     string                      `json:"algorithm"`
	MinScore      float64                     `json:"minScore"`
	TrainCount    int                         `json:"trainCount"`
	DatasetDigest string                      `json:"datasetDigest"`
	ModelDigest   string                      `json:"modelDigest"`
	Evaluation    classificationml.Evaluation `json:"evaluation"`
	CreatedBy     int64                       `json:"createdBy"`
	Actor         string                      `json:"actor"`
	CreatedAt     time.Time                   `json:"createdAt"`
}
type ClassificationTrainingPrediction struct {
	classificationml.Prediction
	ID            int64     `json:"id"`
	ModelID       int64     `json:"modelId"`
	ModelDigest   string    `json:"modelDigest"`
	AssetID       int64     `json:"assetId"`
	AssetRevision int64     `json:"assetRevision"`
	CreatedBy     int64     `json:"createdBy"`
	CreatedAt     time.Time `json:"createdAt"`
}

// List and detail views need model statistics only. Vocabulary and token counts
// can contain original words and are loaded solely when running a prediction.
const classificationTrainingColumns = `m.id,m.model->>'algorithm',m.model->'minScore',m.model->'trainCount',
	m.dataset_digest,m.model_digest,m.evaluation,m.created_by,m.created_at`

func scanClassificationTraining(row pgx.Row) (ClassificationTrainingModel, error) {
	var m ClassificationTrainingModel
	e := row.Scan(&m.ID, &m.Algorithm, &m.MinScore, &m.TrainCount, &m.DatasetDigest, &m.ModelDigest, &m.Evaluation, &m.CreatedBy, &m.CreatedAt)
	m.Name = fmt.Sprintf("训练模型 #%d", m.ID)
	m.Actor = fmt.Sprintf("成员 #%d", m.CreatedBy)
	return m, e
}
func (s *Store) ClassificationTrainingModels(ctx context.Context, ws, actor int64) ([]ClassificationTrainingModel, error) {
	out := []ClassificationTrainingModel{}
	e := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, "SELECT "+classificationTrainingColumns+" FROM plume.classification_training_models m WHERE m.workspace_id=$1 ORDER BY m.id DESC LIMIT 100", ws)
		if e != nil {
			return e
		}
		out, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ClassificationTrainingModel, error) {
			return scanClassificationTraining(row)
		})
		return e
	})
	return out, storeError(e)
}
func (s *Store) ClassificationTrainingModel(ctx context.Context, ws, actor, id int64) (ClassificationTrainingModel, error) {
	var out ClassificationTrainingModel
	e := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		out, e = scanClassificationTraining(tx.QueryRow(ctx, "SELECT "+classificationTrainingColumns+" FROM plume.classification_training_models m WHERE m.workspace_id=$1 AND m.id=$2", ws, id))
		return e
	})
	return out, storeError(e)
}
func classificationMetadataText(m ClassificationAIMetadata) string {
	var b strings.Builder
	b.WriteString(m.Name)
	b.WriteByte(' ')
	b.WriteString(m.System)
	b.WriteByte(' ')
	b.WriteString(m.Kind)
	for _, f := range m.Fields {
		b.WriteByte(' ')
		b.WriteString(f.Name)
		b.WriteByte(' ')
		b.WriteString(f.Type)
	}
	return b.String()
}
func (s *Store) PredictClassificationModel(ctx context.Context, ws, actor, modelID, assetID, revision int64) (ClassificationTrainingPrediction, error) {
	metadata, e := s.ClassificationAIInput(ctx, ws, actor, assetID, revision)
	if e != nil {
		return ClassificationTrainingPrediction{}, e
	}
	out := ClassificationTrainingPrediction{ModelID: modelID, AssetID: assetID, AssetRevision: revision, CreatedBy: actor}
	e = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := classificationAIEditor(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var model classificationml.Model
		if e := tx.QueryRow(ctx, "SELECT model,model_digest FROM plume.classification_training_models WHERE workspace_id=$1 AND id=$2", ws, modelID).Scan(&model, &out.ModelDigest); e != nil {
			return e
		}
		out.Prediction = model.Predict(classificationMetadataText(metadata))
		out.MatchedTokens = []string{}
		var current int64
		if e := tx.QueryRow(ctx, "SELECT classification_revision FROM plume.assets WHERE workspace_id=$1 AND id=$2 FOR NO KEY UPDATE", ws, assetID).Scan(&current); e != nil {
			return e
		}
		if current != revision {
			return ErrConflict
		}
		raw, e := json.Marshal(out.Prediction)
		if e != nil {
			return e
		}
		return tx.QueryRow(ctx, "INSERT INTO plume.classification_training_predictions(workspace_id,model_id,asset_id,asset_revision,snapshot,created_by) VALUES($1,$2,$3,$4,$5,$6) RETURNING id,created_at", ws, modelID, assetID, revision, raw, actor).Scan(&out.ID, &out.CreatedAt)
	})
	return out, storeError(e)
}
