package aidranalysis

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIndependentControlEvidence(t *testing.T) {
	for kind, spec := range controlRules {
		t.Run(kind, func(t *testing.T) {
			e := signal("control:example", "control", kind, "P2", 0)
			e.Control = kind
			if kind == "receipt_conflict" {
				e.Control = "receipt_gap"
			}
			f := finding(t, []Event{e}, kind)
			if f.Title != spec.title || f.Recommendation == "" || f.Retest == "" || len(f.Evidence) != 1 {
				t.Fatalf("missing control guidance: %+v", f)
			}
			// Identical entity references must not allow unrelated telemetry
			// to influence a configuration check.
			report := InvestigateOffline(f, []Event{e, signal("signal:1", "identity", "identity_risk", "P1", 0), signal("gateway:1", "gateway", "tool_unknown", "P1", 0)})
			if len(report.Steps) != 6 || report.Mode != "rules" || len(report.Steps[1].Evidence) != 1 || report.Steps[1].Summary != spec.impact {
				t.Fatalf("incorrect control report: %+v", report)
			}
			e.Kind, e.Severity = "control_verified", "P3"
			if len(Analyze([]Event{e})) != 0 {
				t.Fatal("verified check was reported as a finding")
			}
			e.Kind, e.Source, e.Severity = kind, "edr", "P1"
			if len(Analyze([]Event{e})) != 0 {
				t.Fatal("collector claimed a local check")
			}
		})
	}
}

func TestLocalReviewOmitsControlReferences(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(payload), "secret-") || !strings.Contains(string(payload), "control/identity_gap") {
			t.Errorf("unexpected model input")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"2,1"}}]}`)
	}))
	defer server.Close()
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_URL", server.URL+"/v1/chat/completions")
	t.Setenv("PLUME_TRACEWING_LOCAL_MODEL_NAME", "test")
	e := signal("control:secret-check", "control", "identity_gap", "P2", 0)
	e.Control, e.ApplicationRef, e.EntityRef = "identity_gap", "secret-reference", "secret-object"
	events := []Event{e}
	plan := Investigate(t.Context(), finding(t, events, e.Kind), events)
	if plan.Mode != "local_model" || !strings.Contains(plan.Focus, "过期") {
		t.Fatalf("missing local control review: %+v", plan)
	}
}
