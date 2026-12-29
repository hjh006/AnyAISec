package store

import (
	"context"
	"errors"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"github.com/jackc/pgx/v5"
)

type SpearGate struct {
	Key    string `json:"key"`
	Passed bool   `json:"passed"`
}

type SpearDecision struct {
	Level             int         `json:"level,omitempty"`
	CredentialCount   int         `json:"credentialCount,omitempty"`
	PreviousIncidents int         `json:"previousIncidents,omitempty"`
	MTLSBound         bool        `json:"mtlsBound"`
	Nodes             int         `json:"nodes"`
	Hits              int         `json:"hits"`
	Injections        int         `json:"injections"`
	ToolAbuses        int         `json:"toolAbuses"`
	Gates             []SpearGate `json:"gates"`
}

// Only the worker constructs an executable decision. No client, model,
// external feed or stored snapshot can supply any of these values.
type spearFacts struct {
	credentials, previous, activeLevel                                              int
	dedicated, mtls, impact                                                         bool
	scope, identity, gateway, credential, incident, fresh, sustained, quiet, budget bool
	nodes, hits, injections, abuses                                                 int
	trigger                                                                         int64
	validUntil                                                                      time.Time
}

func (f spearFacts) level() int {
	if !f.dedicated {
		return 2
	}
	switch {
	case f.hits >= 16 || f.previous >= 2:
		return 5
	case f.hits >= 12 || f.previous >= 1:
		return 4
	case f.hits >= 10 || f.credentials >= 2:
		return 3
	case f.hits >= 8:
		return 2
	default:
		return 1
	}
}

func (f spearFacts) decision() SpearDecision {
	return SpearDecision{Level: f.level(), CredentialCount: f.credentials, PreviousIncidents: f.previous, MTLSBound: f.mtls, Nodes: f.nodes, Hits: f.hits, Injections: f.injections, ToolAbuses: f.abuses, Gates: []SpearGate{
		{"scope", f.scope}, {"identity", f.identity && f.gateway}, {"lineage", f.credential},
		{"proof", f.incident}, {"severity", f.hits >= 6}, {"sustained", f.sustained && f.fresh && f.trigger > 0},
		{"diversity", f.nodes >= 2 && f.injections >= 2 && f.abuses >= 2}, {"quiet", f.quiet}, {"impact", f.impact}, {"budget", f.budget && f.level() > f.activeLevel},
	}}
}

func (f spearFacts) allow() bool {
	gates := f.decision().Gates
	if len(gates) != 10 {
		return false
	}
	for _, gate := range gates {
		if !gate.Passed {
			return false
		}
	}
	return true
}

// Receipt origin is assigned during ingestion, after proof verification.
// Revalidate both node registrations and their key revisions. The same
// event replayed by another node never earns another vote. Event AND
// arrival times must be spread out to exclude bursts of delayed reports.
const spearFactsSQL = `WITH guard AS (
 SELECT s.*,statement_timestamp() AS at FROM plume.spear_guards s
 WHERE s.workspace_id=$1 AND s.id=$2 AND s.automatic
), family AS (
 SELECT k.* FROM guard s JOIN plume.ai_gateway_credentials k ON k.workspace_id=s.workspace_id
  AND k.workload_binding_id=s.binding_id AND k.workload_binding_revision=s.binding_revision
  AND (s.scope_type='dedicated' OR k.id=s.credential_id)
  AND k.application_id=coalesce(s.application_id,k.application_id)
), history AS (
 SELECT p.*, coalesce(p.ended_at,CASE WHEN h.released_at<h.until_at THEN h.released_at END,p.recovery_until,p.response_until) AS finished
 FROM guard s JOIN plume.spear_guards p ON p.workspace_id=s.workspace_id AND p.binding_id=s.binding_id
 AND p.binding_revision=s.binding_revision AND p.application_id=s.application_id
 AND p.scope_type='dedicated' AND p.automatic AND p.executed_at>s.at-interval '1 hour' AND p.level>0
 LEFT JOIN plume.ai_defense_holds h ON h.workspace_id=p.workspace_id AND h.id=p.hold_id
), prior AS (
 SELECT count(*) AS n, count(*) FILTER(WHERE p.finished<=statement_timestamp() AND p.ended_at IS NULL
   AND p.finished=p.recovery_until AND p.level>=2) AS completed,
 coalesce(max(level) FILTER(WHERE p.finished>statement_timestamp()),0) AS active,
 max(p.finished) FILTER(WHERE p.finished<=statement_timestamp() AND
     (p.ended_at IS NULL OR NOT EXISTS(SELECT FROM history later WHERE later.executed_at>p.executed_at))) AS cutoff
 FROM history p
), events AS (
 SELECT DISTINCT ON (e.spear_request_ref) e.credential_id,e.ref_id,e.signal,e.observed_at,e.received_at,e.case_id,n.id AS node_id,
   least(n.expires_at,secret.valid_until) AS node_until,
   (s.scope_type='dedicated' OR e.case_id=s.case_id) AND e.credential_id=s.credential_id AND e.ref_id<>s.first_ref AND e.received_at>s.created_at
      AND e.observed_at>s.created_at AND e.observed_at>s.at-interval '30 seconds' AS fresh
 FROM guard s JOIN plume.ai_defense_evidence e ON e.workspace_id=s.workspace_id
   AND e.gateway_revision=s.gateway_revision
 JOIN plume.ai_defense_cases c ON c.workspace_id=e.workspace_id AND c.id=e.case_id
   AND c.origin='gateway' AND c.credential_id=e.credential_id AND c.priority=1
   AND c.state IN ('open','acknowledged') AND c.signal=e.signal
 JOIN family token ON token.workspace_id=$1 AND token.id=e.credential_id
 JOIN plume.node_registrations n ON n.workspace_id=$1 AND n.id=e.spear_node_id
   AND n.revision=e.spear_node_revision AND n.purpose='gateway' AND n.heartbeat_ref IS NOT NULL
   AND n.revoked_at IS NULL AND n.expires_at>s.at
 JOIN plume.node_secrets secret ON secret.workspace_id=$1 AND secret.node_id=n.id
   AND secret.revision=n.revision AND secret.valid_until>s.at
 WHERE e.origin='gateway' AND e.outcome='blocked' AND e.ref_id>0 AND e.spear_request_ref IS NOT NULL
   AND e.signal IN ('injection','tool_abuse')
   AND e.observed_at>s.at-interval '2 minutes' AND e.observed_at>=token.created_at
   AND e.observed_at>=coalesce(n.rotated_at,n.created_at)
   AND token.revoked_at IS NULL AND e.received_at<token.expires_at AND token.expires_at<=token.created_at+interval '5 minutes'
   AND ((SELECT cutoff FROM prior) IS NULL OR e.observed_at>(SELECT cutoff FROM prior))
   AND (s.scope_type='dedicated' OR e.received_at>=s.created_at) AND e.received_at<=s.at
   AND e.received_at-e.observed_at BETWEEN interval '0' AND interval '10 seconds'
 ORDER BY e.spear_request_ref,e.received_at,e.ref_id
), corroboration AS (
 SELECT node_id FROM events GROUP BY node_id HAVING count(DISTINCT signal)=2
), evidence AS (
 SELECT count(DISTINCT credential_id) AS credentials,count(DISTINCT ref_id) AS hits,
  count(DISTINCT ref_id) FILTER(WHERE signal='injection') AS injections,
  count(DISTINCT ref_id) FILTER(WHERE signal='tool_abuse') AS abuses,
  coalesce(max(observed_at)-min(observed_at)>=interval '15 seconds'
   AND max(received_at)-min(received_at)>=interval '15 seconds',false) AS sustained,
  coalesce(bool_or(fresh),false) AS fresh,
  (array_agg(ref_id ORDER BY observed_at DESC, ref_id DESC) FILTER(WHERE fresh))[1] AS trigger_ref,
  max(observed_at) FILTER(WHERE fresh)+interval '30 seconds' AS fresh_until,
  min(node_until) AS nodes_until, min(observed_at)+interval '2 minutes' AS evidence_until
 FROM events
)
SELECT
 s.stopped_at IS NULL AND s.executed_at IS NULL AND s.created_at<=s.at AND s.at<s.expires_at
   AND EXISTS(SELECT FROM plume.workspaces w JOIN plume.tenants t ON t.id=w.tenant_id
     WHERE w.id=$1 AND w.gateway_access_revision=s.access_revision
      AND t.revision=s.tenant_revision AND NOT(t.suspended OR t.paused)),
 EXISTS(SELECT FROM plume.ai_gateway_workload_bindings b WHERE b.workspace_id=$1
    AND b.spear_scope=s.scope_type AND (NOT b.require_mtls OR k.mtls_thumbprint IS NOT NULL)
    AND b.id=s.binding_id AND b.revision=s.binding_revision AND b.enabled AND b.application_id=k.application_id
    AND k.workload_binding_id=b.id AND k.workload_binding_revision=b.revision
    AND k.expires_at IS NOT NULL AND k.expires_at>k.created_at
    AND k.expires_at<=k.created_at+interval '5 minutes'
    AND (s.scope_type='dedicated' OR NOT EXISTS(SELECT FROM plume.ai_gateway_credentials other
      WHERE other.workspace_id=$1 AND other.workload_binding_id=b.id AND other.id<>k.id
        AND least(other.expires_at,other.revoked_at)>s.created_at))),
 coalesce(g.revision=s.gateway_revision AND g.configuration->'enabled'='true'::jsonb
   AND g.configuration->>'catalogDigest'=s.catalog_digest
   AND (coalesce(p.published_revision,0)=0 OR p.published_digest=s.catalog_digest),false),
 coalesce(k.enabled AND k.revoked_at IS NULL AND k.expires_at>s.at
   AND EXISTS(SELECT FROM jsonb_array_elements(g.configuration->'applications') app
     WHERE app->>'id'=k.application_id AND app->'enabled'='true'::jsonb),false),
 EXISTS(SELECT FROM events WHERE case_id=s.case_id AND ref_id=s.first_ref),
 e.fresh,e.sustained,(SELECT count(*) FROM corroboration),e.hits,e.injections,e.abuses,coalesce(e.trigger_ref,0),
 NOT EXISTS(SELECT FROM plume.ai_gateway_reservations r WHERE r.workspace_id=$1 AND r.credential_id IN (SELECT id FROM family)
   AND (r.state<>'settled' OR r.created_at>=s.at-interval '2 minutes' OR r.settled_at IS NULL OR r.settled_at>=s.at-interval '2 minutes'))
 AND NOT EXISTS(SELECT FROM plume.ai_gateway_task_execution_leases l
   JOIN plume.ai_gateway_tasks t ON t.workspace_id=l.workspace_id AND t.id=l.task_id
   WHERE l.workspace_id=$1 AND l.credential_id IN (SELECT id FROM family)
    AND (t.status='active' OR t.updated_at>=s.at-interval '2 minutes'))
 AND NOT EXISTS(SELECT FROM plume.ai_gateway_task_lease_changes x CROSS JOIN family member WHERE x.workspace_id=$1
    AND x.created_at>=s.at-interval '2 minutes' AND (x.actor_credential_id=member.id
    OR x.changes @> jsonb_build_array(jsonb_build_object('oldCredentialId',member.id))
    OR x.changes @> jsonb_build_array(jsonb_build_object('newCredentialId',member.id)))),
 s.scope_type IN ('','dedicated') AND (s.scope_type<>'dedicated' OR (
   NOT EXISTS(SELECT FROM events GROUP BY credential_id HAVING count(DISTINCT signal)<2)
   AND NOT EXISTS(SELECT FROM family f WHERE f.enabled AND f.revoked_at IS NULL AND f.expires_at>s.at
      AND NOT EXISTS(SELECT FROM events r WHERE r.credential_id=f.id))
   AND NOT EXISTS(SELECT FROM family f WHERE f.mtls_thumbprint IS DISTINCT FROM k.mtls_thumbprint
      AND (f.expires_at>s.at OR f.id IN (SELECT credential_id FROM events))))),
 NOT EXISTS(SELECT FROM plume.ai_defense_holds h WHERE h.workspace_id=$1 AND h.credential_id IN (SELECT id FROM family)
    AND NOT (s.scope_type='dedicated' AND EXISTS(SELECT FROM history hs WHERE hs.hold_id=h.id))
    AND coalesce(h.released_at,h.until_at)>s.at-interval '5 minutes')
 AND CASE WHEN s.scope_type='dedicated' THEN
    pr.n<5 AND pr.active<3 AND (pr.active>0 OR pr.cutoff IS NULL OR pr.cutoff<=s.at-interval '2 minutes')
    AND (pr.n>0 OR (SELECT count(DISTINCT binding_id) FROM plume.spear_guards other WHERE other.workspace_id=$1
          AND other.executed_at>s.at-interval '1 hour')<4)
   ELSE NOT EXISTS(SELECT FROM plume.spear_guards other WHERE other.workspace_id=$1 AND other.executed_at>s.at-interval '1 hour') END
 AND NOT EXISTS(SELECT FROM plume.ai_defense_policies d WHERE d.workspace_id=$1 AND d.settings->>'mode'='protect'
   AND d.settings->'isolate'='true'::jsonb AND EXISTS(SELECT FROM family f WHERE d.settings->'credentials' @> to_jsonb(f.id))),
 s.scope_type='dedicated',k.mtls_thumbprint IS NOT NULL,e.credentials,pr.completed,pr.active,
 least(s.expires_at,k.expires_at,e.fresh_until,e.evidence_until,e.nodes_until),
 s.catalog_digest,coalesce(k.application_id,''),coalesce((SELECT app->>'principalId'
  FROM jsonb_array_elements(g.configuration->'applications') app
  WHERE app->>'id'=k.application_id AND app->'enabled'='true'::jsonb),'')
FROM guard s CROSS JOIN evidence e CROSS JOIN prior pr
LEFT JOIN plume.ai_gateway_credentials k ON k.workspace_id=$1 AND k.id=s.credential_id
LEFT JOIN plume.ai_gateway_settings g ON g.workspace_id=$1
LEFT JOIN plume.ai_security_configurations p ON p.workspace_id=$1`

func readSpearFacts(ctx context.Context, tx pgx.Tx, ws, id int64) (f spearFacts, err error) {
	if err = scopeNodeSecrets(ctx, tx, ws); err != nil {
		return
	}
	var scope gatewaygovernance.TaskCheckInput
	err = tx.QueryRow(ctx, spearFactsSQL, ws, id).Scan(&f.scope, &f.identity, &f.gateway, &f.credential, &f.incident,
		&f.fresh, &f.sustained, &f.nodes, &f.hits, &f.injections, &f.abuses, &f.trigger, &f.quiet, &f.impact, &f.budget, &f.dedicated, &f.mtls, &f.credentials, &f.previous, &f.activeLevel, &f.validUntil, &scope.CatalogDigest, &scope.ApplicationID, &scope.PrincipalID)
	if err != nil || !f.gateway || !f.credential {
		return
	}
	// ResolveGateway also checks a registered draft before first publication
	// and the principal's lease. Never substitute an old gateway digest for it.
	policy, e := gatewayCurrentCatalogPolicy(ctx, tx, ws, scope, false)
	if errors.Is(e, ErrForbidden) {
		f.gateway = false
		return f, nil
	}
	if e != nil {
		return f, e
	}
	if policy.expiresAt != nil && policy.expiresAt.Before(f.validUntil) {
		f.validUntil = *policy.expiresAt
	}
	return
}
