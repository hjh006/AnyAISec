package store

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func TestRecommendationMixedReviewAndOptimisticLock(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, actor := f.ws.ID, f.user.ID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"个人贷款申请信息", "采购单价", "客户服务记录"} {
		_, err := f.repo.CreateAsset(ctx, ws, name, "业务系统", "")
		must(err)
	}
	page, err := f.repo.ClassificationWorkbench(ctx, ws, actor, ClassificationWorkbenchFilter{})
	must(err)
	if len(page.Items) != 3 {
		t.Fatal("missing assets")
	}
	req := ReviewRecommendationsInput{StandardID: classificationstandards.DefaultID, RuleID: "industry-business-classification"}
	for i, item := range page.Items {
		r := item.Recommendation
		if r == nil || r.Blocked != "" || item.Revision != 0 || r.Category != []string{"sensitive_personal", "business", ""}[i] {
			t.Fatalf("unexpected recommendation: %#v", r)
		}
		req.Items = append(req.Items, ReviewRecommendation{ClassificationAssetRevision: ClassificationAssetRevision{AssetID: item.Asset.ID}, Category: r.Category, BusinessLevel: r.BusinessLevel, Digest: r.Digest})
	}
	// A vague customer-service name has weak topic hints only. Bind a model
	// response to the exact input, asset, destination and engine revisions.
	id := req.Items[2].AssetID
	profile, err := f.repo.SaveClassificationAIProfile(ctx, ws, actor, 0, ClassificationAIProfileInput{Name: "fixture", Model: "classifier", BaseURL: "https://example.invalid/v1", Protocol: "responses", Enabled: true, AllowMetadata: true})
	must(err)
	cfg, err := f.repo.SaveClassificationEngineSettings(ctx, ws, actor, ClassificationEngineSettingsInput{Mode: "hybrid", DefaultProfileID: &profile.ID})
	must(err)
	in, err := f.repo.ClassificationAIInput(ctx, ws, actor, id, 0)
	must(err)
	raw, _ := json.Marshal(in.Projected)
	if strings.Contains(string(raw), "客户服务记录") || !strings.Contains(string(raw), "customer_service") {
		t.Fatalf("unexpected projection: %s", raw)
	}
	s := ClassificationAISuggestionInput{AssetID: id, ProfileID: profile.ID, ProfileRevision: profile.Revision, EngineRevision: cfg.Revision, Model: profile.Model, Category: "personal", BusinessLevel: "internal", Rationale: "fixture", InputDigest: in.InputDigest}
	saved, err := f.repo.SaveClassificationAISuggestion(ctx, ws, actor, s)
	must(err)
	req.Items[2].Category, req.Items[2].BusinessLevel, req.Items[2].SuggestionID = s.Category, s.BusinessLevel, saved.ID
	stale := req.Items[2]
	req.Items[2].Digest = strings.Repeat("0", 64)
	if err = f.repo.ReviewClassificationRecommendations(ctx, ws, actor, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("invalid digest accepted: %v", err)
	}
	req.Items[2] = stale
	req.Items[2].Category = "business"
	if err = f.repo.ReviewClassificationRecommendations(ctx, ws, actor, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("forged AI result accepted: %v", err)
	}
	req.Items[2] = stale
	first, err := f.repo.GetAssetClassification(ctx, ws, actor, req.Items[0].AssetID)
	must(err)
	if first.Revision != 0 {
		t.Fatal("partial commit")
	}
	must(f.repo.ReviewClassificationRecommendations(ctx, ws, actor, req))
	for _, d := range req.Items {
		item, err := f.repo.GetAssetClassification(ctx, ws, actor, d.AssetID)
		must(err)
		if item.Asset.Category != d.Category || item.Asset.BusinessLevel != d.BusinessLevel || item.Asset.StatutoryCategory != "unknown" || item.Origin != "manual" || len(item.History) != 1 || item.History[0].RecommendationDigest != d.Digest {
			t.Fatal("review lost its basis")
		}
		h := item.History[0]
		if d.SuggestionID == 0 && h.RecommendationSource != "local" || d.SuggestionID > 0 && (h.RecommendationSource != "ai" || h.SuggestionID == nil || *h.SuggestionID != d.SuggestionID) {
			t.Fatalf("wrong provenance: %+v", h)
		}
	}
	if err = f.repo.ReviewClassificationRecommendations(ctx, ws, actor, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("manual revision reused: %v", err)
	}
}

func TestRecognitionDiscoveryStrongFormatsAndSignalCap(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	_, run := f.discovery(t, "mysql")
	table := collector.DiscoveryTable{Database: "inventory", Schema: "inventory", Name: "records", ScannedRows: 3, PermissionsStatus: "unknown"}
	add := func(field, code, target, method string) {
		table.Fields = append(table.Fields, collector.DiscoveryField{Name: field, Type: "text", Hits: []collector.DiscoveryHit{
			{RuleKey: "builtin." + target + "." + code, RuleVersion: 1, Category: code, Method: method, MatchCount: 1, ScannedCount: 1},
		}})
	}
	for i := range 24 {
		add(fmt.Sprintf("product_%d", i), "product", "field", "metadata")
	}
	add("restricted-note", "medical_record", "field", "metadata")
	add("org", "uscc", "format", "bounded_customer_sample")
	add("key", "pem_private", "format", "bounded_customer_sample")
	run("collect", "success", []collector.DiscoveryTable{table})
	get := func() ClassificationWorkbenchItem {
		t.Helper()
		page, err := f.repo.ClassificationWorkbench(ctx, f.ws.ID, f.user.ID, ClassificationWorkbenchFilter{Kind: "table"})
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("table not available: %v", err)
		}
		return page.Items[0]
	}
	current := get()
	if current.Asset.Category != "business" || current.Asset.BusinessLevel != "confidential" || current.Origin != "automatic" || current.Asset.StatutoryCategory != "unknown" ||
		current.CandidateCount != 27 || len(current.Candidates) != 20 || current.SuggestedCategory != "sensitive_personal" || current.Recommendation.Category != "sensitive_personal" || current.Candidates[0].PolicyName != "病历与就诊记录" {
		t.Fatalf("wrong strongest signals: %s / %s %v %+v", current.Asset.Category, current.Asset.BusinessLevel, current.Recommendation, current.Candidates[0])
	}
	in, err := f.repo.ClassificationAIInput(ctx, f.ws.ID, f.user.ID, current.Asset.ID, current.Revision)
	if err != nil || len(in.Projected.Signals) < 3 {
		t.Fatalf("lost original signals: %v %+v", err, in.Projected)
	}
	fields, err := f.repo.ClassificationWorkbench(ctx, f.ws.ID, f.user.ID, ClassificationWorkbenchFilter{Kind: "field", Status: "pending"})
	if err != nil || len(fields.Items) != 25 {
		t.Fatalf("missing reviewable fields: %v / %d", err, len(fields.Items))
	}
	for _, field := range fields.Items {
		if field.Revision != 0 || field.Automatic == nil || field.Automatic.Stale || field.Recommendation.Blocked != "" || field.NeedsReview {
			t.Fatal("unreviewed field mistaken for an expired human decision")
		}
	}
	before := current.Recommendation.Digest
	run("collect", "success", []collector.DiscoveryTable{table})
	observed := get()
	if observed.Revision != current.Revision || observed.Recommendation.Digest == before {
		t.Fatal("repeated poll churned classification or lost freshness")
	}
	run("collect", "error", nil)
	if stale := get(); stale.SuggestedCategory != "" || stale.Recommendation.Blocked != "stale" {
		t.Fatal("stale evidence promoted")
	}
}
func TestFileClassificationRequiresCollectionStartedAfterReview(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, actor := f.ws.ID, f.user.ID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	must(os.WriteFile(filepath.Join(root, "records.txt"), []byte("demo@example.invalid"), 0600))
	token := fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug)))
	source, err := f.repo.SaveDiscoverySource(ctx, ws, actor, 0, DiscoverySourceInput{
		Source: "fixture", Provider: "local_files", System: "local_files", Database: "fixture",
		Scopes: []string{"."}, IntervalMinutes: 15, Enabled: true,
	}, token)
	must(err)
	collect := func(run int, afterClaim func()) {
		t.Helper()
		must(f.repo.QueueDiscoverySource(ctx, ws, actor, source.ID, source.Revision, "collect"))
		c, err := f.repo.ClaimDiscovery(ctx, token, fmt.Sprintf("%032x", run))
		must(err)
		if c == nil {
			t.Fatal("missing file lease")
		}
		if afterClaim != nil {
			afterClaim()
		}
		key := []byte(strings.Repeat("z", 32))
		files, err := collector.DiscoverLocalFiles(ctx, c.Config, root, collector.FileScanOptions{DigestKey: key})
		must(err)
		projection, err := collector.ProjectDiscovery(c.Config, files, key)
		must(err)
		_, err = f.repo.SubmitDiscovery(ctx, token, DiscoverySubmission{
			SourceID: source.ID, Revision: source.Revision, RunRef: c.RunRef, ObservedAt: time.Now().UTC(), Status: "success", Result: projection})
		must(err)
	}
	read := func() ClassificationWorkbenchItem {
		t.Helper()
		page, err := f.repo.ClassificationWorkbench(ctx, ws, actor, ClassificationWorkbenchFilter{Kind: "file"})
		must(err)
		if len(page.Items) != 1 || page.Items[0].Automatic == nil {
			t.Fatal("missing file observation")
		}
		return page.Items[0]
	}
	collect(1, nil)
	first := read()
	if first.Origin != "automatic" || first.Asset.Category != "personal" || first.Revision != 1 || first.Automatic.Stale || first.NeedsReview {
		t.Fatalf("unexpected initial observation: origin=%s category=%s revision=%d stale=%t review=%t", first.Origin, first.Asset.Category, first.Revision, first.Automatic.Stale, first.NeedsReview)
	}
	collect(2, func() {
		_, err := f.repo.UpdateAssetClassification(ctx, ws, actor, first.Asset.ID, AssetClassificationInput{
			Revision: 1, Category: "personal", BusinessLevel: "internal", StatutoryCategory: "unknown", Basis: "人工确认分类分级",
			StandardID: classificationstandards.DefaultID, RuleID: "industry-business-classification"})
		must(err)
	})
	if item := read(); !item.Automatic.Stale || !item.NeedsReview || item.Revision != 2 {
		t.Fatal("accepted a lease that started before review")
	}
	collect(3, nil)
	if item := read(); item.Automatic.Stale || item.NeedsReview || item.Revision != 2 || item.Origin != "manual" {
		t.Fatal("new file observation remained stale or overwrote the review")
	}
	must(os.WriteFile(filepath.Join(root, "records.txt"), []byte("联系 demo@example.invalid "+strings.Repeat("示例", 790)), 0600))
	collect(4, nil)
	if item := read(); item.Catalog == nil || item.Catalog.SampleStatus != "partial" || item.Catalog.Sampled == nil ||
		*item.Catalog.Sampled != 1 || item.Origin != "manual" || item.Revision != 2 {
		t.Fatal("missing partial coverage or overwritten manual classification")
	}
}
func TestRecognitionDistributionUsesOnlySameFieldAndCurrentRun(t *testing.T) {
	f := assessmentSourceTestStore(t)
	_, run := f.discovery(t, "mysql")
	ctx, ws, actor := t.Context(), f.ws.ID, f.user.ID
	n := int64(4)
	column := func(labelled bool) collector.DiscoveryField {
		field := collector.DiscoveryField{Name: "v1", Type: "text", Sampled: &n, Hits: []collector.DiscoveryHit{{
			RuleKey: "builtin.profile.diagnosis_values", RuleVersion: 1, Category: "diagnosis_values", Method: "bounded_customer_sample",
			Basis: "distribution", MatchCount: 3, ScannedCount: 4,
		}}}
		if labelled {
			field.Hits = append(field.Hits, collector.DiscoveryHit{RuleKey: "builtin.field.diagnosis", RuleVersion: 1, Category: "diagnosis", Method: "metadata",
				Basis: "comment", MatchCount: 1, ScannedCount: 1})
		}
		return field
	}
	collect := func(paired bool) {
		run("collect", "success", []collector.DiscoveryTable{{Database: "inventory", Schema: "inventory", Name: "患者诊断结果", Comment: "病历摘要", ScannedRows: n, PermissionsStatus: "unknown", Fields: []collector.DiscoveryField{column(paired)}}})
	}
	read := func(kind string) ClassificationWorkbenchItem {
		t.Helper()
		page, err := f.repo.ClassificationWorkbench(ctx, ws, actor, ClassificationWorkbenchFilter{Kind: kind})
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("%s missing: %v", kind, err)
		}
		return page.Items[0]
	}
	collect(false)
	field, table := read("field"), read("table")
	if field.CandidateCount != 1 || table.CandidateCount < 3 || field.Revision != 0 || table.Revision != 0 || field.SuggestedCategory != "sensitive_personal" || field.Candidates[0].Corroborated || field.Recommendation.Blocked != "" {
		t.Fatalf("table context was ignored or used to authorize field-level automation: %v %v", table.Candidates, field.Candidates)
	}
	collect(true)
	for _, kind := range []string{"field", "table"} {
		item := read(kind)
		if item.Revision != 1 || item.Origin != "automatic" || item.Asset.Category != "sensitive_personal" || item.Asset.BusinessLevel != "confidential" || item.Asset.StatutoryCategory != "unknown" || item.Catalog.Sampled == nil || *item.Catalog.Sampled != n || !item.Candidates[0].Corroborated {
			t.Fatalf("linked %s is inconsistent: %s, %v", kind, item.Asset.Category, item.Candidates)
		}
		input, err := f.repo.ClassificationAIInput(ctx, ws, actor, item.Asset.ID, item.Revision)
		if err != nil || len(input.Projected.Evidence) != 1 || input.Projected.Evidence[0].Frequency != "frequent" || !input.Projected.Evidence[0].Corroborated {
			t.Fatalf("lost projected evidence %s: %v %v", kind, err, input.Projected.Evidence)
		}
		raw, _ := json.Marshal(input.Projected)
		for _, secret := range []string{"患者", "病历", "field_", "table_", "matchCount", "scannedCount", "inventory"} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("unapproved projection", secret)
			}
		}
	}
	// A weaker later observation cannot revoke the previous classification.
	collect(false)
	latest := read("field")
	if latest.Revision != 1 || latest.Asset.Category != "sensitive_personal" || latest.Candidates[0].Corroborated {
		t.Fatal("stale pairing or silent downgrade")
	}
}
