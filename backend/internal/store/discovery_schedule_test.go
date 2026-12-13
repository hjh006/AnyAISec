package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func TestDiscoveryWindowsAndRetries(t *testing.T) {
	for _, tt := range []struct{ zone, start, end, at, want string }{
		{"Asia/Shanghai", "22:00", "02:00", "2026-04-01T13:59:58Z", "2026-04-01T14:00:00Z"},
		{"Asia/Shanghai", "22:00", "02:00", "2026-04-01T17:59:59Z", "2026-04-01T17:59:59Z"},
		{"Asia/Shanghai", "22:00", "02:00", "2026-04-01T18:00:00Z", "2026-04-02T14:00:00Z"},
		{"America/New_York", "02:00", "03:00", "2026-03-08T06:50:00Z", "2026-03-09T06:00:00Z"},
		{"America/New_York", "02:30", "03:30", "2026-03-08T06:50:00Z", "2026-03-08T07:00:00Z"},
		{"America/New_York", "01:15", "01:35", "2026-11-01T05:40:00Z", "2026-11-01T06:15:00Z"},
		{"UTC", "10:01", "10:02", "2026-03-08T10:01:00Z", "2026-03-08T10:01:00Z"},
	} {
		at, err := time.Parse(time.RFC3339, tt.at)
		if err != nil {
			t.Fatal(err)
		}
		p, err := PreviewDiscoverySchedule(at, 15, DiscoverySchedule{Window: &DiscoveryWindow{tt.zone, tt.start, tt.end}})
		if err != nil || len(p.Starts) != 5 || p.Starts[0].Format(time.RFC3339) != tt.want || !p.WindowMayExceedFreshness {
			t.Errorf("%+v -> %+v, %v", tt, p, err)
		}
	}
	for _, s := range []DiscoverySchedule{
		{Window: &DiscoveryWindow{"Local", "07:00", "08:00"}},
		{Window: &DiscoveryWindow{"../unstable", "01:00", "04:00"}},
		{Window: &DiscoveryWindow{"Unknown/Here", "01:00", "04:00"}},
		{Window: &DiscoveryWindow{"UTC", "07:00", "07:00"}},
		{Window: &DiscoveryWindow{"UTC", "7:00", "08:00"}},
		{Window: &DiscoveryWindow{"UTC", "20:00", "24:00"}},
		{FileScan: "metadata-only"}, {FileBatches: "continuous"}, {Retry: "never-stop"}, {RuleChanges: "skip"},
	} {
		if _, err := PreviewDiscoverySchedule(time.Now(), 15, s); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %+v", s)
		}
	}
	s := DiscoverySchedule{}
	for _, tt := range []struct {
		period, n int
		want      time.Duration
	}{
		{1, 0, time.Minute}, {15, 1, 61 * time.Second}, {1, 2, time.Minute}, {15, 3, 241 * time.Second}, {15, 4, 15 * time.Minute}, {1, 6, 32 * time.Minute}, {15, 10000, time.Hour}, {1440, 9, 24 * time.Hour},
	} {
		if d := s.delay(tt.period, tt.n, 1); d != tt.want {
			t.Errorf("%+v -> %v", tt, d)
		}
	}
	if (DiscoverySchedule{Retry: "interval"}).delay(10, 1, 9) != 10*time.Minute {
		t.Fatal("interval override ignored")
	}
}

func TestDiscoveryAutomaticRecovery(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	token := fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug)))
	src, e := f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, 0, DiscoverySourceInput{
		Source: "auto", Provider: "mysql", Database: "approved", Enabled: true, IntervalMinutes: 15,
	}, token)
	must(e)
	read := func() DiscoverySource {
		t.Helper()
		all, err := f.repo.ListDiscoverySources(ctx, f.ws.ID)
		must(err)
		for _, s := range all {
			if s.ID == src.ID {
				return s
			}
		}
		t.Fatal("missing source")
		return DiscoverySource{}
	}
	if src.Schedule == nil || src.Schedule.Retry != "automatic" || src.Schedule.FileBatches != "automatic" || src.Schedule.RuleChanges != "automatic" || src.System != "mysql" {
		t.Fatal("missing defaults")
	}
	ref := func(n int) string { return fmt.Sprintf("%032x", n) }
	submit := func(c *DiscoveryClaim, status, code string) DiscoverySubmission {
		in := DiscoverySubmission{SourceID: c.SourceID, Revision: c.Revision, RunRef: c.RunRef, Status: status, ErrorCode: code, ObservedAt: time.Now().UTC()}
		if status == "success" {
			in = CatalogFixtureResult(t, c.Config, in)
		}
		return in
	}
	queue := func(mode string) {
		t.Helper()
		must(f.repo.QueueDiscoverySource(ctx, f.ws.ID, f.user.ID, src.ID, src.Revision, mode))
	}
	claim := func(n int, trigger, mode string) *DiscoveryClaim {
		t.Helper()
		c, err := f.repo.ClaimDiscovery(ctx, token, ref(n))
		must(err)
		if c == nil || c.Trigger != trigger || c.Mode != mode {
			t.Fatalf("expected %s %s, got %+v", trigger, mode, c)
		}
		return c
	}
	queue("test")
	testClaim := claim(1, "manual", "test")
	_, e = f.repo.SubmitDiscovery(ctx, token, submit(testClaim, "error", "configuration_required"))
	must(e)
	if s := read(); s.LatestRun == nil || s.LatestRun.Mode != "test" || s.ConsecutiveFailures != 0 || !s.NextRunAt.Equal(src.NextRunAt) {
		t.Fatal("test displaced first collection")
	}
	var wg sync.WaitGroup
	got := make(chan *DiscoveryClaim, 12)
	for i := 2; i < 14; i++ {
		wg.Go(func() {
			c, err := f.repo.ClaimDiscovery(ctx, token, ref(i))
			if err != nil {
				t.Error(err)
			} else if c != nil {
				got <- c
			}
		})
	}
	wg.Wait()
	close(got)
	if len(got) != 1 {
		t.Fatalf("queued %d collectors", len(got))
	}
	first := <-got
	if first.Trigger != "scheduled" || first.Mode != "collect" {
		t.Fatal("automatic collection unavailable")
	}
	fail := submit(first, "error", "collection_failed")
	receipt, err := f.repo.SubmitDiscovery(ctx, token, fail)
	must(err)
	replay, err := f.repo.SubmitDiscovery(ctx, token, fail)
	must(err)
	s := read()
	if receipt.ID != replay.ID || s.ConsecutiveFailures != 1 || s.LastContactAt == nil || s.LatestRun.ID != receipt.ID || s.NextRunAt.Sub(receipt.CreatedAt) != src.Schedule.delay(15, 1, src.ID) {
		t.Fatal("retry lost or duplicated")
	}
	if c, err := f.repo.ClaimDiscovery(ctx, token, ref(15)); err != nil || c != nil {
		t.Fatal("ignores backoff")
	}
	_, e = f.pool.Exec(ctx, `UPDATE plume.discovery_sources SET next_run_at=now() WHERE id=$1`, src.ID)
	must(e)
	retry := claim(16, "retry", "collect")
	ok, err := f.repo.SubmitDiscovery(ctx, token, submit(retry, "success", ""))
	must(err)
	s = read()
	if s.ConsecutiveFailures != 0 || s.LastSuccessAt == nil || s.NextRunAt.Sub(ok.CreatedAt) != 15*time.Minute {
		t.Fatal("normal cadence not restored")
	}
	queue("test")
	dead := claim(17, "manual", "test")
	_, e = f.pool.Exec(ctx, `UPDATE plume.discovery_sources SET lease_until=now()-interval '1 second' WHERE id=$1`, src.ID)
	must(e)
	for range 4 {
		wg.Go(func() {
			_, err := f.repo.ExpireDiscoveryClaims(ctx, 4)
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	history, err := f.repo.ListDiscoveryRuns(ctx, f.ws.ID, src.ID)
	must(err)
	if len(history) != 4 || history[0].ErrorCode != "collection_timeout" || history[0].RunRef != dead.RunRef || read().LatestRun.ID != history[0].ID || read().Health.Fresh || !read().LastSuccessAt.Equal(ok.ObservedAt) || !read().NextRunAt.Equal(s.NextRunAt) {
		t.Fatal("incorrect lease expiry")
	}
	if _, err = f.repo.SubmitDiscovery(ctx, token, submit(dead, "success", "")); !errors.Is(err, ErrConflict) {
		t.Fatal("late completion accepted")
	}
	queue("collect")
	old := claim(18, "manual", "collect")
	_, e = f.repo.SaveDiscoveryRule(ctx, f.ws.ID, f.user.ID, collector.DiscoveryRule{Key: "business.fixture", Version: 1, Kind: "keyword", Target: "metadata", Category: "custom", Status: "published"})
	must(e)
	if _, err = f.repo.SubmitDiscovery(ctx, token, submit(old, "success", "")); !errors.Is(err, ErrConflict) {
		t.Fatal("stale policy accepted")
	}
	c := claim(19, "rules_changed", "collect")
	if len(c.Config.Rules) != len(old.Config.Rules)+1 {
		t.Fatal("stale rules after refresh")
	}
	_, e = f.repo.SubmitDiscovery(ctx, token, submit(c, "success", ""))
	must(e)
	if s = read(); s.RulesPending || s.Running || s.ConsecutiveFailures != 0 {
		t.Fatal("rule refresh not settled")
	}
}

func TestDiscoveryScheduleOverrideAndHistory(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	token := fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug)))
	input := DiscoverySourceInput{Source: "managed", Provider: "mysql", Database: "approved", Enabled: true, IntervalMinutes: 60,
		Schedule: &DiscoverySchedule{Retry: "interval", RuleChanges: "interval", FileScan: "full", FileBatches: "interval"}}
	source, err := f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, 0, input, token)
	must(err)
	src := source.DiscoverySourceInput
	src.Schedule = nil
	source, err = f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, source.ID, src, "")
	must(err)
	if *source.Schedule != *input.Schedule {
		t.Fatal("old client overwrote configuration")
	}
	collect := func(n int, rows int) DiscoveryRun {
		t.Helper()
		if n > 1 {
			must(f.repo.QueueDiscoverySource(ctx, f.ws.ID, f.user.ID, source.ID, source.Revision, "collect"))
		}
		c, e := f.repo.ClaimDiscovery(ctx, token, fmt.Sprintf("%032x", n))
		must(e)
		if c == nil {
			t.Fatal("scheduled claim unavailable")
		}
		in := DiscoverySubmission{SourceID: source.ID, Revision: source.Revision, RunRef: c.RunRef, Status: "success", ObservedAt: time.Now().UTC()}
		if rows > 0 {
			in.Result.Tables = []collector.DiscoveryTable{{Database: "approved", Schema: "approved", Name: "test", ScannedRows: int64(rows), PermissionsStatus: "unknown",
				Fields: []collector.DiscoveryField{{Name: "address", Type: "text", Hits: []collector.DiscoveryHit{{RuleKey: "builtin.email", RuleVersion: 1, Category: "email", Method: "bounded_customer_sample", MatchCount: 1, ScannedCount: int64(rows)}}}}}}
		}
		run, e := f.repo.SubmitDiscovery(ctx, token, CatalogFixtureResult(t, c.Config, in))
		must(e)
		if run.Changes == nil {
			t.Fatal("missing changes")
		}
		return run
	}
	a := collect(1, 1)
	if *a.Changes != (DiscoveryChanges{Added: 3}) {
		t.Fatal(a.Changes)
	}
	b := collect(2, 1)
	if *b.Changes != (DiscoveryChanges{Unchanged: 3}) {
		t.Fatal(b.Changes)
	}
	entries, e := f.repo.ListCatalogEntries(ctx, f.ws.ID, "table", "")
	must(e)
	if len(entries) != 1 || entries[0].Revision != 1 || !entries[0].Current || !entries[0].ObservedAt.Equal(b.ObservedAt) {
		t.Fatal("unchanged entries lost freshness or gained revision")
	}
	var captures int
	must(f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.discovery_rule_hits WHERE workspace_id=$1 AND run_id IN ($2,$3)`, f.ws.ID, a.ID, b.ID).Scan(&captures))
	if captures != 2 {
		t.Fatal("audit facts lost")
	}
	c := collect(3, 2)
	if *c.Changes != (DiscoveryChanges{Updated: 2, Unchanged: 1}) {
		t.Fatal(c.Changes)
	}
	history, e := f.repo.CatalogEntryHistory(ctx, f.ws.ID, entries[0].ID)
	must(e)
	if len(history) != 2 || history[0].Revision != 2 || history[1].Revision != 1 {
		t.Fatal("catalog history")
	}
	d := collect(4, 0)
	if *d.Changes != (DiscoveryChanges{NotObserved: 2, Unchanged: 1}) {
		t.Fatal(d.Changes)
	}
	entries, e = f.repo.ListCatalogEntries(ctx, f.ws.ID, "table", "")
	must(e)
	if len(entries) != 1 || entries[0].Current || entries[0].Revision != 2 {
		t.Fatal("unobserved entry lost or current")
	}
	_, e = f.repo.SaveDiscoveryRule(ctx, f.ws.ID, f.user.ID, collector.DiscoveryRule{Key: "window.fixture", Version: 1, Kind: "keyword", Target: "metadata", Category: "custom", Status: "published"})
	must(e)
	if c, e := f.repo.ClaimDiscovery(ctx, token, fmt.Sprintf("%032x", 5)); e != nil || c != nil {
		t.Fatal("schedule override ignored")
	}
	start := time.Now().UTC().Add(3 * time.Hour)
	input = source.DiscoverySourceInput
	input.Schedule.Window = &DiscoveryWindow{TimeZone: "UTC", Start: start.Format("15:04"), End: start.Add(time.Hour).Format("15:04")}
	source, e = f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, source.ID, input, "")
	must(e)
	must(f.repo.QueueDiscoverySource(ctx, f.ws.ID, f.user.ID, source.ID, source.Revision, "test"))
	if c, e := f.repo.ClaimDiscovery(ctx, token, fmt.Sprintf("%032x", 6)); e != nil || c != nil {
		t.Fatal("window not enforced for tests")
	}
	if source.NextRunAt.Before(start.Add(-time.Minute)) || source.NextRunAt.After(start) {
		t.Fatal("next run lacks configured window")
	}
	input = source.DiscoverySourceInput
	input.Schedule.RuleChanges = "automatic"
	source, e = f.repo.SaveDiscoverySource(ctx, f.ws.ID, f.user.ID, source.ID, input, "")
	must(e)
	_, e = f.repo.SaveDiscoveryRule(ctx, f.ws.ID, f.user.ID, collector.DiscoveryRule{Key: "window.automatic", Version: 1, Kind: "keyword", Target: "metadata", Category: "custom", Status: "published"})
	must(e)
	checkWindow := func(pending bool) {
		t.Helper()
		sources, e := f.repo.ListDiscoverySources(ctx, f.ws.ID)
		must(e)
		if len(sources) != 1 || sources[0].RulesPending != pending || !sources[0].NextRunAt.Equal(source.NextRunAt) || sources[0].Health.WindowOpen {
			t.Fatal("window lost on automatic event")
		}
	}
	checkWindow(true)
	newToken := fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug+"new")))
	must(f.repo.RotateDiscoveryToken(ctx, f.ws.ID, f.user.ID, source.ID, source.Revision, newToken))
	checkWindow(false)
	if c, e := f.repo.ClaimDiscovery(ctx, newToken, fmt.Sprintf("%032x", 7)); e != nil || c != nil {
		t.Fatal("token rotation bypassed collection window")
	}
}
