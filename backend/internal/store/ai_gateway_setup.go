package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// AIGatewaySetup supports initial configuration of an unconfigured gateway.
// Existing deployments retain explicit routing choices even while disabled.
type AIGatewaySetup struct {
	PublishedRevision int64             `json:"publishedRevision"`
	Apply             bool              `json:"apply"`
	Bindings          []AIGatewayChoice `json:"bindings,omitempty"`
	RequestsPerMinute int64             `json:"requestsPerMinute,omitempty"`
	TokensPerMinute   int64             `json:"tokensPerMinute,omitempty"`
}
type AIGatewayChoice struct {
	Application int `json:"application"`
	Principal   int `json:"principal"`
}
type AIGatewayCandidate struct {
	Application       int   `json:"application"`
	Candidates        []int `json:"candidates"`
	Principal         int   `json:"principal,omitempty"`
	Models            []int `json:"models"`
	IntakeReady       bool  `json:"intakeReady"`
	ExecutionObserved bool  `json:"executionObserved"`
}
type AIProfileSlot struct {
	Models      []int  `json:"models"`
	EndpointEnv string `json:"endpointEnv"`
	KeyEnv      string `json:"keyEnv"`
}
type AISetupPlan struct {
	Draft                   AISetupDraft         `json:"draft"`
	PublishedRevision       int64                `json:"publishedRevision"`
	PublicationReviewSource string               `json:"publicationReviewSource"`
	GatewayRevision         int64                `json:"gatewayRevision"`
	Applications            []AIGatewayCandidate `json:"applications"`
	Profiles                []AIProfileSlot      `json:"profiles"`
	Blockers                []string             `json:"gatewayBlockers"`
	QuotaMode               string               `json:"quotaMode"`
	RequestsPerMinute       int64                `json:"requestsPerMinute"`
	TokensPerMinute         int64                `json:"tokensPerMinute"`
	Applied                 bool                 `json:"applied"`
}

func (p *AISetupPlan) block(code string) {
	if !slices.Contains(p.Blockers, code) {
		p.Blockers = append(p.Blockers, code)
	}
}
func (p *AISetupPlan) gatewayDefaults(in AIGatewaySetup, c aisecurity.Config, coverage map[string]*AIApplicationCoverage) (GatewayConfig, error) {
	g := GatewayConfig{Enabled: true, CatalogDigest: aisecurity.ConfigDigest(c), Applications: []GatewayApplication{}, Providers: []GatewayProvider{}}
	selected := map[int]int{}
	for _, v := range in.Bindings {
		if v.Application < 1 || v.Application > len(c.Applications) || !c.Applications[v.Application-1].Enabled || v.Principal < 1 || selected[v.Application] != 0 {
			return g, ErrInvalid
		}
		selected[v.Application] = v.Principal
	}
	for i, a := range c.Applications {
		if !a.Enabled {
			continue
		}
		b := AIGatewayCandidate{Application: i + 1, Candidates: []int{}, Models: []int{}}
		if v := coverage[a.ID]; v != nil {
			b.IntakeReady = v.IntakeReadySources > 0
			b.ExecutionObserved = v.ExecutionReceipt
		}
		for j, v := range c.Principals {
			if v.Enabled && slices.Contains(v.ApplicationIDs, a.ID) && slices.Contains(a.PrincipalIDs, v.ID) {
				b.Candidates = append(b.Candidates, j+1)
			}
		}
		b.Principal = selected[b.Application]
		if b.Principal != 0 && !slices.Contains(b.Candidates, b.Principal) {
			return g, ErrInvalid
		}
		if b.Principal == 0 {
			switch len(b.Candidates) {
			case 0:
				p.block("no_mutual_identity")
			case 1:
				b.Principal = b.Candidates[0]
			default:
				p.block("choose_identity")
			}
		}
		app := GatewayApplication{ID: a.ID, Name: fmt.Sprintf("app-%d", i+1), Enabled: true, RequireTask: a.RequireTask, QuotaMode: gatewayQuotaRateOnly, RequestsPerMinute: p.RequestsPerMinute, TokensPerMinute: p.TokensPerMinute, ModelIDs: []string{}, ToolIDs: []string{}}
		if b.Principal > 0 {
			app.PrincipalID = c.Principals[b.Principal-1].ID
		}
		for j, m := range c.Models {
			if m.Enabled && slices.Contains(a.ModelIDs, m.ID) && slices.Contains(m.AllowedApplicationIDs, a.ID) {
				app.ModelIDs = append(app.ModelIDs, m.ID)
				b.Models = append(b.Models, j+1)
			}
		}
		if len(b.Models) == 0 {
			p.block("no_mutual_model")
		}
		p.Applications = append(p.Applications, b)
		g.Applications = append(g.Applications, app)
	}
	if len(g.Applications) == 0 {
		p.block("enabled_application")
	}
	profiles, groups, err := aisecurity.AutomaticGatewayProfiles(c, p.PublishedRevision)
	if err != nil {
		p.block("review_model_profiles")
		return g, nil
	}
	for _, v := range profiles {
		p.Profiles = append(p.Profiles, AIProfileSlot{EndpointEnv: strings.TrimPrefix(v.EndpointRef, "env:"), KeyEnv: v.APIKeyEnv})
	}
	for i, m := range c.Models {
		if !m.Enabled {
			continue
		}
		n := groups[m.EndpointRef]
		v := profiles[n]
		p.Profiles[n].Models = append(p.Profiles[n].Models, i+1)
		upstream := m.UpstreamModel
		if upstream == "" {
			upstream = m.ID
		}
		id := fmt.Sprintf("model-%d", i+1)
		g.Providers = append(g.Providers, GatewayProvider{ID: id, Name: id, ModelID: m.ID, Enabled: true, UpstreamModel: upstream, Provider: m.Provider, Region: m.Region, ResponseFormat: m.ResponseFormat, EndpointRef: v.EndpointRef, SecretRef: "env:" + v.APIKeyEnv, FallbackModelIDs: []string{}})
	}
	if len(p.Blockers) == 0 && ValidateGatewayConfig(g) != nil {
		p.block("review_model_profiles")
	}
	return g, nil
}

func (s *Store) SetupAIGateway(ctx context.Context, ws, actor int64, in AIGatewaySetup) (out AISetupPlan, err error) {
	if in.PublishedRevision < 0 || in.PublishedRevision == 0 && (in.Apply || len(in.Bindings) > 0) || len(in.Bindings) > 128 || in.RequestsPerMinute < 0 || in.RequestsPerMinute > 1_000_000 || in.TokensPerMinute < 0 || in.TokensPerMinute > 1_000_000_000 {
		return out, ErrInvalid
	}
	out = AISetupPlan{QuotaMode: gatewayQuotaRateOnly, RequestsPerMinute: in.RequestsPerMinute, TokensPerMinute: in.TokensPerMinute, Applications: []AIGatewayCandidate{}, Profiles: []AIProfileSlot{}, Blockers: []string{}}
	if out.RequestsPerMinute == 0 {
		out.RequestsPerMinute = 60
	}
	if out.TokensPerMinute == 0 {
		out.TokensPerMinute = 60000
	}
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead}
	if in.Apply {
		opts.IsoLevel = pgx.ReadCommitted
	}
	err = pgx.BeginTxFunc(ctx, s.pool, opts, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		v, e := aiConfiguration(ctx, tx, ws, in.Apply)
		if e != nil {
			return e
		}
		if in.PublishedRevision > 0 && in.PublishedRevision != v.PublishedRevision {
			return ErrConflict
		}
		var now time.Time
		if e = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); e != nil {
			return e
		}
		now = now.UTC()
		out.Draft = draftSetup(v.Configuration, v.Revision, now)
		controls := AIMarketReadiness{AsOf: now}
		if e = readAIControls(ctx, tx, ws, &controls); e != nil {
			return e
		}
		out.PublishedRevision, out.GatewayRevision, out.PublicationReviewSource = controls.PublishedRevision, controls.GatewayRevision, controls.PublicationReviewSource
		if out.GatewayRevision != 0 {
			if in.Apply {
				return ErrConflict
			}
			out.block("gateway_already_configured")
		}
		if v.PublishedRevision == 0 {
			out.block("published_catalog")
			return nil
		}
		if v.Revision != v.PublishedRevision {
			out.block("unpublished_draft")
		}
		for _, control := range controls.Controls {
			if control.Status != "gap" {
				continue
			}
			switch control.Code {
			// These are measured independently after bootstrap. No fabricated
			// execution, health, traffic, or credential is generated by setup.
			case "gateway_catalog_binding", "gateway_application_identity", "recent_healthy_node", "intake_capacity", "recent_execution_receipt":
			default:
				out.block(control.Code)
			}
		}
		c, _, e := publishedAISecurityCatalog(ctx, tx, ws)
		if e != nil {
			return e
		}
		_, coverage, e := readAIPublishedCoverage(ctx, tx, ws, now)
		if e != nil {
			return e
		}
		g, e := out.gatewayDefaults(in, c, coverage)
		if e != nil || !in.Apply {
			return e
		}
		if len(out.Blockers) > 0 {
			return ErrEvidenceRequired
		}
		var saved GatewayConfig
		if e = writeGatewayConfig(ctx, tx, ws, actor, 0, g, &saved); e != nil {
			return e
		}
		out.Applied, out.GatewayRevision = true, saved.Revision
		return nil
	})
	return out, storeError(err)
}
