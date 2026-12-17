package store

import (
	"context"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/jackc/pgx/v5"
)

// Only a real trace identifier can link stages. A source may deliver the
// downstream operation first. Re-read bounded traces while the source row
// is locked, so out-of-order batches produce one finding per downstream
// observation, independently of the original alert. Neither is actionable
// evidence for a gateway hold.
type chainPoint struct {
	ID         int64
	Trace      string
	Seen       time.Time
	Operation  string
	Signal     string
	Outcome    string
	Classes    []string
	Reported   bool
	EventID    string
	Inspection string
	Links      []aiobserve.ValueLink
}

func chainRelevant(e aiobserve.Event) bool {
	if e.Trace == "" || e.Outcome != "succeeded" && e.Outcome != "observed" {
		return false
	}
	return e.ContextRisk || e.Signal == "injection" || e.Operation == "tool" || len(e.Categories) > 0 && slices.Contains([]string{"retrieval", "chat", "generation", "completion"}, e.Operation)
}
func chainHits(ctx context.Context, tx pgx.Tx, ws, source int64, refs map[string]bool) ([]defenseHit, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(refs))
	for key := range refs {
		keys = append(keys, key)
	}
	points, err := listDefenseRows[chainPoint](ctx, tx, `SELECT p.id,t.trace,p.observed_at,p.event->>'operation',CASE WHEN p.event->>'contextRisk'='true' THEN 'injection' ELSE p.event->>'signal' END,p.event->>'outcome',
      ARRAY(SELECT jsonb_array_elements_text(p.event->'categories')),
      EXISTS(SELECT FROM plume.ai_defense_evidence e WHERE e.workspace_id=$1 AND e.origin='observer_chain' AND e.ref_id=p.id AND e.ref_id>0),
      p.event_id,p.event->>'inspection',p.value_links
    FROM unnest($3::text[]) t(trace) CROSS JOIN LATERAL (
       SELECT o.id,o.observed_at,o.event,o.event_id,o.value_links FROM plume.ai_observations o
       WHERE o.workspace_id=$1 AND o.source_id=$2 AND o.trace_ref=t.trace AND o.observed_at>statement_timestamp()-interval '7 days'
       ORDER BY o.observed_at,o.id LIMIT 64
    ) p ORDER BY t.trace,p.observed_at,p.id`, ws, source, keys)
	if err != nil {
		return nil, err
	}
	return detectChains(points), nil
}
func detectChains(points []chainPoint) []defenseHit {
	var hits []defenseHit
	values := map[int64][]string{}
	for _, link := range matchChainValues(points) {
		if !slices.Contains(values[link.To], link.Category) {
			values[link.To] = append(values[link.To], link.Category)
		}
	}
	var trace string
	var injection time.Time
	fromRetrieval := map[string]time.Time{}
	for _, p := range points {
		if p.Trace != trace {
			trace = p.Trace
			injection = time.Time{}
			clear(fromRetrieval)
		}
		if trace == "" || p.Outcome != "succeeded" && p.Outcome != "observed" {
			continue
		}
		if p.Signal == "injection" {
			injection = p.Seen
		}
		if p.Operation == "retrieval" {
			for _, k := range p.Classes {
				if k != "other" {
					fromRetrieval[k] = p.Seen
				}
			}
		}
		if p.Reported || !slices.Contains([]string{"tool", "chat", "generation", "completion"}, p.Operation) {
			continue
		}
		hit := defenseHit{Ref: p.ID, ObservedAt: p.Seen, Operation: p.Operation, Outcome: "correlated"}
		within := func(t time.Time) bool { return p.Seen.After(t) && p.Seen.Sub(t) <= 10*time.Minute }
		for _, k := range p.Classes {
			if within(fromRetrieval[k]) {
				hit.Categories = append(hit.Categories, k)
			}
		}
		switch {
		case p.Operation == "tool" && within(injection):
			hit.Signal = "injection_then_tool"
		case len(values[p.ID]) > 0:
			hit.Signal = "retrieval_value_model"
			if p.Operation == "tool" {
				hit.Signal = "retrieval_value_tool"
			}
			hit.Categories = values[p.ID]
			slices.Sort(hit.Categories)
		case p.Operation == "tool" && len(hit.Categories) > 0:
			hit.Signal = "retrieval_then_tool"
		case len(hit.Categories) > 0:
			hit.Signal = "retrieval_then_model"
		default:
			continue
		}
		hits = append(hits, hit)
	}
	return hits
}

// A local comparison is untrusted until both actual observations exist in
// this source and bounded trace. Recheck direction, time, inspection and
// class at query time; never expose opaque event keys to the console.
type DefenseValueMatch struct {
	From     int64  `json:"from"`
	To       int64  `json:"to"`
	Category string `json:"category"`
}

func matchChainValues(points []chainPoint) []DefenseValueMatch {
	if !slices.ContainsFunc(points, func(p chainPoint) bool { return len(p.Links) > 0 }) {
		return nil
	}
	observed := make(map[string]*chainPoint, len(points))
	for i := range points {
		p := &points[i]
		if p.Trace != "" && p.EventID != "" && (p.Outcome == "observed" || p.Outcome == "succeeded") && (p.Inspection == "limited" || p.Inspection == "sampled") {
			observed[p.EventID] = p
		}
	}
	var out []DefenseValueMatch
	seen := map[DefenseValueMatch]bool{}
	for i := range points {
		p := &points[i]
		if observed[p.EventID] != p {
			continue
		}
		for _, l := range p.Links {
			a, b := p, observed[l.Peer]
			if b == nil || a.Trace != b.Trace || l.Event != p.EventID || !slices.Contains(a.Classes, l.Category) || !slices.Contains(b.Classes, l.Category) {
				continue
			}
			if b.Operation == "retrieval" {
				a, b = b, a
			}
			if a.Operation != "retrieval" || !slices.Contains([]string{"tool", "chat", "generation", "completion"}, b.Operation) ||
				!a.Seen.Before(b.Seen) || b.Seen.Sub(a.Seen) > 10*time.Minute {
				continue
			}
			v := DefenseValueMatch{From: a.ID, To: b.ID, Category: l.Category}
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}
