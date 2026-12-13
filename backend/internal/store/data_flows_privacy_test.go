package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDataFlowPrivateScopesKeepIdentityAndFrozenEvidence(t *testing.T) {
	f, other := assessmentSourceTestStore(t), assessmentSourceTestStore(t)
	ctx := t.Context()
	const private = "synthetic-private-flow"
	now := time.Now().UTC().Truncate(time.Microsecond)
	scope := DataFlowFilter{Service: private + "-service", Category: private + "-category", Focus: private + "-focus"}
	graph := DataFlowGraph{Scope: scope, GeneratedAt: now, WindowStart: now.Add(-time.Hour), RetentionDays: 7, Warnings: []string{private}, Nodes: []DataFlowNode{
		{ID: "table:237", Kind: "table", AssetID: 237, Label: private, Category: "personal", Categories: []string{"email", private}, Evidence: []DataFlowEvidence{{Kind: "catalog_discovery", Source: private, SourceID: 1, Record: private, Warnings: []string{private}, Details: map[string]any{"free": private}}}},
		{ID: "api:" + flowID(scope.Service, "GET", "/"+private), Kind: "api", Label: "GET /" + private, Service: scope.Service},
	}}
	graph.Edges = []DataFlowEdge{{ID: private, From: graph.Nodes[1].ID, To: "table:237", Relation: "database_target", Categories: []string{"email"}, Evidence: []DataFlowEvidence{}}}
	graph.Summary = summarizeDataFlow(graph)
	originalDigest := flowDigest(graph)
	var oldID int64
	if e := f.pool.QueryRow(ctx, `INSERT INTO plume.data_flow_snapshots(workspace_id,actor_id,origin,scope,digest,payload)VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, f.ws.ID, f.user.ID, private, scope, originalDigest, graph).Scan(&oldID); e != nil {
		t.Fatal(e)
	}
	clean := func(v any) {
		t.Helper()
		b, _ := json.Marshal(v)
		if strings.Contains(string(b), private) || strings.Contains(string(b), graph.Nodes[1].ID) {
			t.Fatal("flow result contains private label or dictionary-testable node ID")
		}
	}
	read := func(s *Store, w, a, id int64) DataFlowSnapshot {
		t.Helper()
		v, e := s.DataFlowSnapshot(ctx, w, a, id)
		if e != nil {
			t.Fatal(e)
		}
		clean(v)
		return v
	}
	h := read(f.repo, f.ws.ID, f.user.ID, oldID)
	if h.Scope.Service == "" || h.Scope.Focus == "" || h.Graph.Summary != graph.Summary || h.Digest != flowDigest(h.Graph) || h.Digest == originalDigest {
		t.Fatal("legacy projection lost structure or digest")
	}
	if _, e := other.repo.DataFlowSnapshot(ctx, other.ws.ID, other.user.ID, oldID); !errors.Is(e, ErrNotFound) {
		t.Fatalf("cross-workspace snapshot read: %v", e)
	}
	capture := func(v DataFlowFilter) DataFlowSnapshot {
		t.Helper()
		snap, e := f.repo.CaptureDataFlowSnapshot(ctx, f.ws.ID, f.user.ID, v)
		if e != nil {
			t.Fatal(e)
		}
		clean(snap)
		return snap
	}
	first := capture(scope)
	replay := capture(first.Scope)
	if first.ID != replay.ID || first.Scope != h.Scope || first.Digest != flowDigest(first.Graph) {
		t.Fatal("scope cannot round-trip or deduplicate")
	}
	forged := DataFlowFilter{Service: "~" + strings.Repeat("A", 38), Category: "~" + strings.Repeat("A", 38)}
	unverified := capture(forged)
	if forged.Service == unverified.Scope.Service || forged.Category == unverified.Scope.Category {
		t.Fatal("an unsigned lookalike bypassed projection")
	}
	foreign, e := other.repo.CaptureDataFlowSnapshot(ctx, other.ws.ID, other.user.ID, scope)
	if e != nil || foreign.Scope.Service == first.Scope.Service {
		t.Fatalf("workspace reference separation: %v", e)
	}
	diff := scope
	diff.Service += "-another"
	otherScope := capture(diff)
	if otherScope.Scope.Service == first.Scope.Service || otherScope.ID == first.ID {
		t.Fatal("private scopes collapsed")
	}
	if _, e := f.repo.CompareDataFlowSnapshots(ctx, f.ws.ID, f.user.ID, oldID, otherScope.ID); !errors.Is(e, ErrInvalid) {
		t.Fatalf("compared different scopes: %v", e)
	}
	v, e := f.repo.CompareDataFlowSnapshots(ctx, f.ws.ID, f.user.ID, oldID, first.ID)
	if e != nil || len(v.RemovedEdges) != 1 {
		t.Fatalf("real change absent: %v", e)
	}
	clean(v)
	list, e := f.repo.ListDataFlowSnapshots(ctx, f.ws.ID, f.user.ID)
	if e != nil {
		t.Fatal(e)
	}
	clean(list)
	for _, s := range list {
		if s.ID == h.ID && (s.Digest != h.Digest || s.Scope != h.Scope) {
			t.Fatal("list did not match frozen detail")
		}
	}
	var original, cleanNew bool
	if e = f.pool.QueryRow(ctx, `SELECT (SELECT strpos(payload::text,$2)>0 AND digest=$3 FROM plume.data_flow_snapshots WHERE id=$1),(SELECT bool_and(strpos(scope::text||payload::text,$2)=0) FROM plume.data_flow_snapshots WHERE workspace_id=$4 AND id<>$1)`, oldID, private, originalDigest, f.ws.ID).Scan(&original, &cleanNew); e != nil || !original || !cleanNew {
		t.Fatalf("original retained=%t new rows clean=%t error=%v", original, cleanNew, e)
	}
}
