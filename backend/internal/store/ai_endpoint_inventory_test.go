package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

func TestEndpointAIInventoryPreviewAndSourceCapacity(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	digest := assessmentDigest(f.ws.Slug)
	source, err := f.repo.CreateOperationsSource(ctx, f.ws.ID, f.user.ID, OperationsSourceInput{Name: "Synthetic endpoint discovery", Kind: "security_events", OwnerTeam: "Security"}, digest)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.pool.Exec(ctx, `
		INSERT INTO plume.ai_endpoint_inventory(workspace_id,source_id,device_ref,observed_at,report_digest,report)
		SELECT $1,$2,device,observed,$3,jsonb_build_object('deviceRef',device,'observedAt',observed,
			'os','linux','processScan','complete','tools','[]'::jsonb,'skills','[]'::jsonb,'skillScans','[]'::jsonb)
		FROM (SELECT lpad(to_hex(i),64,'0') AS device,
			now()-CASE WHEN i=1 THEN interval '31 days' ELSE interval '1 day' END AS observed
			FROM generate_series(1,$4::int) AS i) candidates
	`, f.ws.ID, source.ID, digest, endpointAIDeviceLimit)
	if err != nil {
		t.Fatal(err)
	}
	report := aiendpointdiscovery.Report{DeviceRef: strings.Repeat("a", 64), OS: "linux", ObservedAt: time.Now(), ProcessScan: aiendpointdiscovery.Unavailable}
	if _, err = f.repo.ReceiveEndpointAIDiscovery(ctx, digest, report); err != nil {
		t.Fatal("expired inventory failed to free capacity", err)
	}
	inventory, err := f.repo.EndpointAIInventory(ctx, f.ws.ID, f.user.ID)
	if err != nil || !inventory.HasMore || len(inventory.Items) != endpointAIListLimit || inventory.Items[0].DeviceRef != report.DeviceRef || !inventory.Items[0].Fresh {
		t.Fatal("bounded newest preview failed", inventory.Limit, inventory.HasMore, len(inventory.Items), err)
	}
	var stored int
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_endpoint_inventory WHERE source_id=$1`, source.ID).Scan(&stored); err != nil || stored != endpointAIDeviceLimit {
		t.Fatal("source inventory did not preserve its capacity", stored, err)
	}
	report.DeviceRef = strings.Repeat("b", 64)
	if _, err = f.repo.ReceiveEndpointAIDiscovery(ctx, digest, report); !errors.Is(err, ErrRuntimeLimit) {
		t.Fatal("source accepted more devices than its declared limit", err)
	}
}

func TestEndpointAIResultsHideLegacyNamesAndRequireNewReview(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	tokenDigest := assessmentDigest(f.ws.Slug)
	const raw = "private-endpoint-fixture"
	source, err := f.repo.CreateOperationsSource(ctx, f.ws.ID, f.user.ID, OperationsSourceInput{Name: raw, Kind: "security_events", OwnerTeam: "Security"}, tokenDigest)
	if err != nil {
		t.Fatal(err)
	}
	ref := "skill-" + strings.Repeat("a", 32)
	now := time.Now().UTC().Truncate(time.Microsecond)
	report := aiendpointdiscovery.Report{DeviceRef: strings.Repeat("b", 64), OS: "linux", ObservedAt: now, ProcessScan: "complete", Tools: []string{"codex"},
		SkillScans: []aiendpointdiscovery.SkillScan{{Runtime: "codex", Status: "complete"}},
		Skills:     []aiendpointdiscovery.Skill{{Runtime: "codex", Name: ref, MarkerDigest: strings.Repeat("a", 64)}, {Runtime: "codex", Name: raw, MarkerDigest: strings.Repeat("c", 64)}}}
	legacyKey := endpointSkillKey(report.Skills[0])
	changes := map[string]EndpointAISkillChange{legacyKey: {PreviousDigest: strings.Repeat("f", 64), ChangedAt: now}}
	if _, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_endpoint_inventory(workspace_id,source_id,device_ref,observed_at,report_digest,report,skill_changes) VALUES($1,$2,$3,$4,$5,$6,$7)`, f.ws.ID, source.ID, report.DeviceRef, now, assessmentDigest(report), report, changes); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_endpoint_reviews(workspace_id,source_id,device_ref,kind,item_key,marker_digest,revision,status,reason,reviewed_by) VALUES($1,$2,$3,'skill',$4,$5,7,'approved',$6,$7)`, f.ws.ID, source.ID, report.DeviceRef, legacyKey, report.Skills[0].MarkerDigest, raw, f.user.ID); err != nil {
		t.Fatal(err)
	}
	view := func() EndpointAIObservation {
		t.Helper()
		v, err := f.repo.EndpointAIInventory(ctx, f.ws.ID, f.user.ID)
		if err != nil || len(v.Items) != 1 {
			t.Fatalf("endpoint count %d, err=%v", len(v.Items), err)
		}
		wire, _ := json.Marshal(v)
		if strings.Contains(string(wire), raw) || strings.Contains(string(wire), strings.Repeat("f", 64)) {
			t.Fatal("old source name, marker history or review escaped")
		}
		return v.Items[0]
	}
	first := view()
	if first.Fresh || first.ResultProtocol != 0 || len(first.Skills) != 2 || first.Skills[0].Name == ref || first.Skills[0].Review != nil || first.Skills[0].MarkerDigest != "" || first.Skills[0].Change != nil {
		t.Fatal("legacy skill masqueraded as a private result")
	}
	in := EndpointAIReviewInput{SourceID: source.ID, DeviceRef: report.DeviceRef, Kind: "skill", ItemKey: legacyKey, MarkerDigest: report.Skills[0].MarkerDigest, ObservedAt: now, Status: "approved", Reason: raw}
	if err := f.repo.ReviewEndpointAI(ctx, f.ws.ID, f.user.ID, in); err == nil {
		t.Fatal("accepted review against legacy fingerprint")
	}
	if _, err := f.repo.ReceiveEndpointAIDiscovery(ctx, tokenDigest, report); !errors.Is(err, ErrInvalid) {
		t.Fatalf("raw input accepted: %v", err)
	}
	report.Skills = report.Skills[:1]
	if _, err := f.repo.ReceiveEndpointAIDiscovery(ctx, tokenDigest, report); err != nil {
		t.Fatal(err)
	}
	current := view()
	if !current.Fresh || current.ResultProtocol != 1 || current.Skills[0].Name != ref || current.Skills[0].Change != nil || current.Skills[0].Review != nil {
		t.Fatal("legacy history or approval applied to new result")
	}
	if err := f.repo.ReviewEndpointAI(ctx, f.ws.ID, f.user.ID, in); err != nil {
		t.Fatal(err)
	}
	review := view().Skills[0].Review
	if review == nil || review.Status != "approved" || review.Revision != 1 || review.Owner == f.user.Username || review.Reason == raw {
		t.Fatal("new review projection failed")
	}
	var old, private int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE result_protocol=0 AND reason=$1),count(*) FILTER(WHERE result_protocol=1 AND reason<>$1) FROM plume.ai_endpoint_reviews WHERE source_id=$2`, raw, source.ID).Scan(&old, &private); err != nil || old != 1 || private != 1 {
		t.Fatalf("old review preserved=%d new projection=%d err=%v", old, private, err)
	}
}
