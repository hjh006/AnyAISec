package legacy_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hjh006/scarlet-plume/backend/internal/httpapi"
	"github.com/hjh006/scarlet-plume/backend/internal/legacy"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestDjangoHistory(t *testing.T) {
	dsn := os.Getenv("PLUME_LEGACY_TEST_DSN")
	if dsn == "" {
		t.Skip("set PLUME_LEGACY_TEST_DSN for the disposable Django fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("could not configure the historical fixture database")
	}
	defer pool.Close()

	const slug, owner, reviewer = "Django_History", "legacy-import-owner", "legacy-import-reviewer"
	const inactive, unusable = "legacy-import-inactive", "legacy-import-unusable"
	var fixtureCount, workspaceCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE slug = $1 AND name = 'Django import fixture'), count(*)
		FROM public.governance_workspace
	`, slug).Scan(&fixtureCount, &workspaceCount); err != nil || fixtureCount != 1 || workspaceCount != 1 {
		t.Fatal("PLUME_LEGACY_TEST_DSN must point to a disposable database seeded with the Django import fixture")
	}

	repo := store.New(pool)
	if err := repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	preflight, err := legacy.Import(ctx, pool, false)
	if err != nil {
		t.Fatal(err)
	}
	if preflight.Mode != "check" || preflight.Counts.Workspaces != 1 || preflight.Counts.Users != 2 ||
		preflight.Counts.Memberships != 2 || preflight.Counts.Assets != 4 || preflight.Counts.Activities != 2 ||
		preflight.Counts.Checks != 4 || preflight.Counts.Evidence != 3 || preflight.Counts.Events != 12 ||
		preflight.Counts.Requirements != 14 || preflight.Counts.NewRequirements != 0 {
		t.Fatalf("unexpected preflight: %+v", preflight)
	}
	var copied bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.workspaces WHERE django_id IS NOT NULL)
		OR EXISTS(SELECT FROM plume.django_import)`).Scan(&copied); err != nil || copied {
		t.Fatal("read-only preflight changed the Go schema")
	}

	if _, err := pool.Exec(ctx, `INSERT INTO plume.workspaces (slug, name) VALUES ($1, 'Conflicting Go workspace')`, slug); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Import(ctx, pool, true); err == nil || !strings.Contains(err.Error(), "1 workspace slugs") {
		t.Fatalf("workspace conflict was not rejected: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM plume.workspaces WHERE slug = $1 AND name = 'Conflicting Go workspace'`, slug); err != nil {
		t.Fatal(err)
	}

	// Only an exact match in the registered catalog is a rule, never free-form
	// business text supplied by a previous installation.
	if _, err := pool.Exec(ctx, `INSERT INTO public.governance_requirement(code,title,citation,source_url,summary)
		VALUES ('X99','fixture','fixture','https://example.invalid','private-history-marker')`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Import(ctx, pool, false); err == nil || !strings.Contains(err.Error(), "unregistered") || strings.Contains(err.Error(), "private-history-marker") {
		t.Fatal("unregistered legacy rule passed preflight or exposed its content")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM public.governance_requirement WHERE code='X99'`); err != nil {
		t.Fatal(err)
	}
	const privateUser = "private-history-marker@example.invalid"
	if _, err := pool.Exec(ctx, "UPDATE public.auth_user SET username=$1 WHERE username=$2", privateUser, owner); err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		if _, err := legacy.Import(ctx, pool, apply); err == nil || !strings.Contains(err.Error(), "alias") || strings.Contains(err.Error(), privateUser) {
			t.Fatal("sensitive management identifier accepted or disclosed")
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE public.auth_user SET username=$1 WHERE username=$2", owner, privateUser); err != nil {
		t.Fatal(err)
	}

	// Exercise rollback after users, assets and checks have already been inserted.
	var evidenceID int64
	var summary string
	if err := pool.QueryRow(ctx, "SELECT id, summary FROM public.governance_evidence ORDER BY id LIMIT 1").
		Scan(&evidenceID, &summary); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE public.governance_evidence SET summary = '' WHERE id = $1", evidenceID); err != nil {
		t.Fatal(err)
	}
	_, failedApply := legacy.Import(ctx, pool, true)
	if _, err := pool.Exec(ctx, "UPDATE public.governance_evidence SET summary = $1 WHERE id = $2", summary, evidenceID); err != nil {
		t.Fatal(err)
	}
	if failedApply == nil || !strings.Contains(failedApply.Error(), "copy Django evidence") {
		t.Fatalf("late evidence constraint did not fail the import: %v", failedApply)
	}
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.users WHERE django_id IS NOT NULL)
		OR EXISTS(SELECT FROM plume.workspaces WHERE django_id IS NOT NULL)
		OR EXISTS(SELECT FROM plume.checks WHERE django_id IS NOT NULL)
		OR EXISTS(SELECT FROM plume.django_import)`).Scan(&copied); err != nil || copied {
		t.Fatal("partial imported records remained after a late constraint failure")
	}

	if _, err := pool.Exec(ctx, `
		WITH users AS (
			INSERT INTO public.auth_user (
				username, password, is_active, is_superuser, is_staff, first_name, last_name, email, date_joined
			) VALUES ($1, 'test-placeholder', false, false, false, '', '', '', clock_timestamp()),
			         ($2, '!test-unusable-marker', true, false, false, '', '', '', clock_timestamp())
			RETURNING id
		)
		INSERT INTO public.governance_membership (workspace_id, user_id, role)
		SELECT w.id, u.id, 'viewer' FROM public.governance_workspace w CROSS JOIN users u WHERE w.slug = $3
	`, inactive, unusable, slug); err != nil {
		t.Fatal(err)
	}
	preflight.Counts.Users += 2
	preflight.Counts.Memberships += 2

	// A backfilled event has the highest source ID but predates the submitted
	// event. The destination uses insertion ID for latest review revision.
	if _, err := pool.Exec(ctx, `
		INSERT INTO public.governance_checkevent (control_check_id, action, actor_id, note, created_at)
		SELECT c.id, 'submitted', c.created_by_id, 'Legacy backfill', c.created_at - interval '1 second'
		FROM public.governance_check c WHERE c.status = 'in_review'
	`); err != nil {
		t.Fatal(err)
	}
	preflight.Counts.Events++
	const marker = "private-history-marker"
	if _, err := pool.Exec(ctx, `
		UPDATE public.governance_asset SET name='private-history-marker'||id,system='private-history-marker',
			description='private-history-marker',classification_basis='private-history-marker',owner_team='private-history-marker';
		UPDATE public.governance_activity SET name='private-history-marker'||id,purpose='private-history-marker',
			recipient='private-history-marker',region='private-history-marker',retention_policy='private-history-marker';
		UPDATE public.governance_check SET owner_team='private-history-marker',note='private-history-marker';
		UPDATE public.governance_evidence SET source_system='private-history-marker',source_record='private-history-marker'||id,summary='private-history-marker';
		UPDATE public.governance_checkevent SET note='private-history-marker' WHERE note<>'Legacy backfill'`); err != nil {
		t.Fatal(err)
	}
	applied, err := legacy.Import(ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Mode != "applied" || applied.CompletedAt == nil || applied.Counts != preflight.Counts {
		t.Fatalf("unexpected apply report: %+v", applied)
	}
	if contract, e := repo.TenantContract(ctx, slug); e != nil || contract.ExpectedRevision != 1 || contract.Suspended {
		t.Fatalf("imported workspace did not retain its original slug and active plan: %v", e)
	}
	repeated, err := legacy.Import(ctx, pool, true)
	if err != nil || repeated.Mode != "already-applied" || repeated.Counts != applied.Counts ||
		repeated.CompletedAt == nil || !repeated.CompletedAt.Equal(*applied.CompletedAt) {
		t.Fatalf("unexpected repeated import: %+v %v", repeated, err)
	}

	for _, table := range []string{"assets", "activities", "checks", "check_evidence", "check_events"} {
		var copiedText bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM plume."+table+" p WHERE p.django_id IS NOT NULL AND strpos(to_jsonb(p)::text,$1)>0)", marker).Scan(&copiedText); err != nil || copiedText {
			t.Fatalf("legacy %s copied original text or could not be verified: %v", table, err)
		}
	}

	for _, item := range []struct {
		kind, query string
	}{
		{"assets", `SELECT count(*) FROM public.governance_asset d
			LEFT JOIN plume.assets p ON p.django_id = d.id
			WHERE (p.name,p.system,p.category,p.business_level,p.statutory_category,p.classification_basis,p.owner_team,p.description,p.created_at)
			IS DISTINCT FROM ('历史资产 #'||d.id,'Django',d.category,d.business_level,d.statutory_category,'已登记分类依据','未登记责任组','',d.created_at)`},
		{"activities", `SELECT count(*) FROM public.governance_activity d
			LEFT JOIN plume.activities p ON p.django_id = d.id LEFT JOIN plume.assets a ON a.id = p.asset_id
			WHERE (a.django_id,p.name,p.kind,p.purpose,p.recipient,p.region,p.retention_policy,p.created_at)
			IS DISTINCT FROM (d.asset_id,'历史活动 #'||d.id,d.kind,'已登记','已登记','已登记','已登记',d.created_at)`},
		{"checks", `SELECT count(*) FROM public.governance_check d
			JOIN public.governance_requirement r ON r.id = d.requirement_id
			LEFT JOIN plume.checks p ON p.django_id = d.id LEFT JOIN plume.assets a ON a.id = p.asset_id
			LEFT JOIN plume.users c ON c.id = p.created_by LEFT JOIN plume.users s ON s.id = p.submitted_by
			WHERE (a.django_id,p.requirement_code,p.owner_team,p.note,p.status,c.django_id,s.django_id,p.created_at,p.updated_at)
			IS DISTINCT FROM (d.asset_id,r.code,'未登记责任组','历史检查',d.status,d.created_by_id,d.submitted_by_id,d.created_at,d.updated_at)`},
		{"evidence", `SELECT count(*) FROM public.governance_evidence d
			LEFT JOIN plume.check_evidence p ON p.django_id = d.id LEFT JOIN plume.checks c ON c.id = p.check_id
			LEFT JOIN plume.users u ON u.id = p.created_by
			WHERE (c.django_id,p.kind,p.source_system,p.source_record,p.summary,p.observed_at,u.django_id,p.created_at)
			IS DISTINCT FROM (d.control_check_id,d.kind,'历史来源','recorded',d.kind,d.observed_at,d.created_by_id,d.created_at)`},
		{"events", `SELECT count(*) FROM public.governance_checkevent d
			LEFT JOIN plume.check_events p ON p.django_id = d.id LEFT JOIN plume.checks c ON c.id = p.check_id
			LEFT JOIN plume.users u ON u.id = p.actor_id
			WHERE (c.django_id,p.action,u.django_id,p.note,p.created_at)
			IS DISTINCT FROM (d.control_check_id,d.action,d.actor_id,'',d.created_at)`},
	} {
		var mismatches int
		if err := pool.QueryRow(ctx, item.query).Scan(&mismatches); err != nil || mismatches != 0 {
			t.Fatalf("imported %s differ: %d mismatches, %v", item.kind, mismatches, err)
		}
	}

	reviewerUser, err := repo.FindUser(ctx, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := repo.Membership(ctx, reviewerUser.ID, slug)
	if err != nil || workspace.Role != "reviewer" {
		t.Fatalf("reviewer membership changed: %+v %v", workspace, err)
	}
	checks, err := repo.ListChecks(ctx, workspace.ID, "in_review", 0, 50)
	if err != nil || len(checks) != 1 {
		t.Fatalf("imported review queue incorrect: %+v %v", checks, err)
	}
	detail, err := repo.CheckDetail(ctx, workspace.ID, reviewerUser.ID, checks[0].ID)
	if err != nil || !detail.CanReview || detail.ReviewRevision == 0 {
		t.Fatalf("imported check cannot be independently reviewed: %v", err)
	}
	var backfill bool
	if err := pool.QueryRow(ctx, `SELECT d.note='Legacy backfill' FROM plume.check_events e
		JOIN public.governance_checkevent d ON d.id=e.django_id WHERE e.id=$1`, detail.ReviewRevision).Scan(&backfill); err != nil || backfill {
		t.Fatalf("backfilled event displaced the original review revision: %v", err)
	}

	const password, origin = "Django-fixture-new-password!", "https://scarlet.example"
	handler := httpapi.New(repo, origin, true)
	signIn := func(username string, want int) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"username": username, "password": password})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, origin+"/api/v1/session", strings.NewReader(string(body)))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("unexpected response during imported login: got %d, want %d", response.Code, want)
		}
	}
	signIn(owner, http.StatusUnauthorized)
	hash, err := httpapi.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.ActivateUser(ctx, pool, owner, hash); err != nil {
		t.Fatal(err)
	}
	if err := legacy.ActivateUser(ctx, pool, owner, hash); err == nil {
		t.Fatal("import activation could reset an already active user")
	}
	signIn(owner, http.StatusNoContent)
	signIn(reviewer, http.StatusUnauthorized)
	for _, username := range []string{inactive, unusable} {
		if err := legacy.ActivateUser(ctx, pool, username, hash); err == nil {
			t.Fatal("an ineligible imported user was activated")
		}
		signIn(username, http.StatusUnauthorized)
	}
}
