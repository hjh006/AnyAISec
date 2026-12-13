package store

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

const aiBaselinePackID = "scarlet-authorization-baseline"

// The separator cannot occur in a validated legacy ID. An old customer string
// equal to an issued reference therefore cannot collide in the unique index.
const aiResultPackPrefix = "result-v1\n"

var aiRegressionProbeNames = func() map[string]string {
	names := map[string]string{}
	for _, probe := range aiRegressionProbes() {
		names[probe.id] = probe.name
	}
	return names
}()

func aiRegressionFamilyRef(k flowResultKey, family string, issued bool) string {
	if family == aiBaselinePackID {
		return family
	}
	return k.value("regression-family", family, issued)
}

func aiRegressionVersionRef(k flowResultKey, family, version string, issued bool) string {
	if family == aiBaselinePackID && version == "1.0.0" {
		return version
	}
	return k.value("regression-version", version, issued)
}

func aiRegressionCaseRef(k flowResultKey, id string, issued bool) string {
	if _, fixed := aiRegressionProbeNames[id]; fixed {
		return id
	}
	return k.value("regression-case", id, issued)
}

func aiRegressionTagRefs(k flowResultKey, tags []string, issued bool) []string {
	out := make([]string, len(tags))
	for i, tag := range tags {
		switch tag {
		case "authorization", "upgrade-regression":
			out[i] = tag
		default:
			out[i] = k.value("regression-tag", tag, issued)
		}
	}
	return out
}

func aiRegressionSummaryResult(k flowResultKey, s AISecurityRegressionPackSummary, issued bool) AISecurityRegressionPackSummary {
	s.Version = aiRegressionVersionRef(k, s.PackID, s.Version, issued)
	s.PackID = aiRegressionFamilyRef(k, s.PackID, issued)
	s.RiskTags = aiRegressionTagRefs(k, s.RiskTags, issued)
	dimensions := []string{}
	for _, d := range s.RequiredDimensions {
		if slices.Contains(AISecurityRegressionDimensions(), d) && !slices.Contains(dimensions, d) {
			dimensions = append(dimensions, d)
		}
	}
	s.RequiredDimensions = dimensions
	if !securityHex(s.Digest, 64) {
		s.Digest = ""
	}
	if !issued || !securityHex(s.ResultDigest, 64) {
		s.ResultDigest = ""
	}
	return s
}

// A marked document can contain edits to an exported result. Any reference in
// the reserved namespace must verify under the same field and workspace key.
func aiValidRegressionRefs(k flowResultKey, p AISecurityRegressionPack) bool {
	valid := func(domain, value string) bool {
		return !strings.HasPrefix(value, "~") || k.valid(domain, value)
	}
	tagsOK := func(tags []string) bool {
		for _, tag := range tags {
			if !valid("regression-tag", tag) {
				return false
			}
		}
		return true
	}
	if !valid("regression-family", p.PackID) || !valid("regression-version", p.Version) || !tagsOK(p.RiskTags) {
		return false
	}
	for _, c := range p.Cases {
		if !valid("regression-case", c.ID) || !tagsOK(c.RiskTags) || c.NameRef != "" && !k.valid("regression-name", c.NameRef) {
			return false
		}
	}
	return true
}

func aiRegressionPackResult(k flowResultKey, p AISecurityRegressionPack) (AISecurityRegressionPack, error) {
	issued := p.ResultVersion == 1
	if issued && !aiValidRegressionRefs(k, p) {
		return AISecurityRegressionPack{}, ErrInvalid
	}
	originalDigest := p.Digest
	p.Digest = ""
	p.Version = aiRegressionVersionRef(k, p.PackID, p.Version, issued)
	p.PackID = aiRegressionFamilyRef(k, p.PackID, issued)
	p.RiskTags = aiRegressionTagRefs(k, p.RiskTags, issued)
	p.Cases = slices.Clone(p.Cases)
	probes := aiRegressionProbeNames
	for i := range p.Cases {
		c := &p.Cases[i]
		c.ID = aiRegressionCaseRef(k, c.ID, issued)
		c.RiskTags = aiRegressionTagRefs(k, c.RiskTags, issued)
		if c.Name != probes[c.Probe] {
			c.NameRef = k.ref("regression-name", c.Name)
		}
		c.Name = probes[c.Probe]
	}
	p.ResultVersion = 1
	p.Digest = aiPackDigest(p)
	// A signed export is only valid when every reference verifies in this
	// workspace. A modified export can be re-authored by preview with no digest.
	if issued && originalDigest != "" && p.Digest != originalDigest {
		return AISecurityRegressionPack{}, ErrInvalid
	}
	return p, nil
}

func (s *Store) PreviewAISecurityRegressionPack(ctx context.Context, ws, actor int64, p AISecurityRegressionPack) (out AISecurityRegressionPreview, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		k, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		out, e = ValidateAISecurityRegressionPack(p, false)
		if e != nil {
			return e
		}
		projected, e := aiRegressionPackResult(k, p)
		if e != nil {
			return e
		}
		out, e = ValidateAISecurityRegressionPack(projected, true)
		return e
	})
	return
}

type aiRegressionFamilyState struct {
	id        int64
	version   string
	duplicate bool
	count     int
}

// There are at most 1000 imported packs in a workspace. Read only scalar
// identity columns, including legacy names that cannot be reversed from a ref.
func aiRegressionFamily(ctx context.Context, tx pgx.Tx, ws int64, k flowResultKey, family, version string) (state aiRegressionFamilyState, err error) {
	rows, err := tx.Query(ctx, `SELECT id,pack_id,version FROM plume.ai_security_regression_packs WHERE workspace_id=$1 ORDER BY id DESC`, ws)
	if err != nil {
		return state, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name, v string
		if e := rows.Scan(&id, &name, &v); e != nil {
			return state, e
		}
		state.count++
		raw, issued := strings.CutPrefix(name, aiResultPackPrefix)
		if aiRegressionFamilyRef(k, raw, issued) != family {
			continue
		}
		v = aiRegressionVersionRef(k, raw, v, issued)
		if state.id == 0 {
			state.id, state.version = id, v
		}
		if v == version {
			state.duplicate = true
		}
	}
	return state, rows.Err()
}
