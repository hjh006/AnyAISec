package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCMDBSnapshotProjection(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	const header = `{"source":"site","version":1,"observedAt":"2026-12-12T09:58:00Z","records":[`
	const a = `{"kind":"business","sourceRef":"canary-biz","name":"canary-name","metadata":{"ownerTeam":"canary-team","sharingRecipients":"canary-recipient","description":"canary-details","region":"CN"}}`
	const b = `{"kind":"application","sourceRef":"canary-app","parentRef":"canary-biz"}`
	project := func(raw string) (CMDBImport, error) {
		out, at, err := ProjectCMDBDocument([]byte(raw), "site", make([]byte, 32), true, now)
		if err == nil && at != now.Add(-2*time.Minute) {
			t.Fatal("customer timestamp replaced")
		}
		return out, err
	}
	p, err := project(header + a + "," + b + "]}")
	q, err2 := project(header + b + "," + a + "]}")
	body, _ := json.Marshal(p)
	if err != nil || err2 != nil || p.Version != 2 || len(p.Records) != 2 || p.BatchID != q.BatchID || strings.Contains(string(body), "canary") || p.Records[0].ParentRef != p.Records[1].SourceRef || p.Records[1].Metadata["region"] != "CN" {
		t.Fatal("incorrect projection or unstable identity", err, err2)
	}
	base := header + a + "]}"
	for i, raw := range []string{
		header + "]}", base + "{}", header + a + "," + a + "]}",
		strings.Replace(base, "site", "other", 1), strings.Replace(base, "version\":1", "version\":2", 1),
		strings.Replace(base, "09:58", "10:06", 1), strings.Replace(base, "12-12", "12-11", 1),
		strings.Replace(base, `"name"`, `"assetId":1,"name"`, 1), strings.Replace(base, `"name"`, `"canary":"ignored","name"`, 1),
		strings.Replace(base, `"name"`, `"Name":"one","name"`, 1),
		strings.Replace(base, `"ownerTeam"`, `"OWNERTEAM":"one","ownerTeam"`, 1),
		strings.Replace(base, `"sourceRef"`, `"parentRef":"canary-biz","sourceRef"`, 1),
	} {
		if _, err := project(raw); err == nil {
			t.Fatalf("accepted invalid snapshot %d", i)
		}
	}
}

func TestCMDBJobScopeReplayAndConflicts(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws, user := t.Context(), f.ws.ID, f.user.ID
	key := make([]byte, 32)
	token := strings.Repeat("d", 64)
	reg, err := CMDBRegistration("site", key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateAutomationJob(ctx, ws, user, AutomationJobInput{Provider: "cmdb", Source: "raw-site"}, token); !errors.Is(err, ErrInvalid) {
		t.Fatal("raw source accepted", err)
	}
	job, err := f.repo.CreateAutomationJob(ctx, ws, user, reg, token)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	payload := func(seq int, region string) AutomationDelivery {
		p, err := ProjectCMDB(CMDBImport{Version: 1, Source: "site", Records: []CMDBRecord{
			{SourceRef: "private-asset", Kind: "business", Metadata: map[string]string{"region": region, "ownerTeam": "private-team"}},
			{SourceRef: "private-app", ParentRef: "private-asset", Kind: "application"},
		}}, key)
		if err != nil {
			t.Fatal(err)
		}
		return AutomationDelivery{Provider: "cmdb", RunID: fmt.Sprintf("%032x", seq), Digest: discoveryDigest([]any{seq, p}), ObservedAt: start.Add(time.Duration(seq) * time.Second), CMDB: &p}
	}
	deliver := func(d AutomationDelivery) AutomationRun {
		t.Helper()
		r, e := f.repo.DeliverAutomationRun(ctx, token, d)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	d := payload(1, "CN")
	first := deliver(d)
	if first.CreatedCount != 2 || first.ExistingCount != 0 || first.CMDBUpdated != 0 || first.Status != "success" {
		t.Fatal("initial import", first)
	}
	if replay := deliver(d); !replay.Replayed || replay.ID != first.ID {
		t.Fatal("retry duplicated")
	}
	if _, err = f.repo.DeliverAutomationRun(ctx, token, payload(1, "DE")); !errors.Is(err, ErrConflict) {
		t.Fatal("run reused", err)
	}
	if r := deliver(payload(2, "CN")); r.ExistingCount != 2 || r.CMDBUpdated != 0 {
		t.Fatal("unchanged refreshed", r)
	}
	for i, region := range []string{"DE", "CN"} {
		if r := deliver(payload(i+3, region)); r.CreatedCount != 0 || r.ExistingCount != 2 || r.CMDBUpdated != 1 {
			t.Fatal("change or return missed", r)
		}
	}
	stale := payload(5, "GB")
	stale.ObservedAt = start
	if r := deliver(stale); r.Code != "stale_observation" {
		t.Fatal("stale accepted")
	}
	var id, rev int64
	var region string
	if err = f.pool.QueryRow(ctx, "SELECT id,revision,metadata->>'region' FROM plume.catalog_entries WHERE workspace_id=$1 AND kind='business'", ws).Scan(&id, &rev, &region); err != nil || rev != 4 || region != "CN" {
		t.Fatal("wrong revision", err, rev, region)
	}
	if err = f.repo.ConfirmCatalogMetadata(ctx, ws, user, id, rev, map[string]string{"region": "CN"}); err != nil {
		t.Fatal(err)
	}
	conflict := deliver(payload(6, "US"))
	if conflict.CMDBConflicts != 1 || conflict.CMDBUpdated != 1 {
		t.Fatal("manual decision lost", conflict)
	}
	if r := deliver(payload(7, "US")); r.CMDBConflicts != 1 || r.CMDBUpdated != 0 {
		t.Fatal("repeated conflict mutated", r)
	}
	jobs, err := f.repo.ListAutomationJobs(ctx, ws, user)
	if err != nil || len(jobs) != 1 || jobs[0].LatestRun.CMDBConflicts != 1 {
		t.Fatal("conflict missing", err)
	}
	status, err := f.repo.AutomationStatus(ctx, ws, user)
	if err != nil || status.Channels[1].Kind != "inventory" || status.Channels[1].Limited != 1 {
		t.Fatal("conflict omitted", err)
	}
	if r := deliver(payload(8, "CN")); r.CMDBConflicts != 0 || r.CMDBUpdated != 1 {
		t.Fatal("matching confirmation not restored", r)
	}
	for i, fn := range []func(*CMDBImport){
		func(p *CMDBImport) { p.Source = "source-" + strings.Repeat("b", 32) },
		func(p *CMDBImport) { p.Records[0].AssetID = id },
		func(p *CMDBImport) { p.Records[0].Name = "injected" },
		func(p *CMDBImport) { p.Records[0].Metadata["description"] = "injected" },
		func(p *CMDBImport) { p.Records[1].Kind = "database" },
	} {
		d := payload(9+i, "FR")
		fn(d.CMDB)
		d.CMDB.BatchID = discoveryDigest(d.CMDB.Records)[:32]
		if _, err = f.repo.DeliverAutomationRun(ctx, token, d); !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrConflict) {
			t.Fatal("accepted cross-scope or conflicting record", i, err)
		}
	}
	var n, leak int
	if err = f.pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE metadata::text LIKE '%private-%' OR metadata::text LIKE '%FR%') FROM plume.catalog_history WHERE workspace_id=$1`, ws).Scan(&n, &leak); err != nil || leak != 0 || n != 7 {
		t.Fatal("unexpected history", n, leak, err)
	}
	if err = f.repo.RevokeAutomationJob(ctx, ws, user, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.DeliverAutomationRun(ctx, token, payload(30, "CN")); !errors.Is(err, ErrAutomationUnauthorized) {
		t.Fatal("revoked job accepted", err)
	}
}
