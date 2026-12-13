package store

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

func TestDataFlowInvestigationScopedReferencesAndAuditRetention(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, owner := f.ws.ID, f.user.ID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const private = "syntheticprivate"
	token := assessmentDigest(f.ws.Slug)
	source, err := f.repo.CreateRuntimeSource(ctx, ws, owner, private+"_source", private+"_service", "otlp", token)
	must(err)
	// PostgreSQL rounds JSON timestamps to microseconds. The native binary
	// timestamptz codec truncates; bind the timestamp actually stored by audit.
	now := time.Now().UTC().Truncate(time.Microsecond).Add(750 * time.Nanosecond)
	fields := []runtimesecurity.DataField{{Name: private + "_field", Location: "request", Method: "format", Category: "email", Count: 1, Observed: 1}}
	observation := runtimesecurity.Observation{ObservedAt: now, Method: "GET", Status: 201, Route: "/" + private, ClientIP: "192.0.2.122",
		Transport: "https", Context: &runtimesecurity.RuntimeContext{DestinationDomain: private + ".invalid", Purpose: private},
		DatabaseTargets: []runtimesecurity.DatabaseTarget{{System: "postgresql", Source: private, Database: private, Schema: private, Table: private, Operation: "SELECT"}},
		DataFields:      fields}
	second := observation
	second.DataFields = append([]runtimesecurity.DataField(nil), fields...)
	second.DataFields[0].Count = 0
	batch := assessmentDigest("fixture-observations")
	observations := []runtimesecurity.Observation{observation, second}
	_, err = f.repo.DeliverRuntimeBatch(ctx, "otlp", token, batch, observations)
	must(err)
	replay, err := f.repo.DeliverRuntimeBatch(ctx, "otlp", token, batch, observations)
	must(err)
	if !replay.Replayed {
		t.Fatal("batch retry created new facts")
	}
	var distinctAudits, retained, correctlyBound int
	var persisted string
	must(f.pool.QueryRow(ctx, `SELECT count(DISTINCT e.runtime_audit_id),count(*),
		count(*) FILTER(WHERE (a.observation->'dataFields'->0->>'count')::int = 1-e.ordinal),
		string_agg(e.observation::text,'') FROM plume.data_flow_observations e
		JOIN plume.runtime_request_audit a ON a.source_id=e.source_id AND a.id=e.runtime_audit_id
		WHERE e.source_id=$1 AND e.batch_id=$2`, source.ID, batch).Scan(&distinctAudits, &retained, &correctlyBound, &persisted))
	if retained != 2 || distinctAudits != 2 || correctlyBound != 2 || strings.Contains(persisted, private) || strings.Contains(persisted, "192.0.2.") {
		t.Fatal("flow facts duplicated raw evidence or bound the wrong observations")
	}
	var legacyID int64
	must(f.pool.QueryRow(ctx, `INSERT INTO plume.data_flow_observations(workspace_id,source_id,batch_id,ordinal,observed_at,observation)
		VALUES($1,$2,$3,0,$4,$5) RETURNING id`, ws, source.ID, assessmentDigest("legacy"), now, observation).Scan(&legacyID))
	get := func(filter DataFlowFilter) DataFlowInvestigation {
		t.Helper()
		result, err := f.repo.InvestigateDataFlows(ctx, ws, owner, filter)
		must(err)
		wire, err := json.Marshal(result)
		must(err)
		for _, raw := range []string{private, "192.0.2.", "clientIp", "context", "valueFingerprints"} {
			if bytes.Contains(wire, []byte(raw)) {
				t.Fatal("sensitive observation entered investigation response", raw)
			}
		}
		return result
	}
	var key flowResultKey
	must(f.pool.QueryRow(ctx, "SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1", ws).Scan(&key))
	result := get(DataFlowFilter{Service: key.service(source.Service)})
	if len(result.Items) != 3 || result.Truncated {
		t.Fatal("legacy/new observations did not share registered service filter")
	}
	for _, item := range result.Items {
		if item.Source != operationsSourceLabel(source.ID) || item.Service != key.service(source.Service) || item.Route != "/"+key.ref("route", observation.Route) ||
			len(item.DataFields) != 1 || !key.valid("field", item.DataFields[0].Name) || item.DataFields[0].Category != "email" ||
			len(item.DatabaseTargets) != 1 || !key.valid("table", item.DatabaseTargets[0].Table) || item.Status != 201 {
			t.Fatal("missing or unsafe scoped investigation fields")
		}
	}
	var legacyKept bool
	must(f.pool.QueryRow(ctx, `SELECT observation->>'clientIp'=$2 AND runtime_audit_id IS NULL FROM plume.data_flow_observations WHERE id=$1`, legacyID, observation.ClientIP).Scan(&legacyKept))
	if !legacyKept {
		t.Fatal("legacy evidence was rewritten")
	}
	var missingID int64
	must(f.pool.QueryRow(ctx, `SELECT id FROM plume.data_flow_observations WHERE source_id=$1 AND batch_id=$2 AND ordinal=1`, source.ID, batch).Scan(&missingID))
	_, err = f.pool.Exec(ctx, `DELETE FROM plume.runtime_request_audit WHERE id=(SELECT runtime_audit_id FROM plume.data_flow_observations WHERE id=$1)`, missingID)
	must(err)
	result = get(DataFlowFilter{})
	for _, item := range result.Items {
		if item.ID == missingID {
			if item.Status != 201 || item.Method != "GET" || item.Route != "" || len(item.DataFields) != 0 || len(item.DatabaseTargets) != 0 {
				t.Fatal("expired audit attached unrelated context")
			}
			return
		}
	}
	t.Fatal("expired audit lost its retained counts")
}
