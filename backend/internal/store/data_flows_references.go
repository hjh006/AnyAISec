package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

type flowResultKey []byte

func loadFlowResultKey(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, ws int64) (flowResultKey, error) {
	var key []byte
	err := tx.QueryRow(ctx, `SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1`, ws).Scan(&key)
	return key, err
}
func (k flowResultKey) mac(purpose, domain string, value []byte) []byte {
	mac := hmac.New(sha256.New, k)
	mac.Write([]byte("scarlet.flow.v1\x00" + purpose + "\x00" + domain + "\x00"))
	mac.Write(value)
	return mac.Sum(nil)
}

// The verifier lets a filter round-trip without trusting user-supplied text
// just because it looks like a previously issued reference.
func (k flowResultKey) ref(domain, value string) string {
	if value == "" {
		return ""
	}
	id := k.mac("id", domain, []byte(value))[:16]
	tag := k.mac("tag", domain, id)[:12]
	raw := make([]byte, 0, 28)
	raw = append(raw, id...)
	raw = append(raw, tag...)
	return "~" + base64.RawURLEncoding.EncodeToString(raw)
}
func (k flowResultKey) valid(domain, v string) bool {
	if len(v) != 39 || v[0] != '~' {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(v[1:])
	return err == nil && len(raw) == 28 && hmac.Equal(raw[16:], k.mac("tag", domain, raw[:16])[:12])
}
func (k flowResultKey) service(v string) string { return k.ref("service", v) }
func (k flowResultKey) category(v string) string {
	switch v {
	case "", "email", "phone", "national_id", "financial_account", "credential", "personal_name", "address", "ip_address", "personal_information", "business", "personal", "sensitive_personal", "unknown", "none":
		return v
	}
	return k.ref("category", v)
}
func numericFlowID(v string) bool {
	n, err := strconv.ParseInt(v, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == v
}
func flowKind(v string) string {
	if slices.Contains([]string{"application", "api", "database_type", "table", "subject"}, v) {
		return v
	}
	return "unknown"
}
func (k flowResultKey) nodeID(id, kind string) string {
	if kind == "table" && strings.HasPrefix(id, "table:") && numericFlowID(strings.TrimPrefix(id, "table:")) {
		return id
	}
	kind = flowKind(kind)
	return kind + ":" + k.ref("node/"+kind, id)
}
func (k flowResultKey) focus(v string, issued bool) string {
	if v == "" {
		return ""
	}
	if kind, body, ok := strings.Cut(v, ":"); ok && flowKind(kind) == kind {
		if issued && k.valid("node/"+kind, body) {
			return v
		}
		return k.nodeID(v, kind)
	}
	if issued && k.valid("focus", v) {
		return v
	}
	return k.ref("focus", v)
}
func (k flowResultKey) scope(f DataFlowFilter, issued bool) DataFlowFilter {
	if !issued || !k.valid("service", f.Service) {
		f.Service = k.service(f.Service)
	}
	if !issued || !k.valid("category", f.Category) {
		f.Category = k.category(f.Category)
	}
	f.Focus = k.focus(f.Focus, issued)
	if !securityHex(f.SubjectRef, 64) {
		f.SubjectRef = ""
	}
	if !securityHex(f.TraceRef, 32) {
		f.TraceRef = ""
	}
	return f
}

// Only values already registered in this workspace may become SQL filters.
// An unmatched, private user input is never bound to an SQL statement.
func (k flowResultKey) queryFilter(ctx context.Context, tx pgx.Tx, ws int64, f DataFlowFilter) (DataFlowFilter, error) {
	s := k.scope(f, true)
	resolve := func(domain, query, id string) (string, bool, error) {
		rows, err := tx.Query(ctx, query, ws)
		if err != nil {
			return "", false, err
		}
		defer rows.Close()
		for rows.Next() {
			var value string
			if err = rows.Scan(&value); err != nil {
				return "", false, err
			}
			if k.ref(domain, value) == id {
				return value, true, nil
			}
		}
		return "", false, rows.Err()
	}
	var err error
	var found bool
	if s.Service != "" {
		f.Service, found, err = resolve("service", `SELECT service FROM plume.runtime_security_sources WHERE workspace_id=$1 UNION SELECT source FROM plume.api_security_scans WHERE workspace_id=$1`, s.Service)
		if err != nil {
			return f, err
		}
		if !found {
			f.unavailable = true
			return f, nil
		}
	}
	if k.valid("category", s.Category) {
		f.Category, found, err = resolve("category", `SELECT DISTINCT category FROM plume.discovery_rule_versions WHERE workspace_id=$1`, s.Category)
		if err != nil {
			return f, err
		}
		if !found {
			f.unavailable = true
		}
	}
	return f, nil
}

func (k flowResultKey) rawFocus(focus string, nodes []DataFlowNode) string {
	if focus == "" {
		return ""
	}
	wanted := k.focus(focus, true)
	for _, n := range nodes {
		if k.nodeID(n.ID, n.Kind) == wanted {
			return n.ID
		}
	}
	return fmt.Sprintf("unmatched/%s", wanted)
}
