package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCatalogMetadataHistoryProjectionAndRevisionCopies(t *testing.T) {
	f, other := assessmentSourceTestStore(t), assessmentSourceTestStore(t)
	ctx := t.Context()
	const sensitive = "synthetic-private-catalog-text"
	team, nextTeam, source := "ref-"+strings.Repeat("a", 32), "ref-"+strings.Repeat("b", 32), "source-"+strings.Repeat("c", 32)
	asset, err := f.repo.CreateAsset(ctx, f.ws.ID, "Catalog QA", "system", "team")
	if err != nil {
		t.Fatal(err)
	}
	observed := map[string]any{"region": "CN", "scannedRows": 3, "permissionsStatus": "observed", "comment": sensitive, "coverage": map[string]any{"metadata": "projected", "warnings": []string{sensitive}}, "ruleHits": []any{map[string]any{"ruleKey": "builtin.email", "ruleVersion": 1, "category": "email", "method": "metadata", "matchCount": int64(1), "scannedCount": int64(1), "raw": sensitive}, map[string]any{"ruleKey": sensitive, "ruleVersion": 1, "category": sensitive}}, "unknown": map[string]any{"raw": sensitive}}
	confirmed := map[string]any{"ownerTeam": team, "description": sensitive}
	conflicts := map[string]any{"ownerTeam": map[string]any{"incoming": nextTeam, "confirmed": team, "source": source, "note": sensitive}, "unknown": sensitive}
	var id int64
	if err = f.pool.QueryRow(ctx, `INSERT INTO plume.catalog_entries(workspace_id,asset_id,kind,parent_ref,source,source_ref,metadata,confirmed_metadata,conflicts) VALUES($1,$2,'table','parent-qa','qa','ref-qa',$3,$4,$5) RETURNING id`, f.ws.ID, asset.ID, observed, confirmed, conflicts).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `INSERT INTO plume.catalog_history(workspace_id,entry_id,revision,origin,metadata) SELECT workspace_id,id,revision,$3,jsonb_build_object('observed',metadata,'confirmed',confirmed_metadata,'conflicts',conflicts,'extra',$3::text) FROM plume.catalog_entries WHERE workspace_id=$1 AND id=$2`, f.ws.ID, id, sensitive); err != nil {
		t.Fatal(err)
	}
	read := func() CatalogEntry {
		t.Helper()
		list, err := f.repo.ListCatalogEntries(ctx, f.ws.ID, "table", "Catalog QA")
		if err != nil || len(list) != 1 {
			t.Fatalf("list entries=%d err=%v", len(list), err)
		}
		history, err := f.repo.CatalogEntryHistory(ctx, f.ws.ID, id)
		if err != nil || len(history) == 0 {
			t.Fatalf("history count=%d err=%v", len(history), err)
		}
		b, _ := json.Marshal([]any{list, history})
		if strings.Contains(string(b), sensitive) {
			t.Fatal("uncontrolled catalog metadata reached the list/history")
		}
		v := list[0]
		if v.ID != id || v.ParentRef != "parent-qa" || v.ConfirmedMetadata["ownerTeam"] != team || v.Metadata["region"] != "CN" {
			t.Fatal("catalog identity or confirmed business data changed")
		}
		return v
	}
	if xs, err := f.repo.CatalogEntryHistory(ctx, other.ws.ID, id); err != nil || len(xs) != 0 {
		t.Fatal("cross-workspace history")
	}
	v := read()
	if v.Conflicts["ownerTeam"] == nil || v.Metadata["ruleHits"] == nil {
		t.Fatal("valid conflict or rule evidence disappeared")
	}
	if err := f.repo.ConfirmCatalogMetadata(ctx, f.ws.ID, other.user.ID, id, 1, map[string]string{"region": "CN"}); err == nil {
		t.Fatal("foreign editor accepted")
	}
	if err := f.repo.ConfirmCatalogMetadata(ctx, f.ws.ID, f.user.ID, id, 1, map[string]string{"region": "CN"}); err != nil {
		t.Fatal(err)
	}
	v = read()
	if v.Revision != 2 {
		t.Fatal("manual confirmation did not create a revision")
	}
	if err := f.repo.ConfirmCatalogMetadata(ctx, f.ws.ID, f.user.ID, id, 1, map[string]string{"region": "CN"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.catalog_entries SET metadata=metadata||jsonb_build_object('injected',$2::text) WHERE id=$1`, id, sensitive); err != nil {
		t.Fatal(err)
	}
	in := CMDBImport{Version: 2, Source: source, BatchID: strings.Repeat("d", 32), Records: []CMDBRecord{{AssetID: asset.ID, Kind: "table", SourceRef: "asset-" + strings.Repeat("e", 32), Name: "asset-" + strings.Repeat("e", 32), System: "cmdb", Metadata: map[string]string{"ownerTeam": nextTeam}}}}
	if _, err = f.repo.ImportCMDB(ctx, f.ws.ID, f.user.ID, in); err != nil {
		t.Fatal(err)
	}
	v = read()
	if v.Revision != 3 || v.Conflicts["ownerTeam"] == nil {
		t.Fatal("CMDB conflict missing")
	}
	var currentClean, historyClean, original bool
	if err = f.pool.QueryRow(ctx, `SELECT strpos((metadata||confirmed_metadata||conflicts)::text,$2)=0,(SELECT bool_and(strpos(metadata::text,$2)=0) FROM plume.catalog_history WHERE entry_id=$1 AND revision>1),(SELECT strpos(metadata::text,$2)>0 FROM plume.catalog_history WHERE entry_id=$1 AND revision=1) FROM plume.catalog_entries WHERE id=$1`, id, sensitive).Scan(&currentClean, &historyClean, &original); err != nil || !currentClean || !historyClean || !original {
		t.Fatalf("current clean=%t new history clean=%t original retained=%t err=%v", currentClean, historyClean, original, err)
	}
}
