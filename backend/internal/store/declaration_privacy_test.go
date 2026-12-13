package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDeclarationResultsKeepOnlyReferences(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
	const marker = "private-customer-13900123456"
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	clean := func(label string, v any) {
		t.Helper()
		raw, err := json.Marshal(v)
		check(err)
		if strings.Contains(string(raw), marker) {
			t.Errorf("%s included customer text", label)
		}
	}
	for _, label := range []string{marker, "用户test@example.invalid", "客服 password=fixture", "Bearer test-only-token"} {
		if _, err := f.repo.CreateAsset(ctx, ws, label, "system", "QA"); err != ErrInvalid {
			t.Fatal("sensitive asset name accepted", err)
		}
	}
	node, err := f.repo.SaveClassificationTaxonomy(ctx, ws, actor, 0, ClassificationTaxonomyInput{Name: "Test category", Description: marker, Enabled: true})
	check(err)
	clean("taxonomy", node)
	var description string
	check(f.pool.QueryRow(ctx, `SELECT description FROM plume.classification_taxonomy WHERE id=$1`, node.ID).Scan(&description))
	clean("stored taxonomy", description)
	asset, err := f.repo.CreateAsset(ctx, ws, "fixture", "fixture", "QA")
	check(err)
	input := ActivityInput{AssetID: asset.ID, Kind: "cross_border", Name: marker, Purpose: marker, Recipient: marker, Region: marker, RetentionPolicy: marker, TransferPath: marker, Safeguards: marker}
	activity, err := f.repo.CreateActivity(ctx, ws, actor, input)
	check(err)
	clean("created activity", activity)
	if activity.Purpose == "" || activity.Safeguards == "" || activity.Purpose == activity.Safeguards {
		t.Error("activity references missing or not separated by field")
	}
	for _, same := range []ActivityInput{input, activity.ActivityInput} {
		current, err := f.repo.UpdateActivity(ctx, ws, actor, activity.ID, ActivityUpdateInput{ActivityInput: same, Revision: activity.Revision})
		check(err)
		if current.Revision != activity.Revision {
			t.Fatal("no-op changed revision")
		}
	}
	edit := activity.ActivityInput
	edit.Recipient = marker + "-second"
	updated, err := f.repo.UpdateActivity(ctx, ws, actor, activity.ID, ActivityUpdateInput{ActivityInput: edit, Revision: activity.Revision})
	check(err)
	history, err := f.repo.ActivityHistory(ctx, ws, actor, activity.ID, 0, 10)
	check(err)
	clean("activity history", history)
	if len(history) != 1 || history[0].After.Recipient != updated.Recipient || updated.Recipient == activity.Recipient || updated.Name != activity.Name {
		t.Fatal("activity references did not round trip")
	}
	binding, err := f.repo.SaveSecurityNetworkBinding(ctx, ws, actor, SecurityNetworkBindingInput{Site: marker, Circuit: marker, VRF: marker, ApplicationRef: marker, Region: marker, Receiver: marker, Purpose: marker, EvidenceRef: marker, AssetIDs: []int64{asset.ID}, ActivityIDs: []int64{activity.ID}})
	check(err)
	clean("created binding", binding)
	change, err := f.repo.CreateSecurityNetworkChange(ctx, ws, actor, SecurityNetworkChangeInput{BindingID: binding.ID, ExpectedRevision: binding.Revision, ProposedRegion: marker, ProposedApplicationRef: binding.ApplicationRef, Reason: marker})
	check(err)
	clean("proposal", change)
	if len(change.Warnings) != 1 {
		t.Error("same region or application produced a false change")
	}
	reviewed, err := f.repo.ReviewSecurityNetworkChange(ctx, ws, gatewayTestMember(t, f, "reviewer"), change.ID, "accepted", marker)
	check(err)
	clean("review", reviewed)
	var saved string
	check(f.pool.QueryRow(ctx, `SELECT to_jsonb(a)::text || to_jsonb(h)::text || to_jsonb(b)::text || to_jsonb(c)::text
        FROM plume.activities a JOIN plume.activity_changes h ON h.activity_id=a.id,
        plume.security_network_bindings b JOIN plume.security_network_changes c ON c.binding_id=b.id
        WHERE a.id=$1 AND c.id=$2`, activity.ID, change.ID).Scan(&saved))
	clean("stored records", saved)
	// Older installations can have raw declarations and notes. Exercise normal reads.
	_, err = f.pool.Exec(ctx, `UPDATE plume.security_network_bindings SET configuration=jsonb_set(configuration,'{receiver}',to_jsonb($2::text)) WHERE id=$1`, binding.ID, marker)
	check(err)
	_, err = f.pool.Exec(ctx, `UPDATE plume.security_network_changes SET review_note=$2,proposal=jsonb_set(proposal,'{reason}',to_jsonb($2::text)) WHERE id=$1`, change.ID, marker)
	check(err)
	_, err = f.pool.Exec(ctx, `UPDATE plume.activities SET purpose=$2 WHERE id=$1`, activity.ID, marker)
	check(err)
	legacy, err := f.repo.Activity(ctx, ws, activity.ID)
	check(err)
	clean("legacy activity", legacy)
	platform, err := f.repo.SecurityPlatform(ctx, ws, actor)
	check(err)
	clean("legacy platform", platform)
}
