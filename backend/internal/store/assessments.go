package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

type assessmentRecord struct {
	AssessmentDetail
	ActivityDigest string
	FactsDigest    string
	EditorIDs      []int64
	CheckIDs       []int64
	Frozen         json.RawMessage
}

const assessmentBasis = "报告采用所列模板版本、活动快照、答题及来源证据。适用性和法规义务按实际业务条件核验，组织治理建议在题目中单独标记。"

// Only a system-owned template may contribute display text to a result.
const assessmentFrom = ` FROM plume.assessments a JOIN plume.check_templates t ON t.id=a.template_revision_id AND (t.workspace_id IS NULL OR t.workspace_id=a.workspace_id)`
const assessmentSummaryColumns = `a.id,a.kind,CASE WHEN t.workspace_id IS NULL THEN t.title ELSE '专项评估模板 #'||t.id::text END,a.status,a.activity_id,a.template_revision_id,a.creator_id,a.updated_at,a.due_at,a.stale`

const assessmentSelect = "SELECT " + assessmentSummaryColumns + `,
 a.revision,COALESCE(a.reviewer_id,0),a.review_note,a.activity_snapshot,a.facts,a.answers,a.reassessment_pending,a.facts_refreshed_at,a.refresh_minutes,a.refresh_mode,a.next_refresh_at,a.worker_failures,a.worker_retry_at,
 a.activity_digest,a.facts_digest,a.editor_ids,a.check_ids,a.frozen_report,a.auto_reassessment,a.reassessment_days,
 COALESCE((SELECT successor_id FROM plume.assessment_reassessment_tasks WHERE assessment_id=a.id),0),
 COALESCE((SELECT assessment_id FROM plume.assessment_reassessment_tasks WHERE successor_id=a.id),0)
` + assessmentFrom

func scanAssessment(row pgx.Row) (assessmentRecord, error) {
	var r assessmentRecord
	err := row.Scan(&r.ID, &r.Kind, &r.Title, &r.Status, &r.ActivityID, &r.TemplateRevisionID, &r.CreatorID, &r.UpdatedAt, &r.DueAt, &r.Stale,
		&r.Revision, &r.ReviewerID, &r.ReviewNote, &r.Activity, &r.Facts, &r.Answers, &r.ReassessmentPending, &r.FactsRefreshedAt, &r.RefreshMinutes, &r.RefreshMode, &r.NextRefreshAt, &r.WorkerFailures, &r.WorkerRetryAt,
		&r.ActivityDigest, &r.FactsDigest, &r.EditorIDs, &r.CheckIDs, &r.Frozen, &r.AutoReassessment, &r.ReassessmentDays, &r.ReassessmentID, &r.ReassessesID)
	if r.CreatorID > 0 {
		r.Creator = fmt.Sprintf("用户 #%d", r.CreatorID)
	}
	if r.ReviewerID > 0 {
		r.Reviewer = fmt.Sprintf("用户 #%d", r.ReviewerID)
	}
	return r, storeError(err)
}
func readAssessmentRecord(ctx context.Context, tx pgx.Tx, workspaceID, id int64, lock bool) (assessmentRecord, error) {
	query := assessmentSelect + ` WHERE a.workspace_id=$1 AND a.id=$2`
	if lock {
		query += " FOR UPDATE OF a"
	}
	return scanAssessment(tx.QueryRow(ctx, query, workspaceID, id))
}
func assessmentFactsDigest(facts []AssessmentFact) string {
	values := make([][4]string, 0, len(facts))
	for _, f := range facts {
		values = append(values, [4]string{f.Key, f.State, f.Value, f.Source})
	}
	return assessmentDigest(values)
}
func readAssessmentDetail(ctx context.Context, tx pgx.Tx, workspaceID, actorID int64, r assessmentRecord, role string) (AssessmentDetail, error) {
	detail := r.AssessmentDetail
	var err error
	detail.Template, err = readAssessmentTemplate(ctx, tx, workspaceID, detail.TemplateRevisionID)
	if err != nil {
		return detail, err
	}
	actual, err := scanActivity(tx.QueryRow(ctx, activitySelect+` WHERE p.workspace_id=$1 AND p.id=$2`, workspaceID, detail.ActivityID))
	if err != nil {
		return detail, err
	}
	if !assessmentNote(detail.ReviewNote) {
		detail.ReviewNote = ""
	}
	detail.Answers = resultAnswers(detail.Template, detail.Answers)
	detail.Facts = resultFacts(detail.Facts)
	detail.Activity = resultActivity(detail.Activity)
	detail.Stale = detail.Stale || !matchesAssessmentActivity(actual, r.ActivityDigest)
	detail.Checks = []AssessmentCheck{}
	rows, err := tx.Query(ctx, `SELECT id,requirement_code,status FROM plume.checks WHERE workspace_id=$1 AND id=ANY($2::bigint[]) ORDER BY id`, workspaceID, r.CheckIDs)
	if err != nil {
		return detail, err
	}
	detail.Checks, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (AssessmentCheck, error) {
		var c AssessmentCheck
		err := row.Scan(&c.ID, &c.RequirementCode, &c.Status)
		return c, err
	})
	if err != nil {
		return detail, err
	}
	selectedEvidence := []int64{}
	for _, answer := range detail.Answers {
		selectedEvidence = append(selectedEvidence, answer.EvidenceIDs...)
	}
	rows, err = tx.Query(ctx, `SELECT e.id,c.id,e.kind,e.observed_at FROM plume.check_evidence e JOIN plume.checks c ON c.id=e.check_id
 WHERE c.workspace_id=$1 AND c.asset_id=$2 AND (c.activity_id=$3 OR c.activity_id IS NULL) ORDER BY (e.id=ANY($4::bigint[])) DESC,e.id DESC LIMIT 201`, workspaceID, detail.Activity.AssetID, detail.ActivityID, selectedEvidence)
	if err != nil {
		return detail, err
	}
	detail.Evidence, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (AssessmentEvidence, error) {
		var e AssessmentEvidence
		err := row.Scan(&e.ID, &e.CheckID, &e.Kind, &e.ObservedAt)
		if !resultEvidenceKind(e.Kind) {
			e.Kind = "other"
		}
		return e, err
	})
	if err != nil {
		return detail, err
	}
	if len(detail.Evidence) > 200 {
		detail.Evidence = detail.Evidence[:200]
		detail.EvidenceTruncated = true
	}
	rows, err = tx.Query(ctx, `SELECT e.id,e.action,COALESCE(e.actor_id,0),e.note,e.created_at FROM plume.assessment_events e WHERE e.assessment_id=$1 ORDER BY e.id DESC LIMIT 100`, detail.ID)
	if err != nil {
		return detail, err
	}
	detail.Events, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (AssessmentEvent, error) {
		var e AssessmentEvent
		err := row.Scan(&e.ID, &e.Action, &e.ActorID, &e.Note, &e.CreatedAt)
		e = assessmentResultEvent(e)
		if e.ActorID > 0 {
			e.Actor = fmt.Sprintf("用户 #%d", e.ActorID)
		} else {
			e.Actor = "system"
		}
		return e, err
	})
	if err != nil {
		return detail, err
	}
	detail.AutomaticApplicability = automaticAssessmentApplicability(detail.Kind, detail.Activity)
	detail.Gaps, detail.Risks, detail.Applicability = evaluateAssessment(detail)
	detail.CanEdit = checkEditor(role) && (detail.Status == "draft" || detail.Status == "needs_work")
	detail.CanReview = (role == "owner" || role == "reviewer") && detail.Status == "submitted" && actorID != detail.CreatorID && !slices.Contains(r.EditorIDs, actorID)
	if detail.CanReview {
		var contributed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plume.check_evidence e JOIN plume.checks c ON c.id=e.check_id WHERE c.workspace_id=$1 AND e.created_by=$2 AND (e.id=ANY($3::bigint[]) OR c.id=ANY($4::bigint[])))`, workspaceID, actorID, selectedEvidence, r.CheckIDs).Scan(&contributed); err != nil {
			return detail, err
		}
		detail.CanReview = !contributed
	}
	detail.CanApprove = detail.CanReview && !detail.Stale && len(detail.Gaps) == 0 && len(detail.Risks) == 0
	detail.Basis = assessmentBasis
	return detail, nil
}
func assessmentResultEvent(e AssessmentEvent) AssessmentEvent {
	e.Actor = ""
	e.Action = resultEnum(e.Action, "created", "answers_saved", "submit", "return", "approve", "stale", "refresh_policy_changed", "reassessment_prepared", "reassessment_resolved")
	if !assessmentNote(e.Note) && !(e.Action == "stale" && (e.Note == "activity_changed" || e.Note == "facts_or_activity_changed")) {
		e.Note = ""
	}
	return e
}

func storedAssessmentSnapshot(d AssessmentDetail) AssessmentDetail {
	d = assessmentReportSnapshot(d)
	// The published template revision is immutable and can be joined on export.
	d.Template = AssessmentTemplate{ID: d.TemplateRevisionID}
	d.Title = ""
	for i := range d.Gaps {
		d.Gaps[i].Title = ""
	}
	for i := range d.Risks {
		d.Risks[i].Title = ""
	}
	return d
}

func assessmentReportSnapshot(detail AssessmentDetail) AssessmentDetail {
	detail.Answers = resultAnswers(detail.Template, detail.Answers)
	detail.Facts = resultFacts(detail.Facts)
	detail.Activity = resultActivity(detail.Activity)
	if !assessmentNote(detail.ReviewNote) {
		detail.ReviewNote = ""
	}
	detail.Creator = ""
	detail.Reviewer = ""
	for i, e := range detail.Events {
		detail.Events[i] = assessmentResultEvent(e)
	}
	for i := range detail.Checks {
		c := &detail.Checks[i]
		c.OwnerTeam = ""
		c.Status = reportCheckStatus(c.Status)
		c.RequirementCode = resultEnum(c.RequirementCode, "G01", "G02", "G03", "G04", "G05", "I01", "I03", "I05", "P01", "P04", "P05", "T01", "T03", "X01")
	}
	selected := map[int64]bool{}
	for _, answer := range detail.Answers {
		for _, id := range answer.EvidenceIDs {
			selected[id] = true
		}
	}
	evidence := []AssessmentEvidence{}
	for _, record := range detail.Evidence {
		if selected[record.ID] {
			if !resultEvidenceKind(record.Kind) {
				record.Kind = "other"
			}
			evidence = append(evidence, AssessmentEvidence{ID: record.ID, CheckID: record.CheckID, Kind: record.Kind, ObservedAt: record.ObservedAt})
		}
	}
	detail.Evidence = evidence
	detail.EvidenceTruncated = false
	detail.CanEdit = false
	detail.CanReview = false
	detail.CanApprove = false
	detail.Title = assessmentTitle(detail.Template)
	detail.Basis = assessmentBasis
	detail.AutomaticApplicability = automaticAssessmentApplicability(detail.Kind, detail.Activity)
	detail.Gaps, detail.Risks, detail.Applicability = evaluateAssessment(detail)
	if !detail.Template.BuiltIn {
		// Recompute gaps with the adopted questions first, then replace workspace
		// question labels and keys by positions in the same immutable revision.
		for i := range detail.Gaps {
			for n, q := range detail.Template.Questions {
				if q.Key == detail.Gaps[i].Key {
					detail.Gaps[i].Key = fmt.Sprintf("question:%d", n+1)
					detail.Gaps[i].Title = fmt.Sprintf("题目 %d", n+1)
					break
				}
			}
		}
		detail.Answers = storedAssessmentAnswers(detail.Template, detail.Answers)
		detail.Template = assessmentTemplateReferences(detail.Template)
	}

	return detail
}
func automaticAssessmentApplicability(kind string, activity Activity) AssessmentApplicability {
	result := AssessmentApplicability{State: "unknown", Reason: "现有采集无法确认全部业务与法律触发条件，需取证核验。", Source: "business_fact"}
	if kind == "ai" && activity.Kind == "ai" || kind == "cross_border" && activity.Kind == "cross_border" {
		result = AssessmentApplicability{State: "applicable", Reason: "登记的处理活动类型符合该专项评估范围；具体法定义务仍按各题条件核验。", Source: "activity", Record: fmt.Sprint(activity.ID)}
	}
	return result
}
func initialAssessmentAnswers(t AssessmentTemplate, activity Activity, facts []AssessmentFact) []AssessmentAnswer {
	answers := []AssessmentAnswer{}
	for _, q := range t.Questions {
		if q.Key == "applicable" && q.Kind == "single" && slices.Contains(q.Options, "yes") && automaticAssessmentApplicability(t.Kind, activity).State == "applicable" {
			answers = append(answers, AssessmentAnswer{Key: q.Key, Value: "yes", Note: "activity_scope"})
		}
		if q.Kind == "text" && hasResultFact(q.FactKey, facts) {
			answers = append(answers, AssessmentAnswer{Key: q.Key, Value: "source_ref"})
		}
	}
	return answers
}
func hasResultFact(key string, facts []AssessmentFact) bool {
	return key != "" && slices.ContainsFunc(facts, func(f AssessmentFact) bool { return f.Key == key && f.State == "known" })
}
func evaluateAssessment(d AssessmentDetail) ([]AssessmentGap, []AssessmentGap, string) {
	gaps, risks := []AssessmentGap{}, []AssessmentGap{}
	machineApplicable := (d.Kind == "ai" && d.Activity.Kind == "ai") || (d.Kind == "cross_border" && d.Activity.Kind == "cross_border")
	answers := map[string]AssessmentAnswer{}
	for _, a := range d.Answers {
		answers[a.Key] = a
	}
	applicable := "unknown"
	gate := answers["applicable"]
	if gate.Value == "yes" {
		applicable = "applicable"
	}
	hasReason := gate.Note == "scope_excluded" && slices.ContainsFunc(d.Answers, func(a AssessmentAnswer) bool { return len(a.EvidenceIDs) > 0 })
	if gate.Value == "no" && hasReason {
		applicable = "not_applicable"
		if machineApplicable {
			risks = append(risks, AssessmentGap{Key: "applicable", Title: "适用性与登记事实冲突", Reason: "活动类型与不适用答复不一致，需要先纠正活动范围或核验结论。"})
		}
	}
	if gate.Value == "no" && !hasReason {
		gaps = append(gaps, AssessmentGap{Key: "applicable", Title: "适用性依据", Reason: "不适用结论需要填写具体理由和证据引用。"})
	}
	for _, q := range d.Template.Questions {
		if !q.Required {
			continue
		}
		if applicable == "not_applicable" && q.Key != "applicable" && q.Kind != "evidence" {
			continue
		}
		a, exists := answers[q.Key]
		missing := !exists
		switch q.Kind {
		case "single":
			missing = missing || a.Value == "" || a.Value == "unknown"
		case "multi":
			missing = missing || len(a.Values) == 0 || slices.Contains(a.Values, "unknown")
		case "text":
			missing = missing || len(a.EvidenceIDs) == 0 && !(a.Value == "source_ref" && hasResultFact(q.FactKey, d.Facts))
		case "number":
			missing = missing || a.Number == nil
		case "evidence":
			missing = missing || len(a.EvidenceIDs) == 0
		}
		if missing {
			gaps = append(gaps, AssessmentGap{Key: q.Key, Title: q.Title, Reason: "缺少经核验的业务答复或取证记录。"})
		}
	}
	for _, c := range d.Checks {
		if c.Status != "verified" {
			risks = append(risks, AssessmentGap{Key: fmt.Sprint(c.ID), Title: "关联整改检查", Reason: "检查尚未完成独立复核。"})
		}
	}
	return gaps, risks, applicable
}
func (s *Store) ListAssessments(ctx context.Context, workspaceID, actorID int64, kind, status string) ([]Assessment, error) {
	return s.ListScopedAssessments(ctx, workspaceID, actorID, kind, status, 0, 0)
}
func (s *Store) ListScopedAssessments(ctx context.Context, workspaceID, actorID int64, kind, status string, assetID, activityID int64) ([]Assessment, error) {
	return s.ListAssessmentPage(ctx, workspaceID, actorID, kind, status, assetID, activityID, 0, 100)
}

func (s *Store) ListAssessmentPage(ctx context.Context, workspaceID, actorID int64, kind, status string, assetID, activityID, before int64, limit int) ([]Assessment, error) {
	if assetID < 0 || activityID < 0 || before < 0 || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	if kind != "" && !validAssessmentKind(kind) {
		return nil, ErrInvalid
	}
	if status != "" && !slices.Contains([]string{"draft", "submitted", "needs_work", "approved"}, status) {
		return nil, ErrInvalid
	}
	maxID := int64(math.MaxInt64)
	if before > 0 {
		maxID = before - 1
	}
	result := []Assessment{}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, workspaceID, actorID, false); err != nil {
			return err
		}
		var assetExists bool
		var activityAssetID int64
		if err := tx.QueryRow(ctx, `SELECT ($2=0::bigint OR EXISTS(SELECT 1 FROM plume.assets WHERE workspace_id=$1 AND id=$2)), COALESCE((SELECT asset_id FROM plume.activities WHERE workspace_id=$1 AND id=$3),0)`, workspaceID, assetID, activityID).Scan(&assetExists, &activityAssetID); err != nil {
			return err
		}
		if !assetExists || activityID > 0 && activityAssetID == 0 {
			return ErrNotFound
		}
		if assetID > 0 && activityID > 0 && activityAssetID != assetID {
			return ErrInvalid
		}
		rows, err := tx.Query(ctx, `SELECT `+assessmentSummaryColumns+assessmentFrom+` WHERE a.workspace_id=$1 AND ($2='' OR a.kind=$2) AND ($3='' OR a.status=$3) AND ($4=0::bigint OR a.activity_id=$4) AND ($5=0::bigint OR EXISTS(SELECT 1 FROM plume.activities p WHERE p.workspace_id=a.workspace_id AND p.id=a.activity_id AND p.asset_id=$5)) AND a.id<=$6 ORDER BY a.id DESC LIMIT $7`, workspaceID, kind, status, activityID, assetID, maxID, limit)
		if err != nil {
			return err
		}
		result, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Assessment, error) {
			var item Assessment
			err := row.Scan(&item.ID, &item.Kind, &item.Title, &item.Status, &item.ActivityID, &item.TemplateRevisionID, &item.CreatorID, &item.UpdatedAt, &item.DueAt, &item.Stale)
			return item, err
		})
		return err
	})
	return result, storeError(err)
}
func (s *Store) Assessment(ctx context.Context, workspaceID, actorID, id int64) (AssessmentDetail, error) {
	var result AssessmentDetail
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, workspaceID, actorID, false)
		if err != nil {
			return err
		}
		r, err := readAssessmentRecord(ctx, tx, workspaceID, id, false)
		if err != nil {
			return err
		}
		result, err = readAssessmentDetail(ctx, tx, workspaceID, actorID, r, role)
		return err
	})
	return result, storeError(err)
}
func (s *Store) CreateAssessment(ctx context.Context, workspaceID, actorID int64, in AssessmentInput) (AssessmentDetail, error) {
	if in.ActivityID < 1 || in.TemplateRevisionID < 1 || in.DueAt.IsZero() || in.DueAt.Before(time.Now().Add(-time.Minute)) {
		return AssessmentDetail{}, ErrInvalid
	}
	if in.RefreshMode == "" {
		in.RefreshMode = "automatic"
	}
	if in.RefreshMode != "automatic" && in.RefreshMode != "interval" {
		return AssessmentDetail{}, ErrInvalid
	}
	if in.RefreshMinutes == 0 {
		in.RefreshMinutes = 1440
	}
	if in.RefreshMinutes < 5 || in.RefreshMinutes > 43200 {
		return AssessmentDetail{}, ErrInvalid
	}
	var id int64
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, workspaceID, actorID, true)
		if err != nil {
			return err
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		template, err := readAssessmentTemplate(ctx, tx, workspaceID, in.TemplateRevisionID)
		if err != nil {
			return err
		}
		if template.State != "published" || (in.Title != "" && in.Title != template.Title) {
			return ErrInvalid
		}
		if err := lockAssessmentActivityCreation(ctx, tx, workspaceID, in.ActivityID); err != nil {
			return err
		}
		activity, err := scanActivity(tx.QueryRow(ctx, activitySelect+` WHERE p.workspace_id=$1 AND p.id=$2 FOR SHARE OF p`, workspaceID, in.ActivityID))
		if err != nil {
			return err
		}
		facts, err := assessmentFacts(ctx, tx, workspaceID, activity)
		facts = resultFacts(facts)
		if err != nil {
			return err
		}
		id, err = insertAssessmentDraft(ctx, tx, workspaceID, actorID, template, activity, facts, in.DueAt, in.RefreshMinutes, in.RefreshMode, 7)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO plume.assessment_events(assessment_id,actor_id,action)VALUES($1,$2,'created')`, id, actorID)
		return err
	})
	if err != nil {
		return AssessmentDetail{}, storeError(err)
	}
	return s.Assessment(ctx, workspaceID, actorID, id)
}
func validateAssessmentAnswers(template AssessmentTemplate, answers []AssessmentAnswer) bool {
	if len(answers) > len(template.Questions) {
		return false
	}
	questions := map[string]AssessmentQuestion{}
	for _, q := range template.Questions {
		questions[q.Key] = q
	}
	seen := map[string]bool{}
	evidenceRefs := map[int64]bool{}
	for _, a := range answers {
		q, exists := questions[a.Key]
		if !exists || seen[a.Key] || !assessmentNote(a.Note) || len(a.EvidenceIDs) > 25 {
			return false
		}
		seen[a.Key] = true
		switch q.Kind {
		case "single":
			if a.Value != "" && !slices.Contains(q.Options, a.Value) {
				return false
			}
			if len(a.Values) > 0 || a.Number != nil || len(a.EvidenceIDs) > 0 {
				return false
			}
		case "multi":
			if a.Value != "" || a.Number != nil || len(a.EvidenceIDs) > 0 || len(a.Values) > len(q.Options) {
				return false
			}
			opts := map[string]bool{}
			for _, v := range a.Values {
				if !slices.Contains(q.Options, v) || opts[v] {
					return false
				}
				opts[v] = true
			}
		case "text":
			if (a.Value != "" && (a.Value != "source_ref" || q.FactKey == "")) || a.Number != nil || len(a.Values) > 0 {
				return false
			}
		case "number":
			if a.Value != "" || len(a.Values) > 0 || len(a.EvidenceIDs) > 0 {
				return false
			}
			if a.Number != nil && (math.IsNaN(*a.Number) || math.IsInf(*a.Number, 0) || *a.Number < 0 || *a.Number > 1e15 || q.Key == "subject_count" && math.Trunc(*a.Number) != *a.Number) {
				return false
			}
		case "evidence":
			if a.Value != "" || a.Number != nil || len(a.Values) > 0 {
				return false
			}

		default:
			return false
		}
		ids := map[int64]bool{}
		for _, id := range a.EvidenceIDs {
			if id < 1 || ids[id] {
				return false
			}
			ids[id] = true
			evidenceRefs[id] = true
			if len(evidenceRefs) > 100 {
				return false
			}
		}
	}
	return true
}

func refreshAssessmentFacts(ctx context.Context, tx pgx.Tx, workspaceID, actorID, id int64, acknowledge bool) error {
	r, err := readAssessmentRecord(ctx, tx, workspaceID, id, true)
	if err != nil {
		return err
	}
	activity, err := scanActivity(tx.QueryRow(ctx, activitySelect+` WHERE p.workspace_id=$1 AND p.id=$2 FOR SHARE OF p`, workspaceID, r.ActivityID))
	if err != nil {
		return err
	}
	facts, err := assessmentFacts(ctx, tx, workspaceID, activity)
	legacyFactsMatch := r.FactsDigest == assessmentFactsDigest(facts)
	facts = resultFacts(facts)
	if err != nil {
		return err
	}
	activityChanged := !matchesAssessmentActivity(activity, r.ActivityDigest)
	factsChanged := !legacyFactsMatch && assessmentFactsDigest(facts) != r.FactsDigest
	oldStale := r.Stale
	editable := r.Status == "draft" || r.Status == "needs_work"
	if acknowledge && !editable {
		return ErrConflict
	}
	if editable && (acknowledge || !activityChanged) {
		r.Facts = facts
		r.FactsDigest = assessmentFactsDigest(facts)
		if acknowledge {
			r.Activity = resultActivity(activity)
			r.ActivityDigest = assessmentActivityDigest(activity)
			r.Stale = false
			r.ReassessmentPending = false
			if activityChanged {
				r.Answers = []AssessmentAnswer{}
				r.CheckIDs = []int64{}
			}
		}
	} else if !r.Stale && (activityChanged || factsChanged) {
		r.Stale = true
		r.ReassessmentPending = true
	}
	if r.Stale && !oldStale {
		if _, err := tx.Exec(ctx, `INSERT INTO plume.assessment_reassessment_tasks(assessment_id,reason)VALUES($1,'facts_or_activity_changed')ON CONFLICT(assessment_id)DO UPDATE SET state='pending',reason=excluded.reason,resolved_at=NULL`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO plume.assessment_events(assessment_id,actor_id,action,note)VALUES($1,NULLIF($2::bigint,0),'stale','facts_or_activity_changed')`, id, actorID); err != nil {
			return err
		}
	}
	if acknowledge {
		if !slices.Contains(r.EditorIDs, actorID) {
			r.EditorIDs = append(r.EditorIDs, actorID)
		}
		if _, err := tx.Exec(ctx, `UPDATE plume.assessment_reassessment_tasks SET state='resolved',resolved_at=clock_timestamp()WHERE assessment_id=$1`, id); err != nil {
			return err
		}
	}
	if !editable {
		if actorID == 0 && r.Status == "approved" && r.AutoReassessment && r.ReassessmentPending && r.ReassessmentID == 0 {
			if err = prepareReassessment(ctx, tx, workspaceID, r, activity, facts); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE plume.assessments SET stale=$3,reassessment_pending=$4,worker_retry_at=NULL,worker_failures=0,next_refresh_at=clock_timestamp()+make_interval(mins=>refresh_minutes),facts_refreshed_at=clock_timestamp(),revision=revision+CASE WHEN $3 AND NOT stale THEN 1 ELSE 0 END WHERE workspace_id=$1 AND id=$2`, workspaceID, id, r.Stale, r.ReassessmentPending)
		if err == nil && r.RefreshMode == "automatic" {
			err = boundAssessmentFreshness(ctx, tx, workspaceID, id, activity.AssetID)
		}
		return err
	}
	t, err := readAssessmentTemplate(ctx, tx, workspaceID, r.TemplateRevisionID)
	if err != nil {
		return err
	}
	r.Answers = storedAssessmentAnswers(t, r.Answers)
	r.Activity = resultActivity(r.Activity)
	r.Facts = resultFacts(r.Facts)
	_, err = tx.Exec(ctx, `UPDATE plume.assessments SET activity_snapshot=$3,activity_digest=$4,facts=$5,facts_digest=$6,answers=$7,check_ids=$8,editor_ids=$12,
 stale=$9,reassessment_pending=$10,revision=revision+CASE WHEN $11 THEN 1 ELSE 0 END,facts_refreshed_at=clock_timestamp(),worker_retry_at=NULL,worker_failures=0,next_refresh_at=clock_timestamp()+make_interval(mins=>refresh_minutes),updated_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2`, workspaceID, id, r.Activity, r.ActivityDigest, r.Facts, r.FactsDigest, r.Answers, r.CheckIDs, r.Stale, r.ReassessmentPending, activityChanged || factsChanged || acknowledge, r.EditorIDs)
	if err == nil && r.RefreshMode == "automatic" {
		err = boundAssessmentFreshness(ctx, tx, workspaceID, id, activity.AssetID)
	}
	return err
}
func (s *Store) RefreshAssessment(ctx context.Context, workspaceID, actorID, id int64) (AssessmentDetail, error) {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, workspaceID, actorID, true)
		if err != nil {
			return err
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		return refreshAssessmentFacts(ctx, tx, workspaceID, actorID, id, true)
	})
	if err != nil {
		return AssessmentDetail{}, storeError(err)
	}
	return s.Assessment(ctx, workspaceID, actorID, id)
}
func (s *Store) SaveAssessmentAnswers(ctx context.Context, workspaceID, actorID, id int64, in AssessmentAnswersInput) (AssessmentDetail, error) {
	if len(in.CheckIDs) > 25 {
		return AssessmentDetail{}, ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, workspaceID, actorID, true)
		if err != nil {
			return err
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		r, err := readAssessmentRecord(ctx, tx, workspaceID, id, true)
		if err != nil {
			return err
		}
		if r.Revision != in.Revision || r.Status != "draft" && r.Status != "needs_work" || r.Stale {
			return ErrConflict
		}
		activity, err := scanActivity(tx.QueryRow(ctx, activitySelect+` WHERE p.workspace_id=$1 AND p.id=$2 FOR SHARE OF p`, workspaceID, r.ActivityID))
		if err != nil {
			return err
		}
		if !matchesAssessmentActivity(activity, r.ActivityDigest) {
			return ErrConflict
		}
		template, err := readAssessmentTemplate(ctx, tx, workspaceID, r.TemplateRevisionID)
		if err != nil {
			return err
		}
		return writeAssessmentAnswers(ctx, tx, workspaceID, actorID, id, in, r, activity, template)
	})
	if err != nil {
		return AssessmentDetail{}, storeError(err)
	}
	return s.Assessment(ctx, workspaceID, actorID, id)
}

// The draft row and its activity are locked and revision-checked by the caller.
// The full-answer and completion paths share evidence, editor and audit rules.
func writeAssessmentAnswers(ctx context.Context, tx pgx.Tx, workspaceID, actorID, id int64, in AssessmentAnswersInput, r assessmentRecord, activity Activity, template AssessmentTemplate) error {
	if len(in.CheckIDs) > 25 {
		return ErrInvalid
	}
	if !validateAssessmentAnswers(template, in.Answers) {
		return ErrInvalid
	}
	for _, answer := range in.Answers {
		if answer.Value == "source_ref" && !slices.ContainsFunc(template.Questions, func(q AssessmentQuestion) bool { return q.Key == answer.Key && hasResultFact(q.FactKey, r.Facts) }) {
			return ErrInvalid
		}
		for _, evidenceID := range answer.EvidenceIDs {
			var exists bool
			err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plume.check_evidence e JOIN plume.checks c ON c.id=e.check_id WHERE e.id=$1 AND c.workspace_id=$2 AND c.asset_id=$3 AND (c.activity_id IS NULL OR c.activity_id=$4))`, evidenceID, workspaceID, activity.AssetID, activity.ID).Scan(&exists)
			if err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
		}
	}
	checks := map[int64]bool{}
	for _, checkID := range in.CheckIDs {
		if checkID < 1 || checks[checkID] {
			return ErrInvalid
		}
		checks[checkID] = true
		var exists bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plume.checks WHERE id=$1 AND workspace_id=$2 AND asset_id=$3 AND (activity_id IS NULL OR activity_id=$4))`, checkID, workspaceID, activity.AssetID, activity.ID).Scan(&exists)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
	}
	if in.CheckIDs == nil {
		in.CheckIDs = []int64{}
	}
	if in.Answers == nil {
		in.Answers = []AssessmentAnswer{}
	}
	if _, err := tx.Exec(ctx, `UPDATE plume.assessments SET answers=$3,check_ids=$4,editor_ids=CASE WHEN $5::bigint=ANY(editor_ids)THEN editor_ids ELSE array_append(editor_ids,$5::bigint)END,revision=revision+1,updated_at=clock_timestamp()WHERE workspace_id=$1 AND id=$2`, workspaceID, id, storedAssessmentAnswers(template, in.Answers), in.CheckIDs, actorID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO plume.assessment_events(assessment_id,actor_id,action)VALUES($1,$2,'answers_saved')`, id, actorID)
	return err
}
func (s *Store) ReviewAssessment(ctx context.Context, workspaceID, actorID, id int64, in AssessmentReviewInput) (AssessmentDetail, error) {
	if !slices.Contains([]string{"submit", "return", "approve"}, in.Action) || !assessmentNote(in.Note) || in.Action == "return" && in.Note == "" {
		return AssessmentDetail{}, ErrInvalid
	}
	var workflowErr error
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, workspaceID, actorID, true)
		if err != nil {
			return err
		}
		if in.Action == "approve" {
			// Lock parent before child, in the same order as activity edits.
			if _, err = tx.Exec(ctx, `SELECT a.id FROM plume.assessments a JOIN plume.assessment_reassessment_tasks t ON t.assessment_id=a.id WHERE a.workspace_id=$1 AND t.successor_id=$2 FOR UPDATE OF a`, workspaceID, id); err != nil {
				return err
			}
		}
		r, err := readAssessmentRecord(ctx, tx, workspaceID, id, true)
		if err != nil {
			return err
		}
		if r.Revision != in.Revision {
			return ErrConflict
		}
		if err := refreshAssessmentFacts(ctx, tx, workspaceID, actorID, id, false); err != nil {
			return err
		}
		r, err = readAssessmentRecord(ctx, tx, workspaceID, id, true)
		if err != nil {
			return err
		}
		d, err := readAssessmentDetail(ctx, tx, workspaceID, actorID, r, role)
		if err != nil {
			return err
		}
		action, status := in.Action, r.Status
		switch in.Action {
		case "submit":
			if !d.CanEdit {
				return ErrForbidden
			}
			if d.Stale {
				workflowErr = ErrConflict
				return nil
			}
			status = "submitted"
		case "return":
			if !d.CanReview {
				return ErrForbidden
			}
			status = "needs_work"
		case "approve":
			if !d.CanReview {
				return ErrForbidden
			}
			if !d.CanApprove {
				workflowErr = ErrConflict
				return nil
			}
			status = "approved"
		}
		reviewer := int64(0)
		if in.Action != "submit" {
			reviewer = actorID
		}
		if _, err := tx.Exec(ctx, `UPDATE plume.assessments SET status=$3,reviewer_id=NULLIF($4::bigint,0),review_note=$5,revision=revision+1,updated_at=clock_timestamp()WHERE workspace_id=$1 AND id=$2`, workspaceID, id, status, reviewer, in.Note); err != nil {
			return err
		}
		r, err = readAssessmentRecord(ctx, tx, workspaceID, id, false)
		if err != nil {
			return err
		}
		d, err = readAssessmentDetail(ctx, tx, workspaceID, actorID, r, role)
		if err != nil {
			return err
		}
		d = storedAssessmentSnapshot(d)
		if _, err := tx.Exec(ctx, `INSERT INTO plume.assessment_events(assessment_id,actor_id,action,note,snapshot)VALUES($1,$2,$3,$4,$5)`, id, actorID, action, in.Note, d); err != nil {
			return err
		}
		if in.Action == "approve" && r.ReassessesID != 0 {
			if err = resolveReassessment(ctx, tx, workspaceID, actorID, r); err != nil {
				return err
			}
		}
		if in.Action == "submit" || in.Action == "approve" {
			_, err = tx.Exec(ctx, `UPDATE plume.assessments SET frozen_report=$3 WHERE workspace_id=$1 AND id=$2`, workspaceID, id, d)
		}
		return err
	})
	if err != nil {
		return AssessmentDetail{}, storeError(err)
	}
	if workflowErr != nil {
		return AssessmentDetail{}, workflowErr
	}
	return s.Assessment(ctx, workspaceID, actorID, id)
}
func (s *Store) AssessmentReport(ctx context.Context, workspaceID, actorID, id int64) (AssessmentDetail, error) {
	var result AssessmentDetail
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, workspaceID, actorID, false)
		if err != nil {
			return err
		}
		r, err := readAssessmentRecord(ctx, tx, workspaceID, id, false)
		if err != nil {
			return err
		}
		live, err := readAssessmentDetail(ctx, tx, workspaceID, actorID, r, role)
		if err != nil {
			return err
		}
		result = live
		if (r.Status == "approved" || r.Status == "submitted") && len(r.Frozen) > 0 {
			// A field absent from an old revision must not inherit today's answer.
			result = AssessmentDetail{}
			if err := json.Unmarshal(r.Frozen, &result); err != nil {
				return err
			}
			result.Template = live.Template
			result.ID = live.ID
			result.Kind = live.Kind
			result.ActivityID = live.ActivityID
			result.TemplateRevisionID = live.TemplateRevisionID
			result.Status = resultEnum(result.Status, "draft", "submitted", "needs_work", "approved")
			result.Stale = live.Stale
			result.ReassessmentPending = live.ReassessmentPending
		}
		result = assessmentReportSnapshot(result)
		return nil
	})
	return result, storeError(err)
}
