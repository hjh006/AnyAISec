package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

// The fact digest identifies the source observation for evidence matching.
// Keep it and all row-specific timestamps and IDs. Descriptive material and
// customer rule parameters are not needed to prove the classification result.
func catalogAssessmentResult(a CatalogClassificationAssessment) CatalogClassificationAssessment {
	a.Source, a.Database, a.Schema, a.Table = "", "", "", ""
	a.Fields = slices.Clone(a.Fields)
	for i := range a.Fields {
		f := &a.Fields[i]
		if !collector.ValidCatalogAlias("field", f.Name) {
			f.Name = ""
		}
		f.Type = "observed"
		f.Comment = ""
	}
	if a.AppliedRulesDigest == "" {
		a.AppliedRulesDigest = discoveryDigest(a.AppliedRules)
	}
	a.AppliedRules = catalogRuleReferences(a.AppliedRules)
	if a.Evaluation != nil {
		value := catalogEvaluation(*a.Evaluation)
		a.Evaluation = &value
	}
	a.Coverage = collector.ProjectDiscoveryCoverage(a.Coverage)
	a.Reasons = nil
	if len(a.MissingConditions) > 0 {
		a.MissingConditions = []string{"additional_evidence_required"}
	}
	return a
}

func projectHistoryCatalog(ctx context.Context, tx pgx.Tx, ws int64, apply bool) (int64, error) {
	rules, err := loadCatalogRules(ctx, tx, ws)
	if err != nil {
		return 0, err
	}
	var changed int64
	// Group repeated revisions by the full JSONB digest within bounded ID pages.
	// Only one original per distinct shape crosses the local database connection.
	// The assessment grouping omits exactly the columns restored per row below.
	for _, kind := range []string{"metadata", "assessment"} {
		var after int64
		for {
			query := `WITH page AS (SELECT id,sha256(convert_to(metadata::text,'UTF8')) AS fingerprint,origin FROM plume.catalog_history
     WHERE workspace_id=$1 AND id>$2 AND (metadata->'observed' ?| ARRAY['comment','description','sharingRecipients','permissions','constraints','lineage']
        OR metadata->'confirmed'<>'{}' OR metadata->'conflicts'<>'{}' OR origin NOT IN ('manual','discovery'))
     ORDER BY id LIMIT 16384), g AS (SELECT min(id) AS first_id,array_agg(id) AS ids FROM page GROUP BY fingerprint,origin)
     SELECT ids,h.metadata,h.origin FROM g JOIN plume.catalog_history h ON h.id=g.first_id`
			if kind == "assessment" {
				query = `WITH page AS (SELECT id,sha256(convert_to((assessment - ARRAY['id','runId','observedAt','collectionStartedAt','previousCheckId'])::text,'UTF8')) AS fingerprint
      FROM plume.catalog_classification_assessments WHERE workspace_id=$1 AND id>$2 AND
      (assessment->>'source'<>'' OR assessment->>'database'<>'' OR assessment->>'table'<>'' OR assessment->>'schema'<>''
       OR jsonb_path_exists(assessment,'$.fields[*].comment ? (@ != "")')
       OR jsonb_path_exists(assessment,'$.appliedRules[*].expression ? (@ != "")')
       OR jsonb_path_exists(assessment,'$.appliedRules[*].dictionary ? (@ != null)'))
       ORDER BY id LIMIT 8192),g AS (SELECT min(id) AS first_id,array_agg(id) AS ids FROM page GROUP BY fingerprint)
       SELECT ids,h.assessment,'assessment' FROM g JOIN plume.catalog_classification_assessments h ON h.id=g.first_id`
			}
			rows, err := tx.Query(ctx, query, ws, after)
			if err != nil {
				return 0, err
			}
			batch := &pgx.Batch{}
			seen := 0
			for rows.Next() {
				var group []int64
				var raw []byte
				var origin string
				if err = rows.Scan(&group, &raw, &origin); err != nil {
					rows.Close()
					return 0, err
				}
				if len(group) == 0 {
					rows.Close()
					return 0, ErrInvalid
				}
				after = max(after, slices.Max(group))
				seen += len(group)
				if kind == "metadata" {
					var src struct{ Observed, Confirmed, Conflicts json.RawMessage }
					if err = json.Unmarshal(raw, &src); err != nil {
						rows.Close()
						return 0, err
					}
					state := rules.snapshot(src.Observed, src.Confirmed, src.Conflicts)
					stmt := "SELECT 1 FROM plume.catalog_history"
					if apply {
						stmt = "UPDATE plume.catalog_history SET metadata=$3,origin=$4"
					}
					batch.Queue(stmt+` WHERE workspace_id=$1 AND id=ANY($2)
       AND (metadata,origin) IS DISTINCT FROM ($3::jsonb,$4::text)`, ws, group, state, catalogHistoryOrigin(origin))
				} else {
					var a CatalogClassificationAssessment
					if err = json.Unmarshal(raw, &a); err != nil {
						rows.Close()
						return 0, err
					}
					if !digestPattern.MatchString(a.FactDigest) {
						rows.Close()
						return 0, errors.New("missing catalog digest")
					}
					if !apply {
						batch.Queue(`SELECT 1 FROM plume.catalog_classification_assessments
       WHERE workspace_id=$1 AND id=ANY($2) AND fact_digest=$3 AND assessment->>'factDigest'=fact_digest`, ws, group, a.FactDigest)
						continue
					}
					// Never substitute the representative's run ID, observation time or
					// predecessor for another member of this group.
					batch.Queue(`UPDATE plume.catalog_classification_assessments SET assessment=
       ($3::jsonb - ARRAY['id','runId','observedAt','collectionStartedAt','previousCheckId']) ||
       jsonb_strip_nulls(jsonb_build_object('id',assessment->'id','runId',assessment->'runId',
       'observedAt',assessment->'observedAt','collectionStartedAt',assessment->'collectionStartedAt',
       'previousCheckId',assessment->'previousCheckId'))
       WHERE workspace_id=$1 AND id=ANY($2) AND fact_digest=$4 AND assessment->>'factDigest'=fact_digest`, ws, group, catalogAssessmentResult(a), a.FactDigest)
				}
			}
			rows.Close()
			if err = rows.Err(); err != nil {
				return 0, err
			}
			if seen == 0 {
				break
			}
			results := tx.SendBatch(ctx, batch)
			pageChanged := int64(0)
			for range batch.QueuedQueries {
				tag, e := results.Exec()
				if e != nil {
					results.Close()
					return 0, e
				}
				pageChanged += tag.RowsAffected()
			}
			if kind == "assessment" && pageChanged != int64(seen) {
				results.Close()
				return 0, ErrReportArchiveIntegrity
			}
			changed += pageChanged
			if err = results.Close(); err != nil {
				return 0, err
			}
		}
	}
	// Only actual changes to current entries need write locks.
	ids, err := historyIDs(ctx, tx, `SELECT id FROM plume.catalog_entries WHERE workspace_id=$1 ORDER BY id`, ws)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		var o, c, x []byte
		if err = tx.QueryRow(ctx, `SELECT metadata,confirmed_metadata,conflicts FROM plume.catalog_entries WHERE workspace_id=$1 AND id=$2`, ws, id).Scan(&o, &c, &x); err != nil {
			return 0, err
		}
		state := rules.snapshot(o, c, x)
		stmt := "SELECT 1 FROM plume.catalog_entries"
		if apply {
			stmt = "UPDATE plume.catalog_entries SET metadata=$3,confirmed_metadata=$4,conflicts=$5"
		}
		tag, err := tx.Exec(ctx, stmt+`
      WHERE workspace_id=$1 AND id=$2 AND (metadata,confirmed_metadata,conflicts) IS DISTINCT FROM ($3::jsonb,$4::jsonb,$5::jsonb)`, ws, id, state.Observed, state.Confirmed, state.Conflicts)
		if err != nil {
			return 0, err
		}
		changed += tag.RowsAffected()
	}
	return changed, nil
}

// The current resolver takes rule parameters only from the customer node.
// The versioned reference remains stable for hits, reports and comparisons.
func projectHistoryDiscoveryRules(ctx context.Context, tx pgx.Tx, ws int64) (int64, error) {
	tag, e := tx.Exec(ctx, `UPDATE plume.discovery_rule_versions SET name=rule_key,expression='',dictionary='[]'
		WHERE workspace_id=$1 AND (name<>rule_key OR expression<>'' OR dictionary<>'[]'::jsonb)`, ws)
	return tag.RowsAffected(), e
}
