package store

import (
	"context"
	"errors"
	"regexp"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

type CMDBRecord struct {
	AssetID   int64             `json:"assetId,omitempty"`
	SourceRef string            `json:"sourceRef"`
	ParentRef string            `json:"parentRef"`
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	System    string            `json:"system"`
	Metadata  map[string]string `json:"metadata"`
}
type CMDBImport struct {
	Version int          `json:"version"`
	Source  string       `json:"source"`
	BatchID string       `json:"batchId"`
	Records []CMDBRecord `json:"records"`
}
type CMDBImportResult struct {
	Imported         int  `json:"imported"`
	Replayed         bool `json:"replayed"`
	Conflicts        int  `json:"conflicts"`
	created, updated int
}

var catalogBusinessKeys = map[string]bool{"business": true, "application": true, "ownerTeam": true, "businessOrganization": true, "region": true, "sharingRecipients": true, "retention": true, "description": true, "cmdbId": true}

var regionCodePattern = regexp.MustCompile(`^[A-Z]{2}$`)
var cmdbBatchPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func ProjectCMDB(input CMDBImport, key []byte) (CMDBImport, error) {
	if len(key) != 32 || !validAutomationAssetSource(input.Source) || len(input.Records) == 0 || len(input.Records) > 1000 {
		return CMDBImport{}, ErrInvalid
	}
	out := CMDBImport{Version: 2, Source: collector.CatalogAlias(key, "source", "cmdb", input.Source), Records: make([]CMDBRecord, 0, len(input.Records))}
	for _, v := range input.Records {
		if !validCheckText(v.SourceRef, 500) || v.AssetID < 0 {
			return CMDBImport{}, ErrInvalid
		}
		ref := collector.CatalogAlias(key, "asset", "cmdb", input.Source, v.SourceRef)
		rec := CMDBRecord{AssetID: v.AssetID, SourceRef: ref, Kind: v.Kind, Name: ref, System: "cmdb", Metadata: map[string]string{}}
		if v.ParentRef != "" {
			rec.ParentRef = collector.CatalogAlias(key, "asset", "cmdb", input.Source, v.ParentRef)
		}
		for k, value := range v.Metadata {
			if !catalogBusinessKeys[k] || value == "" || k == "description" || k == "sharingRecipients" {
				continue
			}
			if k == "region" && regionCodePattern.MatchString(value) {
				rec.Metadata[k] = value
				continue
			}
			rec.Metadata[k] = collector.CatalogAlias(key, "ref", "cmdb", input.Source, k, value)
		}
		if !slices.Contains([]string{"business", "application", "database", "table", "field"}, rec.Kind) {
			return CMDBImport{}, ErrInvalid
		}
		out.Records = append(out.Records, rec)
	}
	out.BatchID = discoveryDigest(out.Records)[:32]
	return out, nil
}
func validCatalogBusinessMetadata(metadata map[string]string) bool {
	if len(metadata) > len(catalogBusinessKeys) {
		return false
	}
	for k, v := range metadata {
		if !catalogBusinessValue(k, v) {
			return false
		}
	}
	return true
}
func (s *Store) ConfirmCatalogMetadata(ctx context.Context, ws, actor, id, revision int64, metadata map[string]string) error {
	if !validCatalogBusinessMetadata(metadata) {
		return ErrInvalid
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" && role != "operator" {
			return ErrForbidden
		}
		rules, e := loadCatalogRules(ctx, tx, ws)
		if e != nil {
			return e
		}
		var observed, confirmed, conflicts []byte
		e = tx.QueryRow(ctx, `SELECT metadata,confirmed_metadata,conflicts FROM plume.catalog_entries WHERE workspace_id=$1 AND id=$2 AND revision=$3 FOR UPDATE`, ws, id, revision).Scan(&observed, &confirmed, &conflicts)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrConflict
		}
		if e != nil {
			return e
		}
		state := rules.snapshot(observed, confirmed, conflicts)
		for k, v := range metadata {
			state.Confirmed[k] = v
			delete(state.Conflicts, k)
		}
		if _, e = tx.Exec(ctx, `UPDATE plume.catalog_entries SET metadata=$3,confirmed_metadata=$4,conflicts=$5,revision=revision+1 WHERE workspace_id=$1 AND id=$2`, ws, id, state.Observed, state.Confirmed, state.Conflicts); e != nil {
			return e
		}
		return recordCatalogHistory(ctx, tx, ws, id, revision+1, "manual", &actor, state)
	})
}
func validCMDBResult(input CMDBImport) bool {
	if input.Version != 2 || !collector.ValidCatalogAlias("source", input.Source) || !cmdbBatchPattern.MatchString(input.BatchID) || len(input.Records) > 1000 || len(input.Records) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range input.Records {
		if !collector.ValidCatalogAlias("asset", r.SourceRef) || r.ParentRef != "" && !collector.ValidCatalogAlias("asset", r.ParentRef) || r.Name != r.SourceRef || r.System != "cmdb" || !validCatalogBusinessMetadata(r.Metadata) || seen[r.SourceRef] || r.AssetID < 0 {
			return false
		}
		switch r.Kind {
		case "business", "application", "database", "table", "field":
		default:
			return false
		}
		seen[r.SourceRef] = true
	}
	return true
}

func (s *Store) ImportCMDB(ctx context.Context, ws, actor int64, input CMDBImport) (CMDBImportResult, error) {
	var result CMDBImportResult
	if !validCMDBResult(input) {
		return result, ErrInvalid
	}
	e := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" && role != "operator" {
			return ErrForbidden
		}
		if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, int32(ws), int32(0x434d44)); e != nil {
			return e
		}
		var digest string
		var count int
		e = tx.QueryRow(ctx, `SELECT payload_digest,imported_count FROM plume.cmdb_imports WHERE workspace_id=$1 AND source=$2 AND batch_id=$3`, ws, input.Source, input.BatchID).Scan(&digest, &count)
		if e == nil {
			if digest != discoveryDigest(input) {
				return ErrConflict
			}
			result.Imported = count
			result.Replayed = true
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if e = mergeCMDB(ctx, tx, ws, actor, input, &result); e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO plume.cmdb_imports(workspace_id,source,batch_id,payload_digest,imported_count) VALUES($1,$2,$3,$4,$5)`, ws, input.Source, input.BatchID, discoveryDigest(input), result.Imported)
		return e
	})
	return result, storeError(e)
}

func mergeCMDB(ctx context.Context, tx pgx.Tx, ws, actor int64, input CMDBImport, result *CMDBImportResult) error {
	rules, e := loadCatalogRules(ctx, tx, ws)
	if e != nil {
		return e
	}
	for _, r := range input.Records {
		var entryID, revision int64
		assetID := r.AssetID
		created := false
		if assetID == 0 {
			// All CMDB writers hold the same workspace lock. Do not rewrite
			// an asset or a catalog revision just because the poll repeated.
			e = tx.QueryRow(ctx, `WITH old AS (
				SELECT id FROM plume.assets WHERE workspace_id=$1 AND source_provider='cmdb' AND source=$4 AND source_ref=$5
			), added AS (
				INSERT INTO plume.assets(workspace_id,name,system,source_provider,source,source_ref)
				SELECT $1,$2,$3,'cmdb',$4,$5 WHERE NOT EXISTS (SELECT FROM old) RETURNING id
			) SELECT id,true FROM added UNION ALL SELECT id,false FROM old`, ws, r.Name, r.System, input.Source, r.SourceRef).Scan(&assetID, &created)
			if e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, `INSERT INTO plume.catalog_entries(workspace_id,asset_id,kind,parent_ref,source,source_ref,system) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(workspace_id,asset_id) DO NOTHING`, ws, assetID, r.Kind, r.ParentRef, "cmdb:"+input.Source, r.SourceRef, r.System); e != nil {
				return e
			}
		}
		var observed, confirmed, conflicts []byte
		var kind, source, ref string
		e = tx.QueryRow(ctx, `SELECT id,revision,metadata,confirmed_metadata,conflicts,kind,source,source_ref
			FROM plume.catalog_entries WHERE workspace_id=$1 AND asset_id=$2 FOR UPDATE`, ws, assetID).Scan(&entryID, &revision, &observed, &confirmed, &conflicts, &kind, &source, &ref)
		if e != nil {
			return storeError(e)
		}
		if r.AssetID == 0 && (source != "cmdb:"+input.Source || ref != r.SourceRef || kind != r.Kind) {
			return ErrConflict
		}
		state := rules.snapshot(observed, confirmed, conflicts)
		for key, value := range r.Metadata {
			if adopted, ok := state.Confirmed[key]; ok && adopted != value {
				state.Conflicts[key] = map[string]any{"incoming": value, "confirmed": adopted, "source": input.Source}
				result.Conflicts++
			} else {
				state.Observed[key] = value
				if r.AssetID == 0 {
					delete(state.Conflicts, key)
				}
			}
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.catalog_entries SET metadata=$3,confirmed_metadata=$4,conflicts=$5,revision=revision+1,observed_at=now(),
				parent_ref=CASE WHEN $6 THEN $7 ELSE parent_ref END WHERE workspace_id=$1 AND id=$2
				AND ($8 OR NOT $6 OR (metadata,confirmed_metadata,conflicts,parent_ref)
				  IS DISTINCT FROM ($3::jsonb,$4::jsonb,$5::jsonb,$7::text))`, ws, entryID, state.Observed, state.Confirmed, state.Conflicts, r.AssetID == 0, r.ParentRef, created)
		if e != nil {
			return e
		}
		result.Imported++
		if tag.RowsAffected() == 0 {
			continue
		}
		if created {
			result.created++
		} else {
			result.updated++
		}
		if e = recordCatalogHistory(ctx, tx, ws, entryID, revision+1, "cmdb:"+input.Source, &actor, state); e != nil {
			return e
		}
	}
	return nil
}
