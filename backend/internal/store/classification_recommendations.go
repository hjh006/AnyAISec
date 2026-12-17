package store

import (
	"context"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

// Workbench recommendations are computed from current evidence without
// modifying the ledger. No statutory conclusion or blanket grade is implied.
type ClassificationRecommendation struct {
	Digest        string `json:"digest"`
	Category      string `json:"category,omitempty"`
	BusinessLevel string `json:"businessLevel,omitempty"`
	Blocked       string `json:"blocked,omitempty"`
}

func classificationRecommendation(item ClassificationWorkbenchItem) *ClassificationRecommendation {
	r := &ClassificationRecommendation{Category: item.SuggestedCategory, BusinessLevel: item.SuggestedBusinessLevel}
	switch {
	case item.Revision > 0 && item.Origin != "automatic":
		r.Blocked = "manual"
	case item.Asset.StatutoryCategory != "unknown" || item.Revision == 0 && (item.Asset.Category != "unknown" || item.Asset.BusinessLevel != "unknown" || item.Asset.ClassificationBasis != ""):
		r.Blocked = "existing"
	case item.NeedsReview || item.TaxonomyStale || item.Catalog != nil && !item.Catalog.Current ||
		item.Automatic != nil && (item.Automatic.Stale || item.Automatic.Comparison == "conflict"):
		r.Blocked = "stale"
	}
	if item.Automatic != nil && !item.Automatic.Stale && item.Automatic.Evaluation.AutoApplicable {
		e := item.Automatic.Evaluation
		strongerClassification(&r.Category, &r.BusinessLevel, e.Category, e.BusinessLevel)
	}
	if item.Origin == "automatic" && r.Blocked == "" {
		strongerClassification(&r.Category, &r.BusinessLevel, item.Asset.Category, item.Asset.BusinessLevel)
	}
	// Include the observed run, not just the grade. The reviewer must see
	// fresh evidence if a collection finishes while the dialog is open.
	r.Digest = discoveryDigest([]any{collector.RecognitionVersion, item.Asset.ID, item.Revision, item.Catalog, item.Candidates,
		item.CandidateCount, item.Automatic, item.Facts, r.Category, r.BusinessLevel, r.Blocked})
	return r
}

type ReviewRecommendation struct {
	ClassificationAssetRevision
	Digest        string `json:"digest"`
	Category      string `json:"category"`
	BusinessLevel string `json:"businessLevel"`
	SuggestionID  int64  `json:"suggestionId,omitempty"`
}

type ReviewRecommendationsInput struct {
	Items      []ReviewRecommendation `json:"items"`
	StandardID string                 `json:"standardId"`
	RuleID     string                 `json:"ruleId"`
}

func checkAISuggestion(ctx context.Context, tx pgx.Tx, ws int64, decision ReviewRecommendation) error {
	var input ClassificationAIMetadata
	if err := readClassificationAIInput(ctx, tx, ws, decision.AssetID, decision.Revision, &input); err != nil {
		return err
	}
	var valid bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM plume.classification_ai_suggestions s
		JOIN plume.classification_ai_profiles p ON p.workspace_id=s.workspace_id AND p.id=s.profile_id AND p.revision=s.profile_revision
		JOIN plume.classification_engine_settings e ON e.workspace_id=p.workspace_id
		WHERE s.workspace_id=$1 AND s.id=$2 AND s.asset_id=$3 AND s.asset_revision=$4
		AND s.category=$5 AND s.business_level=$6 AND s.input_digest=$7 AND s.knowledge_context='[]'::jsonb
		AND p.enabled AND p.allow_metadata AND e.mode='hybrid')`, ws, decision.SuggestionID, decision.AssetID,
		decision.Revision, decision.Category, decision.BusinessLevel, input.InputDigest).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrConflict
	}
	return nil
}

// ReviewClassificationRecommendations atomically accepts different suggestions
// with one shared, explicitly reviewed basis. Use the normal single-item editor
// for overrides, legal grades, changing the taxonomy or revising manual records.
func (s *Store) ReviewClassificationRecommendations(ctx context.Context, ws, actor int64, input ReviewRecommendationsInput) error {
	if len(input.Items) < 1 || len(input.Items) > 100 || input.StandardID == "" {
		return ErrInvalid
	}
	ids := make([]int64, 0, len(input.Items))
	byID := make(map[int64]ReviewRecommendation, len(input.Items))
	for _, d := range input.Items {
		if _, exists := byID[d.AssetID]; exists || d.AssetID < 1 || d.Revision < 0 || d.SuggestionID < 0 || !digestPattern.MatchString(d.Digest) ||
			classificationCategoryRank(d.Category) == 0 || classificationBusinessRank(d.BusinessLevel) == 0 ||
			d.Category == "sensitive_personal" && d.BusinessLevel != "confidential" {
			return ErrInvalid
		}
		ids = append(ids, d.AssetID)
		byID[d.AssetID] = d
	}
	slices.Sort(ids)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, ws, actor, true)
		if err != nil {
			return err
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		if err = lockClassificationPublicationAssets(ctx, tx, ws, ids); err != nil {
			return err
		}
		items, err := readClassificationSelection(ctx, tx, ws, ids, false)
		if err != nil {
			return err
		}
		if len(items) != len(ids) {
			return ErrConflict
		}
		for _, item := range items {
			d := byID[item.Asset.ID]
			r := item.Recommendation
			if item.Revision != d.Revision || r == nil || r.Blocked != "" || r.Digest != d.Digest {
				return ErrConflict
			}
			source := "local"
			if d.SuggestionID != 0 {
				// The quick path cannot lower a stronger local signal.
				if classificationCategoryRank(d.Category) < classificationCategoryRank(r.Category) ||
					classificationBusinessRank(d.BusinessLevel) < classificationBusinessRank(r.BusinessLevel) {
					return ErrConflict
				}
				if err = checkAISuggestion(ctx, tx, ws, d); err != nil {
					return err
				}
				source = "ai"
			} else if d.Category != r.Category || d.BusinessLevel != r.BusinessLevel {
				return ErrConflict
			}
			_, err = updateAssetClassificationTx(ctx, tx, ws, actor, d.AssetID, AssetClassificationInput{Revision: d.Revision,
				Category: d.Category, BusinessLevel: d.BusinessLevel, StatutoryCategory: "unknown",
				Basis: "人工确认分类分级", StandardID: input.StandardID, RuleID: input.RuleID,
				recommendationSource: source, recommendationDigest: d.Digest, suggestionID: d.SuggestionID})
			if err != nil {
				return err
			}
		}
		return captureDataFlowSnapshot(ctx, tx, ws, actor, "classification")
	})
	return storeError(err)
}
