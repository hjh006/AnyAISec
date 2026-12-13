package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestStructuredResultCursorFollowsCommitOrderWithinWorkspace(t *testing.T) {
	f := assessmentSourceTestStore(t)
	other := assessmentSourceTestStore(t)
	ctx := t.Context()
	report := func(n int) aisecurity.ResultEnvelope {
		return aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{
			EventID: fmt.Sprintf("%032x", n), ObservedAt: time.Now().UTC(), Stage: "completed", Kind: "openapi_scan",
			Decision: "allow", Code: "processed", Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded"},
		}}
	}
	first, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Rollback(ctx)
	early, err := insertResult(ctx, first, f.ws.ID, nil, report(1))
	if err != nil {
		t.Fatal(err)
	}
	foreignCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := other.repo.ReceiveGatewayResult(foreignCtx, other.ws.Slug, report(2)); err != nil {
		t.Fatalf("an uncommitted result blocked a different workspace: %v", err)
	}

	second, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Rollback(ctx)
	if _, err := second.Exec(ctx, "SET LOCAL lock_timeout='150ms'"); err != nil {
		t.Fatal(err)
	}
	laterReport := report(3)
	later, err := insertResult(ctx, second, f.ws.ID, nil, laterReport)
	if err == nil {
		if err := second.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		page, err := f.repo.StructuredResults(ctx, f.ws.ID, f.user.ID, 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		t.Fatalf("cursor exposed higher committed result %d (%v) while earlier result %d was still uncommitted", later.ID, page, early.ID)
	}
	var lockError *pgconn.PgError
	if !errors.As(err, &lockError) || lockError.Code != "55P03" {
		t.Fatalf("unexpected concurrent insert error: %v", err)
	}
	if err := second.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	later, err = f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, laterReport)
	if err != nil || later.ID <= early.ID {
		t.Fatalf("result did not advance after commit: %+v %v", later, err)
	}
}
