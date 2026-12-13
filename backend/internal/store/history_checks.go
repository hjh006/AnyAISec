package store

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationai"
	"github.com/jackc/pgx/v5"
)

// The caller holds the workspace transaction. Read only a bounded set of
// original fields at once. Only projected values are bound to UPDATEs.
func projectHistoryChecks(ctx context.Context, tx pgx.Tx, ws int64) (int64, error) {
	key, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return 0, err
	}
	var total int64
	type step struct {
		query   string
		project func(pgx.Row, *int64, *pgx.Batch) error
	}
	for _, s := range []step{
		{`SELECT x.id,x.owner_team,x.note FROM plume.checks x WHERE x.workspace_id=$1`,
			func(row pgx.Row, id *int64, batch *pgx.Batch) error {
				var owner, note string
				if err := row.Scan(id, &owner, &note); err != nil {
					return err
				}
				c := Check{Note: note}.Result()
				team := key.riskTeam(owner)
				if note != c.Note || team != owner {
					batch.Queue("UPDATE plume.checks SET owner_team=$2,note=$3 WHERE id=$1 AND workspace_id=$4", *id, team, c.Note, ws)
				}
				return nil
			}},
		{`SELECT x.id,x.owner_team,x.reason FROM plume.runtime_risk_triage x WHERE x.workspace_id=$1`,
			func(row pgx.Row, id *int64, batch *pgx.Batch) error {
				var owner, reason string
				if err := row.Scan(id, &owner, &reason); err != nil {
					return err
				}
				team, code := key.riskTeam(owner), runtimeRiskReason(reason)
				if team != owner || code != reason {
					batch.Queue("UPDATE plume.runtime_risk_triage SET owner_team=$2,reason=$3 WHERE id=$1 AND workspace_id=$4", *id, team, code, ws)
				}
				return nil
			}},
		{`SELECT x.id,x.action,x.note FROM plume.check_events x JOIN plume.checks c ON c.id=x.check_id WHERE c.workspace_id=$1`,
			func(row pgx.Row, id *int64, batch *pgx.Batch) error {
				var action, note string
				if err := row.Scan(id, &action, &note); err != nil {
					return err
				}
				if code := checkEventNote(action, note); note != "" && note != code {
					batch.Queue("UPDATE plume.check_events SET note=$2 WHERE id=$1", *id, code)
				}
				return nil
			}},
		{`SELECT x.id,x.kind,x.source_system,x.source_record,x.summary,
			coalesce(x.feishu_snapshot_digest,''),coalesce(x.feishu_member_present,false),coalesce(x.feishu_permission,'')
			FROM plume.check_evidence x JOIN plume.checks c ON c.id=x.check_id WHERE c.workspace_id=$1`,
			func(row pgx.Row, id *int64, batch *pgx.Batch) error {
				var kind, source, record, summary string
				var f FeishuObservation
				if err := row.Scan(id, &kind, &source, &record, &summary, &f.SnapshotDigest, &f.MemberPresent, &f.Permission); err != nil {
					return err
				}
				s, r, v := checkEvidenceText(kind, source, record, summary, &f)
				if source != s || record != r || summary != v {
					batch.Queue("UPDATE plume.check_evidence SET source_system=$2,source_record=$3,summary=$4 WHERE id=$1", *id, s, r, v)
				}
				return nil
			}},
		{`SELECT x.id,x.reason FROM plume.control_actions x WHERE x.workspace_id=$1`,
			func(row pgx.Row, id *int64, batch *pgx.Batch) error {
				var reason string
				if err := row.Scan(id, &reason); err != nil {
					return err
				}
				if code := historyControlReason(key, reason); code != reason {
					batch.Queue("UPDATE plume.control_actions SET reason=$2 WHERE id=$1 AND workspace_id=$3", *id, code, ws)
				}
				return nil
			}},
		{`SELECT x.id,a.kind,x.action,x.note FROM plume.control_action_events x
			JOIN plume.control_actions a ON a.id=x.action_id AND a.workspace_id=x.workspace_id WHERE x.workspace_id=$1`,
			func(row pgx.Row, id *int64, batch *pgx.Batch) error {
				var kind, action, note string
				if err := row.Scan(id, &kind, &action, &note); err != nil {
					return err
				}
				code := controlEventView(kind, action, 0, note, false).Note
				switch action {
				case "proposed":
					code = historyControlReason(key, note)
					if strings.HasPrefix(code, "场景检查#") {
						code = "scenario_finding"
					}
				case "approved":
					code = "independent_approval"
				case "rollback_requested":
					code = controlReasonCode(note, "manual_rollback")
				}
				if code != note && note != "" {
					batch.Queue("UPDATE plume.control_action_events SET note=$2 WHERE id=$1 AND workspace_id=$3", *id, code, ws)
				}
				return nil
			}},
	} {
		var last int64
		for {
			rows, err := tx.Query(ctx, s.query+" AND x.id>$2 ORDER BY x.id LIMIT 256 FOR UPDATE OF x", ws, last)
			if err != nil {
				return 0, err
			}
			batch := &pgx.Batch{}
			n := 0
			for rows.Next() {
				if err := s.project(rows, &last, batch); err != nil {
					rows.Close()
					return 0, err
				}
				n++
			}
			if err := rows.Err(); err != nil {
				return 0, err
			}
			if batch.Len() > 0 {
				results := tx.SendBatch(ctx, batch)
				for range batch.Len() {
					tag, err := results.Exec()
					if err != nil {
						_ = results.Close()
						return 0, err
					}
					total += tag.RowsAffected()
				}
				if err := results.Close(); err != nil {
					return 0, err
				}
			}
			if n < 256 {
				break
			}
		}
	}
	cases, err := projectHistoryCaseNotes(ctx, tx, ws)
	return total + cases, err
}

// An interrupted proposal is recovered by its exact run/finding prefix.
// Preserve only a canonical numeric ID and one of the supported finding IDs.
func historyControlReason(k flowResultKey, reason string) string {
	if reason == "scenario_finding" {
		return reason
	}
	if v, ok := strings.CutPrefix(reason, "场景检查#"); ok {
		run, rest, _ := strings.Cut(v, "/")
		id, err := strconv.ParseInt(run, 10, 64)
		finding, _, hasSuffix := strings.Cut(rest, "：")
		suffix, runtime := strings.CutPrefix(finding, "runtime_")
		if err == nil && id > 0 && strconv.FormatInt(id, 10) == run && hasSuffix &&
			(finding == "pg_public_select" || runtime && (securityHex(suffix, 32) || k.valid("scenario-finding", suffix))) {
			return "场景检查#" + run + "/" + finding + "：scenario_finding"
		}
	}
	return controlReasonCode(reason, "manual_request")
}

// The case digest binds the original event snapshot, not the title or notes.
// Keep the digest and the immutable links in validated AI references.
func projectHistoryCaseNotes(ctx context.Context, tx pgx.Tx, ws int64) (int64, error) {
	tag, err := tx.Exec(ctx, `UPDATE plume.data_security_cases SET title='数据安全调查' WHERE workspace_id=$1 AND title<>'数据安全调查'`, ws)
	if err != nil {
		return 0, err
	}
	total := tag.RowsAffected()
	ids, err := historyIDs(ctx, tx, `SELECT id FROM plume.data_security_cases c WHERE workspace_id=$1 AND EXISTS
		(SELECT FROM plume.data_security_case_notes n WHERE n.workspace_id=c.workspace_id AND n.case_id=c.id) ORDER BY id FOR UPDATE`, ws)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		c, err := scanDataSecurityCase(tx.QueryRow(ctx, "SELECT "+dataSecurityCaseColumns+" FROM plume.data_security_cases c WHERE c.workspace_id=$1 AND c.id=$2", ws, id))
		if err != nil {
			return 0, err
		}
		facts := DataSecurityCaseFacts(c)
		rows, err := tx.Query(ctx, "SELECT id,kind,snapshot FROM plume.data_security_case_notes WHERE workspace_id=$1 AND case_id=$2 ORDER BY id FOR UPDATE", ws, id)
		if err != nil {
			return 0, err
		}
		type note struct {
			id     int64
			result map[string]any
		}
		notes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (note, error) {
			var n note
			var kind string
			var raw json.RawMessage
			if err := row.Scan(&n.id, &kind, &raw); err != nil {
				return n, err
			}
			n.result = historyCaseNote(kind, raw, c.SnapshotDigest, facts)
			return n, nil
		})
		if err != nil {
			return 0, err
		}
		for _, n := range notes {
			tag, err := tx.Exec(ctx, "UPDATE plume.data_security_case_notes SET snapshot=$3 WHERE workspace_id=$1 AND id=$2 AND snapshot IS DISTINCT FROM $3::jsonb", ws, n.id, n.result)
			if err != nil {
				return 0, err
			}
			total += tag.RowsAffected()
		}
	}
	return total, nil
}

func historyCaseNote(kind string, raw json.RawMessage, digest string, facts []classificationai.EventFact) map[string]any {
	switch kind {
	case "feedback":
		var v struct{ Decision string }
		_ = json.Unmarshal(raw, &v)
		code := resultEnum(v.Decision, "needs_investigation", "expected_activity", "false_positive")
		return map[string]any{"decision": code, "note": code, "effect": "human_feedback_only_no_check_closure"}
	case "ai_reference":
		var v struct {
			ProfileID       int64
			ProfileRevision int64
			Protocol        string
			CaseDigest      string
			Result          classificationai.EventAssessment
		}
		if json.Unmarshal(raw, &v) == nil && v.CaseDigest == digest && digestPattern.MatchString(digest) {
			result := v.Result.ResultOnly()
			if classificationai.ValidateEventAssessment(result, facts) {
				return map[string]any{"profileId": v.ProfileID, "profileRevision": v.ProfileRevision, "protocol": resultEnum(v.Protocol, "chat_completions", "responses"), "caseDigest": digest, "adopted": false, "result": result}
			}
		}
	}
	return map[string]any{}
}
