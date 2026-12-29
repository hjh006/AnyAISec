package aidranalysis

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func signal(id, source, kind, severity string, d time.Duration) Event {
	return Event{
		ID: id, Source: source, Kind: kind, Severity: severity, EntityRef: "test-subject",
		ObservedAt: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC).Add(d),
	}
}

func gateway(kinds ...string) []Event {
	var events []Event
	for i, kind := range kinds {
		events = append(events, signal(fmt.Sprintf("gateway:%d", i+1), "gateway", kind, "P3", time.Duration(i)*time.Second))
	}
	return events
}

func finding(t *testing.T, events []Event, rule string) Finding {
	t.Helper()
	findings := Analyze(events)
	for _, f := range findings {
		if f.Rule == rule {
			return f
		}
	}
	t.Fatalf("missing %s in %+v", rule, findings)
	return Finding{}
}

func TestRulesWithTraceableGuidance(t *testing.T) {
	sequence := gateway("sensitive_read", "tool", "model", "denied", "tool_blocked", "denied", "injection", "credential_rebind", "tool", "output_blocked", "tool_unknown", "sensitive_egress", "tool", "tool", "tool", "tool", "tool", "tool", "tool")
	sequence[3].Severity = "P1"
	sequence = append(sequence,
		signal("signal:1", "identity", "identity_risk", "P1", 0),
		signal("signal:2", "edr", "endpoint_alert", "P2", time.Minute),
		signal("signal:3", "browser", "policy_block", "P2", time.Minute),
		signal("signal:4", "browser", "policy_block", "P2", time.Minute),
		signal("signal:5", "browser", "policy_block", "P2", 2*time.Minute),
	)
	canonical := Analyze(sequence)
	if len(canonical) != len(rules) {
		t.Fatalf("matched %d of %d rules", len(canonical), len(rules))
	}
	for rule := range rules {
		f := finding(t, sequence, rule)
		if b, e := hex.DecodeString(f.Key); e != nil || len(b) != 32 || strings.ToLower(f.Key) != f.Key {
			t.Fatalf("%s key %q", rule, f.Key)
		}
		if f.Impact == "" || f.Recommendation == "" || f.Retest == "" || f.Title == "" || len(f.Evidence) == 0 {
			t.Fatalf("missing guidance %s", rule)
		}
		plan := InvestigateOffline(f, sequence)
		if plan.Mode != "rules" || len(plan.Steps) != 6 || len(plan.Gaps) == 0 || plan.Focus == "" {
			t.Fatalf("%s cannot be reviewed: %+v", rule, plan)
		}
		if len(plan.Steps[0].Evidence) != len(f.Evidence) || plan.Steps[4].Summary != f.Recommendation || plan.Steps[5].Summary != f.Retest {
			t.Fatalf("review drift: %+v", plan)
		}
		for _, step := range plan.Steps {
			for _, id := range step.Evidence {
				if strings.HasPrefix(id, "gateway:") != strings.HasPrefix(f.Evidence[0], "gateway:") {
					t.Fatalf("scope mixed in %s evidence", rule)
				}
			}
		}
	}
	for i := 1; i < len(canonical); i++ {
		prev, next := canonical[i-1], canonical[i]
		if prev.Severity > next.Severity || prev.Severity == next.Severity && prev.At.Before(next.At) {
			t.Fatalf("wrong priority %+v", canonical)
		}
	}
	reversed := slices.Clone(sequence)
	slices.Reverse(reversed)
	if !reflect.DeepEqual(canonical, Analyze(append(reversed, sequence...))) {
		t.Fatal("arrival order or replay changed findings")
	}
	if !slices.Equal(finding(t, sequence, "sensitive_model_tool").Evidence, []string{"gateway:1", "gateway:3", "gateway:19"}) {
		t.Fatal("latest chain not selected")
	}
}

func TestNoFabricatedSequences(t *testing.T) {
	t.Run("bad scope", func(t *testing.T) {
		events := gateway("sensitive_read", "tool")
		events[0].EntityRef = "unrelated"
		if len(Analyze(events)) != 0 {
			t.Fatal("crossed entity")
		}
		events[0].EntityRef = events[1].EntityRef
		events[0].Source = "browser"
		if len(Analyze(events)) != 0 {
			t.Fatal("source introduced a gateway operation")
		}
	})
	t.Run("equal times", func(t *testing.T) {
		events := gateway("sensitive_read", "tool", "denied", "denied", "denied", "tool")
		for i := range events {
			events[i].ObservedAt = events[0].ObservedAt
		}
		if matches := Analyze(events); len(matches) != 1 || matches[0].Rule != "repeated_denials" {
			t.Fatalf("created order at a tie: %+v", matches)
		}
	})
	t.Run("conflicting replay", func(t *testing.T) {
		events := gateway("tool_blocked", "denied", "denied")
		conflict := events[2]
		conflict.Kind = "tool"
		if len(Analyze(append(events, conflict, events[2]))) != 0 {
			t.Fatal("counted contradictory evidence")
		}
	})
	t.Run("invalid event", func(t *testing.T) {
		events := gateway("tool_unknown", "injection", "output_blocked", "sensitive_egress", "injection", "tool_unknown")
		events[0].ID = ""
		events[1].EntityRef = ""
		events[2].Severity = "P4"
		events[3].ObservedAt = time.Time{}
		events[4].Source = "untrusted"
		events[5].Kind = "untrusted"
		if len(Analyze(events)) != 0 {
			t.Fatal("invalid signal entered analysis")
		}
	})
	t.Run("new evidence new key", func(t *testing.T) {
		events := gateway("tool_unknown", "tool_unknown")
		if finding(t, events, "tool_unknown").Key == finding(t, events[:1], "tool_unknown").Key {
			t.Fatal("event change did not change key")
		}
	})
}

func TestWindows(t *testing.T) {
	for _, tc := range []struct {
		rule   string
		events []Event
		window time.Duration
	}{
		{"sensitive_then_tool", gateway("sensitive_read", "tool"), 30 * time.Minute},
		{"sensitive_model_tool", gateway("sensitive_read", "model", "tool"), 30 * time.Minute},
		{"tool_burst", gateway("tool", "tool", "tool", "tool", "tool", "tool", "tool", "tool"), time.Minute},
		{"repeated_denials", gateway("denied", "denied", "denied"), 10 * time.Minute},
		{"denials_then_tool", gateway("denied", "denied", "denied", "tool"), 10 * time.Minute},
		{"injection_then_tool", gateway("injection", "tool"), 10 * time.Minute},
		{"rebind_then_tool", gateway("credential_rebind", "tool"), 10 * time.Minute},
		{"device_risk_with_ai", []Event{signal("1", "desktop", "process_start", "P3", 0), signal("2", "siem", "correlated_alert", "P2", 0)}, 15 * time.Minute},
		{"cross_domain_alerts", []Event{signal("1", "xdr", "correlated_alert", "P2", 0), signal("2", "identity", "identity_risk", "P2", 0)}, 15 * time.Minute},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			last := &tc.events[len(tc.events)-1]
			last.ObservedAt = tc.events[0].ObservedAt.Add(tc.window)
			finding(t, tc.events, tc.rule)
			last.ObservedAt = last.ObservedAt.Add(time.Nanosecond)
			for _, f := range Analyze(tc.events) {
				if f.Rule == tc.rule {
					t.Fatal("exceeded correlation window")
				}
			}
		})
	}
}

func TestCollectorSignals(t *testing.T) {
	events := []Event{
		signal("s1", "siem", "correlated_alert", "P3", 0),
		signal("s2", "coding", "process_stop", "P3", time.Minute),
		signal("s3", "edr", "endpoint_alert", "P2", time.Minute),
		signal("s4", "edr", "endpoint_alert", "P2", 2*time.Minute),
	}
	if len(Analyze(events)) != 0 {
		t.Fatal("counted low severity, duplicate domains or process stop")
	}
	events = append(events, signal("s5", "browser", "ai_usage", "P3", 2*time.Minute))
	if !slices.Equal(finding(t, events, "device_risk_with_ai").Evidence, []string{"s4", "s5"}) {
		t.Fatal("wrong activity correlation")
	}
	events[4].EntityRef = "other"
	if len(Analyze(events)) != 0 {
		t.Fatal("mixed device identities")
	}
}

func TestInvestigationIsDerivedAndBounded(t *testing.T) {
	events := gateway("sensitive_read", "model", "tool")
	f := finding(t, events, "sensitive_model_tool")
	f.Title = "UNTRUSTED"
	f.Recommendation = "UNTRUSTED"
	f.Severity = "UNTRUSTED"
	events = append(events,
		signal("extra", "gateway", "credential_rebind", "P3", time.Minute),
		signal("late", "gateway", "tool", "P3", 16*time.Minute),
		signal("foreign", "edr", "endpoint_alert", "P2", time.Minute))
	result := InvestigateOffline(f, events)
	data, _ := json.Marshal(result)
	if len(result.Steps) != 6 || strings.Contains(string(data), "UNTRUSTED") || !slices.Equal(result.Steps[1].Evidence, []string{"gateway:1", "gateway:2", "gateway:3", "extra"}) {
		t.Fatalf("unsafe investigation %s", data)
	}
	for _, invalid := range []Finding{{}, {Key: f.Key, Rule: f.Rule, EntityRef: f.EntityRef, Evidence: f.Evidence[:2]}, {Key: f.Key, Rule: f.Rule, EntityRef: "other", Evidence: f.Evidence}} {
		result := InvestigateOffline(invalid, events)
		if len(result.Steps) != 1 || len(result.Steps[0].Evidence) != 0 {
			t.Fatal("incomplete evidence used")
		}
	}
	events[0].ObservedAt = events[0].ObservedAt.Add(-time.Minute)
	if len(InvestigateOffline(f, events).Steps) != 1 {
		t.Fatal("reused altered evidence")
	}
}

func TestScopeHasBoundedRepresentativeEvidence(t *testing.T) {
	events := gateway("output_blocked")
	f := finding(t, events, "output_blocked")
	for i := 0; i < 50; i++ {
		events = append(events, signal(fmt.Sprintf("sample:%d", i), "gateway", "model", "P3", time.Duration(i)*time.Second))
	}
	events = append(events, signal("after:1", "gateway", "injection", "P1", 2*time.Minute))
	plan := InvestigateOffline(f, events)
	if !slices.Equal(plan.Steps[1].Evidence, []string{"gateway:1", "sample:49", "after:1"}) || !strings.Contains(plan.Steps[3].Summary, "上下文") || !strings.Contains(plan.Gaps[0], "示例") {
		t.Fatalf("incomplete representative evidence: %+v", plan)
	}
}

func BenchmarkAnalyze(b *testing.B) {
	events := make([]Event, 4000)
	for i := range events {
		events[i] = signal(fmt.Sprintf("signal:%d", i), "gateway", []string{"denied", "tool", "sensitive_read", "model", "tool"}[i%5], "P3", time.Duration(i)*time.Millisecond)
		events[i].EntityRef = fmt.Sprintf("root:%d", i%64)
	}
	b.ReportAllocs()
	for b.Loop() {
		Analyze(events)
	}
}

func TestProcessLabelsDescribeObservations(t *testing.T) {
	for kind, want := range map[string]string{"process_start": "发现进程", "process_stop": "进程消失"} {
		events := []Event{signal("1", "coding", kind, "P1", 0)}
		report := InvestigateOffline(finding(t, events, "collector_priority"), events)
		if !strings.Contains(report.Steps[0].Summary, want) || strings.Contains(report.Steps[0].Summary, "启动") || strings.Contains(report.Steps[0].Summary, "结束") {
			t.Fatalf("%s was described as an exact process transition: %+v", kind, report)
		}
	}
}
