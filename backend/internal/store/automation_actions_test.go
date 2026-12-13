package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAutomationActionsCountAndExplainDefaultRecovery(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var ids []int64
	for i, reason := range []string{"collection_failed", "collection_timeout", "scope_denied", "configuration_required", "upstream_stale", "rules_unavailable", "result_limit"} {
		input := DiscoverySourceInput{Source: fmt.Sprintf("private-source-%d", i), System: "mysql", Provider: "mysql", Database: "private-database", IntervalMinutes: 15, Enabled: true}
		token := operationsTestDigest(f.ws.Slug + input.Source)
		source, e := f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, 0, input, token)
		must(e)
		ids = append(ids, source.ID)
		c, e := f.repo.ClaimDiscovery(ctx, token, fmt.Sprintf("%032x", i+1))
		must(e)
		if c == nil {
			t.Fatal("no claim")
		}
		_, e = f.repo.SubmitDiscovery(ctx, token, DiscoverySubmission{SourceID: c.SourceID, Revision: c.Revision, RunRef: c.RunRef, Status: "error", ErrorCode: reason, ObservedAt: time.Now().UTC()})
		must(e)
	}
	status := func(expectedAuto int) AutomationStatus {
		t.Helper()
		v, e := f.repo.AutomationStatus(ctx, f.ws.ID, f.user.ID)
		must(e)
		if v.AutomaticRecovery != expectedAuto || v.Channels[0].Failed != len(ids) || v.Attention != len(ids) || v.ManualAttention != len(ids)-expectedAuto {
			t.Fatalf("counts %d %d %d", v.Attention, v.AutomaticRecovery, v.ManualAttention)
		}
		var seen []int64
		for _, a := range v.Actions {
			if a.Kind != "discovery" || a.Guidance == "" || a.State != "failed" || a.Count != len(a.TargetIDs) || !slices.IsSorted(a.TargetIDs) || (a.Role == "system") != (a.NextAttemptAt != nil) {
				t.Fatal("invalid group", a)
			}
			if a.Role == "system" && (a.Reason != "collection_retry" || !a.NextAttemptAt.After(v.AsOf)) {
				t.Fatal("wrong retry", a)
			}
			if a.Reason == "scope_denied" && a.Role != "owner" {
				t.Fatal("scope escalation")
			}
			seen = append(seen, a.TargetIDs...)
		}
		slices.Sort(seen)
		if !slices.Equal(seen, ids) {
			t.Fatal("missing or duplicate IDs")
		}
		data, e := json.Marshal(v)
		must(e)
		if strings.Contains(string(data), "private-") {
			t.Fatal("source text disclosed")
		}
		return v
	}
	if len(status(2).Actions) != 6 {
		t.Fatal("temporary problems should be grouped")
	}
	_, e := f.pool.Exec(ctx, "UPDATE plume.discovery_sources SET consecutive_failures=4 WHERE id=$1", ids[0])
	must(e)
	status(1)
	_, e = f.pool.Exec(ctx, "UPDATE plume.discovery_sources SET next_run_at=now()-interval '4 minutes',last_contact_at=now() WHERE id=$1", ids[1])
	must(e)
	status(0)
}

func TestAutomationActionBoundedExamplesAndMembership(t *testing.T) {
	f := newOperationsFixture(t)
	ctx := f.ctx
	_, e := f.pool.Exec(ctx, `INSERT INTO plume.discovery_sources(workspace_id,source,provider,system,database_name,token_hash,created_by,next_run_at,interval_minutes)
   SELECT $1,'s'||seq,'mysql','mysql','db',md5($3||seq)||md5($3||seq),$2,now()-interval '30 minutes',15
   FROM generate_series(1,52) seq`, f.workspace.ID, f.owner.ID, f.slug)
	f.must(t, e)
	v, e := f.repo.AutomationStatus(ctx, f.workspace.ID, f.viewer.ID)
	f.must(t, e)
	if len(v.Actions) != 1 || v.Actions[0].Reason != "agent_offline" || v.Actions[0].Count != 52 || len(v.Actions[0].TargetIDs) != 50 || !slices.IsSorted(v.Actions[0].TargetIDs) || v.Attention != 52 || v.ManualAttention != 52 || v.AutomaticRecovery != 0 {
		t.Fatal("bounded diagnostic scope", v.Actions)
	}
	if _, e = f.repo.AutomationStatus(ctx, f.workspace.ID, f.foreign.ID); e == nil {
		t.Fatal("foreign workspace")
	}
	_, e = f.pool.Exec(ctx, "UPDATE plume.discovery_sources SET enabled=false WHERE workspace_id=$1", f.workspace.ID)
	f.must(t, e)
	v, e = f.repo.AutomationStatus(ctx, f.workspace.ID, f.viewer.ID)
	f.must(t, e)
	if v.Channels[0].Paused != 52 || v.Attention != 0 || len(v.Actions) != 0 {
		t.Fatal("paused sources should not trigger recovery")
	}
}
