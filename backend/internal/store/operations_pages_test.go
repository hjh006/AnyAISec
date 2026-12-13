package store

import (
	"testing"
	"time"
)

func TestOperationsEventsPageFindsOlderOpenChecks(t *testing.T) {
	f := newOperationsFixture(t)
	ctx, repo, ws := f.ctx, f.repo, f.workspace.ID
	token := operationsTestDigest(f.slug + "-events")
	source, err := repo.CreateOperationsSource(ctx, ws, f.owner.ID, OperationsSourceInput{Name: "Synthetic source", Kind: "security_events", OwnerTeam: "Security"}, token)
	f.must(t, err)
	record := func(id, rule, severity string) OperationsSecurityEvent {
		t.Helper()
		event, _, err := repo.ReceiveSecurityEvent(ctx, token, SecurityEventInput{
			Outcome: "observed", EventID: id, ObservedAt: time.Now().UTC(), Category: "config",
			Rule: rule, Severity: severity, Count: 1, WindowSeconds: 60,
		})
		f.must(t, err)
		return event
	}
	first := record("first", "fixture.first", "high")
	repeat := record("repeat", "fixture.first", "medium")
	second := record("second", "fixture.second", "medium")
	closed := record("closed", "fixture.closed", "high")
	if first.CheckID != repeat.CheckID || first.CheckID == second.CheckID {
		t.Fatal("incorrect check grouping in test fixture")
	}
	_, err = f.pool.Exec(ctx, `UPDATE plume.checks SET status='verified' WHERE workspace_id=$1 AND id=$2`, ws, closed.CheckID)
	f.must(t, err)
	// Simulate later activity volume, which previously hid older open checks.
	_, err = f.pool.Exec(ctx, `
		INSERT INTO plume.operations_security_events(workspace_id,source_id,event_id,digest,observed_at,category,rule,scope_key,severity,asset_id,metadata)
		SELECT $1,$2,'activity-'||n,repeat('a',64),clock_timestamp(),'config','fixture.activity','fixture.activity','low',$3,
			jsonb_build_object('outcome','activity','eventId','activity-'||n,'category','config','severity','low')
		FROM generate_series(1,501) n`, ws, source.ID, first.AssetID)
	f.must(t, err)
	legacy, err := repo.ListOperationsSecurityEvents(ctx, ws, f.viewer.ID)
	f.must(t, err)
	if len(legacy) != 500 || legacy[len(legacy)-1].ID <= closed.ID {
		t.Fatal("legacy projection changed")
	}
	overview, err := repo.OperationsOverview(ctx, ws, f.viewer.ID)
	f.must(t, err)
	if overview.Counts.OpenEvents != 2 {
		t.Fatalf("overview open count is %d, want 2", overview.Counts.OpenEvents)
	}
	query := OperationsEventPageQuery{OperationsPageQuery: OperationsPageQuery{Limit: 1}, OpenOnly: true}
	page, err := repo.OperationsSecurityEventsPage(ctx, ws, f.viewer.ID, query)
	f.must(t, err)
	if len(page.Items) != 1 || page.Items[0].ID != second.ID || !page.HasMore || page.NextCursor == "" || page.Limit != 1 {
		t.Fatalf("unexpected first open page: %+v", page)
	}
	query.Before = page.NextCursor
	page, err = repo.OperationsSecurityEventsPage(ctx, ws, f.viewer.ID, query)
	f.must(t, err)
	if len(page.Items) != 1 || page.Items[0].ID != repeat.ID || page.Items[0].AssetID != first.AssetID || page.HasMore || page.NextCursor != "" {
		t.Fatalf("older signal was duplicated or missing: %+v", page)
	}
	query.SourceID, query.Category, query.Severity = source.ID, "config", "high"
	_, err = repo.OperationsSecurityEventsPage(ctx, ws, f.viewer.ID, query)
	f.want(t, err, ErrInvalid)
	query.Before = ""
	page, err = repo.OperationsSecurityEventsPage(ctx, ws, f.viewer.ID, query)
	f.must(t, err)
	if len(page.Items) != 1 || page.Items[0].ID != first.ID || page.HasMore {
		t.Fatalf("latest matching signal was not selected before paging: %+v", page)
	}
	_, err = repo.OperationsSecurityEventsPage(ctx, ws, f.foreign.ID, query)
	f.want(t, err, ErrNotFound)
}

func TestOperationsControlsPageFindsOlderPendingApprovals(t *testing.T) {
	f := newOperationsFixture(t)
	ctx, repo, ws := f.ctx, f.repo, f.workspace.ID
	source, err := repo.CreateRuntimeSource(ctx, ws, f.owner.ID, "Synthetic gateway", "Synthetic API", "gateway", operationsTestDigest(f.slug+"-gateway"))
	f.must(t, err)
	proposal := func(reason string) int64 {
		t.Helper()
		var id int64
		err := f.pool.QueryRow(ctx, `
			INSERT INTO plume.control_actions(workspace_id,actor_id,kind,runtime_source_id,spec,reason,status,expires_at)
			VALUES($1,$2,'block_api',$3,'{}',$4,'proposed',clock_timestamp()+interval '1 hour') RETURNING id
		`, ws, f.owner.ID, source.ID, reason).Scan(&id)
		f.must(t, err)
		return id
	}
	first, second := proposal("Older synthetic proposal"), proposal("Newer synthetic proposal")
	_, err = f.pool.Exec(ctx, `
		INSERT INTO plume.control_actions(workspace_id,actor_id,kind,runtime_source_id,spec,reason,status,expires_at)
		SELECT $1,$2,'block_api',$3,'{}','Synthetic applied control','applied',clock_timestamp() FROM generate_series(1,201)
	`, ws, f.owner.ID, source.ID)
	f.must(t, err)
	legacy, err := repo.ListControlActions(ctx, ws, f.viewer.ID)
	f.must(t, err)
	if len(legacy) != 200 || legacy[len(legacy)-1].ID <= second {
		t.Fatal("legacy projection changed")
	}
	overview, err := repo.OperationsOverview(ctx, ws, f.viewer.ID)
	f.must(t, err)
	if overview.Counts.PendingApprovals != 2 {
		t.Fatalf("overview pending count is %d, want 2", overview.Counts.PendingApprovals)
	}
	query := OperationsControlPageQuery{OperationsPageQuery: OperationsPageQuery{Limit: 1}, Status: "proposed"}
	page, err := repo.OperationsControlActionsPage(ctx, ws, f.viewer.ID, query)
	f.must(t, err)
	if len(page.Items) != 1 || page.Items[0].ID != second || !page.HasMore || page.NextCursor == "" || page.Limit != 1 {
		t.Fatalf("unexpected first pending page: %+v", page)
	}
	query.Before = page.NextCursor
	page, err = repo.OperationsControlActionsPage(ctx, ws, f.viewer.ID, query)
	f.must(t, err)
	if len(page.Items) != 1 || page.Items[0].ID != first || page.HasMore || page.NextCursor != "" {
		t.Fatalf("unexpected older pending page: %+v", page)
	}
	foreign, err := repo.Membership(ctx, f.foreign.ID, f.slug+"-foreign")
	f.must(t, err)
	_, err = repo.OperationsControlActionsPage(ctx, foreign.ID, f.foreign.ID, query)
	f.want(t, err, ErrInvalid)
	query.Status = "applied"
	_, err = repo.OperationsControlActionsPage(ctx, ws, f.viewer.ID, query)
	f.want(t, err, ErrInvalid)
	query.Before = ""
	_, err = repo.OperationsControlActionsPage(ctx, ws, f.foreign.ID, query)
	f.want(t, err, ErrNotFound)
}
