package store

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

type ClassificationAssetRevision struct {
	AssetID  int64 `json:"assetId"`
	Revision int64 `json:"revision"`
}
type ClassificationBatchReviewInput struct {
	Items             []ClassificationAssetRevision `json:"items"`
	Category          string                        `json:"category"`
	BusinessLevel     string                        `json:"businessLevel"`
	StatutoryCategory string                        `json:"statutoryCategory"`
	Basis             string                        `json:"basis"`
	StandardID        string                        `json:"standardId"`
	LevelCode         string                        `json:"levelCode"`
	RuleID            string                        `json:"ruleId"`
	TaxonomyID        *int64                        `json:"taxonomyId"`
}
type ClassificationCatalogReference struct {
	Sampled      *int64    `json:"sampled,omitempty"`
	SampleStatus string    `json:"sampleStatus,omitempty"`
	Kind         string    `json:"kind"`
	Source       string    `json:"source"`
	SourceRef    string    `json:"sourceRef"`
	System       string    `json:"system"`
	Database     string    `json:"database"`
	Schema       string    `json:"schema"`
	Table        string    `json:"table"`
	Field        string    `json:"field"`
	Current      bool      `json:"current"`
	ObservedAt   time.Time `json:"observedAt"`
	SourceID     *int64    `json:"sourceId,omitempty"`
	RunID        *int64    `json:"runId,omitempty"`
}
type ClassificationWorkbenchItem struct {
	Recommendation *ClassificationRecommendation `json:"recommendation,omitempty"`
	AssetClassificationItem
	StandardDefinition *classificationstandards.Standard `json:"standardDefinition,omitempty"`
	Catalog            *ClassificationCatalogReference   `json:"catalog,omitempty"`
	PublicationState   string                            `json:"publicationState"`
	NeedsReview        bool                              `json:"needsReview"`
	Facts              json.RawMessage                   `json:"facts,omitempty"`
}
type ClassificationWorkbenchFilter struct {
	Page              int
	PageSize          int
	Q                 string
	Source            string
	System            string
	Kind              string
	Category          string
	BusinessLevel     string
	StatutoryCategory string
	Status            string
	TaxonomyID        int64
}
type ClassificationFacet struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}
type ClassificationWorkbenchFacets struct {
	Category          []ClassificationFacet `json:"category"`
	BusinessLevel     []ClassificationFacet `json:"businessLevel"`
	StatutoryCategory []ClassificationFacet `json:"statutoryCategory"`
	Source            []ClassificationFacet `json:"source"`
	System            []ClassificationFacet `json:"system"`
	Kind              []ClassificationFacet `json:"kind"`
}
type ClassificationWorkbenchCounts struct {
	NeedsReview int64 `json:"needsReview"`
	AssetClassificationCounts
	Changed     int64 `json:"changed"`
	Unpublished int64 `json:"unpublished"`
}
type ClassificationWorkbenchPage struct {
	Items    []ClassificationWorkbenchItem `json:"items"`
	Total    int64                         `json:"total"`
	Page     int                           `json:"page"`
	PageSize int                           `json:"pageSize"`
	Counts   ClassificationWorkbenchCounts `json:"counts"`
	Facets   ClassificationWorkbenchFacets `json:"facets"`
	Taxonomy []ClassificationTaxonomyNode  `json:"taxonomy"`
}

func classificationRevisionItems(items []ClassificationAssetRevision) ([]ClassificationAssetRevision, error) {
	if len(items) < 1 || len(items) > 200 {
		return nil, ErrInvalid
	}
	sorted := append([]ClassificationAssetRevision(nil), items...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].AssetID < sorted[j].AssetID })
	for i, item := range sorted {
		if item.AssetID < 1 || item.Revision < 0 || i > 0 && sorted[i-1].AssetID == item.AssetID {
			return nil, ErrInvalid
		}
	}
	return sorted, nil
}

func (s *Store) BatchReviewAssetClassifications(ctx context.Context, ws, actor int64, input ClassificationBatchReviewInput) ([]AssetClassificationDetail, error) {
	items, e := classificationRevisionItems(input.Items)
	if e != nil {
		return nil, e
	}
	details := make([]AssetClassificationDetail, 0, len(items))
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		for _, selected := range items {
			item, e := updateAssetClassificationTx(ctx, tx, ws, actor, selected.AssetID, AssetClassificationInput{Revision: selected.Revision, Category: input.Category, BusinessLevel: input.BusinessLevel, StatutoryCategory: input.StatutoryCategory, Basis: input.Basis, StandardID: input.StandardID, LevelCode: input.LevelCode, RuleID: input.RuleID, TaxonomyID: input.TaxonomyID})
			if e != nil {
				return e
			}
			detail, e := classificationDetail(ctx, tx, ws, item)
			if e != nil {
				return e
			}
			details = append(details, detail)
		}
		return captureDataFlowSnapshot(ctx, tx, ws, actor, "classification")
	})
	if err != nil {
		return nil, storeError(err)
	}
	return details, nil
}

// The facts deliberately omit poll IDs and timestamps. Repeating an identical
// observation should not invalidate a reviewed publication.
// The workbench has the exact version set for each observation. When a
// publication is withdrawn and the old set is restored, the already verified
// facts are still valid even if the discovery agent has not polled again.
const classificationCatalogCurrent = `(` + discoveryRunFresh + ` AND ds.revision=ce.source_revision AND dr.id=ce.run_id
    AND (NOT ds.rules_pending OR (ce.kind IN ('table','field','file') AND observed_rules.versions=published_rules.versions)))`

func classificationBuiltinRulesSQL() string {
	type version struct {
		Key     string `json:"key"`
		Version int    `json:"version"`
	}
	var versions []version
	for _, r := range collector.BuiltinDiscoveryRules() {
		versions = append(versions, version{r.Key, r.Version})
	}
	encoded, _ := json.Marshal(versions)
	return "$classification_builtin_rules$" + string(encoded) + "$classification_builtin_rules$::jsonb"
}

var classificationWorkbenchCTE = `WITH RECURSIVE taxonomy_tree AS (
 SELECT id,parent_id,name,revision,enabled,name::text AS path,(id::text||':'||revision::text)::text AS signature,ARRAY[id] AS ids
 FROM plume.classification_taxonomy WHERE workspace_id=$1 AND parent_id IS NULL
 UNION ALL
 SELECT n.id,n.parent_id,n.name,n.revision,t.enabled AND n.enabled,t.path||' / '||n.name,t.signature||'/'||n.id::text||':'||n.revision::text,t.ids||n.id
 FROM plume.classification_taxonomy n JOIN taxonomy_tree t ON n.parent_id=t.id WHERE n.workspace_id=$1
), rule_entries AS (
 SELECT jsonb_build_object('key',value->'key','version',value->'version') AS rule FROM jsonb_array_elements(` + classificationBuiltinRulesSQL() + `)
 UNION ALL
 SELECT jsonb_build_object('key',rule_key,'version',version)
 FROM plume.discovery_rule_versions WHERE workspace_id=$1 AND status='published'
), version_set AS (
 SELECT COALESCE(jsonb_agg(rule ORDER BY rule->>'key'),'[]'::jsonb) AS versions FROM rule_entries
), published_rules AS MATERIALIZED (
 SELECT versions,encode(sha256(convert_to(versions::text,'UTF8')),'hex') AS policy_digest FROM version_set
), raw_rows AS (
 SELECT a.*,
 CASE WHEN ce.id IS NULL THEN NULL ELSE jsonb_build_object('kind',ce.kind,'source',ce.source,'sourceRef',ce.source_ref,'system',ce.system,'database',ce.database_name,'schema',ce.schema_name,'table',ce.table_name,'field',ce.field_name,'current',CASE WHEN ce.source_id IS NULL THEN COALESCE(a.source_provider,'') NOT LIKE 'discovery:%' ELSE COALESCE(` + classificationCatalogCurrent + `,false) END,'observedAt',ce.observed_at,'sourceId',ce.source_id,'runId',ce.run_id,
 'sampleStatus',CASE
   WHEN ds.provider='openmetadata' THEN 'metadata_only'
   WHEN ce.kind='file' AND ce.metadata#>>'{fileEvidence,coverage,status}' IN ('partial','unknown') THEN ce.metadata#>>'{fileEvidence,coverage,status}'
   WHEN ce.kind='table' AND (ce.metadata->'warnings') ?| ARRAY['sample_incomplete','sample_permission_or_query_unavailable','columns_without_select','content_budget_exceeded','sample_limit_200_fields_16','source_relation_changed','custom_content_sample_unavailable','custom_content_unavailable'] THEN 'partial'
   END,
 'sampled',CASE WHEN ce.kind='file' AND jsonb_typeof(ce.metadata#>'{fileEvidence,coverage,unitsScanned}')='number' THEN ce.metadata#>'{fileEvidence,coverage,unitsScanned}'
                WHEN ce.kind IN ('table','field') AND ds.provider<>'openmetadata' AND jsonb_typeof(ce.metadata->'scannedRows')='number' THEN ce.metadata->'scannedRows' END) END AS catalog,
 COALESCE(ce.kind,'asset') AS catalog_kind,
 ce.source_id IS NULL OR ` + catalogSourceVerified + ` AS source_verified,
 CASE WHEN ce.source_id IS NULL THEN COALESCE(a.source_provider,'') LIKE 'discovery:%' ELSE NOT COALESCE(` + classificationCatalogCurrent + `,false) END AS catalog_unsafe,
 a.classification_taxonomy IS NOT NULL AND (tt.id IS NULL OR NOT tt.enabled OR a.classification_taxonomy IS DISTINCT FROM jsonb_build_object('id',tt.id,'name',tt.name,'path',tt.path,'revision',tt.revision,'signature',tt.signature)) AS taxonomy_stale,
 COALESCE((pi.classification IS NOT NULL AND (
   (pi.classification->>'classificationRevision')::bigint<>a.classification_revision OR pi.classification->>'comparison'='conflict'
   OR pi.classification#>>'{evaluation,standard,id}'<>COALESCE(a.classification_standard->>'id',w.classification_standard_id,'gbt-43697-2024')
   OR aj.revoked_at IS NOT NULL OR NOT EXISTS(SELECT 1 FROM plume.memberships pg_member WHERE pg_member.workspace_id=a.workspace_id AND pg_member.user_id=aj.actor_id AND pg_member.role IN ('owner','operator')) OR (pi.source_host,pi.source_port,pi.source_database) IS DISTINCT FROM (mp.host,mp.port,mp.database_name)
   OR pi.automation_run_id IS DISTINCT FROM (SELECT max(ar.id) FROM plume.automation_runs ar WHERE ar.job_id=aj.id)
 )),false)
 OR COALESCE(ca.classification_revision<>a.classification_revision,false)
 OR COALESCE(ce.source_id IS NOT NULL AND ce.kind IN ('table','field','file') AND published_rules.versions IS DISTINCT FROM observed_rules.versions,false)
 OR (dr.collection_started_at IS NOT NULL AND a.classification_revision>0 AND a.classification_origin='manual' AND ce.kind IN ('table','field','file')
     AND ce.metadata ? 'classification' AND NOT EXISTS (
        SELECT 1 FROM plume.asset_classification_history h WHERE h.workspace_id=a.workspace_id AND h.asset_id=a.id
          AND h.revision=a.classification_revision AND h.origin='manual'
          AND h.created_at < dr.collection_started_at AND h.created_at < ce.observed_at))
 OR COALESCE(ce.kind IN ('field','file') AND ce.metadata ? 'classification' AND (ce.metadata->>'classificationRevision')::bigint IS DISTINCT FROM a.classification_revision,false)
 OR COALESCE(CASE COALESCE(ca.assessment#>>'{evaluation,category}',ce.metadata#>>'{classification,category}') WHEN 'sensitive_personal' THEN 2 WHEN 'personal' THEN 1 ELSE 0 END > CASE a.category WHEN 'sensitive_personal' THEN 2 WHEN 'personal' THEN 1 ELSE 0 END,false)
 OR COALESCE(CASE COALESCE(ca.assessment#>>'{evaluation,businessLevel}',ce.metadata#>>'{classification,businessLevel}') WHEN 'confidential' THEN 2 WHEN 'internal' THEN 1 ELSE 0 END > CASE a.business_level WHEN 'confidential' THEN 2 WHEN 'internal' THEN 1 ELSE 0 END,false) AS automatic_unsafe,
 jsonb_build_object('projectionVersion',2,'catalogId',ce.id,'sourceId',ce.source_id,'sourceRevision',ce.source_revision,
 'scannedRows',CASE WHEN jsonb_typeof(ce.metadata->'scannedRows')='number' THEN ce.metadata->'scannedRows' END,
 'permissionCount',CASE WHEN jsonb_typeof(ce.metadata->'permissionCount')='number' THEN ce.metadata->'permissionCount' END,
 'matchedCount',(SELECT COALESCE(sum(h.match_count),0) FROM plume.discovery_rule_hits h WHERE h.workspace_id=a.workspace_id AND h.asset_id=a.id AND h.run_id=ce.run_id),
 'autoRevision',CASE WHEN jsonb_typeof(pi.classification->'classificationRevision')='number' THEN pi.classification->'classificationRevision' END,
 'autoCategory',CASE WHEN pi.classification#>>'{evaluation,category}' IN ('business','personal','sensitive_personal') THEN pi.classification#>>'{evaluation,category}' END,
 'catalogCategory',CASE WHEN ca.assessment#>>'{evaluation,category}' IN ('business','personal','sensitive_personal') THEN ca.assessment#>>'{evaluation,category}' END) AS base_facts,
 CASE WHEN ce.source_id IS NOT NULL AND ce.kind IN ('table','field','file') THEN published_rules.versions END AS rule_versions,
 CASE WHEN ce.source_id IS NOT NULL AND ce.kind IN ('table','field','file') THEN published_rules.policy_digest END AS rules_digest,
 pub.revision AS published_revision,pub.facts AS published_facts,
 tt.ids AS taxonomy_ids
 FROM plume.assets a
 CROSS JOIN published_rules
 JOIN plume.workspaces w ON w.id=a.workspace_id
 LEFT JOIN plume.catalog_entries ce ON ce.asset_id=a.id AND ce.workspace_id=a.workspace_id
 LEFT JOIN plume.discovery_sources ds ON ds.id=ce.source_id AND ds.workspace_id=a.workspace_id
 LEFT JOIN plume.discovery_runs dr ON dr.id=ce.run_id AND dr.workspace_id=a.workspace_id
 LEFT JOIN taxonomy_tree tt ON tt.id=(a.classification_taxonomy->>'id')::bigint
 LEFT JOIN plume.postgres_asset_inspections pi ON pi.asset_id=a.id
 LEFT JOIN plume.automation_jobs aj ON aj.id=pi.job_id AND aj.workspace_id=a.workspace_id
 LEFT JOIN plume.managed_postgres_jobs mp ON mp.job_id=aj.id
 LEFT JOIN LATERAL(SELECT classification_revision,assessment FROM plume.catalog_classification_assessments ca WHERE ca.workspace_id=a.workspace_id AND ca.asset_id=a.id ORDER BY ca.id DESC LIMIT 1) ca ON true
 LEFT JOIN LATERAL(SELECT parent_assessment.assessment FROM plume.catalog_entries parent JOIN plume.catalog_classification_assessments parent_assessment ON parent_assessment.workspace_id=parent.workspace_id AND parent_assessment.asset_id=parent.asset_id AND parent_assessment.run_id=ce.run_id WHERE dr.classification_rules IS NULL AND ce.kind='field' AND parent.workspace_id=a.workspace_id AND parent.source_id=ce.source_id AND parent.source_ref=ce.parent_ref ORDER BY parent_assessment.id DESC LIMIT 1) parent_ca ON true
 LEFT JOIN LATERAL(SELECT COALESCE(dr.classification_rules,
   (SELECT jsonb_agg(jsonb_build_object('key',r.value->'key','version',r.value->'version') ORDER BY r.value->>'key')
    FROM jsonb_array_elements(COALESCE(ca.assessment->'appliedRules',parent_ca.assessment->'appliedRules',ce.metadata->'appliedRules','[]'::jsonb)) r),
   '[]'::jsonb) AS versions) observed_rules ON true
 LEFT JOIN LATERAL(SELECT i.revision,i.facts FROM plume.classification_publication_items i JOIN plume.classification_publications p ON p.id=i.publication_id AND p.workspace_id=i.workspace_id WHERE i.workspace_id=a.workspace_id AND i.asset_id=a.id AND p.status='published' ORDER BY p.reviewed_at DESC,p.id DESC LIMIT 1) pub ON true
 WHERE a.workspace_id=$1
), prepared_rows AS (
 SELECT *,base_facts || jsonb_build_object('publishedDiscoveryRules',rule_versions) AS facts,
     base_facts || jsonb_build_object('policyDigest',rules_digest) AS review_facts
 FROM raw_rows
), workbench AS (
 SELECT *, (catalog_unsafe OR automatic_unsafe OR taxonomy_stale) AS needs_review, CASE WHEN published_revision IS NULL THEN 'unpublished' WHEN published_revision<>classification_revision OR catalog_unsafe OR taxonomy_stale OR automatic_unsafe OR facts IS DISTINCT FROM published_facts THEN 'changed' ELSE 'published' END AS publication_state
 FROM prepared_rows
)`

const classificationWorkbenchWhere = ` WHERE ($2='' OR strpos(lower(` + resultAssetName + `||' '||system||' '||` + resultAssetSource + `||' '||COALESCE(source_ref,'')||' '||COALESCE(catalog->>'database','')||' '||COALESCE(catalog->>'table','')||' '||COALESCE(catalog->>'field','')),lower($2))>0)
 AND ($3='' OR source=$3) AND ($4='' OR system=$4) AND ($5='' OR catalog_kind=$5)
 AND ($6='' OR category=$6) AND ($7='' OR business_level=$7) AND ($8='' OR statutory_category=$8)
 AND ($9::bigint=0 OR $9=ANY(taxonomy_ids))
 AND CASE $10::text WHEN 'pending' THEN classification_revision=0 WHEN 'reviewed' THEN classification_revision>0 AND classification_origin='manual' WHEN 'automatic' THEN classification_revision>0 AND classification_origin='automatic' WHEN 'needs_review' THEN needs_review WHEN 'changed' THEN publication_state='changed' WHEN 'unpublished' THEN publication_state='unpublished' ELSE true END`

func scanClassificationWorkbenchItem(row pgx.Row) (ClassificationWorkbenchItem, error) {
	var item ClassificationWorkbenchItem
	var e error
	item.Asset, e = scanAsset(row, &item.Revision, &item.Standard, &item.Origin, &item.Taxonomy, &item.TaxonomyStale, &item.Catalog, &item.PublicationState, &item.Facts, &item.NeedsReview)
	item.Candidates = []ClassificationCandidate{}
	return item, e
}

// Use one hash per current version set on interactive reads. Retain every
// immutable version reference for publications and their comparisons.
const classificationAssetColumns = assetColumns + `,classification_revision,classification_standard,classification_origin,classification_taxonomy,taxonomy_stale,catalog,publication_state,`
const classificationWorkbenchColumns = classificationAssetColumns + `review_facts,needs_review`
const classificationSnapshotColumns = classificationAssetColumns + `facts,needs_review`

// Facets describe the full inventory. Their only catalog dependency is the
// unique entry for each workspace/asset, not any assessment or publication.
const classificationWorkbenchFacetsSQL = `SELECT facet,key,count(*)
 FROM plume.assets a
 LEFT JOIN plume.catalog_entries ce ON ce.workspace_id=a.workspace_id AND ce.asset_id=a.id
 CROSS JOIN LATERAL (VALUES ('category',a.category),('businessLevel',a.business_level),
   ('statutoryCategory',a.statutory_category),('source',COALESCE(a.source,'')),
   ('system',a.system),('kind',COALESCE(ce.kind,'asset'))) f(facet,key)
 WHERE a.workspace_id=$1 GROUP BY facet,key ORDER BY facet,key`

func readClassificationWorkbenchItems(ctx context.Context, tx pgx.Tx, ws int64, ids []int64) ([]ClassificationWorkbenchItem, error) {
	return readClassificationSelection(ctx, tx, ws, ids, true)
}

func readClassificationSelection(ctx context.Context, tx pgx.Tx, ws int64, ids []int64, snapshot bool) ([]ClassificationWorkbenchItem, error) {
	columns := classificationWorkbenchColumns
	if snapshot {
		columns = classificationSnapshotColumns
	}
	rows, e := tx.Query(ctx, classificationWorkbenchCTE+` SELECT `+columns+` FROM workbench WHERE id=ANY($2) ORDER BY id`, ws, ids)
	if e != nil {
		return nil, e
	}
	items, e := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ClassificationWorkbenchItem, error) {
		return scanClassificationWorkbenchItem(row)
	})
	if e != nil {
		return nil, e
	}
	return items, loadClassificationWorkbenchCandidates(ctx, tx, ws, items)
}

func loadClassificationWorkbenchCandidates(ctx context.Context, tx pgx.Tx, ws int64, items []ClassificationWorkbenchItem) error {
	base := make([]AssetClassificationItem, len(items))
	for i := range items {
		base[i] = items[i].AssetClassificationItem
	}
	// The workbench query already projected the taxonomy and its freshness.
	if e := loadClassificationEvidence(ctx, tx, ws, base); e != nil {
		return e
	}
	for i := range items {
		items[i].AssetClassificationItem = base[i]
		items[i].Recommendation = classificationRecommendation(items[i])
	}
	return nil
}

func (s *Store) ClassificationWorkbench(ctx context.Context, ws, actor int64, f ClassificationWorkbenchFilter) (ClassificationWorkbenchPage, error) {
	if f.Page == 0 {
		f.Page = 1
	}
	if f.PageSize == 0 {
		f.PageSize = 50
	}
	if f.Page < 1 || f.Page > 1000000 || f.PageSize < 1 || f.PageSize > 100 || f.TaxonomyID < 0 || utf8.RuneCountInString(f.Q) > 100 || len(f.Source) > 240 || len(f.System) > 240 || !classificationFilterValue(f.Status, "", "pending", "reviewed", "automatic", "needs_review", "changed", "unpublished") || !classificationFilterValue(f.Kind, "", "asset", "business", "application", "database", "table", "field", "file") || !classificationFilterValue(f.Category, "", "unknown", "business", "personal", "sensitive_personal") || !classificationFilterValue(f.BusinessLevel, "", "unknown", "internal", "confidential") || f.StatutoryCategory != "" && !validStatutoryCategory(f.StatutoryCategory) {
		return ClassificationWorkbenchPage{}, ErrInvalid
	}
	result := ClassificationWorkbenchPage{Items: []ClassificationWorkbenchItem{}, Page: f.Page, PageSize: f.PageSize}
	args := []any{ws, strings.TrimSpace(f.Q), f.Source, f.System, f.Kind, f.Category, f.BusinessLevel, f.StatutoryCategory, f.TaxonomyID, f.Status}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		// Count matching rows alongside the unfiltered totals, including empty pages.
		e := tx.QueryRow(ctx, classificationWorkbenchCTE+` SELECT count(*),
			count(*) FILTER (WHERE classification_revision=0),
			count(*) FILTER (WHERE classification_revision>0 AND classification_origin='manual'),
			count(*) FILTER (WHERE classification_revision>0 AND classification_origin='automatic'),
			count(*) FILTER (WHERE statutory_category IN ('important','core')),
			count(*) FILTER (WHERE publication_state='changed'),
			count(*) FILTER (WHERE publication_state='unpublished'),
			count(*) FILTER (WHERE needs_review),
			count(*) FILTER (`+classificationWorkbenchWhere+`)
			FROM workbench`, args...).Scan(
			&result.Counts.Total, &result.Counts.Pending, &result.Counts.Reviewed,
			&result.Counts.Automatic, &result.Counts.ImportantOrCore, &result.Counts.Changed,
			&result.Counts.Unpublished, &result.Counts.NeedsReview, &result.Total,
		)
		if e != nil {
			return e
		}
		pageArgs := append(append([]any(nil), args...), f.PageSize, (f.Page-1)*f.PageSize)
		rows, e := tx.Query(ctx, classificationWorkbenchCTE+` SELECT `+classificationWorkbenchColumns+` FROM workbench`+classificationWorkbenchWhere+` ORDER BY id LIMIT $11 OFFSET $12`, pageArgs...)
		if e != nil {
			return e
		}
		result.Items, e = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ClassificationWorkbenchItem, error) {
			return scanClassificationWorkbenchItem(row)
		})
		if e != nil {
			return e
		}
		if e = loadClassificationWorkbenchCandidates(ctx, tx, ws, result.Items); e != nil {
			return e
		}
		facets, e := tx.Query(ctx, classificationWorkbenchFacetsSQL, ws)
		if e != nil {
			return e
		}
		result.Facets = ClassificationWorkbenchFacets{Category: []ClassificationFacet{}, BusinessLevel: []ClassificationFacet{}, StatutoryCategory: []ClassificationFacet{}, Source: []ClassificationFacet{}, System: []ClassificationFacet{}, Kind: []ClassificationFacet{}}
		for facets.Next() {
			var name string
			var value ClassificationFacet
			if e = facets.Scan(&name, &value.Key, &value.Count); e != nil {
				facets.Close()
				return e
			}
			switch name {
			case "category":
				result.Facets.Category = append(result.Facets.Category, value)
			case "businessLevel":
				result.Facets.BusinessLevel = append(result.Facets.BusinessLevel, value)
			case "statutoryCategory":
				result.Facets.StatutoryCategory = append(result.Facets.StatutoryCategory, value)
			case "source":
				result.Facets.Source = append(result.Facets.Source, value)
			case "system":
				result.Facets.System = append(result.Facets.System, value)
			case "kind":
				result.Facets.Kind = append(result.Facets.Kind, value)
			}
		}
		if e = facets.Err(); e != nil {
			facets.Close()
			return e
		}
		facets.Close()
		result.Taxonomy, e = readClassificationTaxonomy(ctx, tx, ws)
		return e
	})
	return result, storeError(err)
}

func classificationFilterValue(value string, allowed ...string) bool {
	for _, a := range allowed {
		if value == a {
			return true
		}
	}
	return false
}
