package store

import (
	"cmp"
	"context"
	"slices"

	ci "github.com/hjh006/scarlet-plume/backend/internal/componentinventory"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const componentGraphResultLimit = 32
const componentGraphNodeLimit = 128

type ComponentCoverage struct {
	Targets     int `json:"targets"`
	Missing     int `json:"missing"`
	Historical  int `json:"historical"`
	Untrusted   int `json:"untrusted"`
	Expired     int `json:"expired"`
	Evaluated   int `json:"evaluated"`
	Unassessed  int `json:"unassessed"`
	Mismatched  int `json:"mismatched"`
	HighRisk    int `json:"highRisk"`
	Sampled     int `json:"sampled"`
	ResultLimit int `json:"resultLimit"`
	NodeLimit   int `json:"nodeLimit"`
}

// Check freshness across all declared targets. Bound the number of full
// inventories loaded for graph expansion independently of the query window.
func (g *riskGraphBuilder) addComponents(ctx context.Context, tx pgx.Tx, ws int64, c aisecurity.Config) error {
	if g.CatalogSource != "published" || c.Policy.ArtifactProvenance == nil {
		return nil
	}
	targets := componentTargets(c, g.key, g.digest)
	if len(targets) == 0 {
		return nil
	}
	coverage := &ComponentCoverage{Targets: len(targets), ResultLimit: componentGraphResultLimit, NodeLimit: componentGraphNodeLimit}
	g.Components = coverage
	var refs []string
	trusted := map[string]ComponentTarget{}
	for _, target := range targets {
		if !target.Trusted {
			coverage.Untrusted++
			continue
		}
		trusted[target.Subject.TargetRef] = target
		refs = append(refs, target.Subject.TargetRef)
	}
	rows, e := tx.Query(ctx, `SELECT k.ref,coalesce(m.id,0),coalesce(m.catalog_digest,''),coalesce(m.observed_at<=$3,false)
 FROM unnest($2::text[]) k(ref) LEFT JOIN LATERAL (
 SELECT r.id,r.catalog_digest,r.observed_at `+retainedComponent+`AND r.target_ref=k.ref ORDER BY r.id DESC LIMIT 1
 ) m ON true ORDER BY m.id DESC NULLS LAST,k.ref`, ws, refs, g.GeneratedAt.Add(-ci.MaxAge))
	if e != nil {
		return e
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var ref, digest string
		var id int64
		var expired bool
		if e = rows.Scan(&ref, &id, &digest, &expired); e != nil {
			return e
		}
		switch {
		case id == 0:
			coverage.Missing++
		case digest != g.digest:
			coverage.Historical++
		case expired:
			coverage.Expired++
			g.supplySignals = append(g.supplySignals, workSignal{Kind: "supply", Signal: "component_expired", Target: assessmentDigest([]string{"component_expired", ref}), Priority: 2, SourceID: id, Ref: ref})
		case len(ids) >= componentGraphResultLimit:
			g.Truncated = true
		default:
			ids = append(ids, id)
		}
	}
	if e = rows.Err(); e != nil || len(ids) == 0 {
		return e
	}
	rows, e = tx.Query(ctx, "SELECT "+componentFields+retainedComponent+`AND r.id=ANY($2::bigint[]) ORDER BY r.id DESC`, ws, ids)
	if e != nil {
		return e
	}
	versions, e := pgx.CollectRows(rows, scanComponentVersion)
	if e != nil {
		return e
	}
	for _, v := range versions {
		target := trusted[v.Result.Subject.TargetRef]
		if !slices.Equal(target.publicKey, v.publicKey) || target.Subject != v.Result.Subject {
			return ErrConflict
		}
		coverage.Sampled++
		if !v.Summary.Matched {
			coverage.Mismatched++
		}
		if v.Summary.Unassessed > 0 {
			coverage.Unassessed++
		} else {
			coverage.Evaluated++
		}
		coverage.HighRisk += v.Summary.High + v.Summary.Critical
		g.supplySignals = append(g.supplySignals, componentWork(v)...)
	}
	slices.SortStableFunc(versions, func(a, b ComponentVersion) int {
		return cmp.Compare(b.Summary.Critical+b.Summary.High, a.Summary.Critical+a.Summary.High)
	})
	budget := componentGraphNodeLimit
	for _, v := range versions {
		// A mismatch is evidence about a different artifact. Do not attach its
		// dependencies to the catalog asset or infer a runtime deployment.
		if !v.Summary.Matched {
			continue
		}
		if budget <= 0 {
			g.Truncated = true
			break
		}
		target := trusted[v.Result.Subject.TargetRef]
		parent := g.catalog[riskAsset{target.Subject.Kind, target.AssetID}]
		if target.Subject.Kind == "skill" {
			parent = AIRiskGraphNode{ID: g.key.ref("risk-skill", target.AssetID), Kind: "skill", Status: "active", PolicyRef: g.key.ref("risk-skill-pin", target.Subject.ExpectedDigest)}
			for _, id := range target.Applications {
				g.link(g.catalog[riskAsset{"application", id}], parent, "catalog", "application_skill", AgentBehaviorStep{})
			}
		}
		items := slices.Clone(v.Result.Components)
		rank := func(c ci.Component) int {
			switch c.Severity {
			case "critical":
				return 0
			case "high":
				return 1
			case "unknown":
				return 2
			default:
				return 3
			}
		}
		slices.SortStableFunc(items, func(a, b ci.Component) int { return cmp.Compare(rank(a), rank(b)) })
		if len(items) > budget {
			items = items[:budget]
			g.Truncated = true
		}
		budget -= len(items)
		nodes := map[string]AIRiskGraphNode{}
		for _, c := range items {
			n := AIRiskGraphNode{ID: g.key.ref("risk-component", target.Subject.TargetRef+"/"+c.Ref), Kind: "component", Status: "observed", PolicyRef: g.key.ref("risk-component-evidence", assessmentDigest(c))}
			if rank(c) <= 1 {
				n.Severity = "high"
			} else if c.Severity == "medium" {
				n.Severity = "medium"
			}
			g.link(parent, n, "inventory", "artifact_component", AgentBehaviorStep{})
			nodes[c.Ref] = n
		}
		for _, c := range items {
			for _, child := range c.Dependencies {
				if dest, ok := nodes[child]; ok {
					g.link(nodes[c.Ref], dest, "inventory", "component_dependency", AgentBehaviorStep{})
				}
			}
		}
	}
	return nil
}
