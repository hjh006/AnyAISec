package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const (
	endpointBaselineDeviceLimit = 512
	endpointBaselineSourceLimit = 10000
)

type EndpointAISkillBaselineRecord struct {
	aiendpointdiscovery.SkillBaseline
	SourceID          int64     `json:"sourceId"`
	Revision          int64     `json:"revision"`
	PublishedRevision int64     `json:"publishedRevision"`
	Active            bool      `json:"active"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

func (s *Store) EndpointAISkillBaseline(ctx context.Context, ws, actor, sourceID int64, deviceRef, runtime, skillRef string) (out EndpointAISkillBaselineRecord, err error) {
	if sourceID < 1 || !aiendpointdiscovery.ValidSkillBaselineKey(deviceRef, runtime, skillRef) {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := runtimeOwner(ctx, tx, ws, actor); err != nil {
			return err
		}
		out.SourceID, out.DeviceRef, out.Runtime, out.SkillRef = sourceID, deviceRef, runtime, skillRef
		return tx.QueryRow(ctx, `SELECT revision,active,expected_marker_ref,statement_ref,catalog_digest,published_revision,updated_at
			FROM plume.ai_endpoint_skill_baselines WHERE workspace_id=$1 AND source_id=$2 AND device_ref=$3 AND runtime=$4 AND skill_ref=$5`,
			ws, sourceID, deviceRef, runtime, skillRef).Scan(&out.Revision, &out.Active, &out.ExpectedMarkerRef, &out.StatementRef,
			&out.CatalogDigest, &out.PublishedRevision, &out.UpdatedAt)
	})
	return out, storeError(err)
}

func (s *Store) RegisterEndpointAISkillBaseline(ctx context.Context, ws, actor, sourceID, expectedRevision int64, baseline aiendpointdiscovery.SkillBaseline) (out EndpointAISkillBaselineRecord, err error) {
	if sourceID < 1 || expectedRevision < 0 || baseline.Validate() != nil {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := runtimeOwner(ctx, tx, ws, actor); err != nil {
			return err
		}
		// Keep the publication fixed until the registration commits.
		var revision int64
		if err := tx.QueryRow(ctx, `SELECT published_revision FROM plume.ai_security_configurations
			WHERE workspace_id=$1 AND published_revision>0 FOR SHARE`, ws).Scan(&revision); err != nil {
			return err
		}
		if err := lockEndpointSource(ctx, tx, ws, sourceID, true); err != nil {
			return err
		}
		now := time.Now().UTC()
		config, digest, err := publishedAISecurityCatalog(ctx, tx, ws)
		if err != nil {
			return err
		}
		if digest != baseline.CatalogDigest {
			return ErrConflict
		}
		statement := endpointBaselineStatements(config, now)[baseline.StatementRef]
		if !endpointBaselineProjection(statement, baseline.Runtime, baseline.SkillRef, baseline.ExpectedMarkerRef) {
			return ErrConflict
		}
		var report aiendpointdiscovery.Report
		var observed time.Time
		if err := tx.QueryRow(ctx, `SELECT report,observed_at FROM plume.ai_endpoint_inventory WHERE workspace_id=$1 AND source_id=$2
			AND device_ref=$3 AND result_protocol=1 AND observed_at >= $4`, ws, sourceID, baseline.DeviceRef, now.Add(-endpointAIFreshAge)).Scan(&report, &observed); err != nil {
			return err
		}
		if report.ValidateResult() != nil || report.DeviceRef != baseline.DeviceRef || !report.ObservedAt.Equal(observed) {
			return ErrEvidenceRequired
		}
		if _, found := endpointAIReviewTarget(report, "skill", baseline.Runtime+"/"+baseline.SkillRef); !found {
			return ErrEvidenceRequired
		}
		var current int64
		err = tx.QueryRow(ctx, `SELECT revision FROM plume.ai_endpoint_skill_baselines WHERE workspace_id=$1 AND source_id=$2
			AND device_ref=$3 AND runtime=$4 AND skill_ref=$5`, ws, sourceID, baseline.DeviceRef, baseline.Runtime, baseline.SkillRef).Scan(&current)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if current != expectedRevision {
			return ErrConflict
		}
		if current == 0 {
			var sourceCount, deviceCount int
			if err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE device_ref=$2) FROM plume.ai_endpoint_skill_baselines
				WHERE source_id=$1`, sourceID, baseline.DeviceRef).Scan(&sourceCount, &deviceCount); err != nil {
				return err
			}
			if deviceCount >= endpointBaselineDeviceLimit || sourceCount >= endpointBaselineSourceLimit {
				return ErrRuntimeLimit
			}
		}
		out = EndpointAISkillBaselineRecord{SkillBaseline: baseline, SourceID: sourceID, Active: true, PublishedRevision: revision}
		// Source locking serializes both new keys (including their quota) and replacements.
		err = tx.QueryRow(ctx, `INSERT INTO plume.ai_endpoint_skill_baselines AS b
			(workspace_id,source_id,device_ref,runtime,skill_ref,expected_marker_ref,statement_ref,catalog_digest,published_revision,active,revision)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,true,1)
			ON CONFLICT (source_id,device_ref,runtime,skill_ref) DO UPDATE SET expected_marker_ref=EXCLUDED.expected_marker_ref,
				statement_ref=EXCLUDED.statement_ref,catalog_digest=EXCLUDED.catalog_digest,published_revision=EXCLUDED.published_revision,
				active=true,revision=b.revision+1,updated_at=clock_timestamp() RETURNING revision,updated_at`,
			ws, sourceID, baseline.DeviceRef, baseline.Runtime, baseline.SkillRef, baseline.ExpectedMarkerRef, baseline.StatementRef,
			baseline.CatalogDigest, revision).Scan(&out.Revision, &out.UpdatedAt)
		if err != nil {
			return err
		}
		return identityAudit(ctx, tx, ws, actor, "endpoint_ai_baseline_registered", endpointAIReviewAuditTarget, map[string]int64{"revision": out.Revision})
	})
	return out, storeError(err)
}

func endpointBaselineStatements(config aisecurity.Config, now time.Time) map[string]aisecurity.ArtifactStatement {
	byRef := make(map[string]aisecurity.ArtifactStatement)
	current := aisecurity.SkillBaselineStatementRefs(config, now)
	if len(current) > 0 {
		for _, statement := range config.Policy.ArtifactProvenance.Statements {
			if ref, ok := current[statement.AssetID]; ok && statement.Kind == "skill" {
				byRef[ref] = statement
			}
		}
	}
	return byRef
}

func endpointBaselineProjection(statement aisecurity.ArtifactStatement, runtime, skillRef, marker string) bool {
	registeredRuntime, name, _ := strings.Cut(statement.AssetID, ":")
	pack := statement.SkillPackage
	// Old collectors could supply the original directory name or an ordinary
	// SHA-256 with the same shape as a device-scoped HMAC.
	return pack != nil && registeredRuntime == runtime && skillRef != name && marker != "" &&
		marker != statement.Digest && marker != pack.ArchiveSHA256 && marker != pack.ManifestSHA256
}

func (s *Store) RevokeEndpointAISkillBaseline(ctx context.Context, ws, actor, sourceID, expectedRevision int64, deviceRef, runtime, skillRef string) (out EndpointAISkillBaselineRecord, err error) {
	if sourceID < 1 || expectedRevision < 1 || !aiendpointdiscovery.ValidSkillBaselineKey(deviceRef, runtime, skillRef) {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := runtimeOwner(ctx, tx, ws, actor); err != nil {
			return err
		}
		if err := lockEndpointSource(ctx, tx, ws, sourceID, false); err != nil {
			return err
		}
		out.SourceID, out.DeviceRef, out.Runtime, out.SkillRef = sourceID, deviceRef, runtime, skillRef
		err := tx.QueryRow(ctx, `UPDATE plume.ai_endpoint_skill_baselines SET active=false,expected_marker_ref='',statement_ref='',
			catalog_digest='',published_revision=0,revision=revision+1,updated_at=clock_timestamp() WHERE workspace_id=$1 AND source_id=$2
			AND device_ref=$3 AND runtime=$4 AND skill_ref=$5 AND revision=$6 AND active RETURNING revision,updated_at`,
			ws, sourceID, deviceRef, runtime, skillRef, expectedRevision).Scan(&out.Revision, &out.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		return identityAudit(ctx, tx, ws, actor, "endpoint_ai_baseline_revoked", endpointAIReviewAuditTarget, map[string]int64{"revision": out.Revision})
	})
	return out, storeError(err)
}
