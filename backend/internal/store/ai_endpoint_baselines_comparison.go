package store

import (
	"context"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

func compareEndpointSkillBaselines(ctx context.Context, tx pgx.Tx, ws int64, config aisecurity.Config, digest string, now time.Time, result *AIArtifactInventory) error {
	records := make(map[string]*AIArtifactEvidence)
	var refs []string
	if config.Policy.ArtifactProvenance == nil || len(config.Policy.ArtifactProvenance.SkillApplications) == 0 {
		return nil
	}
	var enrolled bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plume.ai_endpoint_skill_baselines
		WHERE workspace_id=$1 AND published_revision=$2 AND catalog_digest=$3 AND active)`,
		ws, result.PublishedRevision, digest).Scan(&enrolled); err != nil || !enrolled {
		return err
	}
	current := endpointBaselineStatements(config, now)
	for i := range result.Published {
		record := &result.Published[i]
		if record.Kind == "skill" {
			records[record.AssetID] = record
		}
	}
	for ref := range current {
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		return nil
	}
	// Read each candidate's bounded report once even if it has many enrolled Skills.
	rows, err := tx.Query(ctx, `WITH devices AS MATERIALIZED (
		SELECT i.source_id,i.device_ref,i.observed_at,i.report FROM plume.ai_endpoint_inventory i
		JOIN plume.operations_sources s ON s.workspace_id=i.workspace_id AND s.id=i.source_id
		JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner'
		WHERE i.workspace_id=$1 AND i.result_protocol=1 AND i.observed_at >= $2 AND s.kind='security_events' AND s.revoked_at IS NULL
		AND EXISTS (SELECT 1 FROM plume.ai_endpoint_skill_baselines b WHERE b.workspace_id=$1 AND b.source_id=i.source_id
			AND b.device_ref=i.device_ref AND b.active AND b.published_revision=$3 AND b.catalog_digest=$4 AND b.statement_ref=ANY($5))
		ORDER BY i.observed_at DESC,i.source_id DESC,i.device_ref LIMIT $6
	) SELECT d.device_ref,d.observed_at,d.report,(
		SELECT jsonb_agg(jsonb_build_object('runtime',b.runtime,'skillRef',b.skill_ref,'expectedMarkerRef',b.expected_marker_ref,'statementRef',b.statement_ref))
		FROM plume.ai_endpoint_skill_baselines b WHERE b.workspace_id=$1 AND b.source_id=d.source_id AND b.device_ref=d.device_ref
		AND b.active AND b.published_revision=$3 AND b.catalog_digest=$4 AND b.statement_ref=ANY($5))
		FROM devices d ORDER BY d.observed_at DESC,d.source_id DESC,d.device_ref`,
		ws, now.Add(-endpointAIFreshAge), result.PublishedRevision, digest, refs, endpointAIListLimit+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for index := 0; rows.Next(); index++ {
		if index == endpointAIListLimit {
			result.EndpointTruncated = true
			break
		}
		var device string
		var observed time.Time
		var report aiendpointdiscovery.Report
		var enrolled []aiendpointdiscovery.SkillBaseline
		if err := rows.Scan(&device, &observed, &report, &enrolled); err != nil {
			return err
		}
		if report.ValidateResult() != nil || report.DeviceRef != device || !report.ObservedAt.Equal(observed) {
			continue
		}
		markers := make(map[string]string, len(report.Skills))
		for _, skill := range report.Skills {
			markers[endpointSkillKey(skill)] = skill.MarkerDigest
		}
		for _, baseline := range enrolled {
			statement := current[baseline.StatementRef]
			marker := markers[baseline.Runtime+"/"+baseline.SkillRef]
			if !endpointBaselineProjection(statement, baseline.Runtime, baseline.SkillRef, marker) ||
				!endpointBaselineProjection(statement, baseline.Runtime, baseline.SkillRef, baseline.ExpectedMarkerRef) {
				continue
			}
			record := records[statement.AssetID]
			record.MarkerComparison = "source_reported_marker"
			if marker == baseline.ExpectedMarkerRef {
				record.MarkerMatches++
			} else {
				record.MarkerMismatches++
			}
		}
	}
	return rows.Err()
}
