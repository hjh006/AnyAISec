package store

import (
	"context"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

// Preserve the original standard-specific evaluation of the four core formats.
// Additional detectors affect data attributes and handling only, never a clause,
// statutory grade, or an already confirmed classification.
func persistCatalogClassification(ctx context.Context, tx pgx.Tx, ws, actor, assetID int64, table collector.DiscoveryTable) (*classificationstandards.Evaluation, error) {
	item, e := scanClassificationAsset(tx.QueryRow(ctx, "SELECT "+assetColumns+`,classification_revision,classification_standard,classification_origin FROM plume.assets WHERE workspace_id=$1 AND id=$2 FOR NO KEY UPDATE`, ws, assetID))
	if e != nil {
		return nil, e
	}
	standard, e := classificationDefaultTx(ctx, tx, ws)
	if e != nil {
		return nil, e
	}
	standard = selectedClassificationStandard(item, standard)
	converted := collector.PostgreSQLTable{MetadataStatus: "partial", Warnings: []string{"catalog_adapter_scope_requires_review"}, Columns: []collector.PostgreSQLColumn{}, ContentAnalysis: &collector.PostgreSQLContentAnalysis{Status: "partial", Method: "bounded_customer_sample", RowsScanned: table.ScannedRows, RowLimit: 200, Columns: []collector.PostgreSQLColumnStatistics{}, Warnings: table.Warnings}}
	var additional []classificationstandards.Fact
	var category, level string
	for _, h := range table.Context {
		if p, ok := collector.MatchBuiltinHit(h); ok && p.Target == "metadata" && len(additional) < 100 {
			count := h.MatchCount
			additional = append(additional, classificationstandards.Fact{Kind: "metadata_candidate", Category: p.Category, Source: "customer_collector_aggregate", Count: &count})
		}
	}
	for _, field := range table.Fields {
		corroborated := collector.CorroboratedHits(field.Hits)
		converted.Columns = append(converted.Columns, collector.PostgreSQLColumn{Name: field.Name, Type: field.Type, Comment: field.Comment, Sensitivity: field.Sensitivity})
		stats := collector.PostgreSQLColumnStatistics{Column: field.Name, Status: "complete", NonNullRows: table.ScannedRows, Matches: []collector.PostgreSQLPatternCount{}}
		for _, hit := range field.Hits {
			p, ok := collector.MatchBuiltinHit(hit)
			if !ok || p.Key == "builtin.metadata.personal" {
				continue
			}
			if p.Automatic && hit.MatchCount <= table.ScannedRows && hit.RuleKey == "builtin."+hit.Category {
				stats.Matches = append(stats.Matches, collector.PostgreSQLPatternCount{Category: hit.Category, Count: hit.MatchCount})
				continue
			}
			kind := "metadata_candidate"
			if p.Target == "content" {
				if hit.MatchCount > table.ScannedRows {
					continue
				}
				kind = "format_match"
			}
			if collector.CanApplyHit(p, hit, corroborated[p.Key]) {
				strongerClassification(&category, &level, p.DataCategory, p.BusinessLevel)
			}
			if len(additional) < 100 {
				count := hit.MatchCount
				additional = append(additional, classificationstandards.Fact{Kind: kind, Column: field.Name, Category: p.Category, Source: "customer_collector_aggregate", Count: &count})
			}
		}
		converted.ContentAnalysis.Columns = append(converted.ContentAnalysis.Columns, stats)
	}
	evaluation, e := classificationstandards.EvaluatePostgreSQL(converted, standard)
	if e != nil {
		return nil, nil
	}
	evaluation.Version = "catalog-bounded-rules-v1"
	if len(additional) > 0 {
		evaluation.Version = "catalog-bounded-rules-v2"
		evaluation.Facts = append(evaluation.Facts, additional...)
		if category != "" {
			evaluation.AutoApplicable = true
			strongerClassification(&evaluation.Category, &evaluation.BusinessLevel, category, level)
			if standard == classificationstandards.DefaultID || standard == "gbt-45574-2025" && category == "sensitive_personal" {
				evaluation.Status = "detected"
			}
		} else if !evaluation.AutoApplicable {
			evaluation.Status = "review_required"
		}
	}
	for i := range evaluation.Facts {
		if evaluation.Facts[i].Source == "source_aggregate" {
			evaluation.Facts[i].Source = "customer_collector_aggregate"
		}
	}
	for i := range evaluation.Rules {
		for j := range evaluation.Rules[i].Facts {
			if evaluation.Rules[i].Facts[j].Source == "source_aggregate" {
				evaluation.Rules[i].Facts[j].Source = "customer_collector_aggregate"
			}
		}
	}
	if e = applyAutomaticClassification(ctx, tx, AutomationJob{workspaceID: ws, actorID: actor}, &item, evaluation); e != nil {
		return nil, e
	}
	catalogResult := catalogEvaluation(evaluation)
	if _, e = tx.Exec(ctx, `UPDATE plume.catalog_entries SET metadata=metadata||jsonb_build_object('classification',$3::jsonb,'classificationRevision',$4::bigint) WHERE workspace_id=$1 AND asset_id=$2`, ws, assetID, catalogResult, item.Revision); e != nil {
		return nil, e
	}
	return &evaluation, nil
}
