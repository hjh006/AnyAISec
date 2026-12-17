package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/jackc/pgx/v5"
)

type DiscoverySourceInput struct {
	Schedule        *DiscoverySchedule `json:"schedule,omitempty"`
	Source          string             `json:"source"`
	Provider        string             `json:"provider"`
	System          string             `json:"system"`
	Database        string             `json:"database"`
	Scopes          []string           `json:"scopes"`
	Service         string             `json:"service"`
	IntervalMinutes int                `json:"intervalMinutes"`
	Enabled         bool               `json:"enabled"`
	Revision        int64              `json:"revision"`
}
type DiscoverySource struct {
	WorkerRecovery
	Health              DiscoveryHealth `json:"automation"`
	FileOffset          int             `json:"-"`
	ConsecutiveFailures int             `json:"consecutiveFailures"`
	LastContactAt       *time.Time      `json:"lastContactAt,omitempty"`
	LastSuccessAt       *time.Time      `json:"lastSuccessAt,omitempty"`
	RulesPending        bool            `json:"rulesPending"`
	LeaseTrigger        string          `json:"-"`
	OwnerActive         bool            `json:"ownerActive"`
	DiscoverySourceInput
	ID        int64         `json:"id"`
	NextRunAt time.Time     `json:"nextRunAt"`
	Queued    bool          `json:"queued"`
	Running   bool          `json:"running"`
	LatestRun *DiscoveryRun `json:"latestRun,omitempty"`
}
type DiscoveryChanges struct {
	PartialFiles    int  `json:"partialFiles"`
	UnknownFiles    int  `json:"unknownFiles"`
	CoverageLimited bool `json:"coverageLimited"`
	Added           int  `json:"added"`
	Updated         int  `json:"updated"`
	Unchanged       int  `json:"unchanged"`
	NotObserved     int  `json:"notObserved"`
}

type DiscoveryRun struct {
	FileCycleID *int64                      `json:"fileCycleId,omitempty"`
	Trigger     string                      `json:"trigger"`
	Changes     *DiscoveryChanges           `json:"changes,omitempty"`
	ID          int64                       `json:"id"`
	SourceID    int64                       `json:"sourceId"`
	Revision    int64                       `json:"revision"`
	RunRef      string                      `json:"runRef"`
	Mode        string                      `json:"mode"`
	Status      string                      `json:"status"`
	ErrorCode   string                      `json:"errorCode"`
	ObservedAt  time.Time                   `json:"observedAt"`
	CreatedAt   time.Time                   `json:"createdAt"`
	Coverage    collector.DiscoveryCoverage `json:"coverage"`
}
type DiscoveryClaim struct {
	FileOffset int                       `json:"fileOffset,omitempty"`
	FileScan   string                    `json:"fileScan,omitempty"`
	Trigger    string                    `json:"trigger"`
	SourceID   int64                     `json:"sourceId"`
	Source     string                    `json:"source"`
	Revision   int64                     `json:"revision"`
	RunRef     string                    `json:"runRef"`
	Mode       string                    `json:"mode"`
	Config     collector.DiscoveryConfig `json:"config"`
}

// In-process adapters can use the compiled-in detector definitions. A
// customer node only receives the versioned references, even if a caller
// serializes a claim directly instead of using the HTTP route.
func (claim DiscoveryClaim) MarshalJSON() ([]byte, error) {
	type wire DiscoveryClaim
	claim.Config.Rules = catalogRuleReferences(claim.Config.Rules)
	return json.Marshal(wire(claim))
}

type DiscoverySubmission struct {
	SourceID   int64                     `json:"sourceId"`
	Revision   int64                     `json:"revision"`
	RunRef     string                    `json:"runRef"`
	Status     string                    `json:"status"`
	ErrorCode  string                    `json:"errorCode"`
	ObservedAt time.Time                 `json:"observedAt"`
	Result     collector.DiscoveryResult `json:"result"`
}

func discoveryDigest(value any) string {
	b, _ := json.Marshal(value)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func validDiscoverySource(i DiscoverySourceInput) bool {
	if !validAutomationAssetSource(i.Source) || !validCheckText(i.Database, 128) || i.IntervalMinutes < 1 || i.IntervalMinutes > 1440 || len(i.Scopes) > 100 {
		return false
	}
	if dataformat.SensitiveLabel(i.Database) || !collector.ValidRegisteredScopes(collector.DiscoveryConfig{Provider: i.Provider, System: i.System, Database: i.Database, Scopes: i.Scopes, Service: i.Service}) {
		return false
	}
	for _, s := range i.Scopes {
		if !validCheckText(s, 128) || dataformat.SensitiveLabel(s) {
			return false
		}
	}
	switch i.Provider {
	case "local_files":
		if i.System != "local_files" || !collector.ValidFileScopes(i.Scopes) {
			return false
		}
	case "postgresql":
		if i.System != "postgresql" || len(i.Scopes) == 0 {
			return false
		}
	case "mysql", "mariadb":
		if i.System != "mysql" && i.System != "mariadb" && !(i.Provider == "mysql" && i.System == "tidb") {
			return false
		}
	case "mongodb":
		if i.System != "mongodb" {
			return false
		}
	case "openmetadata":
		if !validCheckText(i.Service, 256) || dataformat.SensitiveLabel(i.Service) || collector.OpenMetadataSystem(i.System) == "" {
			return false
		}
	default:
		return false
	}
	return true
}
func (s *Store) SaveDiscoverySource(ctx context.Context, workspaceID, actorID, id int64, i DiscoverySourceInput, tokenHash string) (DiscoverySource, error) {
	if i.System == "" && i.Provider != "openmetadata" && id == 0 {
		i.System = i.Provider
	}
	if i.Provider == "openmetadata" {
		i.System = collector.OpenMetadataSystem(i.System)
	} else {
		i.Service = ""
	}
	if i.Scopes == nil {
		i.Scopes = []string{}
	}
	if !validDiscoverySource(i) || id == 0 && !digestPattern.MatchString(tokenHash) {
		return DiscoverySource{}, ErrInvalid
	}
	var result DiscoverySource
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, workspaceID, actorID, true)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		// Older clients update the basic fields only. Keep the customer's
		// scheduling restrictions across such edits.
		if i.Schedule == nil && id != 0 {
			e = tx.QueryRow(ctx, `SELECT schedule FROM plume.discovery_sources WHERE workspace_id=$1 AND id=$2 AND revision=$3 FOR UPDATE`, workspaceID, id, i.Revision).Scan(&i.Schedule)
			if errors.Is(e, pgx.ErrNoRows) {
				return ErrConflict
			}
			if e != nil {
				return e
			}
		}
		schedule := DiscoverySchedule{}
		if i.Schedule != nil {
			schedule = *i.Schedule
		}
		calendar, e := schedule.normalize()
		if e != nil {
			return e
		}
		// ClaimDiscovery compares against the database clock. Use it here
		// too so a small host clock skew cannot defer an immediately due job.
		var now time.Time
		if e = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); e != nil {
			return e
		}
		next := calendar.next(now)
		scope, _ := json.Marshal(i.Scopes)
		if id == 0 {
			e = tx.QueryRow(ctx, `INSERT INTO plume.discovery_sources(workspace_id,source,provider,system,database_name,scopes,service,interval_minutes,enabled,token_hash,created_by,schedule,next_run_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`, workspaceID, i.Source, i.Provider, i.System, i.Database, scope, i.Service, i.IntervalMinutes, i.Enabled, tokenHash, actorID, schedule, next).Scan(&id)
		} else {
			tag, err := tx.Exec(ctx, `UPDATE plume.discovery_sources SET source=$4,provider=$5,system=$6,database_name=$7,scopes=$8,service=$9,interval_minutes=$10,enabled=$11,next_run_at=$12,schedule=$13,`+discoveryReset+` WHERE workspace_id=$1 AND id=$2 AND revision=$3 AND provider=$5`, workspaceID, id, i.Revision, i.Source, i.Provider, i.System, i.Database, scope, i.Service, i.IntervalMinutes, i.Enabled, next, schedule)
			e = err
			if e == nil && tag.RowsAffected() == 0 {
				e = ErrConflict
			}
		}
		if e != nil {
			return storeError(e)
		}
		result, e = readDiscoverySource(ctx, tx, workspaceID, id)
		if e != nil {
			return e
		}
		if i.Revision > 0 {
			if e = queueAssessmentRefresh(ctx, tx, workspaceID, id, nil); e != nil {
				return e
			}
		}
		if e = captureDataFlowSnapshot(ctx, tx, workspaceID, actorID, "discovery_config"); e != nil {
			return e
		}
		return auditDiscoverySettings(ctx, tx, workspaceID, actorID, DiscoveryTarget{id, result.Revision}, i.Enabled, i.IntervalMinutes, schedule)
	})
	return result, storeError(err)
}

const discoverySourceSelect = `SELECT id,source,provider,system,database_name,scopes,service,interval_minutes,enabled,revision,next_run_at,requested_mode IS NOT NULL AND lease_id IS NULL,COALESCE(lease_until>now(),false),latest_run_id,
    worker_failures,worker_retry_at,schedule,consecutive_failures,last_contact_at,rules_pending,lease_trigger,file_offset,
    EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=ds.workspace_id AND m.user_id=ds.created_by AND m.role='owner'),
    (SELECT r.observed_at FROM plume.discovery_runs r WHERE r.workspace_id=ds.workspace_id AND r.source_id=ds.id AND r.source_revision=ds.revision AND r.mode='collect' AND r.status='success' ORDER BY r.id DESC LIMIT 1)
    FROM plume.discovery_sources ds WHERE workspace_id=$1`

func scanDiscoverySource(row pgx.Row) (DiscoverySource, *int64, error) {
	var s DiscoverySource
	var run *int64
	var scope []byte
	e := row.Scan(&s.ID, &s.Source, &s.Provider, &s.System, &s.Database, &scope, &s.Service, &s.IntervalMinutes, &s.Enabled, &s.Revision, &s.NextRunAt, &s.Queued, &s.Running, &run, &s.WorkerFailures, &s.WorkerRetryAt, &s.Schedule, &s.ConsecutiveFailures, &s.LastContactAt, &s.RulesPending, &s.LeaseTrigger, &s.FileOffset, &s.OwnerActive, &s.LastSuccessAt)
	if e == nil {
		if s.Schedule == nil {
			return s, run, ErrInvalid
		}
		calendar, err := s.Schedule.normalize()
		if err != nil {
			return s, run, err
		}
		s.NextRunAt = calendar.next(s.NextRunAt)
	}
	if e == nil {
		e = json.Unmarshal(scope, &s.Scopes)
		if s.Provider != "openmetadata" {
			s.Service = ""
		}
		if s.Scopes == nil {
			s.Scopes = []string{}
		}
	}
	return s, run, e
}
func readDiscoverySource(ctx context.Context, tx pgx.Tx, workspaceID, id int64) (DiscoverySource, error) {
	s, run, e := scanDiscoverySource(tx.QueryRow(ctx, discoverySourceSelect+` AND id=$2`, workspaceID, id))
	if e == nil && run != nil {
		r, re := readDiscoveryRun(ctx, tx, workspaceID, id, *run)
		if re != nil {
			return s, re
		}
		s.LatestRun = &r
	}
	if e == nil {
		s.Health = s.health(time.Now().UTC())
	}
	return s, storeError(e)
}

const discoveryRunSelect = `SELECT id,source_id,source_revision,run_ref,mode,status,error_code,observed_at,created_at,coverage,trigger_kind,changes,file_cycle_id FROM plume.discovery_runs WHERE workspace_id=$1`

func scanDiscoveryRun(row pgx.Row) (DiscoveryRun, error) {
	var r DiscoveryRun
	var raw []byte
	if err := row.Scan(&r.ID, &r.SourceID, &r.Revision, &r.RunRef, &r.Mode, &r.Status, &r.ErrorCode, &r.ObservedAt, &r.CreatedAt, &raw, &r.Trigger, &r.Changes, &r.FileCycleID); err != nil {
		return r, storeError(err)
	}
	if !securityHex(r.RunRef, 32) {
		r.RunRef = ""
	}
	r.Mode = resultEnum(r.Mode, "collect", "test")
	r.ErrorCode = resultEnum(r.ErrorCode, "collection_failed", "collection_timeout", "rules_unavailable", "configuration_required", "scope_denied", "upstream_stale", "result_limit", "rules_changed")
	if json.Unmarshal(raw, &r.Coverage) != nil {
		// Preserve the run and its status if a legacy coverage format is unknown.
		r.Coverage = collector.DiscoveryCoverage{Metadata: "unknown", Content: "unknown", Permissions: "unknown", Lineage: "unknown", Warnings: []string{"source_reported_limits"}}
	}
	r.Coverage = collector.ProjectDiscoveryCoverage(r.Coverage)
	return r, nil
}

func readDiscoveryRun(ctx context.Context, tx pgx.Tx, workspaceID, sourceID, id int64) (DiscoveryRun, error) {
	return scanDiscoveryRun(tx.QueryRow(ctx, discoveryRunSelect+` AND source_id=$2 AND id=$3`, workspaceID, sourceID, id))
}

func (s *Store) ListDiscoverySources(ctx context.Context, workspaceID int64) ([]DiscoverySource, error) {
	all, err := s.DiscoverySourcePage(ctx, workspaceID, 0, 100)
	return all, err
}

func (s *Store) DiscoverySourcePage(ctx context.Context, workspaceID, after int64, limit int) ([]DiscoverySource, error) {
	if after < 0 || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	result := []DiscoverySource{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, discoverySourceSelect+` AND id>$2 ORDER BY id LIMIT $3`, workspaceID, after, limit)
		if err != nil {
			return err
		}
		type latest struct {
			index int
			id    int64
		}
		expected := map[int64]latest{}
		var ids []int64
		for rows.Next() {
			source, runID, err := scanDiscoverySource(rows)
			if err != nil {
				rows.Close()
				return err
			}
			if runID != nil {
				expected[source.ID] = latest{index: len(result), id: *runID}
				ids = append(ids, *runID)
			}
			result = append(result, source)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		rows, err = tx.Query(ctx, discoveryRunSelect+` AND id=ANY($2::bigint[])`, workspaceID, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			run, err := scanDiscoveryRun(rows)
			if err != nil {
				return err
			}
			if ref, ok := expected[run.SourceID]; ok && ref.id == run.ID {
				result[ref.index].LatestRun = &run
			}
		}
		return rows.Err()
	})
	if err == nil {
		now := time.Now().UTC()
		for i := range result {
			result[i].Health = result[i].health(now)
		}
	}
	return result, err
}
func (s *Store) QueueDiscoverySource(ctx context.Context, workspaceID, actorID, id, revision int64, mode string) error {
	if mode != "collect" && mode != "test" {
		return ErrInvalid
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, workspaceID, actorID, true)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.discovery_sources SET requested_mode=$5 WHERE workspace_id=$1 AND id=$2 AND revision=$3 AND enabled AND lease_id IS NULL AND (requested_mode IS NULL OR requested_mode=$5) AND created_by IN(SELECT user_id FROM plume.memberships WHERE workspace_id=$1 AND role='owner') AND $4>0`, workspaceID, id, revision, actorID, mode)
		if e == nil && tag.RowsAffected() == 0 {
			return ErrConflict
		}
		return e
	})
}
func (s *Store) ClaimDiscovery(ctx context.Context, tokenHash, runRef string) (*DiscoveryClaim, error) {
	var result *DiscoveryClaim
	if !digestPattern.MatchString(tokenHash) || !securityHex(runRef, 32) {
		return nil, ErrInvalid
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var ws, id int64
		var ready, heartbeat bool
		var now time.Time
		// The normal idle poll is a single indexed read without loading a
		// catalog, rule set or receipt. Only write a heartbeat once a minute.
		e := tx.QueryRow(ctx, `SELECT workspace_id,id,statement_timestamp(),
            lease_id IS NULL AND (requested_mode IS NOT NULL OR next_run_at<=statement_timestamp()),
            last_contact_at IS NULL OR last_contact_at<=statement_timestamp()-interval '1 minute'
            FROM plume.discovery_sources ds WHERE token_hash=$1 AND enabled AND
            EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=ds.workspace_id AND m.user_id=ds.created_by AND m.role='owner')`, tokenHash).Scan(&ws, &id, &now, &ready, &heartbeat)
		if e != nil {
			return storeError(e)
		}
		if !ready {
			if heartbeat {
				_, e = tx.Exec(ctx, `UPDATE plume.discovery_sources SET last_contact_at=$3
                    WHERE id=$1 AND token_hash=$2 AND enabled AND (last_contact_at IS NULL OR last_contact_at<=$3::timestamptz-interval '1 minute')`, id, tokenHash, now)
			}
			return e
		}
		if e = tenantAccepting(ctx, tx, ws); errors.Is(e, ErrTenantPaused) {
			return nil
		} else if e != nil {
			return e
		}
		var requested *string
		e = tx.QueryRow(ctx, `SELECT requested_mode,clock_timestamp() FROM plume.discovery_sources
            WHERE workspace_id=$1 AND id=$2 AND token_hash=$3 AND enabled AND lease_id IS NULL
            AND (requested_mode IS NOT NULL OR next_run_at<=clock_timestamp()) FOR UPDATE`, ws, id, tokenHash).Scan(&requested, &now)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		source, _, e := scanDiscoverySource(tx.QueryRow(ctx, discoverySourceSelect+` AND id=$2`, ws, id))
		if e != nil {
			return e
		}
		if !source.OwnerActive {
			return ErrForbidden
		}
		calendar, e := source.Schedule.normalize()
		if e != nil {
			return e
		}
		if next := calendar.next(now); next.After(now) {
			_, e = tx.Exec(ctx, `UPDATE plume.discovery_sources SET last_contact_at=$2,
                next_run_at=greatest($3,next_run_at) WHERE id=$1 AND (next_run_at<$3 OR last_contact_at IS NULL OR last_contact_at<=$2::timestamptz-interval '1 minute')`, id, now, next)
			return e
		}
		mode, trigger := "collect", "scheduled"
		switch {
		case requested != nil:
			mode, trigger = *requested, "manual"
		case source.RulesPending:
			trigger = "rules_changed"
		case source.ConsecutiveFailures > 0 && source.Schedule.Retry == "automatic":
			trigger = "retry"
		}
		claim := &DiscoveryClaim{SourceID: id, Source: source.Source, Revision: source.Revision, RunRef: runRef, Mode: mode, Trigger: trigger,
			Config: collector.DiscoveryConfig{Provider: source.Provider, System: source.System, Database: source.Database, Scopes: source.Scopes, Service: source.Service}}
		if source.Provider == "local_files" {
			claim.FileScan = source.Schedule.FileScan
			if mode == "collect" {
				claim.FileOffset = source.FileOffset
			}
		}
		claim.Config.Rules, e = readPublishedDiscoveryRules(ctx, tx, ws)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `UPDATE plume.discovery_sources SET lease_id=$2,lease_until=clock_timestamp()+interval '2 minutes',
            lease_revision=revision,lease_rules=$4,requested_mode=$3,lease_trigger=$5,last_contact_at=clock_timestamp() WHERE id=$1`, id, runRef, mode, catalogRuleReferences(claim.Config.Rules), trigger)
		if e == nil {
			result = claim
		}
		return e
	})
	if err != nil {
		return nil, storeError(err)
	}
	return result, nil
}

func (s *Store) ListDiscoveryRuns(ctx context.Context, workspaceID, sourceID int64) ([]DiscoveryRun, error) {
	rows, err := s.pool.Query(ctx, discoveryRunSelect+` AND source_id=$2 ORDER BY id DESC LIMIT 30`, workspaceID, sourceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DiscoveryRun, error) { return scanDiscoveryRun(row) })
}
func (s *Store) SubmitDiscovery(ctx context.Context, tokenHash string, input DiscoverySubmission) (DiscoveryRun, error) {
	var result DiscoveryRun
	if input.Status != "success" && input.Status != "error" || !securityHex(input.RunRef, 32) || input.ObservedAt.Before(time.Now().Add(-5*time.Minute)) || input.ObservedAt.After(time.Now().Add(time.Minute)) {
		return result, ErrInvalid
	}
	if !digestPattern.MatchString(tokenHash) || input.Status == "success" && input.ErrorCode != "" || input.Status == "error" && (!discoveryAgentFailure(input.ErrorCode) || !reflect.DeepEqual(input.Result, collector.DiscoveryResult{})) {
		return result, ErrInvalid
	}
	obsolete := false
	e := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var ws, id, revision, actorID int64
		var mode string
		var runRef *string
		var until *time.Time
		e := tx.QueryRow(ctx, `SELECT workspace_id,id,revision,COALESCE(requested_mode,'collect'),lease_id,lease_until,created_by FROM plume.discovery_sources WHERE token_hash=$1 AND id=$2 AND enabled AND EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=discovery_sources.workspace_id AND m.user_id=created_by AND m.role='owner') FOR UPDATE`, tokenHash, input.SourceID).Scan(&ws, &id, &revision, &mode, &runRef, &until, &actorID)
		if e != nil {
			return storeError(e)
		}
		var previous int64
		var previousDigest string
		e = tx.QueryRow(ctx, `SELECT id,payload_digest FROM plume.discovery_runs WHERE source_id=$1 AND run_ref=$2`, id, input.RunRef).Scan(&previous, &previousDigest)
		if e == nil {
			if previousDigest != discoveryDigest(input) {
				return ErrConflict
			}
			result, e = readDiscoveryRun(ctx, tx, ws, id, previous)
			return e
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if revision != input.Revision || runRef == nil || *runRef != input.RunRef || until == nil || until.Before(time.Now()) {
			return ErrConflict
		}
		source, e := readDiscoverySource(ctx, tx, ws, id)
		if e != nil {
			return e
		}
		rules, e := readPublishedDiscoveryRules(ctx, tx, ws)
		if e != nil {
			return e
		}
		var leaseRules []collector.DiscoveryRule
		if e = tx.QueryRow(ctx, `SELECT lease_rules FROM plume.discovery_sources WHERE id=$1`, id).Scan(&leaseRules); e != nil {
			return e
		}
		// Older leases may still include built-in display names and patterns.
		// The agent resolves parameters locally from the exact rule version.
		if input.Status == "success" && discoveryDigest(catalogRuleReferences(leaseRules)) != discoveryDigest(catalogRuleReferences(rules)) {
			// A rule publication raced a local scan. Acknowledge no findings
			// under the superseded strategy and release the lease immediately.
			obsolete = true
			input.Status, input.ErrorCode, input.Result = "error", "rules_changed", collector.DiscoveryResult{}
		}
		cfg := collector.DiscoveryConfig{Provider: source.Provider, System: source.System, Database: source.Database, Scopes: source.Scopes, Service: source.Service, Rules: rules}
		if input.Status == "success" {
			if collector.ValidateProjectedDiscovery(cfg, input.Result) != nil {
				return ErrInvalid
			}
			allowed := map[string]collector.DiscoveryRule{}
			for _, r := range rules {
				allowed[r.Key] = r
			}
			for _, table := range input.Result.Tables {
				for _, field := range table.Fields {
					for _, h := range field.Hits {
						r, ok := allowed[h.RuleKey]
						if !ok && (h.RuleKey == "builtin.national_id" && h.Category == "national_id" || h.RuleKey == "builtin.financial_account" && h.Category == "financial_account") && h.RuleVersion == 1 && h.Method == "source_aggregate" {
							continue
						}
						if !ok || r.Version != h.RuleVersion || r.Category != h.Category {
							return ErrConflict
						}
					}
				}
			}
		}
		result, e = finishDiscovery(ctx, tx, ws, actorID, source, mode, input)
		return e
	})
	if e == nil && obsolete {
		return DiscoveryRun{}, ErrConflict
	}
	return result, storeError(e)
}

// RotateDiscoveryToken invalidates the previous credential and any in-flight lease.
func (s *Store) RotateDiscoveryToken(ctx context.Context, ws, actor, id, revision int64, digest string) error {
	if !digestPattern.MatchString(digest) {
		return ErrInvalid
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		var plan DiscoverySchedule
		var now time.Time
		e = tx.QueryRow(ctx, `SELECT schedule,clock_timestamp() FROM plume.discovery_sources WHERE workspace_id=$1 AND id=$2 AND revision=$3 FOR UPDATE`, ws, id, revision).Scan(&plan, &now)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrConflict
		}
		if e != nil {
			return e
		}
		calendar, e := plan.normalize()
		if e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.discovery_sources SET token_hash=$4,revision=revision+1,lease_id=NULL,lease_until=NULL,lease_revision=NULL,requested_mode=NULL,next_run_at=$5,worker_retry_at=NULL,worker_failures=0,file_offset=0,consecutive_failures=0,last_contact_at=NULL,rules_pending=false,lease_rules='[]' WHERE workspace_id=$1 AND id=$2 AND revision=$3`, ws, id, revision, digest, calendar.next(now))
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		if e = queueAssessmentRefresh(ctx, tx, ws, id, nil); e != nil {
			return e
		}
		return captureDataFlowSnapshot(ctx, tx, ws, actor, "discovery_token")
	})
}
