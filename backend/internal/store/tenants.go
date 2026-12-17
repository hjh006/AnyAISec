package store

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrTenantPaused   = errors.New("tenant admission paused")
	ErrTenantCapacity = errors.New("tenant capacity exhausted")
	ErrTenantRate     = errors.New("tenant hourly quota exhausted")
	storedSlug        = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,60}$`) // includes imported Django slugs
	tenantSlug        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,59}$`)
)

// Only the deployment operator can set entitlements. A home workspace owner
// can pause new work or create a child, never raise the purchased limits.
type TenantPlan struct {
	Suspended        bool   `json:"suspended"`
	Plan             string `json:"plan"`
	Region           string `json:"region"`
	WorkspaceLimit   int    `json:"workspaceLimit"`
	NodeLimit        int    `json:"nodeLimit"`
	ModelLimit       int    `json:"modelLimit"`
	ObservationLimit int    `json:"observationLimit"`
	GatewayLimit     int    `json:"gatewayLimit"`
}
type TenantUsage struct {
	Workspaces   int       `json:"workspaces"`
	Nodes        int       `json:"nodes"`
	Models       int       `json:"models"`
	Observations int64     `json:"observations"`
	GatewayCalls int64     `json:"gatewayCalls"`
	ResetsAt     time.Time `json:"resetsAt"`
}
type TenantOverview struct {
	TenantPlan
	Name       string            `json:"name"`
	Revision   int64             `json:"revision"`
	Paused     bool              `json:"paused"`
	Home       bool              `json:"home"`
	Usage      *TenantUsage      `json:"usage,omitempty"`
	Workspaces []Workspace       `json:"workspaces"`
	Storage    AssessmentStorage `json:"storage"`
}

// A workspace session never gains access to another workspace through the
// organization directory. The home owner sees totals and their own memberships.
func (s *Store) TenantOverview(ctx context.Context, ws, actor int64) (out TenantOverview, err error) {
	out.Workspaces = []Workspace{}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		var id int64
		e = tx.QueryRow(ctx, `SELECT t.id,t.name,t.revision,(t.paused OR t.suspended),t.suspended,t.plan,t.region,t.workspace_limit,t.node_limit,
    t.model_limit,t.observation_limit,t.gateway_limit FROM plume.workspaces w JOIN plume.tenants t ON t.id=w.tenant_id
    WHERE w.id=$1`, ws).Scan(&id, &out.Name, &out.Revision, &out.Paused, &out.Suspended, &out.Plan, &out.Region, &out.WorkspaceLimit,
			&out.NodeLimit, &out.ModelLimit, &out.ObservationLimit, &out.GatewayLimit)
		if e != nil {
			return storeError(e)
		}
		out.Home = id == ws
		if out.Storage, e = assessmentStorage(ctx, tx, ws); e != nil {
			return e
		}
		if !out.Home {
			return nil
		}
		u := TenantUsage{}
		e = tx.QueryRow(ctx, `SELECT
  (SELECT count(*) FROM plume.workspaces WHERE tenant_id=$1),
  (SELECT count(*) FROM plume.node_registrations n JOIN plume.workspaces w ON w.id=n.workspace_id
   WHERE w.tenant_id=$1 AND n.revoked_at IS NULL AND n.expires_at>now()),
  (SELECT count(*) FROM plume.tenant_model_leases WHERE tenant_id=$1 AND until_at>now()),
  coalesce(sum(used) FILTER(WHERE kind='observation'),0),coalesce(sum(used) FILTER(WHERE kind='gateway'),0),
  date_trunc('hour',now(),'UTC')+interval '1 hour'
  FROM plume.tenant_usage WHERE tenant_id=$1 AND hour_at=date_trunc('hour',now(),'UTC')`, id).Scan(
			&u.Workspaces, &u.Nodes, &u.Models, &u.Observations, &u.GatewayCalls, &u.ResetsAt)
		if e != nil {
			return e
		}
		out.Usage = &u
		rows, e := tx.Query(ctx, workspaceSelect+` AND w.tenant_id=$2 ORDER BY w.id`, actor, id)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v Workspace
			if e = rows.Scan(&v.ID, &v.Slug, &v.Name, &v.Role); e != nil {
				return e
			}
			out.Workspaces = append(out.Workspaces, v)
		}
		return rows.Err()
	})
	return
}

func tenantAdmin(ctx context.Context, tx pgx.Tx, ws, actor, revision int64) error {
	role, e := checkRole(ctx, tx, ws, actor, true)
	if e != nil {
		return e
	}
	if role != "owner" {
		return ErrForbidden
	}
	var rev int64
	var suspended bool
	e = tx.QueryRow(ctx, `SELECT revision,suspended FROM plume.tenants WHERE id=$1 FOR UPDATE`, ws).Scan(&rev, &suspended)
	if errors.Is(e, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if e != nil {
		return e
	}
	if suspended {
		return ErrTenantPaused
	}
	if revision != rev {
		return ErrConflict
	}
	return nil
}

func (s *Store) SetTenantAdmission(ctx context.Context, ws, actor, revision int64, name string, paused bool) error {
	name = strings.TrimSpace(name)
	if !gatewayText(name, 120) || revision < 1 {
		return ErrInvalid
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := tenantAdmin(ctx, tx, ws, actor, revision); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `UPDATE plume.tenants SET name=$2,paused=$3,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1`, ws, name, paused)
		if e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "tenant.admission_changed", "organization", map[string]any{"revision": revision + 1, "paused": paused})
	})
}

func (s *Store) CreateTenantWorkspace(ctx context.Context, ws, actor, revision int64, slug, name string) (v Workspace, err error) {
	name = strings.TrimSpace(name)
	if !tenantSlug.MatchString(slug) || !gatewayText(name, 120) || revision < 1 {
		return v, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := tenantAdmin(ctx, tx, ws, actor, revision); e != nil {
			return e
		}
		var paused, full bool
		if e := tx.QueryRow(ctx, `SELECT (paused OR suspended),(SELECT count(*) FROM plume.workspaces WHERE tenant_id=$1)>=workspace_limit
   FROM plume.tenants WHERE id=$1`, ws).Scan(&paused, &full); e != nil {
			return e
		}
		if paused {
			return ErrTenantPaused
		}
		if full {
			return ErrTenantCapacity
		}
		v = Workspace{Slug: slug, Name: name, Role: "owner"}
		if e := tx.QueryRow(ctx, `INSERT INTO plume.workspaces(tenant_id,slug,name) VALUES($1,$2,$3) RETURNING id`, ws, slug, name).Scan(&v.ID); e != nil {
			return storeError(e)
		}
		if _, e := tx.Exec(ctx, `INSERT INTO plume.memberships(workspace_id,user_id,role) VALUES($1,$2,'owner')`, v.ID, actor); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `UPDATE plume.tenants SET revision=revision+1,updated_at=clock_timestamp() WHERE id=$1`, ws); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "tenant.workspace_created", strconv.FormatInt(v.ID, 10), map[string]any{"revision": revision + 1})
	})
	return
}

// ExistingWorkspaceSlug accepts the original case and underscores on imported
// identities. Provisioning new workspaces still requires the canonical format.
func ExistingWorkspaceSlug(slug string) bool { return storedSlug.MatchString(slug) }

// TenantContract is the complete read/modify/write document for the platform
// operator. A plan change never clears a separate pause requested by the owner.
type TenantContract struct {
	ExpectedRevision int64 `json:"expectedRevision"`
	TenantPlan
}

func (s *Store) TenantContract(ctx context.Context, home string) (c TenantContract, e error) {
	if !storedSlug.MatchString(home) {
		return c, ErrInvalid
	}
	e = s.pool.QueryRow(ctx, `SELECT t.revision,t.suspended,t.plan,t.region,t.workspace_limit,t.node_limit,t.model_limit,
	t.observation_limit,t.gateway_limit FROM plume.tenants t JOIN plume.workspaces w ON w.id=t.id WHERE w.slug=$1`, home).
		Scan(&c.ExpectedRevision, &c.Suspended, &c.Plan, &c.Region, &c.WorkspaceLimit, &c.NodeLimit, &c.ModelLimit, &c.ObservationLimit, &c.GatewayLimit)
	return c, storeError(e)
}

// ConfigureTenantPlan is deliberately CLI-only. Limits of zero on the two
// event counters mean no additional tenant cap. Source and gateway limits stay.
func (s *Store) ConfigureTenantPlan(ctx context.Context, home string, revision int64, p TenantPlan) error {
	if revision < 1 || !storedSlug.MatchString(home) || !slices.Contains([]string{"standard", "enterprise", "custom"}, p.Plan) ||
		p.Region != "" && !tenantSlug.MatchString(p.Region) || p.WorkspaceLimit < 1 || p.WorkspaceLimit > 500 || p.NodeLimit < 1 || p.NodeLimit > 10000 ||
		p.ModelLimit < 1 || p.ModelLimit > 1000 || p.ObservationLimit < 0 || p.ObservationLimit > 1000000000 || p.GatewayLimit < 0 || p.GatewayLimit > 1000000000 {
		return ErrInvalid
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id int64
		e := tx.QueryRow(ctx, `UPDATE plume.tenants t SET plan=$3,region=$4,workspace_limit=$5,node_limit=$6,
   model_limit=$7,observation_limit=$8,gateway_limit=$9,suspended=$10,revision=t.revision+1,updated_at=clock_timestamp()
   FROM plume.workspaces w WHERE t.id=w.id AND w.slug=$1 AND t.revision=$2 RETURNING t.id`,
			home, revision, p.Plan, p.Region, p.WorkspaceLimit, p.NodeLimit, p.ModelLimit, p.ObservationLimit, p.GatewayLimit, p.Suspended).Scan(&id)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrConflict
		}
		if e != nil {
			return e
		}
		return identityAudit(ctx, tx, id, 0, "tenant.plan_changed", "organization", map[string]any{"revision": revision + 1, "limits": p})
	})
}

func tenantAccepting(ctx context.Context, tx pgx.Tx, ws int64) error {
	var paused bool
	if e := tx.QueryRow(ctx, `SELECT (t.paused OR t.suspended) FROM plume.tenants t JOIN plume.workspaces w ON w.tenant_id=t.id
  WHERE w.id=$1 FOR SHARE OF t`, ws).Scan(&paused); e != nil {
		return storeError(e)
	}
	if paused {
		return ErrTenantPaused
	}
	return nil
}

// Charge only after deduplication, inside the transaction that records the
// accepted work. A refused batch rolls back in full, including its counter.
func useTenantQuota(ctx context.Context, tx pgx.Tx, ws int64, kind string, n int) error {
	if n < 1 || kind != "gateway" && kind != "observation" {
		return ErrInvalid
	}
	var tenant int64
	var limit int
	var paused bool
	e := tx.QueryRow(ctx, `SELECT t.id,(t.paused OR t.suspended),CASE WHEN $2='gateway' THEN t.gateway_limit ELSE t.observation_limit END
    FROM plume.tenants t JOIN plume.workspaces w ON w.tenant_id=t.id WHERE w.id=$1 FOR SHARE OF t`, ws, kind).Scan(&tenant, &paused, &limit)
	if e != nil {
		return storeError(e)
	}
	if paused && kind == "gateway" {
		return ErrTenantPaused
	}
	if limit > 0 && n > limit {
		return ErrTenantRate
	}
	var used int64
	e = tx.QueryRow(ctx, `INSERT INTO plume.tenant_usage AS u(tenant_id,kind,hour_at,used)
   VALUES($1,$2,date_trunc('hour',statement_timestamp(),'UTC'),$3)
   ON CONFLICT(tenant_id,kind) DO UPDATE SET
    used=CASE WHEN u.hour_at<excluded.hour_at THEN excluded.used ELSE u.used+excluded.used END,
    hour_at=greatest(u.hour_at,excluded.hour_at)
   RETURNING used`, tenant, kind, n).Scan(&used)
	if e != nil {
		return e
	}
	if limit > 0 && used > int64(limit) {
		return ErrTenantRate
	}
	return nil
}

// A short database lease enforces the purchased limit across API replicas.
// The model runs without a checked-out connection. Crashes free capacity by TTL.
func (s *Store) AcquireTenantModel(ctx context.Context, ws, actor int64) (id int64, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, true); e != nil {
			return e
		}
		var tenant int64
		var limit int
		var paused bool
		e := tx.QueryRow(ctx, `SELECT t.id,t.model_limit,(t.paused OR t.suspended) FROM plume.tenants t JOIN plume.workspaces w ON w.tenant_id=t.id
    WHERE w.id=$1 FOR SHARE OF t`, ws).Scan(&tenant, &limit, &paused)
		if e != nil {
			return storeError(e)
		}
		if paused {
			return ErrTenantPaused
		}
		// Serialize only model grants for this organization. A gateway request
		// or observation sharing the tenant plan must not queue behind grants.
		if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('plume/model/'||$1::bigint,0))`, tenant); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `DELETE FROM plume.tenant_model_leases WHERE tenant_id=$1 AND until_at<=clock_timestamp()`, tenant); e != nil {
			return e
		}
		e = tx.QueryRow(ctx, `INSERT INTO plume.tenant_model_leases(tenant_id,workspace_id,until_at)
   SELECT $1,$2,clock_timestamp()+interval '15 seconds' WHERE (SELECT count(*) FROM plume.tenant_model_leases WHERE tenant_id=$1)<$3
   RETURNING id`, tenant, ws, limit).Scan(&id)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrTenantCapacity
		}
		return e
	})
	return
}

func (s *Store) ReleaseTenantModel(ctx context.Context, ws, id int64) error {
	_, e := s.pool.Exec(ctx, `DELETE FROM plume.tenant_model_leases WHERE workspace_id=$1 AND id=$2`, ws, id)
	return e
}
