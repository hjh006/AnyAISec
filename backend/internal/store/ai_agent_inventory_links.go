package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

func validateInventoryApplicationLinks(ctx context.Context, tx pgx.Tx, ws int64, assets []AIAgentObservedAsset) error {
	var approved map[string]bool
	for _, asset := range assets {
		if asset.ApplicationID == "" {
			continue
		}
		if approved == nil {
			catalog, _, err := publishedAISecurityCatalog(ctx, tx, ws)
			if errors.Is(err, ErrNotFound) {
				return ErrInvalid
			}
			if err != nil {
				return err
			}
			approved = make(map[string]bool, len(catalog.Applications))
			for _, app := range catalog.Applications {
				approved[app.ID] = true
			}
		}
		if !approved[asset.ApplicationID] {
			return ErrInvalid
		}
	}
	return nil
}
