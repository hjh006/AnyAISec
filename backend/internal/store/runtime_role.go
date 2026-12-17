package store

import (
	"context"
	"errors"
)

// Hosted HTTP and background processes may not alter migrations, entitlements or
// the RLS policy. Check direct, inherited and SET ROLE privileges.
func (s *Store) CheckRuntimeRole(ctx context.Context) error {
	var unsafe bool
	e := s.pool.QueryRow(ctx, `SELECT EXISTS (
   SELECT FROM pg_roles p WHERE pg_has_role(current_user,p.oid,'SET') AND (
     p.rolsuper OR p.rolbypassrls OR p.rolcreatedb OR p.rolcreaterole OR p.rolreplication
     OR has_schema_privilege(p.oid,'plume','CREATE')
     OR has_table_privilege(p.oid,'plume.schema_migrations','INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER')
     OR has_table_privilege(p.oid,'plume.tenants','INSERT,DELETE,TRUNCATE,TRIGGER')
     OR EXISTS (SELECT FROM unnest(ARRAY['suspended','plan','region','workspace_limit','node_limit','model_limit',
        'observation_limit','gateway_limit']) f WHERE has_column_privilege(p.oid,'plume.tenants',f,'UPDATE'))
     OR EXISTS (SELECT FROM pg_class c WHERE c.relnamespace='plume'::regnamespace AND c.relkind IN ('r','p','v')
         AND pg_has_role(p.oid,c.relowner,'USAGE'))))
  OR NOT has_table_privilege(current_user,'plume.schema_migrations','SELECT')
  OR NOT has_table_privilege(current_user,'plume.node_secrets','SELECT')
  OR NOT has_column_privilege(current_user,'plume.tenants','revision','UPDATE')`).Scan(&unsafe)
	if e != nil {
		return errors.New("runtime database role check failed; apply migrations and verify grants")
	}
	if unsafe {
		return errors.New("runtime database role has unsafe or incomplete grants; separate deployment and service accounts")
	}
	return nil
}
