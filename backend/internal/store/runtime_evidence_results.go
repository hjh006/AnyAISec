package store

import (
	"context"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/jackc/pgx/v5"
	"strings"
)

// Only an issued reference is idempotent. A raw configured label that looks
// like a reference must still be projected the first time it leaves the store.
func projectEvidenceScope(k flowResultKey, scope RuntimeEvidenceScope, issued bool) RuntimeEvidenceScope {
	if !issued || !k.valid("service", scope.Service) {
		scope.Service = k.service(scope.Service)
	}
	if !issued || !strings.HasPrefix(scope.Route, "/") || !k.valid("runtime-route", strings.TrimPrefix(scope.Route, "/")) {
		scope.Route = k.runtimeRoute(scope.Route)
	}
	scope.Method = resultEnum(scope.Method, "GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS", "TRACE")
	scope.ClientIP = ""
	scope.SubjectRef = ""
	scope.ValueFingerprint = nil
	return scope
}

func resolveEvidenceResultScope(ctx context.Context, tx pgx.Tx, ws int64, scope RuntimeEvidenceScope) (RuntimeEvidenceScope, error) {
	// A signed route can be paired with a raw service during migration. Validate
	// every selector before either of them becomes a registry query argument.
	if _, err := normalizeRuntimeEvidenceScope(scope); err != nil {
		return scope, err
	}
	serviceRef := strings.HasPrefix(scope.Service, "~")
	routeRef := strings.HasPrefix(scope.Route, "/~")
	if !serviceRef && !routeRef {
		return scope, nil
	}
	key, e := loadFlowResultKey(ctx, tx, ws)
	if e != nil {
		return scope, e
	}
	resolve := func(domain, ref string, rows pgx.Rows) (string, error) {
		defer rows.Close()
		for rows.Next() {
			var raw string
			if e := rows.Scan(&raw); e != nil {
				return "", e
			}
			var alias string
			if domain == "service" {
				alias = key.service(raw)
			} else {
				alias = key.runtimeRoute(raw)
			}
			if alias == ref {
				return raw, nil
			}
		}
		if e := rows.Err(); e != nil {
			return "", e
		}
		return "", ErrInvalid
	}
	if serviceRef {
		if !key.valid("service", scope.Service) {
			return scope, ErrInvalid
		}
		rows, e := tx.Query(ctx, `SELECT service FROM plume.runtime_security_sources WHERE workspace_id=$1 AND ($2::bigint=0 OR id=$2)
			UNION SELECT service FROM plume.api_validation_plans WHERE workspace_id=$1 AND $2=0`, ws, scope.SourceID)
		if e != nil {
			return scope, e
		}
		scope.Service, e = resolve("service", scope.Service, rows)
		if e != nil {
			return scope, e
		}
	}
	if routeRef {
		if !key.valid("runtime-route", strings.TrimPrefix(scope.Route, "/")) {
			return scope, ErrInvalid
		}
		rows, e := tx.Query(ctx, `SELECT r.route FROM plume.runtime_security_routes r JOIN plume.runtime_security_sources s ON s.id=r.source_id
			WHERE s.workspace_id=$1 AND ($2::bigint=0 OR s.id=$2) AND ($3='' OR s.service=$3) AND ($4='' OR r.method=$4)
			UNION SELECT route FROM plume.api_validation_plans WHERE workspace_id=$1 AND $2=0 AND ($3='' OR service=$3) AND ($4='' OR method=$4)`, ws, scope.SourceID, scope.Service, scope.Method)
		if e != nil {
			return scope, e
		}
		scope.Route, e = resolve("route", scope.Route, rows)
		if e != nil {
			return scope, e
		}
	}
	return scope, nil
}

func (k flowResultKey) evidenceEntryResult(in RuntimeEvidenceEntry) RuntimeEvidenceEntry {
	e := in.Observation
	out := RuntimeEvidenceEntry{ID: in.ID, SourceID: in.SourceID, Source: operationsSourceLabel(in.SourceID), Service: k.service(in.Service), Kind: resultEnum(in.Kind, "gateway", "otlp"), SourceCurrent: in.SourceCurrent}
	view := runtimesecurity.Observation{ObservedAt: e.ObservedAt, Method: resultEnum(e.Method, "GET", "POST", "PUT", "DELETE", "HEAD", "PATCH", "OPTIONS", "TRACE"), Route: k.runtimeRoute(e.Route)}
	if e.Status >= 100 && e.Status <= 599 {
		view.Status = e.Status
	}
	// Validate the retained projection before copying finite enums and counts.
	// No subject, IP, trace IDs, fingerprint or destination leaves this reader.
	if o, err := runtimesecurity.NormalizeObservation(e); err == nil {
		view.Transport, view.TransportHop = o.Transport, o.TransportHop
		view.AuthState, view.AuthRequired = o.AuthState, o.AuthRequired
		view.InspectedLocations, view.SecuritySignals = o.InspectedLocations, o.SecuritySignals
		view.DatabaseSystems, view.CaptureWarnings = o.DatabaseSystems, o.CaptureWarnings
		for _, f := range o.DataFields {
			view.DataFields = append(view.DataFields, runtimesecurity.DataField{Name: k.ref("field", f.Name), Location: f.Location, Category: f.Category, Method: f.Method, Count: f.Count, Observed: f.Observed})
		}
	}
	out.Observation = view
	return out
}

func (s *Store) RuntimeEvidenceResult(ctx context.Context, ws, actor int64, scope RuntimeEvidenceScope) (out RuntimeEvidenceWindow, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		if scope.ClientIP != "" || scope.SubjectRef != "" && scope.SourceID < 1 || scope.ValueFingerprint != nil {
			return ErrInvalid
		}
		scope, e := normalizeRuntimeEvidenceScope(scope)
		if e != nil {
			return e
		}
		raw, e := resolveEvidenceResultScope(ctx, tx, ws, scope)
		if e != nil {
			return e
		}
		if e = registeredReportScope(ctx, tx, ws, raw); e != nil {
			return e
		}
		out, e = readRuntimeEvidenceWindow(ctx, tx, ws, raw, 500)
		if e != nil {
			return e
		}
		key, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		out.Scope = projectEvidenceScope(key, out.Scope, false)
		for i := range out.Items {
			out.Items[i] = key.evidenceEntryResult(out.Items[i])
		}
		return nil
	})
	return out, storeError(err)
}
