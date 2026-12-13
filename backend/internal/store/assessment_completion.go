package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// The completion assistant fills only gaps. It cannot clear existing decisions,
// remove related checks, submit, or review. Positions refer to the frozen template.
type AssessmentCompletion struct {
	Revision   int64                     `json:"revision"`
	Applicable *bool                     `json:"applicable,omitempty"`
	Evidence   []AssessmentEvidenceGroup `json:"evidence,omitempty"`
	Apply      bool                      `json:"apply"`
}

type AssessmentEvidenceGroup struct {
	Questions   []int   `json:"questions"`
	EvidenceIDs []int64 `json:"evidenceIds"`
}

type AssessmentCompletionItem struct {
	Question    int     `json:"question"`
	Kind        string  `json:"kind"`
	EvidenceIDs []int64 `json:"candidateEvidenceIds,omitempty"`
}

type AssessmentCompletionPlan struct {
	Revision      int64                      `json:"revision"`
	Applied       bool                       `json:"applied"`
	Updated       []int                      `json:"updated"`
	Missing       []AssessmentCompletionItem `json:"missing"`
	Risks         int                        `json:"risks"`
	EvidenceSince time.Time                  `json:"evidenceSince"`
	MoreEvidence  bool                       `json:"moreEvidence"`
}

type completionCandidate struct {
	id, check int64
	code      string
}

// Show only IDs of verified evidence scoped to this subject since the latest
// activity edit or reassessment trigger. An operator still maps IDs to questions.
func completionCandidates(ctx context.Context, tx pgx.Tx, ws int64, r assessmentRecord, a Activity, plan *AssessmentCompletionPlan) ([]completionCandidate, error) {
	plan.EvidenceSince = a.UpdatedAt
	if r.ReassessesID != 0 {
		if err := tx.QueryRow(ctx, `SELECT greatest($1::timestamptz,created_at) FROM plume.assessment_reassessment_tasks WHERE assessment_id=$2 AND successor_id=$3 AND state='pending'`, a.UpdatedAt, r.ReassessesID, r.ID).Scan(&plan.EvidenceSince); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(ctx, `SELECT e.id,c.id,c.requirement_code FROM plume.check_evidence e JOIN plume.checks c ON e.check_id=c.id
 WHERE c.workspace_id=$1 AND c.asset_id=$2 AND (c.activity_id IS NULL OR c.activity_id=$3) AND c.status='verified'
 AND e.observed_at BETWEEN $4 AND statement_timestamp()
 ORDER BY e.observed_at DESC,e.id DESC LIMIT 201 FOR SHARE OF e,c`, ws, a.AssetID, a.ID, plan.EvidenceSince)
	if err != nil {
		return nil, err
	}
	refs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (v completionCandidate, e error) {
		e = row.Scan(&v.id, &v.check, &v.code)
		return
	})
	if len(refs) > 200 {
		plan.MoreEvidence = true
		refs = refs[:200]
	}
	return refs, err
}

func missingAnswers(d AssessmentDetail, refs []completionCandidate) []AssessmentCompletionItem {
	missing := make(map[string]bool)
	for _, g := range d.Gaps {
		missing[g.Key] = true
	}
	items := []AssessmentCompletionItem{}
	for i, q := range d.Template.Questions {
		if !missing[q.Key] {
			continue
		}
		item := AssessmentCompletionItem{Question: i + 1, Kind: "manual"}
		switch {
		case q.Key == "applicable" && q.Kind == "single" && slices.Contains(q.Options, "yes") && slices.Contains(q.Options, "no"):
			item.Kind = "applicability"
		case q.Kind == "text" || q.Kind == "evidence":
			item.Kind = "evidence"
			for _, v := range refs {
				if q.RequirementCode == "" || q.RequirementCode == v.code {
					item.EvidenceIDs = append(item.EvidenceIDs, v.id)
				}
			}
		}
		items = append(items, item)
	}
	return items
}

func mergeCompletion(d *AssessmentDetail, in AssessmentCompletion, refs []completionCandidate, plan *AssessmentCompletionPlan) error {
	pending := map[int]AssessmentCompletionItem{}
	for _, v := range missingAnswers(*d, refs) {
		pending[v.Question] = v
	}
	updates := map[int]AssessmentAnswer{}
	if in.Applicable != nil {
		for n, v := range pending {
			if v.Kind != "applicability" {
				continue
			}
			a := AssessmentAnswer{Key: "applicable", Value: "yes", Note: "scope_verified"}
			if !*in.Applicable {
				if d.AutomaticApplicability.State == "applicable" || len(in.Evidence) == 0 {
					return ErrEvidenceRequired
				}
				a.Value, a.Note = "no", "scope_excluded"
			}
			updates[n] = a
		}
		if len(updates) == 0 {
			return ErrConflict
		}
	}
	for _, g := range in.Evidence {
		if len(g.Questions) == 0 || len(g.EvidenceIDs) == 0 || len(g.EvidenceIDs) > 25 {
			return ErrInvalid
		}
		for _, n := range g.Questions {
			v, ok := pending[n]
			if !ok || v.Kind != "evidence" || updates[n].Key != "" {
				return ErrInvalid
			}
			q := d.Template.Questions[n-1]
			if in.Applicable != nil && !*in.Applicable && q.Kind != "evidence" {
				return ErrInvalid
			}
			for _, id := range g.EvidenceIDs {
				if !slices.Contains(v.EvidenceIDs, id) {
					return ErrEvidenceRequired
				}
			}
			updates[n] = AssessmentAnswer{Key: q.Key, EvidenceIDs: g.EvidenceIDs}
		}
	}
	for i, q := range d.Template.Questions {
		a, ok := updates[i+1]
		if !ok {
			continue
		}
		n := slices.IndexFunc(d.Answers, func(x AssessmentAnswer) bool { return x.Key == q.Key })
		if n < 0 {
			d.Answers = append(d.Answers, a)
		} else {
			// A partially answered question may already hold a referenced decision.
			if len(d.Answers[n].EvidenceIDs) > 0 {
				return ErrConflict
			}
			d.Answers[n] = a
		}
		plan.Updated = append(plan.Updated, i+1)
	}
	if !validateAssessmentAnswers(d.Template, d.Answers) {
		return ErrInvalid
	}
	d.Gaps, d.Risks, d.Applicability = evaluateAssessment(*d)
	plan.Missing = missingAnswers(*d, refs)
	plan.Risks = len(d.Risks)
	return nil
}

func (s *Store) CompleteAssessment(ctx context.Context, ws, actor, id int64, in AssessmentCompletion) (out AssessmentCompletionPlan, err error) {
	changing := in.Applicable != nil || len(in.Evidence) > 0
	if in.Revision < 0 || changing && in.Revision < 1 || in.Apply && !changing || len(in.Evidence) > 100 {
		return out, ErrInvalid
	}
	out.Updated = []int{}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		a, e := scanActivity(tx.QueryRow(ctx, activitySelect+` WHERE p.workspace_id=$1 AND p.id=(SELECT activity_id FROM plume.assessments WHERE id=$2 AND workspace_id=$1) FOR SHARE OF p`, ws, id))
		if e != nil {
			return e
		}
		r, e := readAssessmentRecord(ctx, tx, ws, id, true)
		if e != nil {
			return e
		}
		if in.Revision > 0 && r.Revision != in.Revision || r.Stale || r.Status != "draft" && r.Status != "needs_work" || !matchesAssessmentActivity(a, r.ActivityDigest) {
			return ErrConflict
		}
		d, e := readAssessmentDetail(ctx, tx, ws, actor, r, role)
		if e != nil {
			return e
		}
		if len(d.Answers) != len(r.Answers) {
			return ErrConflict
		}
		refs, e := completionCandidates(ctx, tx, ws, r, a, &out)
		if e != nil {
			return e
		}
		out.Revision = r.Revision
		if e = mergeCompletion(&d, in, refs, &out); e != nil {
			return e
		}
		if !in.Apply {
			return nil
		}
		answer := AssessmentAnswersInput{Revision: in.Revision, Answers: d.Answers, CheckIDs: slices.Clone(r.CheckIDs)}
		for _, g := range in.Evidence {
			for _, ref := range refs {
				if slices.Contains(g.EvidenceIDs, ref.id) && !slices.Contains(answer.CheckIDs, ref.check) {
					answer.CheckIDs = append(answer.CheckIDs, ref.check)
				}
			}
		}
		if e = writeAssessmentAnswers(ctx, tx, ws, actor, id, answer, r, a, d.Template); e != nil {
			return e
		}
		out.Applied = true
		out.Revision++
		return nil
	})
	return out, storeError(err)
}
