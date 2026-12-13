package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Verify the original JSONB, not a reserialization of it. The immutable pair
// of digests is the bridge from prior exports to the retained result bytes.
func projectHistoryReports(ctx context.Context, tx pgx.Tx, ws int64, out *HistoryProjection) error {
	ids, err := historyIDs(ctx, tx, `SELECT a.automation_run_id FROM plume.automation_report_archives a
 JOIN plume.automation_runs r ON r.id=a.automation_run_id JOIN plume.automation_jobs j ON j.id=r.job_id
 WHERE j.workspace_id=$1 AND a.status='ready' ORDER BY a.automation_run_id FOR UPDATE OF a`, ws)
	if err != nil {
		return err
	}
	for _, id := range ids {
		var raw []byte
		var old, receipt string
		var ok, held bool
		err = tx.QueryRow(ctx, `SELECT report::text,content_digest,
    content_digest=encode(sha256(convert_to(report::text,'UTF8')),'hex') AND
    summary_digest=encode(sha256(convert_to(summary::text,'UTF8')),'hex') AND
    content_bytes=octet_length(convert_to(report::text,'UTF8')),
    legal_hold OR retention_state='retained' OR COALESCE(retain_until>transaction_timestamp(),false),
    COALESCE((SELECT result_digest FROM plume.history_result_receipts WHERE workspace_id=$1 AND kind='report' AND record_id=$2),'')
    FROM plume.automation_report_archives WHERE automation_run_id=$2`, ws, id).Scan(&raw, &old, &ok, &held, &receipt)
		if err != nil {
			return err
		}
		if !ok || receipt != "" && receipt != old {
			return ErrReportArchiveIntegrity
		}
		out.Archives++
		if receipt != "" {
			continue
		} // The linked result was already verified against its immutable receipt.
		var archived ComplianceReport
		if err = json.Unmarshal(raw, &archived); err != nil {
			return err
		}
		projected, err := json.Marshal(resultComplianceReport(archived))
		if err != nil {
			return err
		}
		if bytes.Equal(scenarioCanonicalJSON(projected), scenarioCanonicalJSON(raw)) {
			continue
		}
		if held {
			out.Held++
			continue
		}
		var next string
		if err = tx.QueryRow(ctx, `SELECT encode(sha256(convert_to($1::jsonb::text,'UTF8')),'hex')`, json.RawMessage(projected)).Scan(&next); err != nil {
			return err
		}
		if err = historyReceipt(ctx, tx, ws, "report", id, old, next); err != nil {
			return err
		}
		var valid bool
		if err = tx.QueryRow(ctx, `UPDATE plume.automation_report_archives SET report=$2,
    content_digest=$3,content_bytes=octet_length(convert_to($2::jsonb::text,'UTF8'))
    WHERE automation_run_id=$1 AND content_digest=$4 RETURNING
    content_digest=encode(sha256(convert_to(report::text,'UTF8')),'hex') AND content_bytes=octet_length(report::text)`, id, json.RawMessage(projected), next, old).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return ErrReportArchiveIntegrity
		}
		out.Changed["reports"]++
	}
	return nil
}

func historicalAssessmentSnapshot(raw json.RawMessage, r assessmentRecord, t AssessmentTemplate) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var d AssessmentDetail
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	// Never fill historical answers, timestamps or decisions from the live assessment.
	d.Template, d.TemplateRevisionID, d.ID, d.Kind, d.ActivityID = t, r.TemplateRevisionID, r.ID, r.Kind, r.ActivityID
	d.Status = resultEnum(d.Status, "draft", "submitted", "needs_work", "approved")
	return json.Marshal(storedAssessmentSnapshot(d))
}

func projectHistoryAssessments(ctx context.Context, tx pgx.Tx, ws int64) (int64, error) {
	ids, err := historyIDs(ctx, tx, "SELECT id FROM plume.assessments WHERE workspace_id=$1 ORDER BY id FOR UPDATE", ws)
	if err != nil {
		return 0, err
	}
	var n int64
	for _, id := range ids {
		r, err := readAssessmentRecord(ctx, tx, ws, id, false)
		if err != nil {
			return n, err
		}
		t, err := readAssessmentTemplate(ctx, tx, ws, r.TemplateRevisionID)
		if err != nil {
			return n, err
		}
		a, err := scanActivity(tx.QueryRow(ctx, activitySelect+" WHERE p.workspace_id=$1 AND p.id=$2 FOR UPDATE OF p", ws, r.ActivityID))
		if err != nil {
			return n, err
		}
		if matchesAssessmentActivity(a, r.ActivityDigest) {
			r.ActivityDigest = assessmentActivityDigest(a)
		}
		facts := resultFacts(r.Facts)
		if !r.Stale && r.FactsDigest == assessmentFactsDigest(r.Facts) && r.FactsDigest != assessmentFactsDigest(facts) {
			actual, err := assessmentFacts(ctx, tx, ws, a)
			if err != nil {
				return n, err
			}
			if r.FactsDigest == assessmentFactsDigest(actual) {
				r.FactsDigest = assessmentFactsDigest(facts)
			}
		}
		frozen, err := historicalAssessmentSnapshot(r.Frozen, r, t)
		if err != nil {
			return n, err
		}
		if !assessmentNote(r.ReviewNote) {
			r.ReviewNote = ""
		}
		var old, next string
		err = tx.QueryRow(ctx, `WITH src AS MATERIALIZED (SELECT id,encode(sha256(convert_to(to_jsonb(a)::text,'UTF8')),'hex') AS digest
     FROM plume.assessments a WHERE a.workspace_id=$1 AND a.id=$2)
   UPDATE plume.assessments a SET title='',activity_snapshot=$3,activity_digest=$4,facts=$5,facts_digest=$6,answers=$7,review_note=$8,frozen_report=$9
   FROM src WHERE a.id=src.id AND
   (a.title,a.activity_snapshot,a.activity_digest,a.facts,a.facts_digest,a.answers,a.review_note,a.frozen_report)
    IS DISTINCT FROM ('',$3::jsonb,$4::text,$5::jsonb,$6::text,$7::jsonb,$8::text,$9::jsonb)
   RETURNING src.digest,encode(sha256(convert_to(to_jsonb(a)::text,'UTF8')),'hex')`, ws, id, resultActivity(r.Activity), r.ActivityDigest, facts, r.FactsDigest, storedAssessmentAnswers(t, r.Answers), r.ReviewNote, frozen).Scan(&old, &next)
		if err == nil {
			if err = historyReceipt(ctx, tx, ws, "assessment", id, old, next); err != nil {
				return n, err
			}
			n++
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return n, err
		}
		events, err := historyIDs(ctx, tx, "SELECT id FROM plume.assessment_events WHERE assessment_id=$1 ORDER BY id FOR UPDATE", id)
		if err != nil {
			return n, err
		}
		for _, eventID := range events {
			var e AssessmentEvent
			var raw json.RawMessage
			err = tx.QueryRow(ctx, `SELECT action,note,snapshot,encode(sha256(convert_to(to_jsonb(e)::text,'UTF8')),'hex') FROM plume.assessment_events e WHERE assessment_id=$1 AND id=$2`, id, eventID).Scan(&e.Action, &e.Note, &raw, &old)
			if err != nil {
				return n, err
			}
			clean, err := historicalAssessmentSnapshot(raw, r, t)
			if err != nil {
				return n, err
			}
			err = tx.QueryRow(ctx, `UPDATE plume.assessment_events e SET note=$3,snapshot=$4 WHERE assessment_id=$1 AND id=$2
      AND (note,snapshot) IS DISTINCT FROM ($3::text,$4::jsonb)
      RETURNING encode(sha256(convert_to(to_jsonb(e)::text,'UTF8')),'hex')`, id, eventID, assessmentResultEvent(e).Note, clean).Scan(&next)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return n, err
			}
			if err = historyReceipt(ctx, tx, ws, "assessment_event", eventID, old, next); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}
