package store

import (
	"context"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/jackc/pgx/v5"
)

func persistDataFlowObservations(ctx context.Context, tx pgx.Tx, workspaceID, sourceID int64, batchID string, observations []runtimesecurity.Observation, auditIDs []int64) error {
	if len(observations) != len(auditIDs) {
		return ErrConflict
	}
	times := make([]time.Time, len(observations))
	methods := make([]string, len(observations))
	statuses := make([]int, len(observations))
	for i, o := range observations {
		times[i], methods[i], statuses[i] = o.ObservedAt, o.Method, o.Status
	}
	if _, err := tx.Exec(ctx, `INSERT INTO plume.data_flow_observations
		(workspace_id,source_id,batch_id,ordinal,observed_at,runtime_audit_id,observation)
		SELECT $1,s.id,$3,e.seq-1,COALESCE(a.observed_at,e.observed_at),e.audit_id,
			jsonb_build_object('method',e.method,'status',e.status,'observedAt',COALESCE(a.observed_at,e.observed_at))
		FROM plume.runtime_security_sources s
		CROSS JOIN unnest($4::timestamptz[],$5::text[],$6::integer[],$7::bigint[]) WITH ORDINALITY
			AS e(observed_at,method,status,audit_id,seq)
		LEFT JOIN plume.runtime_request_audit a ON a.id=e.audit_id AND a.source_id=s.id
		WHERE s.workspace_id=$1 AND s.id=$2 ON CONFLICT(source_id,batch_id,ordinal) DO NOTHING`,
		workspaceID, sourceID, batchID, times, methods, statuses, auditIDs); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM plume.data_flow_observations WHERE source_id=$1 AND
		(observed_at<statement_timestamp()-interval '7 days' OR id IN (SELECT id FROM plume.data_flow_observations
		WHERE source_id=$1 ORDER BY observed_at DESC,id DESC OFFSET 20000))`, sourceID)
	return err
}

// Select result fields explicitly: historical observations may contain raw IPs,
// destination details, field names and value fingerprints from older collectors.
func (k flowResultKey) investigationEntry(e DataFlowInvestigationEntry, currentTargets map[string]bool) DataFlowInvestigationEntry {
	out := DataFlowInvestigationEntry{ID: e.ID, SourceID: e.SourceID, Source: operationsSourceLabel(e.SourceID),
		Service: k.service(e.Service), Kind: resultEnum(e.Kind, "otlp", "gateway")}
	out.ObservedAt = e.ObservedAt.UTC()
	out.Method = resultEnum(e.Method, "GET", "POST", "PATCH", "PUT", "DELETE", "HEAD", "OPTIONS", "TRACE")
	if e.Status >= 100 && e.Status <= 599 {
		out.Status = e.Status
	}
	o, err := runtimesecurity.NormalizeObservation(e.Observation)
	if err != nil {
		return out
	}
	out.Route = "/" + k.ref("route", o.Route)
	out.Transport, out.TransportHop = o.Transport, o.TransportHop
	out.AuthState, out.AuthRequired = o.AuthState, o.AuthRequired
	out.TraceRef, out.SpanRef, out.ParentSpanRef, out.SubjectRef = o.TraceRef, o.SpanRef, o.ParentSpanRef, o.SubjectRef
	out.DatabaseSystems, out.SecuritySignals = o.DatabaseSystems, o.SecuritySignals
	out.InspectedLocations, out.CaptureWarnings = o.InspectedLocations, o.CaptureWarnings
	for _, field := range o.DataFields {
		out.DataFields = append(out.DataFields, runtimesecurity.DataField{Name: k.ref("field", field.Name), Location: field.Location,
			Category: field.Category, Method: field.Method, Count: field.Count, Observed: field.Observed})
	}
	for _, target := range o.DatabaseTargets {
		projected := runtimesecurity.DatabaseTarget{System: target.System,
			Source: k.ref("source", target.Source), Database: k.ref("database", target.Database), Schema: k.ref("schema", target.Schema),
			Table: k.ref("table", target.Table), Operation: target.Operation}
		if currentTargets[eventCatalogTargetKey(target)] {
			projected.CatalogSourceID, projected.CatalogRevision = target.CatalogSourceID, target.CatalogRevision
		}
		out.DatabaseTargets = append(out.DatabaseTargets, projected)
	}
	for _, call := range o.ServiceCalls {
		out.ServiceCalls = append(out.ServiceCalls, runtimesecurity.ServiceCall{TargetService: k.service(call.TargetService), SpanRef: call.SpanRef})
	}
	return out
}

func (k flowResultKey) investigationEntries(ctx context.Context, tx pgx.Tx, ws int64, entries []DataFlowInvestigationEntry) ([]DataFlowInvestigationEntry, error) {
	var sourceIDs []int64
	var refs []string
	for _, event := range entries {
		for _, target := range event.DatabaseTargets {
			if target.CatalogSourceID > 0 && collector.ValidCatalogAlias("table", target.Table) {
				sourceIDs = append(sourceIDs, target.CatalogSourceID)
				refs = append(refs, target.Table)
			}
		}
	}
	current := make(map[string]bool)
	if len(refs) > 0 {
		rows, err := tx.Query(ctx, `SELECT ds.id,ds.revision,ce.system,ce.metadata->>'catalogRef' FROM plume.catalog_entries ce
			JOIN plume.discovery_sources ds ON ds.id=ce.source_id AND ds.workspace_id=ce.workspace_id
			JOIN plume.discovery_runs dr ON dr.id=ce.run_id AND dr.workspace_id=ce.workspace_id
			WHERE ce.workspace_id=$1 AND ce.kind='table' AND ds.id=ANY($2) AND ce.metadata->>'catalogRef'=ANY($3)
			AND `+catalogCurrent, ws, sourceIDs, refs)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var target runtimesecurity.DatabaseTarget
			if err := rows.Scan(&target.CatalogSourceID, &target.CatalogRevision, &target.System, &target.Table); err != nil {
				return nil, err
			}
			key := eventCatalogTargetKey(target)
			if _, found := current[key]; found {
				current[key] = false
			} else {
				current[key] = true
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	result := make([]DataFlowInvestigationEntry, 0, len(entries))
	for _, event := range entries {
		result = append(result, k.investigationEntry(event, current))
	}
	return result, nil
}
