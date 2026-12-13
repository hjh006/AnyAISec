package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func setupFixtureCatalog() aisecurity.Config {
	c := aiTestConfig()
	c.Tools = nil
	c.Applications[0].ToolIDs = nil
	c.Models[0].Provider = "fixture"
	return c
}

func setupFixturePreparation(t *testing.T, now time.Time) AIPreparation {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	scan := aisecurity.ModelScanAttestation{ModelID: "approved-model", ModelVersion: "v1", SourceRef: "artifact:s1", ArtifactSHA256: strings.Repeat("b", 64), ScannerID: "approved", ProfileSHA256: strings.Repeat("c", 64), ReportSHA256: strings.Repeat("d", 64), ScannedAt: now.Add(-time.Hour), ExpiresAt: now.Add(24 * time.Hour), Outcome: "completed_pass"}
	scan.Signature = hex.EncodeToString(ed25519.Sign(priv, aisecurity.ModelScanSignatureMessage(scan)))
	return AIPreparation{
		Revision: 1, Leases: []AILeaseGroup{{Principals: []int{1}, Documents: []int{1}, ExpiresAt: scan.ExpiresAt}},
		Documents:  []AIDocumentPin{{1, strings.Repeat("a", 64)}},
		Terms:      []AIDestinationGroup{{Models: []int{1}, ExpiresAt: scan.ExpiresAt, EvidenceSHA256: strings.Repeat("e", 64), ZeroRetentionNoTraining: true}},
		OpenAIChat: []int{1}, Models: []AIModelPin{{1, scan.ModelVersion, scan.SourceRef, scan.ArtifactSHA256}},
		TrustedScanners: []aisecurity.ModelScanner{{ID: scan.ScannerID, PublicKey: hex.EncodeToString(pub), ProfileSHA256: scan.ProfileSHA256}},
		Scans:           []AISignedScanResult{{Model: 1, ReportSHA256: scan.ReportSHA256, ScannedAt: scan.ScannedAt, ExpiresAt: scan.ExpiresAt, Outcome: scan.Outcome, Signature: scan.Signature}},
	}
}

func TestPreparationEnforcesEvidence(t *testing.T) {
	now := time.Now().UTC()
	for name, mutate := range map[string]func(*AIPreparation){
		"unsigned":           func(r *AIPreparation) { r.Scans[0].Signature = strings.Repeat("1", 128) },
		"wrong_model_slot":   func(r *AIPreparation) { r.Scans[0].Model = 2 },
		"unapproved_profile": func(r *AIPreparation) { r.TrustedScanners[0].ProfileSHA256 = strings.Repeat("d", 64) },
		"wrong_report":       func(r *AIPreparation) { r.Scans[0].ReportSHA256 = strings.Repeat("7", 64) },
		"wrong_time":         func(r *AIPreparation) { r.Scans[0].ExpiresAt = r.Scans[0].ExpiresAt.Add(time.Hour) },
		"forged_outcome":     func(r *AIPreparation) { r.Scans[0].Outcome = "completed_fail" },
		"missing_trust":      func(r *AIPreparation) { r.TrustedScanners = nil },
		"missing_pin":        func(r *AIPreparation) { r.Models = nil },
		"wrong_artifact":     func(r *AIPreparation) { r.Models[0].ArtifactSHA256 = strings.Repeat("2", 64) },
		"no_terms":           func(r *AIPreparation) { r.Terms[0].ZeroRetentionNoTraining = false },
		"duplicate_lease":    func(r *AIPreparation) { r.Leases = append(r.Leases, r.Leases[0]) },
		"stale":              func(r *AIPreparation) { r.Leases[0].ExpiresAt = now },
		"unstructured":       func(r *AIPreparation) { r.Models[0].SourceRef = "not for upload" },
		"token":              func(r *AIPreparation) { r.Models[0].SourceRef = "artifact:sk-" + strings.Repeat("a", 22) },
		"outside":            func(r *AIPreparation) { r.Terms[0].Models = []int{0} },
		"contract_body":      func(r *AIPreparation) { r.Terms[0].EvidenceSHA256 = "text" },
	} {
		t.Run(name, func(t *testing.T) {
			r := setupFixturePreparation(t, now)
			mutate(&r)
			c := setupFixtureCatalog()
			if prepareLeasesAndTerms(&c, r, now) == nil && prepareModels(&c, r, now) == nil {
				t.Fatal("invalid inputs admitted")
			}
		})
	}
	c := aiTestConfig()
	in := setupFixturePreparation(t, now)
	if err := prepareLeasesAndTerms(&c, in, now); err != nil || c.Policy.RequireZeroRetentionNoTraining || c.Tools[0].Handling != nil {
		t.Fatal("terms invented for an uncovered tool")
	}
	in.Terms[0].Tools = []int{1}
	if err := prepareLeasesAndTerms(&c, in, now); err != nil || !c.Policy.RequireZeroRetentionNoTraining || !c.Policy.RequireAuthorizationLeases || !c.Policy.RequirePinnedSourceContent {
		t.Fatal("complete evidence was not enforced")
	}
}

func TestPreparationToGatewayWithIndependentReview(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	ws, owner := f.ws.ID, f.user.ID
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var reviewer int64
	must(f.pool.QueryRow(ctx, `INSERT INTO plume.users(username,password_hash) VALUES ($1,'unused') RETURNING id`, fmt.Sprintf("auto-review-%d", ws)).Scan(&reviewer))
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM plume.workspaces WHERE id=$1", ws)
		_, _ = f.pool.Exec(context.Background(), "DELETE FROM plume.users WHERE id=$1", reviewer)
	})
	_, e := f.pool.Exec(ctx, `INSERT INTO plume.memberships(workspace_id,user_id,role) VALUES($1,$2,'reviewer')`, ws, reviewer)
	must(e)
	_, e = f.repo.SaveAISecurityConfiguration(ctx, ws, owner, 0, setupFixtureCatalog())
	must(e)
	pack, e := f.repo.ImportAISecurityRegressionPack(ctx, ws, owner, "", BaselineAISecurityRegressionPack())
	must(e)
	in := setupFixturePreparation(t, time.Now().UTC())
	if _, e = f.repo.PrepareAIControls(ctx, ws, reviewer, in); e != ErrForbidden {
		t.Fatal("non-owner changed trust")
	}
	preview, e := f.repo.PrepareAIControls(ctx, ws, owner, in)
	must(e)
	if !preview.Changed || preview.Applied || preview.PackID != pack.ID || preview.EvaluationID != 0 || !preview.GateEligible || !preview.IndependentReviewRequired || !preview.Draft.StrictDestinations || preview.Draft.Models[0].Scan != "passed" {
		t.Fatalf("preview %+v", preview)
	}
	var n int
	count := func(want int) {
		t.Helper()
		must(f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_security_evaluations WHERE workspace_id=$1`, ws).Scan(&n))
		if n != want {
			t.Fatal("wrong number of runs", n)
		}
	}
	count(0)
	in.Apply = true
	in.ConfirmInvalidations = 1
	if _, e = f.repo.PrepareAIControls(ctx, ws, owner, in); e != ErrConflict {
		t.Fatal("unexpected invalidation count accepted")
	}
	in.ConfirmInvalidations = 0
	type result struct {
		p AIPreparationPlan
		e error
	}
	runs := make(chan result, 2)
	for range 2 {
		go func() { p, e := f.repo.PrepareAIControls(ctx, ws, owner, in); runs <- result{p, e} }()
	}
	var done AIPreparationPlan
	for range 2 {
		r := <-runs
		if r.e == nil {
			done = r.p
		} else if !errors.Is(r.e, ErrConflict) {
			t.Fatal(r.e)
		}
	}
	count(1)
	if !done.Applied || done.EvaluationID < 1 || !done.GateEligible || done.Draft.Revision != 2 || done.PublishedRevision != 0 {
		t.Fatal("draft not saved", done)
	}
	in.Revision = 2
	same, e := f.repo.PrepareAIControls(ctx, ws, owner, in)
	must(e)
	if same.Applied || same.Changed {
		t.Fatal("repeat changed revision")
	}
	count(1)
	if _, e = f.repo.PublishAISecurity(ctx, ws, owner, 2, done.EvaluationID, "self"); e != ErrForbidden {
		t.Fatal("self review accepted")
	}
	_, e = f.repo.PublishAISecurity(ctx, ws, reviewer, 2, done.EvaluationID, "independent")
	must(e)
	plan, e := f.repo.SetupAIGateway(ctx, ws, owner, AIGatewaySetup{})
	must(e)
	if len(plan.Blockers) > 0 || plan.Applications[0].Principal != 1 || plan.PublicationReviewSource != "recorded" || plan.Applied || plan.GatewayRevision != 0 {
		t.Fatal("wrong bootstrap", plan)
	}
	for _, v := range []any{plan, done} {
		b, _ := json.Marshal(v)
		for _, private := range []string{"enterprise-app", "fixture", "approved-model", "artifact:s1", in.Scans[0].Signature, in.Terms[0].EvidenceSHA256, in.TrustedScanners[0].PublicKey} {
			if strings.Contains(string(b), private) {
				t.Fatal("private inputs in plan")
			}
		}
	}
	req := AIGatewaySetup{PublishedRevision: 1, Apply: true}
	if _, e = f.repo.SetupAIGateway(ctx, ws, owner, req); e != ErrConflict {
		t.Fatal("accepted stale version")
	}
	req.PublishedRevision = 2
	if _, e = f.repo.SetupAIGateway(ctx, ws, reviewer, req); e != ErrForbidden {
		t.Fatal("reviewer bootstrap")
	}
	got, e := f.repo.SetupAIGateway(ctx, ws, owner, req)
	must(e)
	if !got.Applied || got.GatewayRevision != 1 {
		t.Fatal("missing gateway")
	}
	if _, e = f.repo.SetupAIGateway(ctx, ws, owner, req); e != ErrConflict {
		t.Fatal("would overwrite existing gateway")
	}
	var g GatewayConfig
	must(f.pool.QueryRow(ctx, `SELECT configuration FROM plume.ai_gateway_settings WHERE workspace_id=$1`, ws).Scan(&g))
	a := g.Applications[0]
	if !g.Enabled || a.enforcesCostQuota() || a.AllowRag || len(a.ToolIDs) > 0 || a.CachePolicy.Enabled || a.RequestsPerMinute <= 0 || a.TokensPerMinute <= 0 || g.Providers[0].SecretRef != "env:"+plan.Profiles[0].KeyEnv {
		t.Fatal("unexpected route grants")
	}
	m, e := f.repo.AIMarketReadiness(ctx, ws, owner, []string{"CN"})
	must(e)
	gaps := []string{}
	for _, v := range m.Controls {
		if v.Status == "gap" {
			gaps = append(gaps, v.Code)
		}
	}
	if !slices.Equal(gaps, []string{"recent_healthy_node", "intake_capacity", "recent_execution_receipt"}) {
		t.Fatal("bootstrap confused with execution", gaps)
	}
	_, e = f.repo.RegisterAIIntake(ctx, ws, owner, receipt.AIIntakeRegistration{PublishedRevision: 2, Apply: true, Bindings: []receipt.AIIntakeBinding{{Application: 1, TokenDigest: strings.Repeat("a", 64)}}})
	must(e)
	next, e := f.repo.PrepareAIControls(ctx, ws, owner, AIPreparation{Revision: 2, Leases: []AILeaseGroup{{Principals: []int{1}, ExpiresAt: time.Now().UTC().Add(48 * time.Hour)}}})
	must(e)
	if next.BaseRevision != 2 || next.Draft.Revision != 3 || next.Applied || next.IntakeBindingsToRenew != 1 || !next.GatewayRebindRequired {
		t.Fatal("missing post-publish effects")
	}
	still, e := f.repo.SetupAIGateway(ctx, ws, owner, AIGatewaySetup{})
	must(e)
	if !still.Applications[0].IntakeReady || still.GatewayRevision != 1 {
		t.Fatal("preview disturbed active bindings")
	}
}

func TestGatewaySetupCannotGuessIdentity(t *testing.T) {
	c := setupFixtureCatalog()
	c.Principals = append(c.Principals, aisecurity.Principal{ID: "other", Enabled: true, ApplicationIDs: []string{"enterprise-app"}})
	c.Applications[0].PrincipalIDs = append(c.Applications[0].PrincipalIDs, "other")
	p := AISetupPlan{PublishedRevision: 1}
	_, e := p.gatewayDefaults(AIGatewaySetup{}, c, nil)
	if e != nil || !slices.Contains(p.Blockers, "choose_identity") || p.Applications[0].Principal != 0 {
		t.Fatal("ambiguous identity chosen")
	}
	c.Principals[1].ApplicationIDs = nil
	if _, e = p.gatewayDefaults(AIGatewaySetup{Bindings: []AIGatewayChoice{{1, 2}}}, c, nil); e != ErrInvalid {
		t.Fatal("one-way grant accepted")
	}
}

func TestAutoPolicyOnlyWithCompleteCurrentProof(t *testing.T) {
	now := time.Now().UTC()
	r := setupFixturePreparation(t, now)
	c := setupFixtureCatalog()
	off := false
	r.EnforceCompletePolicies = &off
	if e := prepareLeasesAndTerms(&c, r, now); e != nil || c.Policy.RequireZeroRetentionNoTraining || c.Policy.RequireAuthorizationLeases || c.Policy.RequirePinnedSourceContent {
		t.Fatal("opt-out ignored")
	}
	if e := prepareLeasesAndTerms(&c, AIPreparation{}, now.Add(25*time.Hour)); e != nil || c.Policy.RequireZeroRetentionNoTraining || c.Policy.RequireAuthorizationLeases {
		t.Fatal("expired proofs enabled")
	}
	if e := prepareLeasesAndTerms(&c, AIPreparation{}, now); e != nil || !c.Policy.RequireZeroRetentionNoTraining || !c.Policy.RequireAuthorizationLeases || !c.Policy.RequirePinnedSourceContent {
		t.Fatal("complete proofs missed")
	}
	if e := prepareLeasesAndTerms(&c, AIPreparation{EnforceCompletePolicies: &off}, now); e != nil || !c.Policy.RequireZeroRetentionNoTraining || !c.Policy.RequireAuthorizationLeases || !c.Policy.RequirePinnedSourceContent {
		t.Fatal("opt-out weakened policies")
	}
}

func TestIntakeChecksPublishedRevisionAfterAllocationLock(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ws, owner := f.ws.ID, f.user.ID
	c := setupFixtureCatalog()
	old := aisecurity.ConfigDigest(c)
	_, e := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at) VALUES($1,1,$2,$3,1,$2,$4,$3,now())`, ws, c, owner, old)
	must(e)
	gate, e := f.pool.Begin(ctx)
	must(e)
	defer gate.Rollback(context.Background())
	var blocker int32
	must(gate.QueryRow(ctx, `SELECT pg_backend_pid() FROM plume.workspaces WHERE id=$1 FOR UPDATE`, ws).Scan(&blocker))
	done := make(chan error, 2)
	hash := func(n int) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("queue-%d-%d", ws, n)))) }
	in := AISecurityRuntimeSourceInput{Name: "test-source", ApplicationID: c.Applications[0].ID, CatalogDigest: old}
	go func() { _, err := f.repo.CreateAISecurityRuntimeSource(ctx, ws, owner, in, hash(1)); done <- err }()
	go func() {
		_, err := f.repo.RegisterAIIntake(ctx, ws, owner, receipt.AIIntakeRegistration{PublishedRevision: 1, Apply: true, Bindings: []receipt.AIIntakeBinding{{Application: 1, TokenDigest: hash(2)}}})
		done <- err
	}()
	for {
		var n int
		must(f.pool.QueryRow(ctx, `WITH RECURSIVE blocked(pid) AS (
   SELECT $1::int UNION SELECT a.pid FROM pg_stat_activity a
   JOIN blocked b ON b.pid=ANY(pg_blocking_pids(a.pid)) WHERE a.datname=current_database()
   ) SELECT count(*)-1 FROM blocked`, blocker).Scan(&n))
		if n >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.Applications[0].Name = "revised"
	_, e = gate.Exec(ctx, `UPDATE plume.ai_security_configurations SET revision=2,configuration=$2,published_revision=2,published_configuration=$2,published_digest=$3 WHERE workspace_id=$1`, ws, c, aisecurity.ConfigDigest(c))
	must(e)
	must(gate.Commit(ctx))
	for range 2 {
		if err := <-done; !errors.Is(err, ErrConflict) {
			t.Errorf("stale registration was not rejected: %v", err)
		}
	}
	var n int
	must(f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.ai_security_runtime_sources WHERE workspace_id=$1", ws).Scan(&n))
	if n != 0 {
		t.Fatal("allocated stale source")
	}
}
