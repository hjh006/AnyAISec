package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	errKBUnavailable = errors.New("read-only knowledge source unavailable")
	errKBDenied      = errors.New("knowledge permission denied")
)

type knowledgeSource struct {
	db        *pgxpool.Pool
	key       []byte
	workspace string
	log       *os.File
	logStat   os.FileInfo
	proof     knowledgeProof
	mu        sync.Mutex
}

// Recheck the effective privileges in each snapshot, including after pool
// reuse. A grant to a running reader must not silently change the trust boundary.
const knowledgeRoleSQL = `SELECT NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
 AND has_schema_privilege('scarlet_kb','USAGE') AND NOT has_schema_privilege('scarlet_kb','CREATE')
 AND NOT EXISTS (
    SELECT 1 FROM pg_roles p WHERE pg_has_role(p.oid,'MEMBER') AND
      (p.rolsuper OR p.rolcreaterole OR p.rolcreatedb OR p.rolreplication OR p.rolbypassrls
       OR p.rolname IN ('pg_read_all_data','pg_write_all_data','pg_read_server_files','pg_write_server_files','pg_execute_server_program')))
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['snapshots','identities','memberships','permissions','documents']) v
   WHERE NOT has_table_privilege('scarlet_kb.'||v,'SELECT') OR has_table_privilege('scarlet_kb.'||v,'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER')
   OR has_any_column_privilege('scarlet_kb.'||v,'INSERT,UPDATE'))
 FROM pg_roles WHERE rolname=current_user`

// The customer owns these views. Group grants and explicit denies are
// evaluated in the same snapshot as the document bytes. Never fall back to
// a cached grant, a last-known good group or a caller-supplied subject.
const knowledgeQuery = `
WITH stamp AS MATERIALIZED (
 SELECT revision,LEAST(valid_until,synced_at+interval '5 minutes') AS valid_until FROM scarlet_kb.snapshots
 WHERE workspace=$1 AND complete AND synced_at<=statement_timestamp()
 AND synced_at>statement_timestamp()-interval '5 minutes' AND valid_until>statement_timestamp()
), actor AS MATERIALIZED (
 SELECT subject_id,revision,valid_until FROM scarlet_kb.identities
 WHERE workspace=$1 AND application_id=$2 AND principal_id=$3 AND enabled AND valid_until>statement_timestamp()
), entitlements AS MATERIALIZED (
 SELECT p.document_id,p.effect,LEAST(p.valid_until,m.valid_until) AS expiry
 FROM scarlet_kb.permissions p CROSS JOIN actor a
 LEFT JOIN scarlet_kb.memberships m ON m.workspace=p.workspace AND m.group_id=p.group_id
   AND m.subject_id=a.subject_id AND m.valid_until>statement_timestamp()
 WHERE p.workspace=$1 AND p.application_id=$2 AND p.document_id=ANY($4::text[]) AND p.valid_until>statement_timestamp()
 AND ((p.subject_id=a.subject_id AND p.group_id IS NULL) OR (p.group_id IS NOT NULL AND p.subject_id IS NULL AND m.subject_id IS NOT NULL))
), allowed AS (
 SELECT document_id,max(expiry) AS expiry FROM entitlements
 GROUP BY document_id HAVING bool_and(effect IS NOT DISTINCT FROM 'allow')
), permitted AS MATERIALIZED (
 SELECT d.document_id,d.version,d.acl_version,d.body,d.content_digest,a.revision AS identity_revision,s.revision AS sync_revision,
 LEAST(a.valid_until,s.valid_until,d.valid_until,p.expiry) AS expires,
 sum(octet_length(d.body)) OVER () AS total,count(*) OVER () AS n
 FROM scarlet_kb.documents d JOIN allowed p ON p.document_id=d.document_id CROSS JOIN actor a CROSS JOIN stamp s
 WHERE d.workspace=$1 AND d.enabled AND d.valid_until>statement_timestamp()
  AND d.document_id=ANY($4::text[]) AND octet_length(d.body) BETWEEN 1 AND 1048576
  AND (SELECT count(*) FROM stamp)=1 AND (SELECT count(*) FROM actor)=1
)
SELECT document_id,version,acl_version,content_digest,identity_revision,sync_revision,expires,
 CASE WHEN $5::bool THEN body ELSE '' END
FROM permitted WHERE total<=4194304 AND n=cardinality($4::text[])
ORDER BY document_id LIMIT 65`

type kbFact struct {
	ID, Version, ACL, Digest, Identity, Snapshot string
	Expires                                      time.Time
}

func (k *knowledgeSource) read(ctx context.Context, in resolveRequest, content bool) ([]kbFact, []resolvedDocument, error) {
	var facts []kbFact
	var docs []resolvedDocument
	err := pgx.BeginTxFunc(ctx, k.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var safe bool
		if err := tx.QueryRow(ctx, knowledgeRoleSQL).Scan(&safe); err != nil || !safe {
			return errKBUnavailable
		}
		rows, e := tx.Query(ctx, knowledgeQuery, in.WorkspaceSlug, in.ApplicationID, in.PrincipalID, in.DocumentIDs, content)
		if e != nil {
			return errKBUnavailable
		}
		defer rows.Close()
		seen := map[string]bool{}
		for rows.Next() {
			var f kbFact
			var text string
			if e = rows.Scan(&f.ID, &f.Version, &f.ACL, &f.Digest, &f.Identity, &f.Snapshot, &f.Expires, &text); e != nil {
				return errKBUnavailable
			}
			if seen[f.ID] || !identifier.MatchString(f.Version) || !identifier.MatchString(f.ACL) || !identifier.MatchString(f.Snapshot) ||
				!identifier.MatchString(f.Identity) || !f.Expires.After(time.Now()) {
				return errKBDenied
			}
			seen[f.ID] = true
			if content {
				sum := sha256.Sum256([]byte(text))
				if hex.EncodeToString(sum[:]) != f.Digest || !validKnowledgeText(text) {
					return errKBDenied
				}
				docs = append(docs, resolvedDocument{ID: f.ID, Version: f.Version, ACLVersion: f.ACL, Content: text, ContentDigest: f.Digest, Authorized: true, AuthorizationExpiresAt: f.Expires})
			}
			facts = append(facts, f)
		}
		if rows.Err() != nil {
			return errKBUnavailable
		}
		if len(facts) != len(in.DocumentIDs) {
			return errKBDenied
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errKBDenied) {
			return nil, nil, errKBDenied
		}
		return nil, nil, errKBUnavailable
	}
	return facts, docs, nil
}

func validKnowledgeText(s string) bool {
	return utf8.ValidString(s) && len(s) > 0 && len(s) <= maxDocumentBytes && !strings.ContainsRune(s, 0)
}

func (k *knowledgeSource) ref(domain string, value any) string {
	mac := hmac.New(sha256.New, k.key)
	mac.Write([]byte("knowledge-source/" + domain + "/v1\x00"))
	_ = json.NewEncoder(mac).Encode(value)
	return hex.EncodeToString(mac.Sum(nil))
}

type knowledgeReceipt struct {
	Sequence      uint64    `json:"sequence"`
	Previous      string    `json:"previous,omitempty"`
	Workspace     string    `json:"workspace"`
	ObservedAt    time.Time `json:"observedAt"`
	Scope         string    `json:"scope"`
	Decision      string    `json:"decision"`
	Count         int       `json:"count"`
	LatencyMicros int64     `json:"latencyMicros"`
	Revisions     []string  `json:"revisions"`
	Digest        string    `json:"digest,omitempty"`
}

func (k *knowledgeSource) record(start time.Time, in resolveRequest, outcome string, facts []kbFact) error {
	item := knowledgeReceipt{ObservedAt: time.Now().UTC(), Scope: k.ref("scope", in), Decision: outcome, Count: len(in.DocumentIDs), LatencyMicros: time.Since(start).Microseconds(), Revisions: []string{}}
	for _, f := range facts {
		item.Revisions = append(item.Revisions, k.ref("revision", []string{f.ID, f.Version, f.ACL, f.Digest, f.Identity, f.Snapshot}))
	}
	return k.appendJournal(item)
}

// A second independent snapshot checks intervening revocations, policy
// replacement and document changes before releasing the encoded response.
func (k *knowledgeSource) handle(w http.ResponseWriter, r *http.Request, in resolveRequest) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	deny := func(err error) {
		code, reason := 503, "unavailable"
		if errors.Is(err, errKBDenied) {
			code, reason = 403, "denied"
		}
		if k.record(start, in, reason, nil) != nil {
			code = 503
		}
		http.Error(w, http.StatusText(code), code)
	}
	seen := map[string]bool{}
	for _, id := range in.DocumentIDs {
		if !identifier.MatchString(id) || seen[id] {
			deny(errKBDenied)
			return
		}
		seen[id] = true
	}
	facts, docs, e := k.read(ctx, in, true)
	if e != nil {
		deny(e)
		return
	}
	until := start.Add(30 * time.Second)
	for i := range docs {
		if docs[i].AuthorizationExpiresAt.After(until) {
			docs[i].AuthorizationExpiresAt = until.UTC()
		}
		if docs[i].AuthorizationExpiresAt.Before(until) {
			until = docs[i].AuthorizationExpiresAt
		}
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(resolveResponse{Identity: in.Identity, WorkspaceSlug: in.WorkspaceSlug, Profile: aisecurity.DocumentSourceProtocolVersion, Documents: docs}) != nil || buf.Len() > maxResponseBytes {
		deny(errKBUnavailable)
		return
	}
	confirmed, _, e := k.read(ctx, in, false)
	if e != nil {
		deny(e)
		return
	}
	if !reflect.DeepEqual(facts, confirmed) || !until.After(time.Now()) {
		deny(errKBDenied)
		return
	}
	if k.record(start, in, "authorized", facts) != nil || !until.After(time.Now()) || ctx.Err() != nil {
		http.Error(w, "source unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = buf.WriteTo(w)
}

func (k *knowledgeSource) ready(ctx context.Context) bool {
	if k.log != nil && !k.journalReady() {
		return false
	}
	var available bool
	e := k.db.QueryRow(ctx, `SELECT (`+knowledgeRoleSQL+`) AND (SELECT count(*)=1 FROM scarlet_kb.snapshots WHERE workspace=$1 AND complete
      AND synced_at<=statement_timestamp() AND synced_at>statement_timestamp()-interval '5 minutes'
      AND valid_until>statement_timestamp())`, k.workspace).Scan(&available)
	return e == nil && available
}

func newKnowledgeSource(workspace, dsnPath, tokenPath, keyPath, receipts string, local bool) (*fileSource, error) {
	if !identifier.MatchString(workspace) || dsnPath == "" || tokenPath == "" || keyPath == "" || receipts == "" {
		return nil, errKBUnavailable
	}
	raw, _, e := readPrivate(dsnPath, 8192)
	if e != nil {
		return nil, errKBUnavailable
	}
	cfg, e := pgxpool.ParseConfig(strings.TrimSpace(string(raw)))
	if e != nil {
		return nil, errKBUnavailable
	}
	c := cfg.ConnConfig
	if len(c.Fallbacks) > 0 || !(local && net.ParseIP(c.Host).IsLoopback()) && (c.TLSConfig == nil || c.TLSConfig.InsecureSkipVerify || c.TLSConfig.ServerName == "") {
		return nil, errKBUnavailable
	}
	cfg.MaxConns = 8
	cfg.MinConns = 0
	c.ConnectTimeout = 2 * time.Second
	c.RuntimeParams["statement_timeout"] = "1800"
	c.RuntimeParams["search_path"] = "pg_catalog"
	c.RuntimeParams["default_transaction_read_only"] = "on"
	token, _, e := readPrivate(tokenPath, 1024)
	if e != nil {
		return nil, errKBUnavailable
	}
	bearer := strings.TrimSpace(string(token))
	if len(bearer) < 32 || len(bearer) > 512 || strings.IndexFunc(bearer, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		return nil, errKBUnavailable
	}
	encoded, _, e := readPrivate(keyPath, 256)
	if e != nil {
		return nil, errKBUnavailable
	}
	key, e := hex.DecodeString(strings.TrimSpace(string(encoded)))
	if e != nil || len(key) != 32 || strings.EqualFold(hex.EncodeToString(key), bearer) || string(key) == bearer {
		return nil, errKBUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	db, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		return nil, errKBUnavailable
	}
	k := &knowledgeSource{db: db, key: key, workspace: workspace}
	if !k.ready(ctx) {
		db.Close()
		return nil, errKBUnavailable
	}
	if e := k.openJournal(receipts, true, tokenPath, keyPath, dsnPath); e != nil {
		db.Close()
		return nil, errKBUnavailable
	}
	return &fileSource{workspace: workspace, bearerHash: sha256.Sum256([]byte("Bearer " + bearer)), slots: make(chan struct{}, 8), knowledge: k}, nil
}
