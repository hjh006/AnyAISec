package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/valuefingerprint"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileDiscoveryRealCollectionAndScopedValueSearch(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	rawToken := strings.Repeat("a", 43)
	sum := sha256.Sum256([]byte(rawToken))
	tokenHash := hex.EncodeToString(sum[:])
	root := t.TempDir()
	value := "actual.synthetic@example.invalid"
	must(os.WriteFile(filepath.Join(root, "contains-private-name.txt"), []byte("Contact "+value+" today"), 0600))
	source, e := f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, 0, DiscoverySourceInput{Source: "Local test files", Provider: "local_files", System: "local_files", Database: "Evidence folder", Scopes: []string{"."}, IntervalMinutes: 5, Enabled: true}, tokenHash)
	must(e)
	claim, e := f.repo.ClaimDiscovery(ctx, tokenHash, fmt.Sprintf("%032x", time.Now().UnixNano()))
	must(e)
	if claim == nil {
		t.Fatal("file task not claimable")
	}
	key := strings.Repeat("31", 32)
	result, e := collector.DiscoverLocalFiles(ctx, claim.Config, root, collector.FileScanOptions{DigestKey: []byte(rawToken), FingerprintKey: key, FingerprintKeyID: "test-key", FingerprintScope: f.ws.Slug})
	must(e)
	_, e = f.repo.SubmitDiscovery(ctx, tokenHash, CatalogFixtureResult(t, claim.Config, DiscoverySubmission{SourceID: source.ID, Revision: source.Revision, RunRef: claim.RunRef, Status: "success", ObservedAt: time.Now().UTC(), Result: result}))
	must(e)
	entries, e := f.repo.ListCatalogEntries(ctx, f.ws.ID, "file", "")
	must(e)
	if len(entries) != 1 || entries[0].AssetID < 1 || !entries[0].Current {
		t.Fatalf("missing actual file asset: %+v", entries)
	}
	page, e := f.repo.ClassificationWorkbench(ctx, f.ws.ID, f.user.ID, ClassificationWorkbenchFilter{Kind: "file"})
	must(e)
	if len(page.Items) != 1 || page.Items[0].CandidateCount < 1 {
		t.Fatal("real file candidates missing from workbench")
	}
	token, e := valuefingerprint.Create(key, "test-key", f.ws.Slug, value)
	must(e)
	found, e := f.repo.SearchValueFingerprints(ctx, f.ws.ID, f.user.ID, ValueSearchInput{Token: token})
	must(e)
	if len(found.Items) != 0 {
		t.Fatalf("fingerprint lost scope/provenance: %+v", found)
	}
	serialized, _ := json.Marshal(entries)
	if bytes.Contains(serialized, []byte(value)) || bytes.Contains(serialized, []byte("contains-private-name")) {
		t.Fatal("raw content/path persisted")
	}
	other := assessmentSourceTestStore(t)
	empty, e := other.repo.SearchValueFingerprints(ctx, other.ws.ID, other.user.ID, ValueSearchInput{Token: token})
	must(e)
	if len(empty.Items) != 0 {
		t.Fatal("fingerprint crossed workspace")
	}
	_, e = f.repo.SaveDiscoveryRule(ctx, f.ws.ID, f.user.ID, collector.DiscoveryRule{Key: "changed-file-policy", Version: 1, Name: "Changed policy", Kind: "keyword", Target: "content", Category: "custom-business", Expression: "new policy", Status: "published"})
	must(e)
	changedPage, e := f.repo.ClassificationWorkbench(ctx, f.ws.ID, f.user.ID, ClassificationWorkbenchFilter{Kind: "file"})
	must(e)
	if len(changedPage.Items) != 1 || !changedPage.Items[0].NeedsReview {
		t.Fatal("new published rules did not invalidate the leased file rule snapshot")
	}
	source.Enabled = false
	_, e = f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, source.ID, source.DiscoverySourceInput, "")
	must(e)
	stale, e := f.repo.SearchValueFingerprints(ctx, f.ws.ID, f.user.ID, ValueSearchInput{Token: token})
	must(e)
	if len(stale.Items) != 0 {
		t.Fatal("historical fingerprint presented as current")
	}
}

func TestFileBatchesShareFreshnessOnlyWithinCurrentCycle(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	token := fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug)))
	key := bytes.Repeat([]byte{17}, 32)
	root := t.TempDir()
	for i := range 102 {
		must(os.WriteFile(filepath.Join(root, fmt.Sprintf("local-%03d.txt", i)), []byte("demo@example.invalid"), 0600))
	}
	src, e := f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, 0, DiscoverySourceInput{Source: "files", Provider: "local_files", System: "local_files", Database: "bounded", Scopes: []string{"."}, IntervalMinutes: 15, Enabled: true}, token)
	must(e)
	run := func(n, offset int, fail bool) DiscoveryRun {
		t.Helper()
		must(f.repo.QueueDiscoverySource(ctx, f.ws.ID, f.user.ID, src.ID, src.Revision, "collect"))
		c, e := f.repo.ClaimDiscovery(ctx, token, fmt.Sprintf("%032x", n))
		must(e)
		if c == nil || c.FileOffset != offset {
			t.Fatal("incorrect continuation")
		}
		in := DiscoverySubmission{SourceID: c.SourceID, Revision: c.Revision, RunRef: c.RunRef, ObservedAt: time.Now().UTC(), Status: "success"}
		if fail {
			in.Status = "error"
			in.ErrorCode = "collection_timeout"
		} else {
			result, e := collector.DiscoverLocalFiles(ctx, c.Config, root, collector.FileScanOptions{DigestKey: key, Offset: c.FileOffset})
			must(e)
			in.Result, e = collector.ProjectDiscovery(c.Config, result, key)
			must(e)
		}
		r, e := f.repo.SubmitDiscovery(ctx, token, in)
		must(e)
		return r
	}
	current := func(want int) {
		t.Helper()
		entries, e := f.repo.ListCatalogEntries(ctx, f.ws.ID, "file", "")
		must(e)
		n := 0
		for _, v := range entries {
			if v.Current {
				n++
			}
		}
		if n != want {
			t.Fatalf("current %d want %d", n, want)
		}
	}
	a := run(1, 0, false)
	sources, e := f.repo.ListDiscoverySources(ctx, f.ws.ID)
	must(e)
	if a.FileCycleID == nil || *a.FileCycleID != a.ID || len(sources) != 1 || !sources[0].Health.BatchPending || sources[0].NextRunAt.Sub(a.CreatedAt) != 30*time.Second {
		t.Fatal("batch continuation missing")
	}
	current(100)
	b := run(2, 100, false)
	if b.FileCycleID == nil || *b.FileCycleID != a.ID || b.Changes.Added != 2 || b.Changes.NotObserved != 0 {
		t.Fatal("earlier page counted as absent")
	}
	current(102)
	_, e = f.pool.Exec(ctx, `UPDATE plume.discovery_runs SET observed_at=now()-interval '75 minutes' WHERE id=$1`, a.ID)
	must(e)
	current(2)
	run(3, 0, true)
	current(0)
	must(os.Remove(filepath.Join(root, "local-020.txt")))
	c := run(4, 0, false)
	if c.Changes.NotObserved != 0 || c.FileCycleID == nil || *c.FileCycleID != c.ID {
		t.Fatal("premature absence or cycle reuse")
	}
	d := run(5, 100, false)
	if d.Changes.NotObserved != 1 || *d.FileCycleID != c.ID {
		t.Fatalf("missing file counted incorrectly: %+v", d.Changes)
	}
	current(101)
	src.Schedule.FileBatches = "interval"
	src, e = f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, src.ID, src.DiscoverySourceInput, "")
	must(e)
	current(0)
	r := run(6, 0, false)
	sources, e = f.repo.ListDiscoverySources(ctx, f.ws.ID)
	must(e)
	if sources[0].NextRunAt.Sub(r.CreatedAt) != 15*time.Minute {
		t.Fatal("customer pacing ignored")
	}
	// Inserting a file before the cursor moves the last item on page one
	// into page two. Only one of the two observations may count as current.
	must(os.WriteFile(filepath.Join(root, "first.txt"), []byte("demo@example.invalid"), 0600))
	run(7, 100, false)
	current(101)
	summary, e := f.repo.CatalogDiscoverySummary(ctx, f.ws.ID)
	must(e)
	var latest, archived int64
	must(f.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE h.run_id=ce.run_id), count(*)
        FROM plume.discovery_rule_hits h JOIN plume.catalog_entries ce ON ce.asset_id=h.asset_id AND ce.workspace_id=h.workspace_id
        WHERE ce.workspace_id=$1 AND h.run_id>=$2`, f.ws.ID, r.ID).Scan(&latest, &archived))
	if latest == 0 || archived <= latest || int64(summary.RuleHits) != latest {
		t.Fatalf("repeated batch: current %d, report %d, all %d", latest, summary.RuleHits, archived)
	}
	must(os.WriteFile(filepath.Join(root, "first.txt"), nil, 0600))
	firstPage := run(8, 0, false)
	lastPage := run(9, 100, false)
	sources, e = f.repo.ListDiscoverySources(ctx, f.ws.ID)
	must(e)
	health, e := f.repo.AutomationStatus(ctx, f.ws.ID, f.user.ID)
	must(e)
	if !firstPage.Changes.CoverageLimited || firstPage.Changes.UnknownFiles != 1 || !lastPage.Changes.CoverageLimited ||
		lastPage.Changes.UnknownFiles != 0 || sources[0].Health.State != "coverage_limited" || health.Channels[0].Limited != 1 || health.Channels[0].Healthy != 0 {
		t.Fatal("incomplete file on previous page hidden", firstPage.Changes, lastPage.Changes, sources[0].Health.State)
	}
	must(os.WriteFile(filepath.Join(root, "first.txt"), []byte("ordinary text"), 0600))
	run(10, 0, false)
	if run(11, 100, false).Changes.CoverageLimited {
		t.Fatal("new scan retained an old coverage warning")
	}
}
