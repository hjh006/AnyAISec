package store

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Exercise the published grant script, including a role provisioned before
// the newest migration. The role, grants and revocations all roll back.
func TestRuntimeRoleGrantsFollowMigrations(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var admin bool
	if err = tx.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname=current_user").Scan(&admin); err != nil {
		t.Fatal(err)
	}
	if !admin {
		t.Skip("requires a disposable cluster with role administration")
	}
	if err = checkServiceGrants(ctx, tx, "all"); err == nil {
		t.Fatal("owner account accepted")
	}
	role := fmt.Sprintf("plume_grant_%d", time.Now().UnixNano())
	ident := pgx.Identifier{role}.Sanitize()
	exec := func(q string) {
		t.Helper()
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE ROLE " + ident + " LOGIN")
	data, err := os.ReadFile("../../../docs/saas-runtime-grants.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), strings.TrimSpace(runtimeResources)) {
		t.Fatal("service grant matrix differs from startup checks")
	}
	_, body, ok := strings.Cut(string(data), "BEGIN;")
	body, _, end := strings.Cut(body, "COMMIT;")
	if !ok || !end {
		t.Fatal("cannot read grants transaction")
	}
	body = strings.NewReplacer(":'runtime_role'", "'"+role+"'", " :\"runtime_role\"", " "+ident).Replace(body)
	exec(body)
	check := func(profile string, want ...string) {
		t.Helper()
		exec("SET LOCAL ROLE " + ident)
		err := checkServiceGrants(ctx, tx, profile)
		exec("RESET ROLE")
		if len(want) == 0 && err != nil {
			t.Fatalf("%s: %v", profile, err)
		}
		for _, missing := range want {
			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Fatalf("%s: wanted %q, got %v", profile, missing, err)
			}
		}
	}
	check("all")
	for _, tt := range []struct{ revoke, missing string }{
		{"UPDATE ON plume.ai_verification_plans", "ai_verification_plans UPDATE"},
		{"SELECT ON plume.ai_verification_runs", "ai_verification_runs SELECT"},
		{"USAGE ON SEQUENCE plume.ai_verification_runs_id_seq", "ai_verification_runs.id sequence USAGE"},
	} {
		exec("REVOKE " + tt.revoke + " FROM " + ident)
		check("all", tt.missing)
		exec(body)
		check("all")
	}
	for _, profile := range []string{"ingest", "worker", "api", "all"} {
		exec("SET LOCAL plume.grant_service TO '" + profile + "'")
		exec(body)
		exec("SET LOCAL ROLE " + ident)
		if err := checkServiceGrants(ctx, tx, profile); err != nil {
			t.Fatalf("%s: %v", profile, err)
		}
		if profile == "ingest" || profile == "worker" {
			var unsafe bool
			if err := tx.QueryRow(ctx, `SELECT
            has_table_privilege(current_user,'plume.ai_verification_exports','INSERT') OR
            has_sequence_privilege(current_user,'plume.ai_verification_exports_id_seq','USAGE') OR
            has_table_privilege(current_user,'plume.classification_model_reviews','INSERT') OR
            has_table_privilege(current_user,'plume.endpoint_browser_trials','INSERT') OR
            ($1::text='ingest' AND (has_table_privilege(current_user,'plume.ai_verification_runs','INSERT') OR
              has_column_privilege(current_user,'plume.ai_verification_plans','interval_hours','UPDATE') OR
              NOT has_column_privilege(current_user,'plume.ai_verification_plans','receipt_due_at','UPDATE')))`, profile).Scan(&unsafe); err != nil || unsafe {
				t.Fatalf("%s privileges incorrect: %v", profile, err)
			}
			if err := checkServiceGrants(ctx, tx, "api"); err == nil {
				t.Fatalf("%s accepted as API", profile)
			}
		}
		exec("RESET ROLE")
		if profile == "worker" || profile == "all" {
			// Revoke the lock and hold privileges together. The readiness
			// report must name every missing dependency independently.
			exec("SAVEPOINT spear_grants")
			exec(`REVOKE UPDATE(result_retention_days,classification_standard_id,legacy_gateway_allowed,gateway_access_revision)
				ON plume.workspaces FROM ` + ident)
			exec(`REVOKE UPDATE ON plume.node_secrets, plume.node_registrations, plume.ai_gateway_credentials,
				plume.ai_gateway_settings, plume.ai_gateway_workload_bindings, plume.ai_security_configurations FROM ` + ident)
			exec("REVOKE SELECT, INSERT ON plume.ai_defense_holds FROM " + ident)
			exec("REVOKE USAGE ON SEQUENCE plume.ai_defense_holds_id_seq FROM " + ident)
			missing := []string{
				"workspaces UPDATE (row lock)",
				"node_secrets UPDATE (row lock)", "node_registrations UPDATE (row lock)",
				"ai_gateway_credentials UPDATE (row lock)", "ai_gateway_settings UPDATE (row lock)",
				"ai_gateway_workload_bindings UPDATE (row lock)", "ai_defense_holds SELECT",
				"ai_defense_holds INSERT", "ai_defense_holds.id sequence USAGE",
			}
			if profile == "worker" {
				missing = append(missing, "ai_security_configurations UPDATE (row lock)")
			} else {
				missing = append(missing, "ai_security_configurations UPDATE")
			}
			check(profile, missing...)
			exec("ROLLBACK TO SAVEPOINT spear_grants")
			// A single column suffices even for the credential FOR UPDATE lock.
			exec("REVOKE UPDATE ON plume.ai_gateway_credentials FROM " + ident)
			exec("GRANT UPDATE(id) ON plume.ai_gateway_credentials TO " + ident)
			check(profile)
			exec("ROLLBACK TO SAVEPOINT spear_grants")
			exec("RELEASE SAVEPOINT spear_grants")
		}
	}
	if checkServiceGrants(ctx, tx, "bogus") == nil {
		t.Fatal("unknown role")
	}
	exec("GRANT UPDATE(version) ON plume.schema_migrations TO " + ident)
	check("all", "unsafe")
}
