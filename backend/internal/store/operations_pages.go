package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

const OperationsPageLimit = 200

type OperationsPageQuery struct {
	Before string
	Limit  int
}

type OperationsEventPageQuery struct {
	OperationsPageQuery
	SourceID int64
	Category string
	Severity string
	OpenOnly bool
}

type OperationsControlPageQuery struct {
	OperationsPageQuery
	Status string
}

type OperationsPage[T any] struct {
	Items      []T    `json:"items"`
	Limit      int    `json:"limit"`
	HasMore    bool   `json:"hasMore"`
	NextCursor string `json:"nextCursor"`
}

func readOperationsPage[T any](ctx context.Context, s *Store, ws, actor int64, q OperationsPageQuery, scope, query string, filters []any, scan func(pgx.Row) (T, error), id func(T) int64) (OperationsPage[T], error) {
	out := OperationsPage[T]{Items: []T{}, Limit: q.Limit}
	before, err := aiOperationsBefore(q.Before, scope)
	if err != nil {
		return out, err
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, ws, actor, false); err != nil {
			return err
		}
		args := append([]any{ws, before, q.Limit + 1}, filters...)
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(out.Items) == q.Limit {
				out.HasMore = true
				break
			}
			item, err := scan(rows)
			if err != nil {
				return err
			}
			out.Items = append(out.Items, item)
		}
		return rows.Err()
	})
	if err == nil && out.HasMore {
		out.NextCursor = aiOperationsNext(id(out.Items[len(out.Items)-1]), scope)
	}
	return out, storeError(err)
}

func (s *Store) OperationsSecurityEventsPage(ctx context.Context, ws, actor int64, q OperationsEventPageQuery) (OperationsPage[OperationsSecurityEvent], error) {
	if q.Limit < 1 || q.Limit > OperationsPageLimit || q.SourceID < 0 ||
		q.Category != "" && !slices.Contains(operationsEventCategories, q.Category) ||
		q.Severity != "" && !slices.Contains(operationsEventSeverities, q.Severity) {
		return OperationsPage[OperationsSecurityEvent]{}, ErrInvalid
	}
	return s.operationsSecurityEventsPage(ctx, ws, actor, q)
}

func (s *Store) operationsSecurityEventsPage(ctx context.Context, ws, actor int64, q OperationsEventPageQuery) (OperationsPage[OperationsSecurityEvent], error) {
	scope := aiOperationsScope("operations-events", ws, q.SourceID, q.Category, q.Severity, q.OpenOnly)
	// The open incident overview counts checks. Select one representative signal
	// per open check across the full matching scope before applying the cursor.
	return readOperationsPage(ctx, s, ws, actor, q.OperationsPageQuery, scope, `
		SELECT e.id,e.source_id,s.name,COALESCE(e.check_id,0),COALESCE(c.status,''),e.asset_id,e.metadata
		FROM plume.operations_security_events e
		JOIN plume.operations_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id
		LEFT JOIN plume.checks c ON c.workspace_id=e.workspace_id AND c.id=e.check_id
		WHERE e.workspace_id=$1 AND ($2::bigint=0 OR e.id<$2)
		  AND ($4::bigint=0 OR e.source_id=$4) AND ($5::text='' OR e.category=$5) AND ($6::text='' OR e.severity=$6)
		  AND (NOT $7::boolean OR c.status<>'verified' AND NOT EXISTS (
			SELECT 1 FROM plume.operations_security_events newer
			WHERE newer.workspace_id=e.workspace_id AND newer.check_id=e.check_id AND newer.id>e.id
			  AND ($4::bigint=0 OR newer.source_id=$4) AND ($5::text='' OR newer.category=$5) AND ($6::text='' OR newer.severity=$6)
		  ))
		ORDER BY e.id DESC LIMIT $3
	`, []any{q.SourceID, q.Category, q.Severity, q.OpenOnly}, scanOperationsSecurityEvent, func(item OperationsSecurityEvent) int64 { return item.ID })
}

func scanOperationsSecurityEvent(row pgx.Row) (OperationsSecurityEvent, error) {
	var event OperationsSecurityEvent
	var assetID int64
	err := row.Scan(&event.ID, &event.SourceID, &event.Source, &event.CheckID, &event.CheckStatus, &assetID, &event.SecurityEventInput)
	event.AssetID = assetID
	return operationsEventView(event), err
}

func (s *Store) OperationsControlActionsPage(ctx context.Context, ws, actor int64, q OperationsControlPageQuery) (OperationsPage[ControlAction], error) {
	if q.Limit < 1 || q.Limit > OperationsPageLimit ||
		!slices.Contains([]string{"", "proposed", "approved", "applied", "failed", "rollback_requested", "rolled_back"}, q.Status) {
		return OperationsPage[ControlAction]{}, ErrInvalid
	}
	scope := aiOperationsScope("operations-controls", ws, q.Status)
	return readOperationsPage(ctx, s, ws, actor, q.OperationsPageQuery, scope, controlActionResultSelect+`
		WHERE a.workspace_id=$1 AND ($2::bigint=0 OR a.id<$2) AND ($4::text='' OR a.status=$4)
		ORDER BY a.id DESC LIMIT $3
	`, []any{q.Status}, scanControlActionResult, func(item ControlAction) int64 { return item.ID })
}
