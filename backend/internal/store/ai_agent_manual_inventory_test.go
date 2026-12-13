package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestManualInventoryPreservesAndHidesLegacySources(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	const marker = "legacy-private-fixture"
	err := pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO plume.ai_agent_inventory_sources(workspace_id,source_id,observed_at,imported_by,assets)
			SELECT $1,$2::text||n,now(),$3,jsonb_build_array(jsonb_build_object('name',$2::text))
			FROM generate_series(1,10) n`, f.ws.ID, marker, f.user.ID)
		if err != nil {
			return err
		}
		return identityAudit(ctx, tx, f.ws.ID, f.user.ID, "agent.inventory_imported", marker, map[string]int{"items": 1})
	})
	if err != nil {
		t.Fatal(err)
	}
	input := AIAgentInventoryManifest{SourceID: "manual/" + strings.Repeat("a", 40), ObservedAt: time.Now().UTC(),
		Assets: []AIAgentObservedAsset{}}
	if err := f.repo.ImportAIAgentInventory(ctx, f.ws.ID, f.user.ID, input); err != nil {
		t.Fatal(err)
	}
	current, err := f.repo.AIAgentInventory(ctx, f.ws.ID, f.user.ID, "", "")
	if err != nil || len(current.Sources) != 1 || current.Sources[0].SourceID != input.SourceID {
		t.Fatalf("legacy sources must be hidden without consuming new slots, err=%v", err)
	}
	var retained int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.ai_agent_inventory_sources WHERE workspace_id=$1 AND strpos(assets::text,$2)>0", f.ws.ID, marker).Scan(&retained); err != nil || retained != 10 {
		t.Fatalf("legacy records unexpectedly changed, count=%d err=%v", retained, err)
	}
	page, err := f.repo.GatewayAudit(ctx, f.ws.ID, f.user.ID, 0, 10)
	if err != nil || !page.Valid || len(page.Items) != 2 || !page.Items[0].PayloadWithheld || page.Items[0].Target != "" ||
		page.Items[1].Target != input.SourceID || page.Items[1].PayloadWithheld {
		t.Fatalf("unexpected legacy or projected audit view, err=%v", err)
	}
	for i := 1; i <= 10; i++ {
		input.SourceID = fmt.Sprintf("manual/%040x", i)
		err := f.repo.ImportAIAgentInventory(ctx, f.ws.ID, f.user.ID, input)
		if i < 10 && err != nil || i == 10 && err != ErrInvalid {
			t.Fatalf("new source quota failed at slot %d, err=%v", i+1, err)
		}
	}
}
