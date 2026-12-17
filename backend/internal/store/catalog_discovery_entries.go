package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

type CatalogEntry struct {
	ID                int64          `json:"id"`
	AssetID           int64          `json:"assetId"`
	Name              string         `json:"name"`
	Kind              string         `json:"kind"`
	ParentRef         string         `json:"parentRef"`
	Source            string         `json:"source"`
	SourceRef         string         `json:"sourceRef"`
	System            string         `json:"system"`
	Database          string         `json:"database"`
	Schema            string         `json:"schema"`
	Table             string         `json:"table"`
	Field             string         `json:"field"`
	Metadata          map[string]any `json:"metadata"`
	ConfirmedMetadata map[string]any `json:"confirmedMetadata"`
	Conflicts         map[string]any `json:"conflicts"`
	Revision          int64          `json:"revision"`
	ObservedAt        time.Time      `json:"observedAt"`
	Current           bool           `json:"current"`
	Category          string         `json:"category"`
	BusinessLevel     string         `json:"businessLevel"`
	StatutoryCategory string         `json:"statutoryCategory"`
}
type CatalogHistory struct {
	Revision  int64          `json:"revision"`
	Origin    string         `json:"origin"`
	Metadata  map[string]any `json:"metadata"`
	CreatedAt time.Time      `json:"createdAt"`
}
type CatalogFlowTarget struct {
	Revision   int64
	AssetID    int64
	SourceID   int64
	RunID      int64
	Source     string
	System     string
	Database   string
	Schema     string
	Table      string
	Categories []string
	ObservedAt time.Time
}
type CatalogDiscoverySummary struct {
	Sources        int      `json:"sources"`
	CurrentSources int      `json:"currentSources"`
	Entries        int      `json:"entries"`
	Tables         int      `json:"tables"`
	Fields         int      `json:"fields"`
	RuleHits       int      `json:"ruleHits"`
	Confirmed      int      `json:"confirmed"`
	Warnings       []string `json:"warnings"`
}

func catalogRef(parts ...string) string { b, _ := json.Marshal(parts); return string(b) }
func saveDiscoveryCatalog(ctx context.Context, tx pgx.Tx, ws, actor int64, source DiscoverySource, runID int64, in DiscoverySubmission) error {
	rules, err := loadCatalogRules(ctx, tx, ws)
	if err != nil {
		return err
	}
	if source.Provider == "local_files" {
		return saveFileDiscoveryCatalog(ctx, tx, ws, actor, source, runID, in, rules)
	}
	dbref := catalogRef(source.System, source.Database)
	if _, e := upsertDiscoveryEntry(ctx, tx, ws, source, runID, in, rules, "database", dbref, "", source.Database, "", "", "", map[string]any{"discoveryProvider": source.Provider, "coverage": in.Result.Coverage}); e != nil {
		return e
	}
	for _, table := range in.Result.Tables {
		ref := catalogRef(source.System, table.Database, table.Schema, table.Name)
		metadata := map[string]any{"catalogRef": table.CatalogRef, "comment": table.Comment, "permissionsStatus": table.PermissionsStatus, "permissionCount": table.PermissionCount, "constraints": table.Constraints, "lineage": table.Lineage, "warnings": table.Warnings, "scannedRows": table.ScannedRows, "ruleHits": table.Context}
		tableAssetID, e := upsertDiscoveryEntry(ctx, tx, ws, source, runID, in, rules, "table", ref, dbref, table.Name, table.Schema, table.Name, "", metadata)
		if e != nil {
			return e
		}
		if e = saveContextHits(ctx, tx, ws, runID, tableAssetID, table.Context); e != nil {
			return e
		}
		evaluation, e := persistCatalogClassification(ctx, tx, ws, actor, tableAssetID, table)
		if e != nil {
			return e
		}
		if e = persistCatalogAssessment(ctx, tx, ws, actor, tableAssetID, runID, source, in, table, evaluation); e != nil {
			return e
		}
		for _, field := range table.Fields {
			fref := catalogRef(source.System, table.Database, table.Schema, table.Name, field.Name)
			meta := map[string]any{"type": field.Type, "comment": field.Comment, "nullable": field.Nullable, "sensitivityCandidate": field.Sensitivity, "ruleHits": field.Hits}
			if field.Sampled != nil {
				meta["scannedRows"] = *field.Sampled
			}
			assetID, e := upsertDiscoveryEntry(ctx, tx, ws, source, runID, in, rules, "field", fref, ref, field.Name, table.Schema, table.Name, field.Name, meta)
			if e != nil {
				return e
			}
			if len(field.Hits) > 0 {
				one := table
				one.Context = nil
				one.Fields = []collector.DiscoveryField{field}
				if _, e = persistCatalogClassification(ctx, tx, ws, actor, assetID, one); e != nil {
					return e
				}
			}
			support := collector.CorroboratedHits(field.Hits)
			for _, hit := range field.Hits {
				scope, _ := json.Marshal(map[string]any{"basis": hit.Basis, "corroborated": support[hit.RuleKey], "database": table.Database, "schema": table.Schema, "table": table.Name, "field": field.Name, "coverage": in.Result.Coverage})
				_, e = tx.Exec(ctx, `INSERT INTO plume.discovery_rule_hits(workspace_id,run_id,asset_id,rule_key,rule_version,category,method,match_count,scanned_count,scope) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`, ws, runID, assetID, hit.RuleKey, hit.RuleVersion, hit.Category, hit.Method, hit.MatchCount, hit.ScannedCount, scope)
				if e != nil {
					return e
				}
			}
		}
	}
	return nil
}
func upsertDiscoveryEntry(ctx context.Context, tx pgx.Tx, ws int64, source DiscoverySource, runID int64, in DiscoverySubmission, rules catalogRules, kind, ref, parent, name, schema, table, field string, metadata map[string]any) (int64, error) {
	var assetID, entryID, revision int64
	e := tx.QueryRow(ctx, `INSERT INTO plume.assets(workspace_id,name,system,source_provider,source,source_ref) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(workspace_id,source_provider,source,source_ref) DO UPDATE SET name=EXCLUDED.name RETURNING id`, ws, name, source.System, "discovery:"+source.Provider, source.Source, ref).Scan(&assetID)
	if e != nil {
		return 0, e
	}
	raw, e := json.Marshal(metadata)
	if e != nil {
		return 0, e
	}
	state := rules.snapshot(raw, nil, nil)
	e = tx.QueryRow(ctx, `INSERT INTO plume.catalog_entries(workspace_id,asset_id,kind,parent_ref,source,source_ref,source_id,run_id,source_revision,system,database_name,schema_name,table_name,field_name,metadata,observed_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		ON CONFLICT(workspace_id,source,source_ref) DO NOTHING RETURNING id,revision`, ws, assetID, kind, parent, source.Source, ref, source.ID, runID, source.Revision, source.System, source.Database, schema, table, field, state.Observed, in.ObservedAt).Scan(&entryID, &revision)
	if errors.Is(e, pgx.ErrNoRows) {
		var observed, confirmed, conflicts []byte
		e = tx.QueryRow(ctx, `SELECT id,metadata,confirmed_metadata,conflicts FROM plume.catalog_entries WHERE workspace_id=$1 AND source=$2 AND source_ref=$3 FOR UPDATE`, ws, source.Source, ref).Scan(&entryID, &observed, &confirmed, &conflicts)
		if e != nil {
			return 0, e
		}
		// A rescan replaces technical facts. Only authorized business
		// enrichment survives independently of the previous observation.
		maps.Copy(state.Observed, catalogBusinessFields(catalogRawObject(observed)))
		state.Confirmed = catalogBusinessFields(catalogRawObject(confirmed))
		state.Conflicts = catalogConflicts(conflicts)
		e = tx.QueryRow(ctx, `UPDATE plume.catalog_entries SET run_id=$3,source_id=$4,source_revision=$5,observed_at=$6,
			metadata=$7,confirmed_metadata=$8,conflicts=$9 WHERE workspace_id=$1 AND id=$2 RETURNING revision`, ws, entryID, runID, source.ID, source.Revision, in.ObservedAt, state.Observed, state.Confirmed, state.Conflicts).Scan(&revision)
	}
	if e != nil {
		return 0, e
	}
	return assetID, nil
}

func recordCatalogHistory(ctx context.Context, tx pgx.Tx, ws, id, revision int64, origin string, actor *int64, state catalogMetadataSnapshot) error {
	_, err := tx.Exec(ctx, `INSERT INTO plume.catalog_history(workspace_id,entry_id,revision,origin,actor_id,metadata) VALUES($1,$2,$3,$4,$5,$6)`, ws, id, revision, origin, actor, state)
	return err
}

// Reports, assessment facts, classification and lineage share the same
// definition of currency, including lost owner authority and pending rules.
const discoveryRunFresh = `(ds.enabled AND (ds.latest_run_id=dr.id OR
    (ds.provider='local_files' AND dr.file_cycle_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM plume.discovery_runs latest_batch
        WHERE latest_batch.id=ds.latest_run_id AND latest_batch.workspace_id=ds.workspace_id
          AND latest_batch.source_id=ds.id AND latest_batch.source_revision=ds.revision
          AND latest_batch.file_cycle_id=dr.file_cycle_id AND latest_batch.status='success' AND latest_batch.mode='collect')))

    AND ds.revision=dr.source_revision AND dr.workspace_id=ds.workspace_id AND dr.source_id=ds.id
    AND dr.status='success' AND dr.mode='collect' AND dr.observed_at>now()-make_interval(mins=>greatest(ds.interval_minutes*3,60))
    AND EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=ds.workspace_id AND m.user_id=ds.created_by AND m.role='owner'))`

const discoveryRunCurrent = `(` + discoveryRunFresh + ` AND NOT ds.rules_pending)`

const catalogCurrent = `(` + discoveryRunCurrent + ` AND ds.revision=ce.source_revision AND dr.id=ce.run_id)`

// An insertion before a folder cursor may repeat an asset in a later page.
// Keep all historical hits but count only the most recent observation per asset.
const currentRuleHitCount = `(SELECT count(*) FROM plume.catalog_entries ce
    JOIN plume.discovery_runs dr ON dr.id=ce.run_id AND dr.workspace_id=ce.workspace_id
    JOIN plume.discovery_sources ds ON ds.id=ce.source_id AND ds.workspace_id=ce.workspace_id
    JOIN plume.discovery_rule_hits h ON h.run_id=ce.run_id AND h.asset_id=ce.asset_id AND h.workspace_id=ce.workspace_id
    WHERE ce.workspace_id=$1 AND ` + catalogCurrent + `)`

func (s *Store) ListCatalogEntries(ctx context.Context, ws int64, kind, query string) ([]CatalogEntry, error) {
	if len(query) > 160 {
		return nil, ErrInvalid
	}
	result := []CatalogEntry{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rules, e := loadCatalogRules(ctx, tx, ws)
		if e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT ce.id,ce.asset_id,a.name,ce.kind,ce.parent_ref,ce.source,ce.source_ref,ce.system,ce.database_name,ce.schema_name,ce.table_name,ce.field_name,ce.metadata,ce.confirmed_metadata,ce.conflicts,ce.revision,ce.observed_at,COALESCE(`+catalogCurrent+`,ce.source_id IS NULL),a.category,a.business_level,a.statutory_category FROM plume.catalog_entries ce JOIN plume.assets a ON a.id=ce.asset_id AND a.workspace_id=ce.workspace_id LEFT JOIN plume.discovery_sources ds ON ds.id=ce.source_id AND ds.workspace_id=ce.workspace_id LEFT JOIN plume.discovery_runs dr ON dr.id=ce.run_id AND dr.workspace_id=ce.workspace_id WHERE ce.workspace_id=$1 AND ($2='' OR ce.kind=$2) AND ($3='' OR strpos(lower(a.name||' '||ce.source||' '||ce.database_name||' '||ce.schema_name||' '||ce.table_name||' '||ce.field_name),lower($3))>0) ORDER BY ce.id DESC LIMIT 1000`, ws, kind, query)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v CatalogEntry
			var meta, confirmed, conflicts []byte
			e = rows.Scan(&v.ID, &v.AssetID, &v.Name, &v.Kind, &v.ParentRef, &v.Source, &v.SourceRef, &v.System, &v.Database, &v.Schema, &v.Table, &v.Field, &meta, &confirmed, &conflicts, &v.Revision, &v.ObservedAt, &v.Current, &v.Category, &v.BusinessLevel, &v.StatutoryCategory)
			if e != nil {
				return e
			}
			state := rules.snapshot(meta, confirmed, conflicts)
			v.Metadata, v.ConfirmedMetadata, v.Conflicts = state.Observed, state.Confirmed, state.Conflicts
			result = append(result, v)
		}
		return rows.Err()
	})
	return result, err
}
func (s *Store) CatalogEntryHistory(ctx context.Context, ws, id int64) ([]CatalogHistory, error) {
	result := []CatalogHistory{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rules, e := loadCatalogRules(ctx, tx, ws)
		if e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT revision,origin,metadata,created_at FROM plume.catalog_history h WHERE h.workspace_id=$1 AND h.entry_id=$2 AND EXISTS(SELECT 1 FROM plume.catalog_entries ce WHERE ce.workspace_id=h.workspace_id AND ce.id=h.entry_id) ORDER BY revision DESC LIMIT 50`, ws, id)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var h CatalogHistory
			var b []byte
			if e = rows.Scan(&h.Revision, &h.Origin, &b, &h.CreatedAt); e != nil {
				return e
			}
			sections := catalogRawObject(b)
			state := rules.snapshot(sections["observed"], sections["confirmed"], sections["conflicts"])
			h.Origin = catalogHistoryOrigin(h.Origin)
			h.Metadata = map[string]any{"observed": state.Observed, "confirmed": state.Confirmed, "conflicts": state.Conflicts}
			result = append(result, h)
		}
		return rows.Err()
	})
	return result, err
}

// readCatalogFlowTargets runs in the caller's repeatable-read transaction.
func readCatalogFlowTargets(ctx context.Context, tx pgx.Tx, ws int64) ([]CatalogFlowTarget, error) {
	result := []CatalogFlowTarget{}
	rows, e := tx.Query(ctx, `SELECT ce.asset_id,ds.id,ds.revision,dr.id,ce.source,ce.system,ce.database_name,ce.schema_name,ce.table_name,dr.observed_at,ARRAY(SELECT DISTINCT h.category FROM plume.discovery_rule_hits h JOIN plume.catalog_entries f ON f.asset_id=h.asset_id AND f.workspace_id=h.workspace_id WHERE h.workspace_id=ce.workspace_id AND h.run_id=ce.run_id AND f.parent_ref=ce.source_ref AND f.source_id=ce.source_id ORDER BY h.category) FROM plume.catalog_entries ce JOIN plume.discovery_sources ds ON ds.id=ce.source_id AND ds.workspace_id=ce.workspace_id JOIN plume.discovery_runs dr ON dr.id=ce.run_id AND dr.workspace_id=ce.workspace_id WHERE ce.workspace_id=$1 AND ce.kind='table' AND `+catalogCurrent+` ORDER BY ce.asset_id LIMIT 1001`, ws)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var t CatalogFlowTarget
		if e = rows.Scan(&t.AssetID, &t.SourceID, &t.Revision, &t.RunID, &t.Source, &t.System, &t.Database, &t.Schema, &t.Table, &t.ObservedAt, &t.Categories); e != nil {
			return nil, e
		}
		result = append(result, t)
	}
	if len(result) > 1000 {
		return nil, ErrDataFlowLimit
	}
	return result, rows.Err()
}
func (s *Store) CurrentCatalogFlowTargets(ctx context.Context, ws int64) ([]CatalogFlowTarget, error) {
	var result []CatalogFlowTarget
	e := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error { var e error; result, e = readCatalogFlowTargets(ctx, tx, ws); return e })
	return result, e
}
func (s *Store) CatalogDiscoverySummary(ctx context.Context, ws int64) (CatalogDiscoverySummary, error) {
	var r CatalogDiscoverySummary
	r.Warnings = []string{"来源缺权限以unknown呈现；命中为候选，人工确认分类优先；负向采样不降级分类。"}
	e := s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM plume.discovery_sources WHERE workspace_id=$1),(SELECT count(*) FROM plume.discovery_sources ds JOIN plume.discovery_runs dr ON dr.id=ds.latest_run_id WHERE ds.workspace_id=$1 AND `+discoveryRunCurrent+`),count(*),count(*) FILTER(WHERE ce.kind='table'),count(*) FILTER(WHERE ce.kind='field'),`+currentRuleHitCount+`,count(*) FILTER(WHERE ce.confirmed_metadata<>'{}') FROM plume.catalog_entries ce WHERE ce.workspace_id=$1`, ws).Scan(&r.Sources, &r.CurrentSources, &r.Entries, &r.Tables, &r.Fields, &r.RuleHits, &r.Confirmed)
	return r, e
}

// Capture the final state once, after classification. Refresh the observation
// on every collection even when the business facts have not changed. Keep
// every run, assessment and hit; never edit an earlier history entry.
func recordDiscoveryChanges(ctx context.Context, tx pgx.Tx, ws int64, source DiscoverySource, run int64, cycle *int64, partial bool, counts DiscoveryChanges) error {
	first := run
	if cycle != nil {
		first = *cycle
	}
	err := tx.QueryRow(ctx, `WITH observed AS MATERIALIZED (
        SELECT ce.id,ce.revision,h.entry_id IS NULL AS added,h.metadata AS prior,
            jsonb_build_object('observed',ce.metadata,'confirmed',ce.confirmed_metadata,'conflicts',ce.conflicts) AS current
        FROM plume.catalog_entries ce
        LEFT JOIN plume.catalog_history h ON h.workspace_id=ce.workspace_id AND h.entry_id=ce.id AND h.revision=ce.revision
        WHERE ce.workspace_id=$1 AND ce.source_id=$2 AND ce.source_revision=$3 AND ce.run_id=$4
    ), saved AS (
        INSERT INTO plume.catalog_history(workspace_id,entry_id,revision,origin,metadata)
        SELECT $1,id,revision+CASE WHEN added THEN 0 ELSE 1 END,'discovery',current FROM observed
        WHERE prior IS DISTINCT FROM current RETURNING entry_id,revision
    ), bumped AS (
        UPDATE plume.catalog_entries ce SET revision=s.revision FROM saved s
        WHERE ce.workspace_id=$1 AND ce.id=s.entry_id AND ce.revision<>s.revision
    )
    SELECT count(*) FILTER(WHERE added),count(*) FILTER(WHERE NOT added AND prior IS DISTINCT FROM current),
        count(*) FILTER(WHERE prior=current),
        (SELECT count(*) FROM plume.catalog_entries ce WHERE ce.workspace_id=$1 AND ce.source_id=$2
            AND ce.source_revision=$3 AND NOT $6 AND ce.run_id<$5 AND ce.run_id>=(
                SELECT coalesce(file_cycle_id,id) FROM plume.discovery_runs WHERE workspace_id=$1 AND source_id=$2 AND source_revision=$3
                AND mode='collect' AND status='success' AND id<$5 ORDER BY id DESC LIMIT 1))
    FROM observed`, ws, source.ID, source.Revision, run, first, partial).Scan(&counts.Added, &counts.Updated, &counts.Unchanged, &counts.NotObserved)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE plume.discovery_runs SET changes=$3,file_cycle_id=$4 WHERE workspace_id=$1 AND id=$2`, ws, run, counts, cycle)
	return err
}

func saveContextHits(ctx context.Context, tx pgx.Tx, ws, runID, assetID int64, hits []collector.DiscoveryHit) error {
	for _, h := range hits {
		scope, _ := json.Marshal(map[string]any{"basis": h.Basis})
		if _, err := tx.Exec(ctx, `INSERT INTO plume.discovery_rule_hits(workspace_id,run_id,asset_id,rule_key,rule_version,category,method,match_count,scanned_count,scope) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, ws, runID, assetID, h.RuleKey, h.RuleVersion, h.Category, h.Method, h.MatchCount, h.ScannedCount, scope); err != nil {
			return err
		}
	}
	return nil
}
