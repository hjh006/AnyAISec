package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

type DefenseSettings struct {
	Mode          string  `json:"mode"`
	Credentials   []int64 `json:"credentials"`
	Isolate       bool    `json:"isolate"`
	RepairText    bool    `json:"repairText"`
	Threshold     int     `json:"threshold"`
	WindowMinutes int     `json:"windowMinutes"`
	HoldMinutes   int     `json:"holdMinutes"`
	HourlyLimit   int     `json:"hourlyLimit"`
}
type DefensePolicy struct {
	Settings        DefenseSettings `json:"settings"`
	Revision        int64           `json:"revision"`
	GatewayRevision int64           `json:"gatewayRevision"`
	UpdatedAt       *time.Time      `json:"updatedAt,omitempty"`
	Current         bool            `json:"current"`
}

type DefenseProposal struct {
	Revision     int64           `json:"revision"`
	Settings     DefenseSettings `json:"settings"`
	Confirmation string          `json:"confirmation,omitempty"`
}

type DefensePreview struct {
	BoundDenials    int       `json:"boundDenials"`
	WouldHold       int       `json:"wouldHold"`
	EligibleCalls   int       `json:"eligibleCalls"`
	ExistingHolds   int       `json:"existingHolds"`
	GatewayRevision int64     `json:"gatewayRevision"`
	Confirmation    string    `json:"confirmation"`
	ValidUntil      time.Time `json:"validUntil"`
}
type DefenseCredential struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Application string `json:"application"`
	Repairable  bool   `json:"repairable"`
}

func (p DefenseSettings) valid() bool {
	if p.Threshold < 2 || p.Threshold > 20 || p.WindowMinutes < 1 || p.WindowMinutes > 60 || p.HoldMinutes < 1 || p.HoldMinutes > 120 || p.HourlyLimit < 1 || p.HourlyLimit > 10 {
		return false
	}
	if p.Mode == "monitor" {
		return len(p.Credentials) == 0 && !p.Isolate && !p.RepairText
	}
	if p.Mode != "simulate" && p.Mode != "protect" || (!p.Isolate && !p.RepairText) || len(p.Credentials) < 1 || len(p.Credentials) > 50 {
		return false
	}
	for i, id := range p.Credentials {
		if id <= 0 || i > 0 && id <= p.Credentials[i-1] {
			return false
		}
	}
	return true
}

func readDefensePolicy(ctx context.Context, tx pgx.Tx, ws int64) (p DefensePolicy, err error) {
	err = tx.QueryRow(ctx, `SELECT p.settings,p.revision,p.gateway_revision,p.updated_at,
   COALESCE(m.role='owner' AND g.revision=p.gateway_revision AND g.configuration->>'catalogDigest'=p.catalog_digest
     AND g.configuration->'enabled'='true'::jsonb
     AND (c.published_revision IS NULL OR c.published_revision=0 OR c.published_digest=p.catalog_digest),false)
   FROM plume.ai_defense_policies p LEFT JOIN plume.memberships m ON m.workspace_id=p.workspace_id AND m.user_id=p.actor_id
   LEFT JOIN plume.ai_gateway_settings g ON g.workspace_id=p.workspace_id
   LEFT JOIN plume.ai_security_configurations c ON c.workspace_id=p.workspace_id
   WHERE p.workspace_id=$1`, ws).Scan(&p.Settings, &p.Revision, &p.GatewayRevision, &p.UpdatedAt, &p.Current)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefensePolicy{Current: true, Settings: DefenseSettings{Mode: "monitor", Credentials: []int64{}, Threshold: 3, WindowMinutes: 5, HoldMinutes: 15, HourlyLimit: 2}}, nil
	}
	if p.Settings.Mode == "monitor" {
		p.Current = true
	}
	return
}

func defenseCredentials(ctx context.Context, tx pgx.Tx, ws int64, cfg GatewayConfig, ids []int64) ([]DefenseCredential, error) {
	out := []DefenseCredential{}
	if !cfg.Enabled {
		return out, nil
	}
	key, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return nil, err
	}
	apps := map[string]bool{}
	for _, app := range cfg.Applications {
		if !app.Enabled {
			continue
		}
		repairable := len(app.ModelIDs) > 0
		for _, id := range app.ModelIDs {
			idx := slices.IndexFunc(cfg.Providers, func(p GatewayProvider) bool { return p.Enabled && p.ModelID == id })
			if idx < 0 || cfg.Providers[idx].ResponseFormat != "openai_chat" {
				repairable = false
				break
			}
		}
		apps[app.ID] = repairable
	}
	rows, e := tx.Query(ctx, `SELECT id,application_id FROM plume.ai_gateway_credentials
 WHERE workspace_id=$1 AND enabled AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>clock_timestamp())
 AND ($2::bigint[] IS NULL OR id=ANY($2)) ORDER BY id DESC LIMIT 1001`, ws, ids)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var v DefenseCredential
		if e = rows.Scan(&v.ID, &v.Application); e != nil {
			return nil, e
		}
		var ok bool
		v.Repairable, ok = apps[v.Application]
		if ok {
			public := gatewayTaskCredentialResult(key, GatewayCredential{ID: v.ID, ApplicationID: v.Application})
			v.Name, v.Application = public.Name, public.ApplicationID
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

func defenseLock(ctx context.Context, tx pgx.Tx, ws int64) error {
	_, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('plume:defense-decision',$1))`, ws)
	return e
}

func checkDefenseProposal(ctx context.Context, tx pgx.Tx, ws, actor int64, in DefenseProposal) (cfg GatewayConfig, key string, err error) {
	if err = runtimeOwner(ctx, tx, ws, actor); err != nil {
		return
	}
	if err = defenseLock(ctx, tx, ws); err != nil {
		return
	}
	current, e := readDefensePolicy(ctx, tx, ws)
	if e != nil {
		return cfg, "", e
	}
	if current.Revision != in.Revision {
		return cfg, "", ErrConflict
	}
	if in.Settings.Mode != "monitor" {
		cfg, e = gatewayConfig(ctx, tx, ws, " FOR SHARE")
		if e != nil {
			return cfg, "", e
		}
		if !cfg.Enabled || cfg.Revision < 1 || !gatewayHash.MatchString(cfg.CatalogDigest) {
			return cfg, "", ErrConflict
		}
		var stale bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.ai_security_configurations WHERE workspace_id=$1 AND published_revision>0 AND published_digest<>$2)`, ws, cfg.CatalogDigest).Scan(&stale); e != nil {
			return cfg, "", e
		}
		if stale {
			return cfg, "", ErrConflict
		}
		list, e := defenseCredentials(ctx, tx, ws, cfg, in.Settings.Credentials)
		if e != nil {
			return cfg, "", e
		}
		if len(list) != len(in.Settings.Credentials) {
			return cfg, "", ErrForbidden
		}
		for _, v := range list {
			if in.Settings.RepairText && !v.Repairable {
				return cfg, "", ErrInvalid
			}
		}
	}
	key = gatewayDigest([]any{ws, actor, in.Revision, in.Settings, cfg.Revision, cfg.CatalogDigest})
	return
}

// Historical impact is a count of distinct credentials reaching the rolling
// threshold, before the hourly limit. It never claims to predict text matches.
func (s *Store) PreviewDefense(ctx context.Context, ws, actor int64, in DefenseProposal) (out DefensePreview, err error) {
	if in.Revision < 0 || in.Confirmation != "" || !in.Settings.valid() {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if in.Settings.Credentials == nil {
			in.Settings.Credentials = []int64{}
		}
		cfg, key, e := checkDefenseProposal(ctx, tx, ws, actor, in)
		if e != nil {
			return e
		}
		out.GatewayRevision = cfg.Revision
		p := in.Settings
		e = tx.QueryRow(ctx, `WITH prior AS (
   SELECT credential_id,count(*) OVER (PARTITION BY credential_id ORDER BY observed_at
    RANGE BETWEEN make_interval(mins=>$4) PRECEDING AND CURRENT ROW) AS events
    FROM plume.ai_defense_evidence WHERE workspace_id=$1 AND origin='gateway' AND outcome='blocked'
     AND gateway_revision=$2 AND credential_id=ANY($3::bigint[]) AND observed_at>statement_timestamp()-interval '24 hours'
     AND observed_at<=statement_timestamp() AND received_at-observed_at BETWEEN interval '-15 seconds' AND interval '2 minutes')
   SELECT count(*),count(DISTINCT credential_id) FILTER (WHERE events>=$5),
    (SELECT count(*) FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND credential_id=ANY($3)
     AND created_at>statement_timestamp()-interval '24 hours' AND authorized->>'kind'='model'),
    (SELECT count(*) FROM plume.ai_defense_holds WHERE workspace_id=$1 AND released_at IS NULL AND until_at>clock_timestamp())
   FROM prior`, ws, cfg.Revision, p.Credentials, p.WindowMinutes, p.Threshold).Scan(&out.BoundDenials, &out.WouldHold, &out.EligibleCalls, &out.ExistingHolds)
		if e != nil {
			return e
		}
		if !p.Isolate {
			out.WouldHold = 0
		}
		if !p.RepairText {
			out.EligibleCalls = 0
		}
		var code [32]byte
		if _, e = rand.Read(code[:]); e != nil {
			return e
		}
		out.Confirmation = hex.EncodeToString(code[:])
		return tx.QueryRow(ctx, `INSERT INTO plume.ai_defense_previews(workspace_id,actor_id,request_digest,challenge_digest,valid_until)
   VALUES($1,$2,$3,$4,clock_timestamp()+interval '5 minutes') ON CONFLICT(workspace_id,actor_id)
   DO UPDATE SET request_digest=excluded.request_digest,challenge_digest=excluded.challenge_digest,valid_until=excluded.valid_until
   RETURNING valid_until`, ws, actor, key, gatewayDigest(out.Confirmation)).Scan(&out.ValidUntil)
	})
	return out, storeError(err)
}

func (s *Store) SaveDefense(ctx context.Context, ws, actor int64, in DefenseProposal) (out DefensePolicy, err error) {
	if in.Revision < 0 || !gatewayHash.MatchString(in.Confirmation) || !in.Settings.valid() {
		return out, ErrInvalid
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if in.Settings.Credentials == nil {
			in.Settings.Credentials = []int64{}
		}
		cfg, key, e := checkDefenseProposal(ctx, tx, ws, actor, in)
		if e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `DELETE FROM plume.ai_defense_previews WHERE workspace_id=$1 AND actor_id=$2 AND request_digest=$3 AND challenge_digest=$4 AND valid_until>clock_timestamp()`, ws, actor, key, gatewayDigest(in.Confirmation))
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		_, e = tx.Exec(ctx, `INSERT INTO plume.ai_defense_policies(workspace_id,revision,actor_id,gateway_revision,catalog_digest,settings)
   VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(workspace_id) DO UPDATE SET revision=excluded.revision,actor_id=excluded.actor_id,
   gateway_revision=excluded.gateway_revision,catalog_digest=excluded.catalog_digest,settings=excluded.settings,updated_at=clock_timestamp()`,
			ws, in.Revision+1, actor, cfg.Revision, cfg.CatalogDigest, in.Settings)
		if e != nil {
			return e
		}
		if out, e = readDefensePolicy(ctx, tx, ws); e != nil {
			return e
		}
		if !out.Current {
			return ErrConflict
		}
		if _, e = tx.Exec(ctx, `INSERT INTO plume.ai_defense_policy_history(workspace_id,revision,gateway_revision,published_at,settings)
		 SELECT workspace_id,revision,gateway_revision,updated_at,settings-'credentials' FROM plume.ai_defense_policies WHERE workspace_id=$1`, ws); e != nil {
			return e
		}
		if e = defenseAction(ctx, tx, ws, 0, 0, actor, out.Revision, "policy_"+out.Settings.Mode, nil); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "defense.policy_changed", "defense", out)
	})
	return out, storeError(err)
}
