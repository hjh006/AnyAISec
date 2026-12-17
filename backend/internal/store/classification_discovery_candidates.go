package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

// Aggregate the entire signal set before limiting the visible evidence.
// A workspace-defined label cannot impersonate a versioned built-in rule.
var candidatePolicyGrades = func() []byte {
	grades := map[string][]any{}
	for _, p := range collector.RecognitionPolicies() {
		if p.Key == "builtin.metadata.personal" {
			continue
		}
		grades[p.Key] = []any{p.Version, p.Category, p.DataCategory, p.BusinessLevel}
	}
	raw, _ := json.Marshal(grades)
	return raw
}()

// loadCatalogClassificationCandidates supplements the PostgreSQL/OpenAPI loader
// with field-level evidence from discovered tables and individual field assets.
func loadCatalogClassificationCandidates(ctx context.Context, tx pgx.Tx, workspaceID int64, items []AssetClassificationItem) error {
	ids := []int64{}
	positions := map[int64]int{}
	for index, item := range items {
		if strings.HasPrefix(item.Asset.SourceProvider, "discovery:") {
			ids = append(ids, item.Asset.ID)
			positions[item.Asset.ID] = index
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		WITH target_fields AS (
			SELECT target.asset_id,ce.asset_id AS field_asset_id,CASE WHEN ce.kind='file' THEN 'text' WHEN ce.kind='table' THEN ce.table_name ELSE ce.field_name END AS field_name,ce.metadata,
			       ce.observed_at,ce.source_id,ce.run_id,dr.run_ref,ds.provider,
			       COALESCE(`+catalogCurrent+`,false) AND target.run_id=ce.run_id AS current
			FROM plume.catalog_entries target
			JOIN plume.catalog_entries ce ON ce.workspace_id=target.workspace_id
			 AND ce.source_id=target.source_id AND ce.kind IN('field','file','table')
			 AND (ce.id=target.id OR (target.kind='table' AND ce.kind='field' AND ce.parent_ref=target.source_ref))
			LEFT JOIN plume.discovery_sources ds ON ds.id=ce.source_id AND ds.workspace_id=ce.workspace_id
			LEFT JOIN plume.discovery_runs dr ON dr.id=ce.run_id AND dr.workspace_id=ce.workspace_id
			WHERE target.workspace_id=$1 AND target.asset_id=ANY($2)
		), candidates AS (
			SELECT asset_id,field_name,metadata->>'sensitivityCandidate' AS category,
			       'discovery:'||provider AS provider,'metadata'::text AS method,
			       observed_at,source_id,run_ref,current,''::text AS rule_key,0::integer AS rule_version,
			       NULL::bigint AS match_count,NULL::bigint AS scanned_count,''::text AS basis, false AS corroborated
			FROM target_fields WHERE COALESCE(metadata->>'sensitivityCandidate','')<>''
			UNION ALL
			SELECT f.asset_id,f.field_name,h.category,'discovery:'||f.provider,h.method,
			       f.observed_at,f.source_id,f.run_ref,f.current,h.rule_key,h.rule_version,h.match_count,h.scanned_count,
			       CASE WHEN h.scope->>'basis' IN ('name','comment','name_comment','header','json_key','table_name','table_comment','table_name_comment','file_name','cell','fragment','mixed','distribution') THEN h.scope->>'basis' ELSE '' END,
			       COALESCE(h.scope->'corroborated'='true'::jsonb,false)
			FROM target_fields f JOIN plume.discovery_rule_hits h
			 ON h.workspace_id=$1 AND h.asset_id=f.field_asset_id AND h.run_id=f.run_id
		), graded AS (
			SELECT c.*,
			       CASE WHEN rule_key='' THEN
			         CASE WHEN category IN ('national_id','financial_account') THEN 'sensitive_personal'
			              WHEN category IN ('email','phone','personal_name','address','ip_address') THEN 'personal' END
			         ELSE grade->>2 END AS attribute,
			       CASE WHEN rule_key='' THEN category IN ('national_id','financial_account','credential')
			            ELSE grade->>3='confidential' END AS confidential
			FROM candidates c
			LEFT JOIN jsonb_each($4::jsonb) g(k,grade) ON c.rule_key=k AND c.rule_version=(grade->>0)::integer AND c.category=grade->>1
			WHERE category<>'' AND char_length(field_name) BETWEEN 1 AND 256
		), ranked AS (
			SELECT *,count(*) OVER(PARTITION BY asset_id) AS candidate_count,
			       max(CASE WHEN NOT current THEN 0 WHEN attribute='sensitive_personal' THEN 3 WHEN attribute='personal' THEN 2 WHEN attribute='business' THEN 1 ELSE 0 END)
			           OVER(PARTITION BY asset_id) AS grade,
			       bool_or(current AND COALESCE(confidential,false)) OVER(PARTITION BY asset_id) AS secret,
			       row_number() OVER(PARTITION BY asset_id ORDER BY current DESC,
			         confidential DESC NULLS LAST,(attribute='sensitive_personal') DESC NULLS LAST,
			         corroborated DESC,(method<>'metadata') DESC,(rule_key<>'') DESC,field_name,category,method,rule_key,rule_version) AS position
			FROM graded
		)
		SELECT asset_id,field_name,category,provider,method,observed_at,source_id,run_ref,current,
		       rule_key,rule_version,match_count,scanned_count,basis,corroborated,candidate_count,grade,secret
		FROM ranked WHERE position<=$3 ORDER BY asset_id,position
	`, workspaceID, ids, classificationCandidateCap, candidatePolicyGrades)
	if err != nil {
		return err
	}
	for rows.Next() {
		var candidate ClassificationCandidate
		var assetID int64
		var count int
		var grade int
		var secret bool
		if err := rows.Scan(&assetID, &candidate.Name, &candidate.Category, &candidate.Source, &candidate.Method,
			&candidate.ObservedAt, &candidate.SourceID, &candidate.RunID, &candidate.Current, &candidate.RuleKey,
			&candidate.RuleVersion, &candidate.MatchCount, &candidate.ScannedCount, &candidate.Basis, &candidate.Corroborated, &count, &grade, &secret); err != nil {
			rows.Close()
			return err
		}
		candidate.Location = "column"
		if strings.HasPrefix(candidate.Basis, "table_") {
			candidate.Location = "table"
		} else if candidate.Source == "discovery:local_files" {
			candidate.Location = "file"
		}
		if p, ok := collector.RecognitionPolicyFor(candidate.RuleKey, candidate.RuleVersion, candidate.Category); ok {
			candidate.PolicyName, candidate.Family = p.Name, p.Family
		}
		item := &items[positions[assetID]]
		item.Candidates = append(item.Candidates, candidate)
		item.CandidateCount = count
		item.SuggestedCategory = [...]string{"", "business", "personal", "sensitive_personal"}[grade]
		if secret {
			item.SuggestedBusinessLevel = "confidential"
		} else if grade > 0 {
			item.SuggestedBusinessLevel = "internal"
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	return loadCatalogAutomaticClassifications(ctx, tx, workspaceID, ids, positions, items)
}

func loadCatalogAutomaticClassifications(ctx context.Context, tx pgx.Tx, workspaceID int64, ids []int64, positions map[int64]int, items []AssetClassificationItem) error {
	defaultID, err := classificationDefaultTx(ctx, tx, workspaceID)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
		SELECT ce.asset_id,ce.kind,
		       CASE WHEN ce.kind IN ('field','file') THEN jsonb_build_object(
		         'classification',ce.metadata->'classification','classificationRevision',ce.metadata->'classificationRevision') END,
		       CASE WHEN ce.kind='table' OR dr.collection_started_at IS NULL THEN ca.assessment END,
		       dr.run_ref,ce.observed_at,dr.collection_started_at,
		       COALESCE(`+catalogCurrent+`,false),h.created_at
		FROM plume.catalog_entries ce
		JOIN plume.discovery_sources ds ON ds.id=ce.source_id AND ds.workspace_id=ce.workspace_id
		JOIN plume.discovery_runs dr ON dr.id=ce.run_id AND dr.workspace_id=ce.workspace_id
		LEFT JOIN plume.catalog_entries parent ON dr.collection_started_at IS NULL AND ce.kind='field' AND parent.workspace_id=ce.workspace_id
		 AND parent.source_id=ce.source_id AND parent.source_ref=ce.parent_ref AND parent.run_id=ce.run_id
		LEFT JOIN plume.catalog_classification_assessments ca ON ca.workspace_id=ce.workspace_id
		 AND ca.asset_id=CASE WHEN ce.kind='table' THEN ce.asset_id ELSE parent.asset_id END AND ca.run_id=ce.run_id
		LEFT JOIN plume.assets a ON a.workspace_id=ce.workspace_id AND a.id=ce.asset_id
		LEFT JOIN plume.asset_classification_history h ON h.workspace_id=ce.workspace_id
		 AND h.asset_id=ce.asset_id AND h.revision=a.classification_revision AND h.origin='manual'
		WHERE ce.workspace_id=$1 AND ce.asset_id=ANY($2) AND ce.kind IN('table','field','file')
	`, workspaceID, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var assetID int64
		var kind, runRef string
		var metadata, assessment []byte
		var observedAt time.Time
		var current bool
		var manualAt, startedAt *time.Time
		if err := rows.Scan(&assetID, &kind, &metadata, &assessment, &runRef, &observedAt, &startedAt, &current, &manualAt); err != nil {
			return err
		}
		item := &items[positions[assetID]]
		var snapshot CatalogClassificationAssessment
		if len(assessment) > 0 {
			if err := json.Unmarshal(assessment, &snapshot); err != nil {
				return err
			}
		}
		if startedAt != nil {
			snapshot.CollectionStartedAt = *startedAt
		}
		var automatic AutomaticClassification
		if kind == "table" {
			if snapshot.Evaluation == nil {
				continue
			}
			automatic.Evaluation = *snapshot.Evaluation
			automatic.ClassificationRevision = snapshot.ClassificationRevision
			automatic.Comparison, automatic.ComparisonReasons = snapshot.Comparison, snapshot.Reasons
		} else {
			var field struct {
				Evaluation *classificationstandards.Evaluation `json:"classification"`
				Revision   *int64                              `json:"classificationRevision"`
			}
			if err := json.Unmarshal(metadata, &field); err != nil {
				return err
			}
			if field.Evaluation == nil {
				continue
			}
			automatic.Evaluation = *field.Evaluation
			if field.Revision != nil {
				automatic.ClassificationRevision = *field.Revision
			} else {
				automatic.Stale = true
			}
			automatic.Comparison, automatic.ComparisonReasons = compareAutomaticClassification(*item, automatic.Evaluation)
		}
		automatic.RunID, automatic.ObservedAt = runRef, observedAt
		automatic.Stale = automatic.Stale || !current || automatic.ClassificationRevision != item.Revision ||
			automatic.Evaluation.Standard.ID != selectedClassificationStandard(*item, defaultID) ||
			(item.Revision > 0 && item.Origin == "manual" && (manualAt == nil || !snapshot.CollectionStartedAt.After(*manualAt) || !observedAt.After(*manualAt)))
		item.Automatic = &automatic
	}
	return rows.Err()
}
