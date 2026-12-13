package store

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestEndpointSkillBaselineOwnerBindingAndCurrentComparison(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, owner := f.ws.ID, f.user.ID
	reviewer := gatewayTestMember(t, f, "reviewer")
	secondOwner := gatewayTestMember(t, f, "owner")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	publicKey, signer, err := ed25519.GenerateKey(nil)
	must(err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	collidingName := "skill-" + strings.Repeat("9", 32)
	st := aisecurity.ArtifactStatement{Kind: "skill", AssetID: "codex:" + collidingName, Version: "v1", SourceRef: "fixture-registry",
		PublisherID: "fixture-publisher", Digest: strings.Repeat("a", 64), SkillPackage: &aisecurity.SignedSkillPackage{
			ArchiveSHA256: strings.Repeat("b", 64), ManifestSHA256: strings.Repeat("c", 64), ExpiresAt: now.Add(time.Hour)}}
	st.Signature = hex.EncodeToString(ed25519.Sign(signer, aisecurity.ArtifactSignatureMessage(st)))
	cfg := aiTestConfig()
	cfg.Policy.ArtifactProvenance = &aisecurity.ArtifactProvenancePolicy{
		Publishers: []aisecurity.ArtifactPublisher{{ID: st.PublisherID, PublicKey: hex.EncodeToString(publicKey)}},
		Statements: []aisecurity.ArtifactStatement{st}, SkillApplications: map[string][]string{st.AssetID: {cfg.Applications[0].ID}},
	}
	_, err = f.repo.SaveAISecurityConfiguration(ctx, ws, owner, 0, cfg)
	must(err)
	pack, err := f.repo.ImportAISecurityRegressionPack(ctx, ws, owner, "", BaselineAISecurityRegressionPack())
	must(err)
	publish := func(revision int64) {
		t.Helper()
		gate, err := f.repo.RunAISecurityRegression(ctx, ws, owner, pack.ID)
		must(err)
		_, err = f.repo.PublishAISecurity(ctx, ws, reviewer, revision, gate.ID, "independent review")
		must(err)
	}
	publish(1)
	ref, ok := aisecurity.SkillBaselineStatementRef(cfg, st.AssetID, now)
	if !ok {
		t.Fatal("signed fixture failed")
	}
	digest := assessmentDigest(f.ws.Slug)
	source, err := f.repo.CreateOperationsSource(ctx, ws, owner, OperationsSourceInput{Name: "Baseline fixture", Kind: "security_events", OwnerTeam: "Security"}, digest)
	must(err)
	baseline := aiendpointdiscovery.SkillBaseline{DeviceRef: strings.Repeat("d", 64), Runtime: "codex", SkillRef: "skill-" + strings.Repeat("e", 32),
		ExpectedMarkerRef: strings.Repeat("f", 64), StatementRef: ref, CatalogDigest: aisecurity.ConfigDigest(cfg)}
	report := aiendpointdiscovery.Report{OS: "linux", ProcessScan: aiendpointdiscovery.Complete, DeviceRef: baseline.DeviceRef, ObservedAt: now,
		SkillScans: []aiendpointdiscovery.SkillScan{{Runtime: baseline.Runtime, Status: aiendpointdiscovery.Complete}},
		Skills: []aiendpointdiscovery.Skill{{Runtime: baseline.Runtime, Name: baseline.SkillRef, MarkerDigest: strings.Repeat("1", 64)},
			{Runtime: baseline.Runtime, Name: collidingName, MarkerDigest: baseline.ExpectedMarkerRef}}}
	observe := func() {
		t.Helper()
		report.ObservedAt = report.ObservedAt.Add(time.Millisecond)
		_, err := f.repo.ReceiveEndpointAIDiscovery(ctx, digest, report)
		must(err)
	}
	compare := func(matches, mismatches int, sameDraft bool) {
		t.Helper()
		artifacts, err := f.repo.AISecurityArtifacts(ctx, ws, reviewer)
		must(err)
		if len(artifacts.Published) != 1 || len(artifacts.Draft) != 1 {
			t.Fatal("missing artifact")
		}
		for i, record := range []AIArtifactEvidence{artifacts.Published[0], artifacts.Draft[0]} {
			expectedMatches, expectedMismatches := matches, mismatches
			if i == 1 && !sameDraft {
				expectedMatches, expectedMismatches = 0, 0
			}
			comparison := "unverified"
			if expectedMatches+expectedMismatches > 0 {
				comparison = "source_reported_marker"
			}
			if record.MarkerMatches != expectedMatches || record.MarkerMismatches != expectedMismatches || record.MarkerComparison != comparison {
				t.Fatalf("unexpected counts/meaning: %+v", record)
			}
		}
	}
	register := func(actor, revision int64, b aiendpointdiscovery.SkillBaseline) (EndpointAISkillBaselineRecord, error) {
		return f.repo.RegisterEndpointAISkillBaseline(ctx, ws, actor, source.ID, revision, b)
	}
	observe()
	compare(0, 0, true)
	rawName := baseline
	rawName.SkillRef = collidingName
	if _, err := register(owner, 0, rawName); !errors.Is(err, ErrConflict) {
		t.Fatal("registered name was used as a device alias", err)
	}
	for _, raw := range []string{st.Digest, st.SkillPackage.ArchiveSHA256, st.SkillPackage.ManifestSHA256} {
		rawBaseline := baseline
		rawBaseline.ExpectedMarkerRef = raw
		if _, err := register(owner, 0, rawBaseline); !errors.Is(err, ErrConflict) {
			t.Fatal("accepted a registered package SHA as a device-scoped reference", err)
		}
	}
	if _, err := register(reviewer, 0, baseline); !errors.Is(err, ErrForbidden) {
		t.Fatal("reviewer registered baseline", err)
	}
	other := assessmentSourceTestStore(t)
	if _, err := f.repo.RegisterEndpointAISkillBaseline(ctx, other.ws.ID, other.user.ID, source.ID, 0, baseline); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign workspace referenced a source", err)
	}
	for _, changed := range []string{"statement", "catalog", "runtime", "alias"} {
		b := baseline
		switch changed {
		case "statement":
			b.StatementRef = st.Digest
		case "catalog":
			b.CatalogDigest = st.Digest
		case "runtime":
			b.Runtime = "agents"
		case "alias":
			b.SkillRef = "skill-" + strings.Repeat("1", 32)
		}
		if _, err := register(owner, 0, b); err == nil {
			t.Fatal("accepted a baseline outside its binding", changed)
		}
	}
	start, results := make(chan struct{}), make(chan error, 2)
	for _, id := range []int64{owner, secondOwner} {
		go func() {
			<-start
			_, err := register(id, 0, baseline)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if !(first == nil && errors.Is(second, ErrConflict) || second == nil && errors.Is(first, ErrConflict)) {
		t.Fatal("registration raced", first, second)
	}
	compare(0, 1, true)
	for _, raw := range []string{st.Digest, st.SkillPackage.ArchiveSHA256, st.SkillPackage.ManifestSHA256} {
		report.Skills[0].MarkerDigest = raw
		observe()
		compare(0, 0, true)
	}
	report.Skills[0].MarkerDigest = ""
	observe()
	compare(0, 0, true)
	report.Skills[0].MarkerDigest = baseline.ExpectedMarkerRef
	observe()
	compare(1, 0, true)
	_, err = f.pool.Exec(ctx, `UPDATE plume.ai_endpoint_skill_baselines SET expected_marker_ref=$2 WHERE source_id=$1`, source.ID, st.Digest)
	must(err)
	compare(0, 0, true)
	_, err = f.pool.Exec(ctx, `UPDATE plume.ai_endpoint_skill_baselines SET expected_marker_ref=$2 WHERE source_id=$1`, source.ID, baseline.ExpectedMarkerRef)
	must(err)
	otherToken := assessmentDigest(f.ws.Slug + "/second-source")
	_, err = f.repo.CreateOperationsSource(ctx, ws, secondOwner, OperationsSourceInput{Name: "Separate enrollment", Kind: "security_events", OwnerTeam: "Security"}, otherToken)
	must(err)
	_, err = f.repo.ReceiveEndpointAIDiscovery(ctx, otherToken, report)
	must(err)
	compare(1, 0, true)
	_, err = f.pool.Exec(ctx, `UPDATE plume.memberships SET role='operator' WHERE workspace_id=$1 AND user_id=$2`, ws, owner)
	must(err)
	compare(0, 0, true)
	if _, err := register(secondOwner, 1, baseline); !errors.Is(err, ErrEvidenceRequired) {
		t.Fatal("source whose issuer lost owner role allowed enrollment", err)
	}
	_, err = f.pool.Exec(ctx, `UPDATE plume.memberships SET role='owner' WHERE workspace_id=$1 AND user_id=$2`, ws, owner)
	must(err)
	testEndpointBaselinePreviewLimit(t, f, source.ID, baseline)
	testEndpointBaselineTombstoneLimits(t, f, source.ID, digest, baseline, report)
	compare(1, 0, true)
	// A fresh legacy observation may have a colliding alias and unkeyed digest.
	_, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_endpoint_inventory
		(workspace_id,source_id,device_ref,result_protocol,report,report_digest,observed_at)
		SELECT workspace_id,source_id,device_ref,0,report,report_digest,observed_at FROM plume.ai_endpoint_inventory
		WHERE workspace_id=$1 AND result_protocol=1`, ws)
	must(err)
	_, err = f.pool.Exec(ctx, `UPDATE plume.ai_endpoint_inventory SET observed_at=now()-interval '2 days' WHERE workspace_id=$1 AND result_protocol=1`, ws)
	must(err)
	compare(0, 0, true)
	if _, err := register(owner, 1, baseline); !errors.Is(err, ErrNotFound) {
		t.Fatal("accepted stale or legacy report", err)
	}
	observe()
	compare(1, 0, true)
	cfg.Applications[0].Name = "Updated fixture"
	_, err = f.repo.SaveAISecurityConfiguration(ctx, ws, owner, 1, cfg)
	must(err)
	compare(1, 0, false)
	publish(2)
	compare(0, 0, true)
	if _, err := register(owner, 1, baseline); !errors.Is(err, ErrConflict) {
		t.Fatal("prior publication accepted", err)
	}
	baseline.CatalogDigest = aisecurity.ConfigDigest(cfg)
	renewed, err := register(owner, 1, baseline)
	must(err)
	if renewed.Revision != 2 || renewed.PublishedRevision != 2 || !renewed.Active {
		t.Fatal("replacement revision incorrect", renewed)
	}
	compare(1, 0, true)
	revoke := func(revision int64) (EndpointAISkillBaselineRecord, error) {
		return f.repo.RevokeEndpointAISkillBaseline(ctx, ws, owner, source.ID, revision, baseline.DeviceRef, baseline.Runtime, baseline.SkillRef)
	}
	rec, err := revoke(2)
	must(err)
	if rec.Active || rec.Revision != 3 || rec.ExpectedMarkerRef != "" {
		t.Fatal("expected a minimal tombstone", rec)
	}
	compare(0, 0, true)
	if _, err := revoke(2); !errors.Is(err, ErrConflict) {
		t.Fatal("stale retry accepted", err)
	}
	if _, err := register(owner, 0, baseline); !errors.Is(err, ErrConflict) {
		t.Fatal("revocation reset optimistic revision", err)
	}
	if _, err := register(owner, 3, baseline); err != nil {
		t.Fatal(err)
	}
	must(f.repo.RevokeOperationsSource(ctx, ws, owner, source.ID))
	compare(0, 0, true)
	if _, err := register(owner, 4, baseline); err == nil {
		t.Fatal("revoked source accepted enrollment")
	}
	_, err = revoke(4)
	must(err)
	got, err := f.repo.EndpointAISkillBaseline(ctx, ws, owner, source.ID, baseline.DeviceRef, baseline.Runtime, baseline.SkillRef)
	must(err)
	if got.Revision != 5 || got.Active || got.StatementRef != "" || got.CatalogDigest != "" || got.PublishedRevision != 0 {
		t.Fatal("revoked registration retained its evidence", got)
	}
}

func testEndpointBaselinePreviewLimit(t *testing.T, f assessmentSourceFixture, sourceID int64, b aiendpointdiscovery.SkillBaseline) {
	t.Helper()
	ctx := t.Context()
	ws := f.ws.ID
	// Simulate additional enrolled devices with the same uploaded result.
	_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_endpoint_inventory(workspace_id,source_id,device_ref,result_protocol,report,report_digest,observed_at)
		SELECT workspace_id,source_id,d.ref,1,jsonb_set(report,'{deviceRef}',to_jsonb(d.ref)),report_digest,observed_at
		FROM plume.ai_endpoint_inventory CROSS JOIN (SELECT lpad(to_hex(i),64,'0') ref FROM generate_series(1,$3::int) i) d
		WHERE source_id=$1 AND device_ref=$2 AND result_protocol=1`, sourceID, b.DeviceRef, endpointAIListLimit)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_endpoint_skill_baselines
		(workspace_id,source_id,device_ref,runtime,skill_ref,expected_marker_ref,statement_ref,catalog_digest,published_revision,active,revision)
		SELECT workspace_id,source_id,d.ref,runtime,skill_ref,expected_marker_ref,statement_ref,catalog_digest,published_revision,true,1
		FROM plume.ai_endpoint_skill_baselines CROSS JOIN (SELECT lpad(to_hex(i),64,'0') ref FROM generate_series(1,$3::int) i) d
		WHERE source_id=$1 AND device_ref=$2 AND active`, sourceID, b.DeviceRef, endpointAIListLimit)
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := f.repo.AISecurityArtifacts(ctx, ws, f.user.ID)
	if err != nil || !artifacts.EndpointTruncated || len(artifacts.Published) != 1 || artifacts.Published[0].MarkerMatches != endpointAIListLimit {
		t.Fatal("bounded, truncated observation preview incorrect", err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM plume.ai_endpoint_skill_baselines WHERE source_id=$1 AND device_ref<>$2`, sourceID, b.DeviceRef); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM plume.ai_endpoint_inventory WHERE source_id=$1 AND device_ref<>$2`, sourceID, b.DeviceRef); err != nil {
		t.Fatal(err)
	}
}

func testEndpointBaselineTombstoneLimits(t *testing.T, f assessmentSourceFixture, sourceID int64, token string, b aiendpointdiscovery.SkillBaseline, report aiendpointdiscovery.Report) {
	t.Helper()
	ctx := t.Context()
	ws := f.ws.ID
	b.SkillRef = "skill-" + strings.Repeat("7", 32)
	report.ObservedAt = report.ObservedAt.Add(time.Microsecond)
	report.Skills = append(report.Skills, aiendpointdiscovery.Skill{Runtime: b.Runtime, Name: b.SkillRef})
	if _, err := f.repo.ReceiveEndpointAIDiscovery(ctx, token, report); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"device", "source"} {
		count := endpointBaselineDeviceLimit
		if scope == "source" {
			count = endpointBaselineSourceLimit
		}
		_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_endpoint_skill_baselines
			(workspace_id,source_id,device_ref,runtime,skill_ref,expected_marker_ref,statement_ref,catalog_digest,published_revision,active,revision)
			SELECT $1,$2,CASE WHEN $4='device' THEN $3 ELSE lpad(to_hex(i),64,'0') END,'codex','skill-'||lpad(to_hex(i),32,'0'),'','','',0,false,2
			FROM generate_series(1,$5::int) i`, ws, sourceID, b.DeviceRef, scope, count-1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.repo.RegisterEndpointAISkillBaseline(ctx, ws, f.user.ID, sourceID, 0, b); !errors.Is(err, ErrRuntimeLimit) {
			t.Fatal(scope, "capacity did not include tombstones", err)
		}
		if _, err = f.pool.Exec(ctx, `DELETE FROM plume.ai_endpoint_skill_baselines WHERE source_id=$1 AND NOT active`, sourceID); err != nil {
			t.Fatal(err)
		}
	}
}
