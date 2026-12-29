package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

//go:embed runtime_resources.sql
var runtimeResources string

// CheckRuntimeRole verifies the combined service profile. It checks direct,
// inherited and SET ROLE privileges over migrations, entitlements and RLS.
func (s *Store) CheckRuntimeRole(ctx context.Context) error {
	return s.CheckServiceRole(ctx, "all")
}

// CheckServiceRole verifies the exact profile used by the service process.
func (s *Store) CheckServiceRole(ctx context.Context, role string) error {
	if err := s.Ready(ctx); err != nil {
		return errors.New("check runtime role after applying required database migrations")
	}
	return checkServiceGrants(ctx, s.pool, role)
}

type runtimeGrantReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func checkServiceGrants(ctx context.Context, db runtimeGrantReader, role string) error {
	if role != "all" && role != "api" && role != "worker" && role != "ingest" {
		return errors.New("unknown runtime service role")
	}
	var unsafe bool
	e := db.QueryRow(ctx, `SELECT EXISTS (
   SELECT FROM pg_roles p WHERE pg_has_role(current_user,p.oid,'SET') AND (
     p.rolsuper OR p.rolbypassrls OR p.rolcreatedb OR p.rolcreaterole OR p.rolreplication
     OR has_schema_privilege(p.oid,'plume','CREATE')
     OR has_any_column_privilege(p.oid,'plume.schema_migrations','INSERT,UPDATE')
     OR has_table_privilege(p.oid,'plume.schema_migrations','INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER')
     OR has_table_privilege(p.oid,'plume.tenants','INSERT,DELETE,TRUNCATE,TRIGGER')
     OR EXISTS (SELECT FROM unnest(ARRAY['suspended','plan','region','workspace_limit','node_limit','model_limit',
        'observation_limit','gateway_limit']) f WHERE has_column_privilege(p.oid,'plume.tenants',f,'UPDATE'))
     OR EXISTS (SELECT FROM pg_class c WHERE c.relnamespace='plume'::regnamespace AND c.relkind IN ('r','p','v')
         AND pg_has_role(p.oid,c.relowner,'USAGE'))))
  OR NOT has_schema_privilege(current_user,'plume','USAGE')
  OR NOT has_table_privilege(current_user,'plume.schema_migrations','SELECT')
  OR NOT has_table_privilege(current_user,'plume.node_secrets','SELECT')
  OR NOT has_column_privilege(current_user,'plume.tenants','revision','UPDATE')`).Scan(&unsafe)
	if e != nil {
		return errors.New("runtime database role check failed; apply migrations and verify grants")
	}
	if unsafe {
		return errors.New("runtime database role has unsafe or incomplete grants; separate deployment and service accounts")
	}
	// Test privileges one at a time. A comma-separated PostgreSQL privilege
	// argument succeeds when *any* one privilege is granted. Only objects this
	// binary uses are checked, so pre-creating later tables permits rolling upgrades.
	// 'l' covers the worker's FOR SHARE / FOR UPDATE locks in lockSpearScope.
	// PostgreSQL accepts UPDATE on any one column. The tenant revision check
	// above and full UPDATE grants on cases and guards already cover their locks.
	var missing string
	err := db.QueryRow(ctx, `WITH resource AS ( `+runtimeResources+`
    ), dependencies(name,has_id,api,worker,ingest,update_column) AS (VALUES
       ('users',false,'s','s','s',''),
       ('memberships',false,'s','s','s',''),
       ('workspaces',false,'s','sl','s',''),
       ('tenants',false,'s','s','s',''),
       ('node_registrations',false,'','sl','',''),
       ('node_secrets',false,'','sl','',''),
       ('sessions',false,'sid','','',''),
       ('ai_security_configurations',false,'siu','sl','s',''),
       ('ai_security_regression_packs',true,'siu','s','',''),
       ('ai_security_runtime_sources',false,'su','s','su',''),
       ('retained_ai_runtime_events',false,'s','s','',''),
       ('retained_structured_results',false,'s','s','',''),
       ('ai_gateway_credentials',false,'','sl','',''),
       ('ai_gateway_workload_bindings',false,'','sl','',''),
       ('ai_gateway_settings',false,'','sl','',''),
       ('ai_gateway_task_lease_changes',false,'s','s','s',''),
       ('ai_gateway_task_lease_proposals',false,'s','s','s',''),
       ('ai_gateway_tasks',false,'su','s','su',''),
       ('ai_gateway_task_steps',false,'su','s','su',''),
       ('ai_defense_cases',true,'siud','siud','siud',''),
       ('ai_defense_evidence',true,'sid','sid','si',''),
       ('ai_defense_holds',true,'','si','',''),
       ('ai_defense_actions',true,'sid','sid','si',''),
       ('runtime_gateway_route_baselines',false,'sid','','s',''),
       ('control_actions',true,'siu','','su',''),
       ('control_action_events',true,'si','','si',''),
       ('endpoint_devices',false,'su','s','siu',''),
       ('operations_sources',false,'','s','',''),
       ('endpoint_channel_receipts',true,'si','','si',''),
       ('endpoint_channel_policies',true,'siu','','su',''),
       ('operations_security_events',true,'si','s','si','')
    ), needed AS (
       SELECT name,has_id,update_column,
         CASE $1::text WHEN 'api' THEN api||ingest WHEN 'worker' THEN worker
              WHEN 'ingest' THEN ingest ELSE api||worker||ingest END AS operations
       FROM (SELECT * FROM dependencies UNION ALL SELECT * FROM resource) p
    ), required AS (
      SELECT name,privilege FROM needed CROSS JOIN
        (VALUES ('s','SELECT'),('i','INSERT'),('u','UPDATE'),('d','DELETE')) AS permission(op,privilege)
      WHERE strpos(operations,op)>0
    ), gaps AS (
      SELECT 'plume.'||name||' '||privilege AS missing FROM required
      WHERE NOT coalesce(has_table_privilege(current_user,to_regclass('plume.'||name),privilege),false)
      UNION ALL
      SELECT 'plume.'||name||'.'||update_column||' UPDATE' FROM needed
      WHERE strpos(operations,'c')>0 AND NOT coalesce(has_column_privilege(current_user,to_regclass('plume.'||name),update_column,'UPDATE'),false)
      UNION ALL
      SELECT 'plume.'||name||' UPDATE (row lock)' FROM needed
      WHERE strpos(operations,'l')>0 AND strpos(operations,'u')=0
        AND NOT coalesce(has_any_column_privilege(current_user,to_regclass('plume.'||name),'UPDATE'),false)
      UNION ALL
      SELECT 'plume.'||name||'.id sequence USAGE' FROM needed WHERE has_id AND strpos(operations,'i')>0 AND
        NOT coalesce(has_sequence_privilege(current_user,pg_get_serial_sequence('plume.'||name,'id'),'USAGE'),false)
    ) SELECT coalesce(string_agg(missing,', ' ORDER BY missing),'') FROM gaps`, role).Scan(&missing)
	if err != nil {
		return errors.New("cannot verify runtime table and sequence privileges; check the migrated schema and service grants")
	}
	if missing != "" {
		return fmt.Errorf("runtime role lacks %s; reapply the runtime grants after migration", missing)
	}
	return nil
}
