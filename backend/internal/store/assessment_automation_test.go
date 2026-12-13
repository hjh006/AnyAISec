package store

import (
	"errors"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func TestAssessmentAutomationHonorsScopeCadenceAndFreshness(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ws, owner := f.ws.ID, f.user.ID
	_, run := f.discovery(t, "mongodb")
	run("collect", "success", []collector.DiscoveryTable{assessmentSourceTable("customers", "email")})
	entries, e := f.repo.ListCatalogEntries(ctx, ws, "table", "")
	must(e)
	a, e := f.repo.CreateActivity(ctx, ws, owner, ActivityInput{AssetID: entries[0].AssetID, Name: "automatic assessment", Kind: "ai", Purpose: "approved synthetic processing"})
	must(e)
	templates, e := f.repo.ListAssessmentTemplates(ctx, ws, owner)
	must(e)
	in := AssessmentInput{ActivityID: a.ID, DueAt: time.Now().Add(time.Hour)}
	for _, v := range templates {
		if v.Kind == "ai" {
			in.TemplateRevisionID = v.ID
		}
	}
	auto, e := f.repo.CreateAssessment(ctx, ws, owner, in)
	must(e)
	if auto.RefreshMode != "automatic" || time.Until(auto.NextRefreshAt) > 61*time.Minute {
		t.Fatal("source expiration did not bound daily refresh")
	}
	in.RefreshMode = "interval"
	fixed, e := f.repo.CreateAssessment(ctx, ws, owner, in)
	must(e)
	if time.Until(fixed.NextRefreshAt) < 23*time.Hour {
		t.Fatal("custom schedule not preserved")
	}
	in.RefreshMode = "invalid"
	if _, e = f.repo.CreateAssessment(ctx, ws, owner, in); !errors.Is(e, ErrInvalid) {
		t.Fatal("invalid mode accepted")
	}
	get := func(id int64) AssessmentDetail {
		t.Helper()
		r, e := f.repo.Assessment(ctx, ws, owner, id)
		must(e)
		return r
	}
	digest := assessmentDigest(f.ws.Slug)
	app, e := f.repo.CreateApplicationSource(ctx, ws, owner, ApplicationSourceInput{Name: "approved", AssetIDs: []int64{entries[0].AssetID}, MaxAgeMinutes: 10}, digest)
	must(e)
	batch := ApplicationSubmission{BatchID: digest[:32], Status: "success", ObservedAt: time.Now().UTC(), Items: []ApplicationObservation{{AssetID: entries[0].AssetID, Facts: map[string]string{"application_training_use": "disabled"}}}}
	_, e = f.repo.ReceiveApplicationObservation(ctx, digest, batch)
	must(e)
	due := get(auto.ID).NextRefreshAt
	if time.Until(due) > 16*time.Second || !get(fixed.ID).NextRefreshAt.Equal(fixed.NextRefreshAt) {
		t.Fatal("edit not queued or affected explicit interval")
	}
	_, e = f.pool.Exec(ctx, `UPDATE plume.assessments SET next_refresh_at=now() WHERE id=$1`, auto.ID)
	must(e)
	_, e = f.repo.RefreshDueAssessments(ctx, 10)
	must(e)
	refreshed := get(auto.ID)
	if time.Until(refreshed.NextRefreshAt) > 11*time.Minute || time.Until(refreshed.NextRefreshAt) < 9*time.Minute || assessmentSourceFact(t, refreshed.Facts, "application_training_use").Value != "disabled" {
		t.Fatal("missing application observation or deadline")
	}
	batch.BatchID = assessmentDigest("another")[:32]
	batch.ObservedAt = time.Now().UTC()
	_, e = f.repo.ReceiveApplicationObservation(ctx, digest, batch)
	must(e)
	if !get(auto.ID).NextRefreshAt.Equal(refreshed.NextRefreshAt) {
		t.Fatal("duplicate observation caused extra assessment")
	}
	must(f.repo.RevokeApplicationSource(ctx, ws, owner, app.ID))
	if time.Until(get(auto.ID).NextRefreshAt) > 16*time.Second {
		t.Fatal("scope revocation did not enqueue refresh")
	}
	policy := AssessmentRefreshPolicy{Revision: fixed.Revision, RefreshMinutes: 30, RefreshMode: "automatic"}
	updated, e := f.repo.SetAssessmentRefreshPolicy(ctx, ws, owner, fixed.ID, policy)
	must(e)
	if updated.RefreshMode != "automatic" || updated.RefreshMinutes != 30 || updated.Revision != fixed.Revision+1 || updated.NextRefreshAt.After(time.Now()) || updated.Events[0].Action != "refresh_policy_changed" {
		t.Fatal("policy change not audited or not due")
	}
	if _, e = f.repo.SetAssessmentRefreshPolicy(ctx, ws, owner, fixed.ID, policy); !errors.Is(e, ErrConflict) {
		t.Fatal("stale revision changed policy")
	}
	off, days := false, 15
	partial, e := f.repo.SetAssessmentRefreshPolicy(ctx, ws, owner, fixed.ID, AssessmentRefreshPolicy{Revision: updated.Revision, AutoReassessment: &off, ReassessmentDays: &days})
	must(e)
	if partial.AutoReassessment || partial.ReassessmentDays != days || partial.RefreshMinutes != updated.RefreshMinutes || partial.RefreshMode != updated.RefreshMode || !updated.NextRefreshAt.Equal(partial.NextRefreshAt) {
		t.Fatal("review settings changed timer")
	}
	days = 366
	if _, e = f.repo.SetAssessmentRefreshPolicy(ctx, ws, owner, fixed.ID, AssessmentRefreshPolicy{Revision: partial.Revision, ReassessmentDays: &days}); e != ErrInvalid {
		t.Fatal("unbounded due date")
	}
}
