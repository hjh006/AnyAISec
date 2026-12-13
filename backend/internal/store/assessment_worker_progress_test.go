package store

import (
	"context"
	"testing"
	"time"
)

func TestAssessmentRefreshSkipsActivityEditAndCommitsOtherWork(t *testing.T) {
	ctx := t.Context()
	makeDue := func(f assessmentSourceFixture, name string) (int64, int64) {
		t.Helper()
		asset, err := f.repo.CreateAsset(ctx, f.ws.ID, name, "fixture", "Data")
		if err != nil {
			t.Fatal(err)
		}
		activity, err := f.repo.CreateActivity(ctx, f.ws.ID, f.user.ID, ActivityInput{
			AssetID: asset.ID, Name: name, Kind: "ai", Purpose: "Synthetic review",
		})
		if err != nil {
			t.Fatal(err)
		}
		templates, err := f.repo.ListAssessmentTemplates(ctx, f.ws.ID, f.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		var revision int64
		for _, template := range templates {
			if template.Kind == "ai" {
				revision = template.ID
			}
		}
		assessment, err := f.repo.CreateAssessment(ctx, f.ws.ID, f.user.ID, AssessmentInput{
			ActivityID: activity.ID, TemplateRevisionID: revision, DueAt: time.Now().Add(time.Hour), RefreshMinutes: 5,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.pool.Exec(ctx, `UPDATE plume.assessments SET next_refresh_at='2000-01-01' WHERE id=$1`, assessment.ID)
		if err != nil {
			t.Fatal(err)
		}
		return activity.ID, assessment.ID
	}
	free := assessmentSourceTestStore(t)
	_, freeID := makeDue(free, "Available activity")
	busy := assessmentSourceTestStore(t)
	busyActivity, busyID := makeDue(busy, "Activity being edited")
	edit, err := busy.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer edit.Rollback(ctx)
	if _, err = edit.Exec(ctx, `SELECT id FROM plume.activities WHERE id=$1 FOR UPDATE`, busyActivity); err != nil {
		t.Fatal(err)
	}
	worker, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	count, refreshErr := free.repo.RefreshDueAssessments(worker, 2)
	var freeAdvanced, busyAdvanced bool
	err = free.pool.QueryRow(ctx, `SELECT
		(SELECT next_refresh_at>clock_timestamp() FROM plume.assessments WHERE id=$1),
		(SELECT next_refresh_at>clock_timestamp() FROM plume.assessments WHERE id=$2)`, freeID, busyID).Scan(&freeAdvanced, &busyAdvanced)
	// Another workspace may have a due row for the worker's second slot.
	if err != nil || refreshErr != nil || count < 1 || count > 2 || !freeAdvanced || busyAdvanced {
		t.Fatalf("claimed=%d freeAdvanced=%t busyAdvanced=%t refresh=%v read=%v", count, freeAdvanced, busyAdvanced, refreshErr, err)
	}
	if err = edit.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if count, err = busy.repo.RefreshDueAssessments(ctx, 1); err != nil || count != 1 {
		t.Fatalf("after edit: count=%d err=%v", count, err)
	}
	if err = busy.pool.QueryRow(ctx, `SELECT next_refresh_at>clock_timestamp() FROM plume.assessments WHERE id=$1`, busyID).Scan(&busyAdvanced); err != nil || !busyAdvanced {
		t.Fatalf("deferred refresh advanced=%t err=%v", busyAdvanced, err)
	}
}
