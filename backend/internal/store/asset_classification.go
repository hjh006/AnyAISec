package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

const (
	classificationPageLimit    = 50
	classificationHistoryLimit = 50
	classificationCandidateCap = 20
)

type ClassificationCandidate struct {
	Basis        string    `json:"basis,omitempty"`
	Corroborated bool      `json:"corroborated,omitempty"`
	PolicyName   string    `json:"policyName,omitempty"`
	Family       string    `json:"family,omitempty"`
	Name         string    `json:"name"`
	Category     string    `json:"category"`
	Source       string    `json:"source"`
	Location     string    `json:"location,omitempty"`
	ObservedAt   time.Time `json:"observedAt"`
	RunID        string    `json:"runId,omitempty"`
	ScanID       *int64    `json:"scanId,omitempty"`
	SourceID     *int64    `json:"sourceId,omitempty"`
	RuleKey      string    `json:"ruleKey,omitempty"`
	RuleVersion  int       `json:"ruleVersion,omitempty"`
	Current      *bool     `json:"current,omitempty"`
	Method       string    `json:"method,omitempty"`
	MatchCount   *int64    `json:"matchCount,omitempty"`
	ScannedCount *int64    `json:"scannedCount,omitempty"`
}

type AssetClassificationItem struct {
	Asset                  Asset                              `json:"asset"`
	Revision               int64                              `json:"revision"`
	Candidates             []ClassificationCandidate          `json:"candidates"`
	CandidateCount         int                                `json:"candidateCount"`
	SuggestedCategory      string                             `json:"suggestedCategory,omitempty"`
	SuggestedBusinessLevel string                             `json:"suggestedBusinessLevel,omitempty"`
	Standard               *classificationstandards.Reference `json:"standard,omitempty"`
	Origin                 string                             `json:"origin"`
	Automatic              *AutomaticClassification           `json:"automatic,omitempty"`
	Taxonomy               *ClassificationTaxonomyReference   `json:"taxonomy,omitempty"`
	TaxonomyStale          bool                               `json:"taxonomyStale,omitempty"`
}

type AssetClassificationHistory struct {
	RecommendationSource      string                             `json:"recommendationSource,omitempty"`
	RecommendationDigest      string                             `json:"recommendationDigest,omitempty"`
	SuggestionID              *int64                             `json:"suggestionId,omitempty"`
	ID                        int64                              `json:"id"`
	Revision                  int64                              `json:"revision"`
	Actor                     string                             `json:"actor"`
	CreatedAt                 time.Time                          `json:"createdAt"`
	Category                  string                             `json:"category"`
	BusinessLevel             string                             `json:"businessLevel"`
	StatutoryCategory         string                             `json:"statutoryCategory"`
	Basis                     string                             `json:"basis"`
	PreviousCategory          string                             `json:"previousCategory"`
	PreviousBusinessLevel     string                             `json:"previousBusinessLevel"`
	PreviousStatutoryCategory string                             `json:"previousStatutoryCategory"`
	PreviousBasis             string                             `json:"previousBasis"`
	Standard                  *classificationstandards.Reference `json:"standard,omitempty"`
	Origin                    string                             `json:"origin"`
	Taxonomy                  *ClassificationTaxonomyReference   `json:"taxonomy,omitempty"`
}

type AssetClassificationDetail struct {
	Collection        *ClassificationCollection `json:"collection,omitempty"`
	InventorySnapshot *AutomaticClassification  `json:"inventorySnapshot,omitempty"`
	AssetClassificationItem
	History          []AssetClassificationHistory `json:"history"`
	HistoryTruncated bool                         `json:"historyTruncated,omitempty"`
}

type AssetClassificationCounts struct {
	Total           int64 `json:"total"`
	Pending         int64 `json:"pending"`
	Reviewed        int64 `json:"reviewed"`
	Automatic       int64 `json:"automatic"`
	ImportantOrCore int64 `json:"importantOrCore"`
}

type AssetClassificationPage struct {
	Items      []AssetClassificationItem `json:"items"`
	NextCursor *int64                    `json:"nextCursor"`
	Counts     AssetClassificationCounts `json:"counts"`
}

type AssetClassificationFilter struct {
	After             int64
	Status            string
	StatutoryCategory string
}

type AssetClassificationInput struct {
	recommendationSource string
	recommendationDigest string
	suggestionID         int64
	Revision             int64
	Category             string
	BusinessLevel        string
	StatutoryCategory    string
	Basis                string
	StandardID           string
	LevelCode            string
	RuleID               string
	TaxonomyID           *int64
}

func validStatutoryCategory(category string) bool {
	switch category {
	case "unknown", "general", "important", "core":
		return true
	default:
		return false
	}
}

func validClassification(input AssetClassificationInput) bool {
	switch input.Category {
	case "unknown", "business", "personal", "sensitive_personal":
	default:
		return false
	}
	switch input.BusinessLevel {
	case "unknown", "internal", "confidential":
	default:
		return false
	}
	return input.Revision >= 0 && validStatutoryCategory(input.StatutoryCategory) && validCheckText(input.Basis, 400)
}

func scanClassificationAsset(row pgx.Row) (AssetClassificationItem, error) {
	item := AssetClassificationItem{Candidates: make([]ClassificationCandidate, 0)}
	var err error
	item.Asset, err = scanAsset(row, &item.Revision, &item.Standard, &item.Origin)
	return item, err
}

func (s *Store) ListAssetClassifications(ctx context.Context, workspaceID, actorID int64, filter AssetClassificationFilter) (AssetClassificationPage, error) {
	if filter.After < 0 || filter.Status != "" && filter.Status != "pending" && filter.Status != "reviewed" && filter.Status != "automatic" ||
		filter.StatutoryCategory != "" && !validStatutoryCategory(filter.StatutoryCategory) {
		return AssetClassificationPage{}, ErrInvalid
	}
	var page AssetClassificationPage
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, workspaceID, actorID, false); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			SELECT count(*), count(*) FILTER (WHERE classification_revision = 0),
			       count(*) FILTER (WHERE classification_revision > 0 AND classification_origin = 'manual'),
			       count(*) FILTER (WHERE classification_revision > 0 AND classification_origin = 'automatic'),
			       count(*) FILTER (WHERE statutory_category IN ('important', 'core'))
			FROM plume.assets WHERE workspace_id = $1
		`, workspaceID).Scan(&page.Counts.Total, &page.Counts.Pending, &page.Counts.Reviewed, &page.Counts.Automatic, &page.Counts.ImportantOrCore); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT "+assetColumns+`, classification_revision, classification_standard, classification_origin
			FROM plume.assets WHERE workspace_id = $1 AND id > $2
			  AND CASE $3::text WHEN 'pending' THEN classification_revision = 0
			                    WHEN 'reviewed' THEN classification_revision > 0 AND classification_origin = 'manual'
			                    WHEN 'automatic' THEN classification_revision > 0 AND classification_origin = 'automatic' ELSE true END
			  AND ($4::text = '' OR statutory_category = $4)
			ORDER BY id LIMIT $5
		`, workspaceID, filter.After, filter.Status, filter.StatutoryCategory, classificationPageLimit+1)
		if err != nil {
			return err
		}
		page.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (AssetClassificationItem, error) {
			return scanClassificationAsset(row)
		})
		if err != nil {
			return err
		}
		if len(page.Items) > classificationPageLimit {
			page.Items = page.Items[:classificationPageLimit]
			cursor := page.Items[classificationPageLimit-1].Asset.ID
			page.NextCursor = &cursor
		}
		return loadClassificationCandidates(ctx, tx, workspaceID, page.Items)
	})
	return page, storeError(err)
}

func (s *Store) GetAssetClassification(ctx context.Context, workspaceID, actorID, assetID int64) (AssetClassificationDetail, error) {
	var detail AssetClassificationDetail
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, workspaceID, actorID, false); err != nil {
			return err
		}
		item, err := scanClassificationAsset(tx.QueryRow(ctx, "SELECT "+assetColumns+`, classification_revision, classification_standard, classification_origin
			FROM plume.assets WHERE workspace_id = $1 AND id = $2`, workspaceID, assetID))
		if err != nil {
			return err
		}
		detail, err = classificationDetail(ctx, tx, workspaceID, item)
		return err
	})
	return detail, storeError(err)
}

func (s *Store) UpdateAssetClassification(ctx context.Context, workspaceID, actorID, assetID int64, input AssetClassificationInput) (AssetClassificationDetail, error) {
	var detail AssetClassificationDetail
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, workspaceID, actorID, true)
		if e != nil {
			return e
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		item, e := updateAssetClassificationTx(ctx, tx, workspaceID, actorID, assetID, input)
		if e != nil {
			return e
		}
		detail, e = classificationDetail(ctx, tx, workspaceID, item)
		if e != nil {
			return e
		}
		return captureDataFlowSnapshot(ctx, tx, workspaceID, actorID, "classification")
	})
	return detail, storeError(err)
}

func updateAssetClassificationTx(ctx context.Context, tx pgx.Tx, workspaceID, actorID, assetID int64, input AssetClassificationInput) (AssetClassificationItem, error) {
	input.Basis = strings.TrimSpace(input.Basis)
	if assetID < 1 || !validClassification(input) || input.TaxonomyID != nil && *input.TaxonomyID < 0 {
		return AssetClassificationItem{}, ErrInvalid
	}
	input.Basis = "人工确认分类分级"
	var selected *classificationstandards.Reference
	if input.StandardID != "" {
		var e error
		selected, e = classificationstandards.Select(input.StandardID, input.LevelCode, input.RuleID, input.StatutoryCategory)
		if e != nil {
			return AssetClassificationItem{}, e
		}
	} else if input.LevelCode != "" || input.RuleID != "" {
		return AssetClassificationItem{}, classificationstandards.ErrSelection
	}
	previous, e := scanClassificationAsset(tx.QueryRow(ctx, "SELECT "+assetColumns+`,classification_revision,classification_standard,classification_origin FROM plume.assets WHERE workspace_id=$1 AND id=$2 FOR NO KEY UPDATE`, workspaceID, assetID))
	if e != nil {
		return AssetClassificationItem{}, e
	}
	if previous.Revision != input.Revision {
		return AssetClassificationItem{}, ErrConflict
	}
	reference := selected
	if reference == nil {
		reference = previous.Standard
		if reference != nil && reference.StatutoryCategory != "" && reference.StatutoryCategory != input.StatutoryCategory {
			return AssetClassificationItem{}, classificationstandards.ErrSelection
		}
	}
	var taxonomy *ClassificationTaxonomyReference
	if e = tx.QueryRow(ctx, `SELECT classification_taxonomy FROM plume.assets WHERE workspace_id=$1 AND id=$2`, workspaceID, assetID).Scan(&taxonomy); e != nil {
		return AssetClassificationItem{}, e
	}
	if input.TaxonomyID != nil {
		taxonomy = nil
		if *input.TaxonomyID > 0 {
			nodes, e := readClassificationTaxonomy(ctx, tx, workspaceID)
			if e != nil {
				return AssetClassificationItem{}, e
			}
			var enabled bool
			taxonomy, enabled, e = classificationTaxonomyReference(indexClassificationTaxonomy(nodes), *input.TaxonomyID)
			if e != nil || !enabled {
				return AssetClassificationItem{}, ErrInvalid
			}
		}
	}
	item, e := scanClassificationAsset(tx.QueryRow(ctx, `UPDATE plume.assets SET category=$3,business_level=$4,statutory_category=$5,classification_basis=$6,classification_revision=classification_revision+1,classification_standard=$7,classification_origin='manual',classification_taxonomy=$8 WHERE workspace_id=$1 AND id=$2 RETURNING `+assetColumns+`,classification_revision,classification_standard,classification_origin`, workspaceID, assetID, input.Category, input.BusinessLevel, input.StatutoryCategory, input.Basis, reference, taxonomy))
	if e != nil {
		return AssetClassificationItem{}, e
	}
	item.Taxonomy = taxonomy
	old := previous.Asset
	_, e = tx.Exec(ctx, `INSERT INTO plume.asset_classification_history(workspace_id,asset_id,revision,actor_id,category,business_level,statutory_category,basis,previous_category,previous_business_level,previous_statutory_category,previous_basis,standard_reference,taxonomy_reference,recommendation_source,recommendation_digest,suggestion_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NULLIF($17::bigint,0))`, workspaceID, assetID, item.Revision, actorID, input.Category, input.BusinessLevel, input.StatutoryCategory, input.Basis, old.Category, old.BusinessLevel, old.StatutoryCategory, "", reference, taxonomy, input.recommendationSource, input.recommendationDigest, input.suggestionID)
	if e == nil {
		e = queueAssessmentRefresh(ctx, tx, workspaceID, 0, []int64{assetID})
	}
	return item, e
}

func classificationDetail(ctx context.Context, tx pgx.Tx, workspaceID int64, item AssetClassificationItem) (AssetClassificationDetail, error) {
	items := []AssetClassificationItem{item}
	if err := loadClassificationCandidates(ctx, tx, workspaceID, items); err != nil {
		return AssetClassificationDetail{}, err
	}
	rows, err := tx.Query(ctx, `
		SELECT h.id, h.revision, '成员 #' || h.actor_id::text, h.created_at, h.category, h.business_level, h.statutory_category,
            CASE WHEN h.origin='automatic' THEN '依据源内格式统计自动分类' ELSE '人工确认分类分级' END,
			       h.previous_category, h.previous_business_level, h.previous_statutory_category, '', h.standard_reference, h.origin, h.taxonomy_reference,h.recommendation_source,h.recommendation_digest,h.suggestion_id
		FROM plume.asset_classification_history h
		WHERE h.workspace_id = $1 AND h.asset_id = $2 ORDER BY h.revision DESC LIMIT $3
	`, workspaceID, item.Asset.ID, classificationHistoryLimit+1)
	if err != nil {
		return AssetClassificationDetail{}, err
	}
	history, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AssetClassificationHistory, error) {
		var record AssetClassificationHistory
		err := row.Scan(&record.ID, &record.Revision, &record.Actor, &record.CreatedAt,
			&record.Category, &record.BusinessLevel, &record.StatutoryCategory, &record.Basis,
			&record.PreviousCategory, &record.PreviousBusinessLevel, &record.PreviousStatutoryCategory, &record.PreviousBasis, &record.Standard, &record.Origin, &record.Taxonomy, &record.RecommendationSource, &record.RecommendationDigest, &record.SuggestionID)
		return record, err
	})
	if err != nil {
		return AssetClassificationDetail{}, err
	}
	out := AssetClassificationDetail{
		AssetClassificationItem: items[0],
		History:                 history[:min(len(history), classificationHistoryLimit)],
		HistoryTruncated:        len(history) > classificationHistoryLimit,
	}
	if err := classificationCollection(ctx, tx, workspaceID, &out); err != nil {
		return AssetClassificationDetail{}, err
	}
	return out, nil
}

func loadClassificationCandidates(ctx context.Context, tx pgx.Tx, workspaceID int64, items []AssetClassificationItem) error {
	if err := loadClassificationTaxonomy(ctx, tx, workspaceID, items); err != nil {
		return err
	}
	return loadClassificationEvidence(ctx, tx, workspaceID, items)
}

func loadClassificationEvidence(ctx context.Context, tx pgx.Tx, workspaceID int64, items []AssetClassificationItem) error {
	// Include assets registered before this catalog shipped. A registered
	// name is a local suggestion and never a source content observation.
	for i := range items {
		item := &items[i]
		if item.Asset.SourceProvider != "" {
			continue
		}
		for _, p := range collector.RecognizeMetadata(item.Asset.Name) {
			item.CandidateCount++
			if len(item.Candidates) < classificationCandidateCap {
				item.Candidates = append(item.Candidates, ClassificationCandidate{
					PolicyName: p.Name, Family: p.Family, Name: item.Asset.Name, Method: "asset_name", Source: "registration", Category: p.Category, RuleKey: p.Key, RuleVersion: p.Version, ObservedAt: item.Asset.CreatedAt,
				})
			}
			strongerClassification(&item.SuggestedCategory, &item.SuggestedBusinessLevel, p.DataCategory, p.BusinessLevel)
		}
	}
	if err := loadCatalogClassificationCandidates(ctx, tx, workspaceID, items); err != nil {
		return err
	}
	ids := make([]int64, 0, len(items))
	positions := make(map[int64]int, len(items))
	for i, item := range items {
		switch item.Asset.SourceProvider {
		case "postgresql", "openapi":
			ids = append(ids, item.Asset.ID)
			positions[item.Asset.ID] = i
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		WITH scoped_assets AS (
			SELECT id, source_provider, source FROM plume.assets WHERE workspace_id = $1 AND id = ANY($2)
		), latest_openapi AS (
			SELECT services.source, latest.id, latest.created_at, latest.operations
			FROM (SELECT DISTINCT source FROM scoped_assets WHERE source_provider = 'openapi') services
			CROSS JOIN LATERAL (
				SELECT s.id, s.created_at, s.operations FROM plume.api_security_scans s
				WHERE s.workspace_id = $1 AND s.source = services.source ORDER BY s.id DESC LIMIT 1
			) latest
		), candidates AS (
			SELECT a.id AS asset_id, field->>'name' AS name, field->>'sensitivity' AS category,
			       'postgresql'::text AS provider, 'column'::text AS location, r.observed_at,
			       r.run_id, NULL::bigint AS scan_id
			FROM scoped_assets a
			JOIN plume.postgres_asset_inspections i ON i.asset_id = a.id
			JOIN plume.automation_jobs j ON j.id = i.job_id AND j.workspace_id = $1
			JOIN plume.automation_runs r ON r.id = i.automation_run_id AND r.job_id = j.id
			CROSS JOIN LATERAL jsonb_array_elements(
				CASE WHEN jsonb_typeof(i.inspection->'columns') = 'array' THEN i.inspection->'columns' ELSE '[]'::jsonb END
			) field
			WHERE a.source_provider = 'postgresql'
			UNION ALL
			SELECT a.id, field->>'name', field->>'category', 'openapi', COALESCE(field->>'location', ''),
			       latest.created_at, '', latest.id
			FROM latest_openapi latest
			CROSS JOIN LATERAL jsonb_array_elements(latest.operations) operation
			JOIN scoped_assets a ON a.source_provider = 'openapi' AND a.source = latest.source AND a.id::text = operation->>'assetId'
			CROSS JOIN LATERAL jsonb_array_elements(
				CASE WHEN jsonb_typeof(operation->'sensitiveFields') = 'array' THEN operation->'sensitiveFields' ELSE '[]'::jsonb END
			) field
		), ranked AS (
			SELECT *, count(*) OVER (PARTITION BY asset_id) AS candidate_count,
			       bool_or(category IN ('national_id', 'financial_account')) OVER (PARTITION BY asset_id) AS sensitive_personal,
			       bool_or(category IN ('email', 'phone', 'personal_name', 'address', 'ip_address')) OVER (PARTITION BY asset_id) AS personal,
			       bool_or(category = 'credential') OVER (PARTITION BY asset_id) AS credential,
			       row_number() OVER (PARTITION BY asset_id ORDER BY
			           (category IN ('national_id', 'financial_account', 'credential')) DESC, name, location, category) AS position
			FROM candidates
			WHERE char_length(name) BETWEEN 1 AND 240
			  AND category IN ('email', 'phone', 'national_id', 'financial_account', 'credential', 'personal_name', 'address', 'ip_address')
		)
		SELECT asset_id, name, category, provider, location, observed_at, run_id, scan_id,
		       candidate_count, sensitive_personal, personal, credential
		FROM ranked WHERE position <= $3 ORDER BY asset_id, position
	`, workspaceID, ids, classificationCandidateCap)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var candidate ClassificationCandidate
		var assetID int64
		var count int
		var sensitive, personal, credential bool
		if err := rows.Scan(&assetID, &candidate.Name, &candidate.Category, &candidate.Source, &candidate.Location,
			&candidate.ObservedAt, &candidate.RunID, &candidate.ScanID, &count, &sensitive, &personal, &credential); err != nil {
			return err
		}
		item := &items[positions[assetID]]
		item.Candidates = append(item.Candidates, candidate)
		item.CandidateCount = count
		switch {
		case sensitive:
			item.SuggestedCategory = "sensitive_personal"
		case personal:
			item.SuggestedCategory = "personal"
		}
		if sensitive || credential {
			item.SuggestedBusinessLevel = "confidential"
		} else if personal {
			item.SuggestedBusinessLevel = "internal"
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return loadAutomaticClassifications(ctx, tx, workspaceID, items)
}
