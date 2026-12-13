package store

import (
	"testing"
	"time"
)

func TestAIMonitorExpiryBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 19, 1, 23, 0, 0, time.UTC)
	r := AIRenewal{Kind: "model_scan"}
	r.add(nil, now, 30)
	for _, delay := range []time.Duration{0, -time.Hour, 5 * time.Minute, 30 * 24 * time.Hour, 30*24*time.Hour + 2*time.Minute} {
		at := now.Add(delay)
		r.add(&at, now, 30)
	}
	if r.Missing != 1 || r.Expired != 2 || r.DueSoon != 2 || r.Current != 1 || r.EarliestExpiry.Sub(now) != 5*time.Minute || r.NextChange.Sub(now) != 2*time.Minute {
		t.Fatal(r)
	}
	p := AIMonitorPolicy{Mode: "automatic", IntervalMinutes: 15, RenewalDays: 30}
	check := AIMonitorCheck{AsOf: now, Renewals: []AIRenewal{r}}
	if !p.valid() || p.next(check).Sub(now) != 2*time.Minute {
		t.Fatal("threshold ignored")
	}
	p.Mode = "interval"
	if p.next(check).Sub(now) != 15*time.Minute {
		t.Fatal("custom interval ignored")
	}
	p.Mode = "manual"
	if p.next(check) != nil {
		t.Fatal("manual mode rearmed")
	}
	p.Mode = "other"
	if p.valid() {
		t.Fatal("unsupported mode accepted")
	}
	p.Mode = "interval"
	p.IntervalMinutes = 1
	if p.valid() {
		t.Fatal("unbounded frequency accepted")
	}
	actions := monitorActions([]AIControlCoverage{{"enabled_principal", "gap", 0, 1}, {"model_region_allowlist", "gap", 1, 4}, {"recent_healthy_node", "observed", 1, 1}}, check.Renewals)
	if len(actions) != 3 || actions[0].Priority != "urgent" || actions[0].Affected != 3 || actions[1].Priority != "renew" || actions[1].Affected != 2 || actions[2].Priority != "review" {
		t.Fatal("priority order")
	}
}
