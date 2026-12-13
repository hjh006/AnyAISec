package store

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const aiFrozenPackColumns = `id,pack,digest,created_at,pack_id,version,(SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1)`
const aiPackByID = `SELECT ` + aiFrozenPackColumns + ` FROM plume.ai_security_regression_packs WHERE workspace_id=$1 AND id=$2`

func aiLoadFrozenPack(ctx context.Context, tx pgx.Tx, ws, id int64) (AISecurityRegressionPack, AISecurityRegressionPackSummary, error) {
	return aiReadPack(tx.QueryRow(ctx, aiPackByID, ws, id), false)
}

func aiLoadPack(ctx context.Context, tx pgx.Tx, ws, id int64) (AISecurityRegressionPack, AISecurityRegressionPackSummary, error) {
	return aiReadPack(tx.QueryRow(ctx, aiPackByID, ws, id), true)
}

func aiScanPackSummary(row pgx.Row) (AISecurityRegressionPackSummary, error) {
	_, summary, err := aiReadPack(row, true)
	return summary, err
}

func aiReadPack(row pgx.Row, project bool) (p AISecurityRegressionPack, summary AISecurityRegressionPackSummary, err error) {
	var id int64
	var raw []byte
	var digest, family, version string
	var at time.Time
	var k flowResultKey
	if e := row.Scan(&id, &raw, &digest, &at, &family, &version, &k); e != nil {
		return p, summary, storeError(e)
	}
	p, summary, err = aiDecodePack(id, raw, digest, at)
	if err != nil {
		return AISecurityRegressionPack{}, AISecurityRegressionPackSummary{}, err
	}
	expected := p.PackID
	if p.ResultVersion == 1 {
		expected = aiResultPackPrefix + expected
	}
	if family != expected || version != p.Version {
		return AISecurityRegressionPack{}, AISecurityRegressionPackSummary{}, ErrConflict
	}
	if !project {
		return p, summary, nil
	}
	result, e := aiRegressionPackResult(k, p)
	if e != nil {
		return AISecurityRegressionPack{}, AISecurityRegressionPackSummary{}, ErrConflict
	}
	summary = aiPackSummary(id, result, at)
	summary.Digest, summary.ResultDigest = digest, result.Digest
	return result, summary, nil
}

func aiDecodePack(id int64, raw []byte, digest string, at time.Time) (p AISecurityRegressionPack, summary AISecurityRegressionPackSummary, err error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil {
		return p, summary, ErrConflict
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return p, summary, ErrConflict
	}
	validated, e := ValidateAISecurityRegressionPack(p, true)
	if e != nil || validated.Pack.Digest != digest {
		return p, summary, ErrConflict
	}
	summary = aiPackSummary(id, p, at)
	return p, summary, nil
}

func (s *Store) AISecurityRegressionPacks(ctx context.Context, ws, actor int64) ([]AISecurityRegressionPackSummary, error) {
	page, err := s.AISecurityRegressionPackPage(ctx, ws, actor, AISecurityHistoryQuery{Limit: 100})
	return page.Items, err
}

func (s *Store) AISecurityRegressionPack(ctx context.Context, ws, actor, id int64) (out AISecurityRegressionPack, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		out, _, e = aiLoadPack(ctx, tx, ws, id)
		return e
	})
	return
}
func (s *Store) ImportAISecurityRegressionPack(ctx context.Context, ws, actor int64, expected string, p AISecurityRegressionPack) (out AISecurityRegressionPackSummary, err error) {
	validated, e := ValidateAISecurityRegressionPack(p, true)
	if e != nil {
		return out, e
	}
	p = validated.Pack
	if !securityText(expected, 80, false) {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if e := aiEditor(ctx, tx, ws, actor); e != nil {
			return e
		}
		var k flowResultKey
		if e := tx.QueryRow(ctx, `SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1 FOR UPDATE`, ws).Scan(&k); e != nil {
			return e
		}
		if p.ResultVersion == 0 {
			// The unversioned import contract supplied the previous authoring version.
			expected = aiRegressionVersionRef(k, p.PackID, expected, false)
		}
		p, e = aiRegressionPackResult(k, p)
		if e != nil {
			return e
		}
		state, e := aiRegressionFamily(ctx, tx, ws, k, p.PackID, p.Version)
		if e != nil {
			return e
		}
		if state.version != expected || state.duplicate {
			return ErrConflict
		}
		if state.count >= 1000 {
			return ErrInvalid
		}
		raw, _ := json.Marshal(p)
		var id int64
		var at time.Time
		if e = tx.QueryRow(ctx, `INSERT INTO plume.ai_security_regression_packs(workspace_id,pack_id,version,digest,pack,created_by) VALUES($1,$2,$3,$4,$5,$6) RETURNING id,created_at`, ws, aiResultPackPrefix+p.PackID, p.Version, p.Digest, raw, actor).Scan(&id, &at); e != nil {
			return storeError(e)
		}
		out = aiPackSummary(id, p, at)
		out.ResultDigest = p.Digest
		return nil
	})
	return
}

func (s *Store) RunAISecurityRegression(ctx context.Context, ws, actor, packID int64) (out AISecurityEvaluation, err error) {
	if packID < 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if e := aiEditor(ctx, tx, ws, actor); e != nil {
			return e
		}
		var key flowResultKey
		if e := tx.QueryRow(ctx, `SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1 FOR SHARE`, ws).Scan(&key); e != nil {
			return e
		}
		v, e := aiConfiguration(ctx, tx, ws, true)
		if e != nil {
			return e
		}
		if packID == 0 {
			out = aiEvaluateConfiguration(v.Configuration, v.Revision, time.Now().UTC())
			out.GateVersion = "legacy"
			out.EngineVersion = aisecurity.RuntimeProtocolVersion
			out.CoverageGaps = []string{"versioned_pack_required"}
		} else {
			p, summary, e := aiLoadPack(ctx, tx, ws, packID)
			if e != nil {
				return e
			}
			out = aiEvaluateRegression(v.Configuration, v.Revision, p, summary, time.Now().UTC())
			latest, e := aiRegressionFamily(ctx, tx, ws, key, p.PackID, p.Version)
			if e != nil {
				return e
			}
			if latest.id != packID {
				out.GateEligible = false
				out.Status = "failed"
				out.CoverageGaps = append(out.CoverageGaps, "test_pack_superseded")
			}
		}
		return storeAIRegression(ctx, tx, ws, actor, key, &out)
	})
	return
}
func storeAIRegression(ctx context.Context, tx pgx.Tx, ws, actor int64, key flowResultKey, out *AISecurityEvaluation) error {
	*out = aiEvaluationResult(key, *out, true)
	raw, e := json.Marshal(out)
	if e != nil {
		return e
	}
	return tx.QueryRow(ctx, `INSERT INTO plume.ai_security_evaluations(workspace_id,actor_id,configuration_revision,catalog_digest,status,result) VALUES($1,$2,$3,$4,$5,$6) RETURNING id,created_at`, ws, actor, out.ConfigurationRevision, out.CatalogDigest, out.Status, raw).Scan(&out.ID, &out.CreatedAt)
}

func aiLoadEvaluation(ctx context.Context, tx pgx.Tx, ws, id int64) (out AISecurityEvaluation, err error) {
	return aiScanEvaluation(tx.QueryRow(ctx, `SELECT `+aiEvaluationColumns+` FROM plume.ai_security_evaluations WHERE workspace_id=$1 AND id=$2`, ws, id))
}
func (s *Store) CompareAISecurityRegression(ctx context.Context, ws, actor, from, to int64) (out AISecurityRegressionComparison, err error) {
	if from < 1 || to < 1 || from == to {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		a, e := aiLoadComparisonEvaluation(ctx, tx, ws, from)
		if e != nil {
			return e
		}
		b, e := aiLoadComparisonEvaluation(ctx, tx, ws, to)
		if e != nil {
			return e
		}
		out, e = aiCompareRegression(a, b)
		return e
	})
	return
}
