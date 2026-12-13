package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// A position is one-based in the indicated revision, counting disabled entries.
// Requests never carry names, business content, contracts, reports or credentials.
type AIPreparation struct {
	EnforceCompletePolicies *bool                     `json:"enforceCompletePolicies,omitempty"`
	Revision                int64                     `json:"revision"`
	Apply                   bool                      `json:"apply"`
	ConfirmInvalidations    int                       `json:"confirmInvalidations,omitempty"`
	PackID                  int64                     `json:"packId,omitempty"`
	Leases                  []AILeaseGroup            `json:"leases,omitempty"`
	Terms                   []AIDestinationGroup      `json:"terms,omitempty"`
	Documents               []AIDocumentPin           `json:"documents,omitempty"`
	Models                  []AIModelPin              `json:"models,omitempty"`
	OpenAIChat              []int                     `json:"openaiChat,omitempty"`
	TrustedScanners         []aisecurity.ModelScanner `json:"trustedScanners,omitempty"`
	Scans                   []AISignedScanResult      `json:"scans,omitempty"`
}

// Scanner identity, expected artifact and profile are recovered only from
// the trusted configuration. A compact result cannot change those values.
type AISignedScanResult struct {
	Model        int       `json:"model"`
	ReportSHA256 string    `json:"reportSha256"`
	Outcome      string    `json:"outcome"`
	ScannedAt    time.Time `json:"scannedAt"`
	ExpiresAt    time.Time `json:"expiresAt"`
	Signature    string    `json:"signature"`
}
type AILeaseGroup struct {
	Principals []int     `json:"principals,omitempty"`
	Documents  []int     `json:"documents,omitempty"`
	ExpiresAt  time.Time `json:"expiresAt"`
}
type AIDestinationGroup struct {
	Models                  []int     `json:"models,omitempty"`
	Tools                   []int     `json:"tools,omitempty"`
	ExpiresAt               time.Time `json:"expiresAt"`
	EvidenceSHA256          string    `json:"evidenceSha256"`
	ZeroRetentionNoTraining bool      `json:"zeroRetentionNoTraining"`
}
type AIModelPin struct {
	Model          int    `json:"model"`
	Version        string `json:"version"`
	SourceRef      string `json:"sourceRef"`
	ArtifactSHA256 string `json:"artifactSha256"`
}
type AIDocumentPin struct {
	Document int    `json:"document"`
	SHA256   string `json:"sha256"`
}
type AISetupModel struct {
	Model      int    `json:"model"`
	NeedsTerms bool   `json:"needsTerms"`
	NeedsPin   bool   `json:"needsPin"`
	Scan       string `json:"scan"`
	OpenAIChat bool   `json:"openaiChat"`
}
type AISetupDraft struct {
	Revision               int64          `json:"revision"`
	Principals             []int          `json:"principalsNeedingLeases"`
	Documents              []int          `json:"documentsNeedingLeases"`
	Pins                   []int          `json:"documentsNeedingPins"`
	Tools                  []int          `json:"toolsNeedingTerms"`
	Models                 []AISetupModel `json:"models"`
	StrictDestinations     bool           `json:"strictDestinations"`
	RequireLeases          bool           `json:"requireLeases"`
	RequirePinnedDocuments bool           `json:"requirePinnedDocuments"`
	ScannerCount           int            `json:"scannerCount"`
}
type AIPreparationPlan struct {
	BaseRevision              int64        `json:"baseRevision"`
	IntakeBindingsToRenew     int          `json:"intakeBindingsToRenew"`
	GatewayRebindRequired     bool         `json:"gatewayRebindRequired"`
	Draft                     AISetupDraft `json:"draft"`
	PublishedRevision         int64        `json:"publishedRevision"`
	Changed                   bool         `json:"changed"`
	Applied                   bool         `json:"applied"`
	Invalidations             int          `json:"invalidations"`
	PackID                    int64        `json:"packId,omitempty"`
	Regression                string       `json:"regression"`
	GateEligible              bool         `json:"gateEligible"`
	EvaluationID              int64        `json:"evaluationId,omitempty"`
	IndependentReviewRequired bool         `json:"independentReviewRequired"`
}

func draftSetup(c aisecurity.Config, rev int64, now time.Time) AISetupDraft {
	p := AISetupDraft{Revision: rev, Principals: []int{}, Documents: []int{}, Pins: []int{}, Tools: []int{}, Models: []AISetupModel{}, StrictDestinations: c.Policy.RequireZeroRetentionNoTraining, RequireLeases: c.Policy.RequireAuthorizationLeases, RequirePinnedDocuments: c.Policy.RequirePinnedSourceContent}
	strict := aisecurity.Policy{RequireZeroRetentionNoTraining: true}
	for i, v := range c.Principals {
		if v.Enabled && (v.AuthorizationExpiresAt == nil || !v.AuthorizationExpiresAt.After(now)) {
			p.Principals = append(p.Principals, i+1)
		}
	}
	for i, v := range c.Documents {
		if !v.Enabled {
			continue
		}
		if v.AuthorizationExpiresAt == nil || !v.AuthorizationExpiresAt.After(now) {
			p.Documents = append(p.Documents, i+1)
		}
		if v.IntegrityDigest == "" {
			p.Pins = append(p.Pins, i+1)
		}
	}
	for i, v := range c.Tools {
		if v.Enabled && !strict.AllowsDestination(v.Handling, now) {
			p.Tools = append(p.Tools, i+1)
		}
	}
	if a := c.Policy.ArtifactProvenance; a != nil && a.ModelScan != nil {
		p.ScannerCount = len(a.ModelScan.Scanners)
	}
	states := map[string]string{}
	for _, v := range aisecurity.ModelScanAdmissions(c, now) {
		states[v.ModelID] = v.Status
	}
	for i, v := range c.Models {
		if !v.Enabled {
			continue
		}
		status := states[v.ID]
		if status == "" {
			status = "not_required"
		}
		p.Models = append(p.Models, AISetupModel{Model: i + 1, NeedsTerms: !strict.AllowsDestination(v.Handling, now), NeedsPin: v.Version == "" || v.SourceRef == "" || v.IntegrityDigest == "", Scan: status, OpenAIChat: v.ResponseFormat == "openai_chat"})
	}
	return p
}

func claimSlots(slots []int, limit int, used map[int]bool) bool {
	for _, n := range slots {
		if n < 1 || n > limit || used[n] {
			return false
		}
		used[n] = true
	}
	return true
}

// Only an owner-supplied date can create a lease. Origin terms require a
// distinct, explicit assertion and an opaque hash of the supporting record.
func prepareLeasesAndTerms(c *aisecurity.Config, in AIPreparation, now time.Time) error {
	principals, docs, models, tools := map[int]bool{}, map[int]bool{}, map[int]bool{}, map[int]bool{}
	for _, g := range in.Leases {
		if !g.ExpiresAt.After(now) || len(g.Principals)+len(g.Documents) == 0 || !claimSlots(g.Principals, len(c.Principals), principals) || !claimSlots(g.Documents, len(c.Documents), docs) {
			return ErrInvalid
		}
		t := g.ExpiresAt.UTC()
		for _, n := range g.Principals {
			v := &c.Principals[n-1]
			if !v.Enabled {
				return ErrInvalid
			}
			v.AuthorizationExpiresAt = &t
		}
		for _, n := range g.Documents {
			v := &c.Documents[n-1]
			if !v.Enabled {
				return ErrInvalid
			}
			v.AuthorizationExpiresAt = &t
		}
	}
	pins := map[int]bool{}
	for _, pin := range in.Documents {
		if !claimSlots([]int{pin.Document}, len(c.Documents), pins) || !gatewayHash.MatchString(pin.SHA256) {
			return ErrInvalid
		}
		v := &c.Documents[pin.Document-1]
		if !v.Enabled || v.IntegrityDigest != "" && v.IntegrityDigest != pin.SHA256 {
			return ErrConflict
		}
		v.IntegrityDigest = pin.SHA256
	}
	for _, g := range in.Terms {
		if !g.ZeroRetentionNoTraining || !g.ExpiresAt.After(now) || !gatewayHash.MatchString(g.EvidenceSHA256) || len(g.Models)+len(g.Tools) == 0 || !claimSlots(g.Models, len(c.Models), models) || !claimSlots(g.Tools, len(c.Tools), tools) {
			return ErrInvalid
		}
		h := &aisecurity.DataHandling{TrainingUse: "prohibited", RetentionHours: 0, EvidenceRef: "sha256:" + g.EvidenceSHA256, AuthorizationExpiresAt: g.ExpiresAt.UTC()}
		for _, n := range g.Models {
			v := &c.Models[n-1]
			if !v.Enabled {
				return ErrInvalid
			}
			v.Handling = h
		}
		for _, n := range g.Tools {
			v := &c.Tools[n-1]
			if !v.Enabled {
				return ErrInvalid
			}
			v.Handling = h
		}
	}
	// Tighten only controls whose prerequisites are already satisfied.
	// An opt-out skips new switches and never weakens an existing policy.
	if in.EnforceCompletePolicies == nil || *in.EnforceCompletePolicies {
		hasDocuments := slices.ContainsFunc(c.Documents, func(v aisecurity.Document) bool { return v.Enabled })
		hasLeases := hasDocuments || slices.ContainsFunc(c.Principals, func(v aisecurity.Principal) bool { return v.Enabled })
		hasDestinations := slices.ContainsFunc(c.Models, func(v aisecurity.Model) bool { return v.Enabled }) || slices.ContainsFunc(c.Tools, func(v aisecurity.Tool) bool { return v.Enabled })
		s := draftSetup(*c, in.Revision, now)
		if hasDestinations && len(s.Tools) == 0 && !slices.ContainsFunc(s.Models, func(m AISetupModel) bool { return m.NeedsTerms }) {
			c.Policy.RequireZeroRetentionNoTraining = true
		}
		if hasLeases && len(s.Principals)+len(s.Documents) == 0 {
			c.Policy.RequireAuthorizationLeases = true
		}
		if hasDocuments && len(s.Pins) == 0 {
			c.Policy.RequirePinnedSourceContent = true
		}
	}
	return nil
}

func prepareModels(c *aisecurity.Config, in AIPreparation, now time.Time) error {
	if !claimSlots(in.OpenAIChat, len(c.Models), map[int]bool{}) {
		return ErrInvalid
	}
	for _, n := range in.OpenAIChat {
		m := &c.Models[n-1]
		if !m.Enabled || m.ResponseFormat != "" && m.ResponseFormat != "openai_chat" {
			return ErrConflict
		}
		m.ResponseFormat = "openai_chat"
	}
	if len(in.Models)+len(in.TrustedScanners)+len(in.Scans) == 0 {
		return nil
	}
	if c.Policy.ArtifactProvenance == nil {
		c.Policy.ArtifactProvenance = &aisecurity.ArtifactProvenancePolicy{}
	}
	a := c.Policy.ArtifactProvenance
	if a.ModelScan == nil {
		a.ModelScan = &aisecurity.ModelScanPolicy{}
	}
	p := a.ModelScan
	require := func(id string) {
		if !slices.Contains(p.RequiredModelIDs, id) {
			p.RequiredModelIDs = append(p.RequiredModelIDs, id)
		}
	}
	// A scanner is an explicit owner decision. Never derive a trust anchor or
	// the expected model digest from a report. Re-keying uses the full editor.
	for _, v := range in.TrustedScanners {
		if dataformat.SensitiveLabel(v.ID) {
			return ErrInvalid
		}
		if slices.Contains(p.Scanners, v) {
			continue
		}
		p.Scanners = append(p.Scanners, v)
	}
	pins := map[int]bool{}
	for _, pin := range in.Models {
		if !claimSlots([]int{pin.Model}, len(c.Models), pins) || !gatewayRuntimeID.MatchString(pin.Version) || !gatewayHash.MatchString(pin.ArtifactSHA256) || !gatewayRuntimeID.MatchString(pin.SourceRef) || !strings.HasPrefix(pin.SourceRef, "artifact:") || len(pin.SourceRef) == len("artifact:") || dataformat.SensitiveLabel(pin.Version, pin.SourceRef) {
			return ErrInvalid
		}
		m := &c.Models[pin.Model-1]
		if !m.Enabled || m.Version != "" && m.Version != pin.Version || m.SourceRef != "" && m.SourceRef != pin.SourceRef || m.IntegrityDigest != "" && m.IntegrityDigest != pin.ArtifactSHA256 {
			return ErrConflict
		}
		m.Version, m.SourceRef, m.IntegrityDigest = pin.Version, pin.SourceRef, pin.ArtifactSHA256
		require(m.ID)
	}
	submitted := map[string]bool{}
	if len(p.Scanners) > 32 {
		return ErrInvalid
	}
	for _, result := range in.Scans {
		if result.Model < 1 || result.Model > len(c.Models) || !gatewayHash.MatchString(result.ReportSHA256) || len(result.Signature) != 128 || result.Outcome != "completed_pass" && result.Outcome != "completed_fail" {
			return ErrInvalid
		}
		m := c.Models[result.Model-1]
		if !m.Enabled || submitted[m.ID] {
			return ErrInvalid
		}
		scan, ok := aisecurity.BindModelScanResult(m, p.Scanners, aisecurity.ModelScanAttestation{
			ReportSHA256: result.ReportSHA256, Outcome: result.Outcome, ScannedAt: result.ScannedAt.UTC(), ExpiresAt: result.ExpiresAt.UTC(), Signature: result.Signature,
		})
		if !ok {
			return ErrEvidenceRequired
		}
		submitted[scan.ModelID] = true
		require(scan.ModelID)
		i := slices.IndexFunc(p.Attestations, func(v aisecurity.ModelScanAttestation) bool { return v.ModelID == scan.ModelID })
		if i < 0 {
			p.Attestations = append(p.Attestations, scan)
		} else {
			old := p.Attestations[i]
			if old.Signature != scan.Signature && !scan.ScannedAt.After(old.ScannedAt) {
				return ErrConflict
			}
			p.Attestations[i] = scan
		}
	}
	if aisecurity.ValidateConfig(*c) != nil {
		return ErrInvalid
	}
	for _, v := range aisecurity.ModelScanAdmissions(*c, now) {
		if submitted[v.ModelID] {
			// A signed negative result must close admission, never turn into a pass.
			if v.Status != "passed" && v.Status != "scan_failed" {
				return ErrEvidenceRequired
			}
			delete(submitted, v.ModelID)
		}
	}
	if len(submitted) != 0 {
		return ErrEvidenceRequired
	}
	return nil
}

// Automatically select the latest pack only if there is exactly one family.
// Don't silently substitute another pack for a stale explicit choice.
func preparationPack(ctx context.Context, tx pgx.Tx, ws int64, key flowResultKey, id int64) (int64, string, error) {
	rows, err := tx.Query(ctx, `SELECT id,pack_id FROM plume.ai_security_regression_packs WHERE workspace_id=$1 ORDER BY id DESC`, ws)
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	latest := map[string]int64{}
	var selected string
	for rows.Next() {
		var n int64
		var name string
		if err = rows.Scan(&n, &name); err != nil {
			return 0, "", err
		}
		raw, issued := strings.CutPrefix(name, aiResultPackPrefix)
		family := aiRegressionFamilyRef(key, raw, issued)
		if latest[family] == 0 {
			latest[family] = n
		}
		if id == n {
			selected = family
		}
	}
	if err = rows.Err(); err != nil {
		return 0, "", err
	}
	if id > 0 {
		if selected == "" || latest[selected] != id {
			return 0, "", ErrConflict
		}
		return id, "ready", nil
	}
	if len(latest) == 0 {
		return 0, "pack_required", nil
	}
	if len(latest) > 1 {
		return 0, "choose_pack", nil
	}
	for _, n := range latest {
		return n, "ready", nil
	}
	return 0, "", ErrConflict
}

type aiPreparationAudit struct {
	Revision      int64 `json:"revision"`
	EvaluationID  int64 `json:"evaluationId"`
	Invalidations int   `json:"invalidations"`
}

func (s *Store) PrepareAIControls(ctx context.Context, ws, actor int64, in AIPreparation) (out AIPreparationPlan, err error) {
	if in.Revision < 1 || in.PackID < 0 || in.ConfirmInvalidations < 0 || len(in.TrustedScanners) > 32 || len(in.Scans) > 128 || len(in.Models) > 128 {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		var key flowResultKey
		if e := tx.QueryRow(ctx, `SELECT data_flow_result_key FROM plume.workspaces WHERE id=$1 FOR SHARE`, ws).Scan(&key); e != nil {
			return e
		}
		v, e := aiConfiguration(ctx, tx, ws, true)
		if e != nil {
			return e
		}
		if in.Revision != v.Revision {
			return ErrConflict
		}
		c := v.Configuration
		now := time.Now().UTC()
		before := aisecurity.ConfigDigest(c)
		if e = prepareLeasesAndTerms(&c, in, now); e != nil {
			return e
		}
		if e = prepareModels(&c, in, now); e != nil {
			return e
		}
		if aisecurity.ValidateConfig(c) != nil || sensitiveCatalogLabels(c) {
			return ErrInvalid
		}
		raw, e := json.Marshal(c)
		if e != nil || len(raw) > 1<<20 {
			return ErrInvalid
		}
		out.BaseRevision = v.Revision
		out.PublishedRevision = v.PublishedRevision
		digest := aisecurity.ConfigDigest(c)
		out.Changed = before != digest
		if v.PublishedRevision > 0 && v.PublishedDigest != digest {
			if e = tx.QueryRow(ctx, `SELECT count(*) FROM plume.ai_security_runtime_sources WHERE workspace_id=$1 AND revoked_at IS NULL AND catalog_digest=$2`, ws, v.PublishedDigest).Scan(&out.IntakeBindingsToRenew); e != nil {
				return e
			}
			g, e := gatewayConfig(ctx, tx, ws, "")
			if e != nil {
				return e
			}
			out.GatewayRebindRequired = g.Enabled && g.CatalogDigest != digest
		}
		next := v.Revision
		if out.Changed {
			next++
			if e = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM plume.ai_security_approvals WHERE workspace_id=$1 AND status IN ('proposed','approved'))+
    (SELECT count(*) FROM plume.ai_gateway_task_lease_proposals WHERE workspace_id=$1 AND status='proposed')`, ws).Scan(&out.Invalidations); e != nil {
				return e
			}
			if in.Apply && out.Invalidations != in.ConfirmInvalidations {
				return ErrConflict
			}
		}
		out.Draft = draftSetup(c, next, now)
		out.IndependentReviewRequired = next != v.PublishedRevision
		out.PackID, out.Regression, e = preparationPack(ctx, tx, ws, key, in.PackID)
		if e != nil {
			return e
		}
		var run AISecurityEvaluation
		if out.PackID > 0 {
			p, summary, e := aiLoadPack(ctx, tx, ws, out.PackID)
			if e != nil {
				return e
			}
			run = aiEvaluateRegression(c, next, p, summary, now)
			out.Regression = run.Status
			out.GateEligible = run.GateEligible && aisecurity.ModelScanPublicationAllowed(c, now) && aisecurity.DestinationPublicationAllowed(c, now)
		}
		if !in.Apply || !out.Changed {
			return nil
		}
		if e = writeAIDraft(ctx, tx, ws, actor, raw); e != nil {
			return e
		}
		if out.PackID > 0 {
			if e = storeAIRegression(ctx, tx, ws, actor, key, &run); e != nil {
				return e
			}
			out.EvaluationID = run.ID
		}
		out.Applied = true
		return identityAudit(ctx, tx, ws, actor, "gateway.draft_prepared", "ai_controls", aiPreparationAudit{next, out.EvaluationID, out.Invalidations})
	})
	return out, storeError(err)
}
