package store

import (
	"context"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"github.com/jackc/pgx/v5"
)

// Reconstruct only catalog-approved opaque source references. The node has
// already checked the customer's actual contents against the pinned revision.
func gatewayResultTaskSources(ctx context.Context, tx pgx.Tx, ws int64, in gatewaygovernance.TaskCheckInput, pins []string) ([]gatewaygovernance.TaskSource, error) {
	if len(pins) == 0 {
		return nil, nil
	}
	if in.TaskID == "" || len(pins) > 64 {
		return nil, ErrInvalid
	}
	policy, err := gatewayCurrentCatalogPolicy(ctx, tx, ws, gatewaygovernance.TaskCheckInput{
		ApplicationID: in.ApplicationID, PrincipalID: in.PrincipalID, CatalogDigest: in.CatalogDigest, Kind: "discovery",
	}, false)
	if err != nil {
		return nil, err
	}
	var sources []gatewaygovernance.TaskSource
	for _, d := range policy.documents {
		src, ok := aisecurity.CatalogTaskSource(d, in.CatalogDigest)
		if ok && slices.Contains(pins, gatewayDigest(src)) {
			sources = append(sources, src)
		}
	}
	if len(sources) != len(pins) {
		return nil, ErrForbidden
	}
	return sources, nil
}
