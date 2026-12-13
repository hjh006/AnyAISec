package store

import (
	"context"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

type AIArtifactEvidence struct {
	aisecurity.ArtifactProvenance
	MarkerComparison string `json:"markerComparison,omitempty"`
	MarkerMatches    int    `json:"markerMatches"`
	MarkerMismatches int    `json:"markerMismatches"`
}

type AIArtifactInventory struct {
	DraftRevision       int64                           `json:"draftRevision"`
	PublishedRevision   int64                           `json:"publishedRevision"`
	Draft               []AIArtifactEvidence            `json:"draft"`
	Published           []AIArtifactEvidence            `json:"published"`
	DraftModelScans     []aisecurity.ModelScanAdmission `json:"draftModelScans,omitempty"`
	PublishedModelScans []aisecurity.ModelScanAdmission `json:"publishedModelScans,omitempty"`
	EndpointTruncated   bool                            `json:"endpointTruncated"`
}

func (s *Store) AISecurityArtifacts(ctx context.Context, ws, actor int64) (result AIArtifactInventory, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, ws, actor, false); err != nil {
			return err
		}
		draft, err := aiConfiguration(ctx, tx, ws, false)
		if err != nil {
			return err
		}
		result.DraftRevision = draft.Revision
		result.PublishedRevision = draft.PublishedRevision
		result.Draft = artifactEvidence(draft.Configuration)
		now := time.Now().UTC()
		result.DraftModelScans = aisecurity.ModelScanAdmissions(draft.Configuration, now)
		result.Published = []AIArtifactEvidence{}
		if draft.PublishedRevision == 0 {
			return nil
		}
		published, digest, err := publishedAISecurityCatalog(ctx, tx, ws)
		if err != nil {
			return err
		}
		result.Published = artifactEvidence(published)
		result.PublishedModelScans = aisecurity.ModelScanAdmissions(published, now)
		if err := compareEndpointSkillBaselines(ctx, tx, ws, published, digest, now, &result); err != nil {
			return err
		}
		if aisecurity.ConfigDigest(draft.Configuration) == digest {
			// Identical catalogs have the same ordered provenance records.
			for i := range result.Draft {
				result.Draft[i].MarkerMatches = result.Published[i].MarkerMatches
				result.Draft[i].MarkerMismatches = result.Published[i].MarkerMismatches
				result.Draft[i].MarkerComparison = result.Published[i].MarkerComparison
			}
		}
		return nil
	})
	return result, storeError(err)
}

func artifactEvidence(config aisecurity.Config) []AIArtifactEvidence {
	results := aisecurity.ArtifactProvenanceResults(config)
	out := make([]AIArtifactEvidence, 0, len(results))
	for _, result := range results {
		record := AIArtifactEvidence{ArtifactProvenance: result}
		if result.Kind == "skill" {
			// The device fingerprint and the signed package digest are in
			// different key spaces. Comparing them cannot identify a package.
			record.MarkerComparison = "unverified"
		}
		out = append(out, record)
	}
	return out
}
