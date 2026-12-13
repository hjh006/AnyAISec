package store

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// Regression tests for detection and retesting inspect the unprojected evidence.
// Application callers use RuntimeFindingResults.
func (s *Store) ListRuntimeFindings(ctx context.Context, ws int64) ([]RuntimeFinding, error) {
	rows, err := s.runtimeFindingRows(ctx, ws, false)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RuntimeFinding, error) {
		finding, _, err := scanRuntimeFinding(row)
		return finding, err
	})
}
