package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/controltime"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type controlAgent struct {
	origin, token, path string
	client              *http.Client
	dbConfig            *pgx.ConnConfig
	journal             map[string]journalEntry
	journalSecret       []byte
	journalHead         string
	reloadJournal       bool
	initialized         bool
}

func main() {
	origin := flag.String("url", "", "platform HTTPS origin")
	local := flag.Bool("local", false, "allow fixed local Docker or loopback endpoints")
	once := flag.Bool("once", false, "claim and execute one command, then exit")
	path := flag.String("journal", "/data/control-journal.json", "private execution results and target references; back up this file and its .key together")
	flag.Parse()
	if flag.NArg() != 0 {
		fatal("unexpected arguments")
	}
	u, err := url.Parse(*origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || u.Scheme != "https" && (u.Scheme != "http" || !*local || !localHost(u.Hostname())) {
		fatal("provide a fixed HTTPS platform origin; local HTTP needs -local")
	}
	token := os.Getenv("SCARLET_OPERATIONS_TOKEN")
	if token == "" || len(token) > 1024 || strings.ContainsAny(token, " \t\r\n") {
		fatal("set SCARLET_OPERATIONS_TOKEN")
	}
	config, err := pgx.ParseConfig(os.Getenv("SCARLET_CONTROL_PG_DSN"))
	if err != nil || len(config.Fallbacks) > 0 || config.Host == "" || strings.ContainsAny(config.Host, "/\\,\r\n") {
		fatal("set a single fixed PostgreSQL connection")
	}
	secure := config.TLSConfig != nil && !config.TLSConfig.InsecureSkipVerify && config.TLSConfig.ServerName == config.Host
	if !secure && (!*local || !(config.Host == "sample-db" || net.ParseIP(config.Host).IsLoopback())) {
		fatal("PostgreSQL must use verified TLS; local sample needs -local")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	agent := controlAgent{origin: strings.TrimRight(u.String(), "/"), token: token, path: *path, dbConfig: config, client: &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, journal: map[string]journalEntry{}}
	closeJournal, err := agent.openJournal()
	if err != nil {
		fatal("cannot safely open control journal, key or lock")
	}
	defer closeJournal()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	defer transport.CloseIdleConnections()
	failures := 0
	for ctx.Err() == nil {
		if err := agent.runOne(ctx); errors.Is(err, store.ErrControlRetired) {
			fmt.Fprintln(os.Stderr, "清单已迁移至只读节点，旧权限执行器停止领取任务。可停用此进程，保留本地执行记录。")
			// Stay quiescent even under an automatic restart policy.
			if !*once {
				<-ctx.Done()
			}
			return
		} else if err != nil {
			if ctx.Err() != nil {
				return
			}
			failures = min(5, failures+1)
			if failures == 1 {
				fmt.Fprintln(os.Stderr, "control task could not complete; retained for retry")
			}
			if *once {
				os.Exit(1)
			}
		} else {
			failures = 0
		}
		if *once {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(min(30*time.Second, 2*time.Second<<max(0, failures-1))):
		}
	}
}
func fatal(message string) { fmt.Fprintln(os.Stderr, message); os.Exit(1) }
func localHost(host string) bool {
	return host == "app" || host == "localhost" || net.ParseIP(host).IsLoopback()
}

func (a *controlAgent) post(ctx context.Context, path string, input, output any) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, a.origin+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+a.token)
	response, err := a.client.Do(r)
	if err != nil {
		return errors.New("platform unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return errors.New("platform rejected command or receipt")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<10+1))
	if err != nil || len(data) > 64<<10 {
		return errors.New("invalid platform response")
	}
	if output == nil && !controltime.Accepted(response.StatusCode, data) {
		return errors.New("unconfirmed control receipt")
	}
	if output != nil && (response.StatusCode != http.StatusOK || json.Unmarshal(data, output) != nil) {
		return errors.New("invalid command envelope")
	}
	return nil
}
func controlJournalKey(command store.ControlCommand) string {
	raw, _ := json.Marshal(struct {
		ID    int64
		Spec  store.ControlSpec
		Phase string
	}{command.ID, command.Spec, command.Phase})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (a *controlAgent) runOne(ctx context.Context) error {
	if a.reloadJournal {
		if err := a.loadJournal(); err != nil {
			return err
		}
		a.reloadJournal = false
	}
	var response struct {
		Command *store.ControlCommand `json:"command"`
		Retired bool                  `json:"retired"`
	}
	sent := time.Now()
	if err := a.post(ctx, "/api/v1/operations/control/claim", struct{}{}, &response); err != nil {
		return err
	}
	if response.Retired {
		if response.Command != nil {
			return errors.New("invalid command envelope")
		}
		return store.ErrControlRetired
	}
	if response.Command == nil {
		return nil
	}
	command := *response.Command
	anchor := controltime.New(command.IssuedAt, sent, time.Now())
	if command.ID < 1 || command.Revision < 1 || command.Lease == "" || command.Phase != "apply" && command.Phase != "rollback" {
		return errors.New("invalid command envelope")
	}
	key := a.commandKey(command)
	entry, ok := a.journal[key]
	if !ok || entry.State != "completed" {
		if a.scopeConflict(command, key) {
			entry = journalEntry{State: "completed", Result: store.ControlResult{Phase: command.Phase, Code: "scope_changed", ObservedAt: anchor.Observed(time.Now())}}
		} else {
			result, err := a.executeAt(ctx, command, key, anchor)
			if err != nil {
				return err
			}
			entry = journalEntry{State: "completed", Result: result, TargetRef: a.journal[key].TargetRef, ActionRef: a.actionRef(command.ID)}
		}
		if err := a.recordCommand(command, key, entry); err != nil {
			return err
		}
	}
	// The phase/result are frozen before delivery. Lease retries never re-run a
	// completed permission change or rewrite the captured original permission.
	return a.post(ctx, "/api/v1/operations/control/receipts", store.ControlReceipt{ActionID: command.ID, Revision: command.Revision, Lease: command.Lease, Result: entry.Result}, nil)
}

const directSelectQuery = `SELECT COALESCE(bool_or(a.privilege_type='SELECT'),false),COALESCE(bool_or(a.privilege_type='SELECT' AND a.is_grantable),false)
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 CROSS JOIN LATERAL pg_catalog.aclexplode(COALESCE(c.relacl,pg_catalog.acldefault('r',c.relowner)))a
 WHERE n.nspname=$1 AND c.relname=$2 AND c.relkind IN('r','p') AND a.grantee=CASE WHEN $3::text='PUBLIC' THEN 0::oid ELSE (SELECT oid FROM pg_catalog.pg_roles WHERE rolname=$3) END`

func (a *controlAgent) execute(parent context.Context, command store.ControlCommand, key string) (store.ControlResult, error) {
	now := time.Now()
	return a.executeAt(parent, command, key, controltime.New(command.IssuedAt, now, now))
}
func (a *controlAgent) executeAt(parent context.Context, command store.ControlCommand, key string, anchor controltime.Clock) (store.ControlResult, error) {
	result := store.ControlResult{Phase: command.Phase, Code: "execution_failed", ObservedAt: anchor.Observed(time.Now())}
	spec := command.Spec
	intent, recovering := a.journal[key]
	recovering = recovering && intent.State == "intent"
	if recovering {
		result.HadSelect = intent.Result.HadSelect
	}
	if command.ID < 1 || command.Lease == "" || command.Phase != "apply" && command.Phase != "rollback" || spec.Schema == "" || spec.Table == "" || spec.Role == "" || spec.Host != a.dbConfig.Host || spec.Port != int(a.dbConfig.Port) || spec.Database != a.dbConfig.Database {
		result.Code = "configuration_mismatch"
		if recovering {
			return result, errors.New("restore the configuration for the pending intent")
		}
		return result, nil
	}
	if command.Phase == "apply" && !time.Now().Before(anchor.Deadline(command.ExpiresAt)) && !recovering {
		result.Code = "expired"
		return result, nil
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, a.dbConfig)
	if err != nil {
		result.Code = "database_unavailable"
		if recovering {
			return result, errors.New("database unavailable for pending intent")
		}
		return result, nil
	}
	defer conn.Close(context.Background())
	var journalErr error
	readyToCommit := false
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout='300ms'"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout='2s'"); err != nil {
			return err
		}
		target := pgx.Identifier{spec.Schema, spec.Table}.Sanitize()
		if _, err := tx.Exec(ctx, "LOCK TABLE ONLY "+target+" IN ACCESS SHARE MODE"); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) {
				switch pe.Code {
				case "42P01", "3F000":
					result.Code = "scope_changed"
				case "42501":
					result.Code = "permission_denied"
				}
			}
			return err
		}
		targetRef, err := a.targetIdentity(ctx, tx, spec)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				result.Code = "scope_changed"
			}
			return err
		}
		if recovering && intent.TargetRef != "" && intent.TargetRef != targetRef {
			result.Code = "scope_changed"
			return errors.New("object identity changed")
		}
		if command.Phase == "rollback" {
			apply := command
			apply.Phase = "apply"
			original, found := a.journal[a.commandKey(apply)]
			if found && original.TargetRef != "" && original.TargetRef != targetRef {
				result.Code = "scope_changed"
				return errors.New("original object replaced")
			}
			if found && original.State == "completed" && !sameOriginal(original.Result, command.Original) {
				result.Code = "scope_changed"
				return errors.New("original result mismatch")
			}
		}

		var before, grantable bool
		if err := tx.QueryRow(ctx, directSelectQuery, spec.Schema, spec.Table, spec.Role).Scan(&before, &grantable); err != nil {
			return err
		}
		if !recovering {
			result.HadSelect = &before
		}
		if command.Phase == "apply" {
			if before && !time.Now().Before(anchor.Deadline(command.ExpiresAt)) {
				result.Code = "expired"
				return errors.New("permission change expired")
			}
			if grantable || before != spec.ExpectedSelect && !(recovering && intent.State == "intent" && intent.Result.HadSelect != nil && *intent.Result.HadSelect) {
				result.Code = "scope_changed"
				return errors.New("permission scope changed")
			}
			if !recovering {
				journalErr = a.recordCommand(command, key, journalEntry{State: "intent", Result: result, TargetRef: targetRef, ActionRef: a.actionRef(command.ID)})
				if journalErr != nil {
					return journalErr
				}
			}
			if before {
				if _, err := tx.Exec(ctx, "REVOKE SELECT ON TABLE "+target+" FROM "+controlRole(spec.Role)+" RESTRICT"); err != nil {
					result.Code = "permission_denied"
					return err
				}
			}
		} else {
			if !confirmedOriginal(command.Original) {
				result.Code = "scope_changed"
				return errors.New("no confirmed original permission")
			}
			if grantable || before && !recovering {
				result.Code = "scope_changed"
				return errors.New("permission changed since revocation")
			}
			if !recovering {
				journalErr = a.recordCommand(command, key, journalEntry{State: "intent", Result: result, TargetRef: targetRef, ActionRef: a.actionRef(command.ID)})
				if journalErr != nil {
					return journalErr
				}
			}
			if !before {
				if _, err := tx.Exec(ctx, "GRANT SELECT ON TABLE "+target+" TO "+controlRole(spec.Role)); err != nil {
					result.Code = "permission_denied"
					return err
				}
			}
		}
		afterRef, err := a.targetIdentity(ctx, tx, spec)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || afterRef != targetRef {
			result.Code = "scope_changed"
			return errors.New("object identity changed")
		}
		var after, afterGrantable bool
		if err := tx.QueryRow(ctx, directSelectQuery, spec.Schema, spec.Table, spec.Role).Scan(&after, &afterGrantable); err != nil {
			return err
		}
		result.HasSelect = &after
		if command.Phase == "apply" && after || command.Phase == "rollback" && after != spec.ExpectedSelect || afterGrantable {
			return errors.New("permission postcondition failed")
		}
		readyToCommit = true
		return nil
	})
	if readyToCommit && err != nil {
		return result, errors.New("commit outcome unknown; keep intent for reconciliation")
	}
	if journalErr != nil {
		return result, journalErr
	}
	result.ObservedAt = anchor.Observed(time.Now())
	if err != nil {
		if recovering && result.Code == "execution_failed" {
			return result, errors.New("pending intent requires a confirmed database observation")
		}
		return result, nil
	}
	result.Success = true
	result.Code = "select_revoked"
	if command.Phase == "rollback" {
		result.Code = "select_restored"
	}
	return result, nil
}

// These OIDs are local transaction observations. Only their scoped keyed
// commitment is added to a new intent, never the names or the OIDs themselves.
func (a *controlAgent) targetIdentity(ctx context.Context, tx pgx.Tx, s store.ControlSpec) (string, error) {
	var id [4]int64
	err := tx.QueryRow(ctx, `SELECT d.oid::bigint,n.oid::bigint,c.oid::bigint,
	CASE WHEN $3::text='PUBLIC' THEN 0::bigint ELSE r.oid::bigint END
	FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
	JOIN pg_catalog.pg_database d ON d.datname=current_database()
	LEFT JOIN pg_catalog.pg_roles r ON r.rolname=$3
	WHERE n.nspname=$1 AND c.relname=$2 AND c.relkind IN ('r','p') AND ($3='PUBLIC' OR r.oid IS NOT NULL)`, s.Schema, s.Table, s.Role).Scan(&id[0], &id[1], &id[2], &id[3])
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(id)
	return a.tag("approved-objects", raw), nil
}
func confirmedOriginal(r *store.ControlResult) bool {
	return r != nil && r.Success && r.Phase == "apply" && r.Code == "select_revoked" && r.HadSelect != nil && *r.HadSelect && r.HasSelect != nil && !*r.HasSelect && !r.ObservedAt.IsZero()
}
func sameOriginal(a store.ControlResult, b *store.ControlResult) bool {
	return confirmedOriginal(&a) && confirmedOriginal(b) && a.ObservedAt.Equal(b.ObservedAt)
}
func controlRole(role string) string {
	if role == "PUBLIC" {
		return "PUBLIC"
	}
	return pgx.Identifier{role}.Sanitize()
}
