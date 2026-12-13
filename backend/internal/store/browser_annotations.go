package store

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/browserannotation"
	"github.com/jackc/pgx/v5"
)

type BrowserAnnotationInput = browserannotation.Input
type BrowserAnnotationField = browserannotation.Field

type BrowserAnnotationCandidate struct {
	Slot         int    `json:"slot"`
	ScanID       int64  `json:"scanId"`
	APIFieldSlot int    `json:"apiFieldSlot"`
	Category     string `json:"category"`
	Status       string `json:"status"`
}

type BrowserAnnotationPage struct {
	Version int    `json:"version,omitempty"`
	PageRef string `json:"pageRef,omitempty"`
	ScanID  int64  `json:"scanId,omitempty"`
}

type BrowserAnnotation struct {
	ID             int64                    `json:"id"`
	AssetID        int64                    `json:"assetId"`
	ActorID        int64                    `json:"actorId"`
	Page           BrowserAnnotationPage    `json:"page"`
	Fields         []BrowserAnnotationField `json:"fields"`
	CreatedAt      time.Time                `json:"createdAt"`
	SnapshotDigest string                   `json:"snapshotDigest,omitempty"`
	Replayed       bool                     `json:"replayed,omitempty"`
	Legacy         bool                     `json:"legacy,omitempty"`
}

// Slots are one-based offsets in the immutable scan for this specific asset.
// Query only categories. Contract field names, routes and locations never
// enter the result. A LEFT JOIN preserves an imported asset with zero fields.
func browserAnnotationSlots(ctx context.Context, tx pgx.Tx, ws, actor int64, input BrowserAnnotationInput, write bool) ([]string, error) {
	role, err := checkRole(ctx, tx, ws, actor, write)
	if err != nil {
		return nil, err
	}
	if !checkEditor(role) {
		return nil, ErrForbidden
	}
	var id int64
	if err = tx.QueryRow(ctx, `SELECT id FROM plume.assets WHERE workspace_id=$1 AND id=$2`, ws, input.AssetID).Scan(&id); err != nil || input.ScanID == 0 {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT field.i,field.item->>'category'
		FROM plume.api_security_scans AS scan
		CROSS JOIN LATERAL jsonb_array_elements(scan.operations) WITH ORDINALITY AS op(item,i)
		LEFT JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(op.item->'sensitiveFields')='array' THEN op.item->'sensitiveFields' ELSE '[]'::jsonb END) WITH ORDINALITY AS field(item,i) ON true
		WHERE scan.workspace_id=$1 AND scan.id=$2 AND op.item->>'assetId'=$3
		ORDER BY op.i,field.i`, ws, input.ScanID, fmt.Sprint(input.AssetID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := false
	var slots []string
	for rows.Next() {
		found = true
		var index *int64
		var category *string
		if err = rows.Scan(&index, &category); err != nil {
			return nil, err
		}
		if index != nil {
			value := ""
			if category != nil && browserannotation.ValidCategory(*category) {
				value = *category
			}
			slots = append(slots, value)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	for _, f := range input.Fields {
		if f.APIFieldSlot != 0 && (f.APIFieldSlot > len(slots) || slots[f.APIFieldSlot-1] != f.Category) {
			return nil, ErrInvalid
		}
	}
	return slots, nil
}

func (s *Store) CreateBrowserAnnotation(ctx context.Context, ws, actor int64, input BrowserAnnotationInput) (BrowserAnnotation, error) {
	if !input.Valid() {
		return BrowserAnnotation{}, ErrInvalid
	}
	// Retrying the same field set in a different order is still the same result.
	input.Fields = slices.Clone(input.Fields)
	slices.SortFunc(input.Fields, func(a, b BrowserAnnotationField) int { return cmp.Compare(a.Slot, b.Slot) })
	encoded, err := json.Marshal(input)
	if err != nil {
		return BrowserAnnotation{}, ErrInvalid
	}
	result := BrowserAnnotation{AssetID: input.AssetID, ActorID: actor, Page: BrowserAnnotationPage{Version: 1, PageRef: input.PageRef, ScanID: input.ScanID}, Fields: input.Fields, SnapshotDigest: fmt.Sprintf("%x", sha256.Sum256(encoded))}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := browserAnnotationSlots(ctx, tx, ws, actor, input, true); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `INSERT INTO plume.browser_annotations(workspace_id,asset_id,actor_id,page,fields,snapshot_digest)
			VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(workspace_id,snapshot_digest) DO NOTHING RETURNING id,created_at`,
			ws, input.AssetID, actor, result.Page, input.Fields, result.SnapshotDigest).Scan(&result.ID, &result.CreatedAt)
		if err == pgx.ErrNoRows {
			result.Replayed = true
			return tx.QueryRow(ctx, `SELECT id,actor_id,created_at FROM plume.browser_annotations WHERE workspace_id=$1 AND snapshot_digest=$2`, ws, result.SnapshotDigest).Scan(&result.ID, &result.ActorID, &result.CreatedAt)
		}
		return err
	})
	return result, storeError(err)
}

const BrowserAnnotationMatchLimit = 1000

type BrowserAnnotationMatchPage struct {
	Candidates []BrowserAnnotationCandidate
	NextCursor int64
	HasMore    bool
}

func (s *Store) MatchBrowserAnnotation(ctx context.Context, ws, actor int64, input BrowserAnnotationInput, after int64, limit int) (BrowserAnnotationMatchPage, error) {
	page := BrowserAnnotationMatchPage{Candidates: []BrowserAnnotationCandidate{}, NextCursor: after}
	if !input.Valid() || after < 0 || limit < 1 || limit > BrowserAnnotationMatchLimit {
		return page, ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		slots, err := browserAnnotationSlots(ctx, tx, ws, actor, input, false)
		if err != nil {
			return err
		}
		byCategory := make(map[string][]int)
		for i, category := range slots {
			byCategory[category] = append(byCategory[category], i+1)
		}

		// A scan is immutable. Sorting the selected DOM slots keeps the same
		// cursor valid if the client resends its result in a different order.
		fields := slices.Clone(input.Fields)
		slices.SortFunc(fields, func(a, b BrowserAnnotationField) int { return cmp.Compare(a.Slot, b.Slot) })
		skip := after
		for _, field := range fields {
			matches := byCategory[field.Category]
			if field.APIFieldSlot != 0 {
				matches = []int{field.APIFieldSlot}
			}
			if skip >= int64(len(matches)) {
				skip -= int64(len(matches))
				continue
			}
			for _, slot := range matches[skip:] {
				if len(page.Candidates) == limit {
					page.HasMore = true
					return nil
				}
				page.Candidates = append(page.Candidates, BrowserAnnotationCandidate{Slot: field.Slot, ScanID: input.ScanID, APIFieldSlot: slot, Category: field.Category, Status: "candidate"})
				page.NextCursor++
			}
			skip = 0
		}
		return nil
	})
	return page, storeError(err)
}

// Legacy snapshots are selected as metadata only, including on direct exports.
// Their free text and content-derived digest never enter the response process.
const browserAnnotationColumns = `id,asset_id,actor_id,created_at,
	CASE WHEN page->'version'='1'::jsonb THEN page ELSE '{}'::jsonb END,
	CASE WHEN page->'version'='1'::jsonb THEN fields ELSE '[]'::jsonb END`

func readBrowserAnnotation(row pgx.Row) (BrowserAnnotation, error) {
	var item BrowserAnnotation
	err := row.Scan(&item.ID, &item.AssetID, &item.ActorID, &item.CreatedAt, &item.Page, &item.Fields)
	if err != nil {
		return item, err
	}
	input := BrowserAnnotationInput{AssetID: item.AssetID, PageRef: item.Page.PageRef, ScanID: item.Page.ScanID, Fields: item.Fields}
	if item.Page.Version != 1 || !input.Valid() {
		item.Legacy, item.Page, item.Fields = true, BrowserAnnotationPage{}, []BrowserAnnotationField{}
		return item, nil
	}
	encoded, err := json.Marshal(input)
	if err == nil {
		item.SnapshotDigest = fmt.Sprintf("%x", sha256.Sum256(encoded))
	}
	return item, err
}

func (s *Store) ListBrowserAnnotations(ctx context.Context, ws, actor, assetID, before int64) ([]BrowserAnnotation, error) {
	if assetID < 0 || before < 0 {
		return nil, ErrInvalid
	}
	result := []BrowserAnnotation{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, ws, actor, false); err != nil {
			return err
		}
		if assetID > 0 {
			var id int64
			if err := tx.QueryRow(ctx, `SELECT id FROM plume.assets WHERE workspace_id=$1 AND id=$2`, ws, assetID).Scan(&id); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `SELECT `+browserAnnotationColumns+` FROM plume.browser_annotations WHERE workspace_id=$1 AND ($2::bigint=0 OR asset_id=$2) AND ($3::bigint=0 OR id<$3) ORDER BY id DESC LIMIT 50`, ws, assetID, before)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			item, err := readBrowserAnnotation(rows)
			if err != nil {
				return err
			}
			result = append(result, item)
		}
		return rows.Err()
	})
	return result, storeError(err)
}

func (s *Store) GetBrowserAnnotation(ctx context.Context, ws, actor, id int64) (BrowserAnnotation, error) {
	if id < 1 {
		return BrowserAnnotation{}, ErrInvalid
	}
	var item BrowserAnnotation
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, ws, actor, false); err != nil {
			return err
		}
		var err error
		item, err = readBrowserAnnotation(tx.QueryRow(ctx, `SELECT `+browserAnnotationColumns+` FROM plume.browser_annotations WHERE workspace_id=$1 AND id=$2`, ws, id))
		return err
	})
	return item, storeError(err)
}
