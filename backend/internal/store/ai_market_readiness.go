package store

import (
	"context"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/governanceops"
	"github.com/jackc/pgx/v5"
)

// AIMarketReadiness summarizes published controls and evidence. It does not
// certify compliance or serialize private catalog, route or source details.
type AIMarketReadiness struct {
	PublicationReviewSource string `json:"publicationReviewSource"`
	nodeDeadline            *time.Time
	ReviewTasks             []AIMarketTask              `json:"reviewTasks"`
	Selection               AIMarketSelection           `json:"selection"`
	RenewalDays             int                         `json:"renewalDays"`
	Renewals                []AIRenewal                 `json:"renewals"`
	Actions                 []AIMonitorAction           `json:"actions"`
	Intake                  AIResultIntake              `json:"intake"`
	AsOf                    time.Time                   `json:"asOf"`
	PublishedRevision       int64                       `json:"publishedRevision"`
	GatewayRevision         int64                       `json:"gatewayRevision"`
	TechnicalStatus         string                      `json:"technicalStatus"`
	Controls                []AIControlCoverage         `json:"controls"`
	Coverage                AIPublishedCoverage         `json:"coverage"`
	Catalog                 governanceops.MarketCatalog `json:"catalog"`
	Reviews                 []AIMarketReview            `json:"reviews"`
	ManualReviewRequired    bool                        `json:"manualReviewRequired"`
}

// AIMarketSelection records explicit codes and suggestions based on enabled
// model regions. Customer names and IPs never determine legal scope.
type AIMarketSelection struct {
	Mode                   string   `json:"mode"`
	ProcessingMarkets      []string `json:"processingMarkets"`
	ServiceMarkets         []string `json:"serviceMarkets"`
	UnresolvedModelRegions int      `json:"unresolvedModelRegions"`
	AdditionalMarkets      []string `json:"additionalMarkets"`
	Guidance               string   `json:"guidance"`
}

func (out *AIMarketReadiness) selectMarkets(countries map[string]int, unknown int) {
	m := &out.Selection
	m.ProcessingMarkets = []string{}
	m.AdditionalMarkets = []string{}
	m.UnresolvedModelRegions = unknown
	m.Guidance = "请补充客户所在地、服务对象、工具接收方和实际处理地，核对跨境路径及行业要求。地区代码仅供复核。"
	for code := range countries {
		m.ProcessingMarkets = append(m.ProcessingMarkets, code)
	}
	slices.Sort(m.ProcessingMarkets)
	combined := append(slices.Clone(m.ProcessingMarkets), m.ServiceMarkets...)
	slices.Sort(combined)
	combined = slices.Compact(combined)
	if m.Mode == "auto" {
		if len(combined) == 0 {
			m.Guidance = "尚无服务市场或可识别的模型处理地。负责人可在巡检配置中设置 serviceMarkets，或本次指定复核地区。"
		} else {
			out.Catalog, _ = governanceops.Markets(combined, out.AsOf)
			m.Guidance = "已合并配置的服务市场与可识别的模型处理地。请核对未知地区、工具接收方及实际数据路径。"
		}
	}
	for _, code := range combined {
		if !slices.ContainsFunc(out.Catalog.Markets, func(m governanceops.Market) bool { return m.Code == code }) {
			m.AdditionalMarkets = append(m.AdditionalMarkets, code)
		}
	}
}

type AIControlCoverage struct {
	Code     string `json:"code"`
	Status   string `json:"status"`
	Observed int64  `json:"observed"`
	Required int64  `json:"required"`
}

type AIMarketReview struct {
	Code                   string   `json:"code"`
	OtherMarketModels      int      `json:"otherMarketModels"`
	UnresolvedModelRegions int      `json:"unresolvedModelRegions"`
	ReviewTopics           []string `json:"reviewTopics"`
}

func (out *AIMarketReadiness) measure(code string, n, total int64) {
	status := "observed"
	if total == 0 {
		status = "not_applicable"
	} else if n != total {
		status = "gap"
		out.TechnicalStatus = "gaps"
	}
	out.Controls = append(out.Controls, AIControlCoverage{code, status, n, total})
}

func (out *AIMarketReadiness) check(code string, ok bool) {
	var observed int64
	if ok {
		observed = 1
	}
	out.measure(code, observed, 1)
}

func (out *AIMarketReadiness) assess(c aisecurity.Config, g GatewayConfig, digest string, reviewed, healthy bool) {
	out.ManualReviewRequired = true
	if out.RenewalDays == 0 {
		out.RenewalDays = defaultRenewalDays
	}
	scan, modelTerms, toolTerms, personal, access := AIRenewal{Kind: "model_scan"}, AIRenewal{Kind: "model_handling"}, AIRenewal{Kind: "tool_handling"}, AIRenewal{Kind: "principal"}, AIRenewal{Kind: "document"}
	add := func(bucket *AIRenewal, t *time.Time) { bucket.add(t, out.AsOf, out.RenewalDays) }
	terms := func(bucket *AIRenewal, h *aisecurity.DataHandling) {
		if h == nil {
			add(bucket, nil)
		} else {
			add(bucket, &h.AuthorizationExpiresAt)
		}
	}
	out.TechnicalStatus = "observed"
	out.check("published_catalog", out.PublishedRevision > 0 && aisecurity.ValidateConfig(c) == nil)
	out.check("publication_review", reviewed)
	out.check("enabled_application", out.Coverage.PublishedApps > 0)
	out.check("gateway_catalog_binding", g.Enabled && digest != "" && g.CatalogDigest == digest && ValidateGatewayConfig(g) == nil)
	out.check("recent_healthy_node", healthy)
	out.measure("intake_capacity", out.Coverage.IntakeReadyApps, out.Coverage.PublishedApps)
	out.measure("recent_execution_receipt", out.Coverage.ExecutionApps, out.Coverage.PublishedApps)

	var destinations, current, models, regions, tools, pinned, documents, principals, leases, tasks, scoped, scans, linked int64
	strict := aisecurity.Policy{RequireZeroRetentionNoTraining: true}
	countries := map[string]int{}
	unknown := 0
	for _, m := range c.Models {
		if !m.Enabled {
			continue
		}
		models++
		terms(&modelTerms, m.Handling)
		destinations++
		if governanceops.KnownMarket(m.Region) {
			countries[m.Region]++
		} else {
			unknown++
		}
		if slices.Contains(c.Policy.AllowedModelRegions, m.Region) {
			regions++
		}
		if strict.AllowsDestination(m.Handling, out.AsOf) {
			current++
		}
	}
	for _, a := range aisecurity.ModelScanAdmissions(c, out.AsOf) {
		if a.Status == "passed" {
			scans++
			add(&scan, a.ExpiresAt)
		} else if a.Status == "evidence_not_current" && a.ExpiresAt != nil && !a.ExpiresAt.After(out.AsOf) {
			add(&scan, a.ExpiresAt)
		}
	}
	scan.Missing = max(0, int(models)-scan.Current-scan.Expired-scan.DueSoon)
	for _, tool := range c.Tools {
		if !tool.Enabled {
			continue
		}
		tools++
		terms(&toolTerms, tool.Handling)
		destinations++
		if strict.AllowsDestination(tool.Handling, out.AsOf) {
			current++
		}
	}
	for _, a := range c.Applications {
		if !a.Enabled {
			continue
		}
		if binding, ok := gatewayTaskApp(g, a.ID); ok && g.Enabled && digest != "" && digest == g.CatalogDigest && slices.Contains(a.PrincipalIDs, binding.PrincipalID) &&
			slices.ContainsFunc(c.Principals, func(p aisecurity.Principal) bool {
				return p.Enabled && p.ID == binding.PrincipalID && slices.Contains(p.ApplicationIDs, a.ID)
			}) {
			linked++
		}
		if len(a.ToolIDs) > 0 {
			tasks++
			if a.RequireTask {
				scoped++
			}
		}
	}
	for _, p := range c.Principals {
		if p.Enabled {
			principals++
			add(&personal, p.AuthorizationExpiresAt)
			if p.AuthorizationExpiresAt != nil && p.AuthorizationExpiresAt.After(out.AsOf) {
				leases++
			}
		}
	}
	for _, doc := range c.Documents {
		if doc.Enabled {
			documents++
			add(&access, doc.AuthorizationExpiresAt)
			if doc.IntegrityDigest != "" && doc.AuthorizationExpiresAt != nil && doc.AuthorizationExpiresAt.After(out.AsOf) {
				pinned++
			}
		}
	}
	out.measure("gateway_application_identity", linked, out.Coverage.PublishedApps)
	if destinations > 0 {
		out.check("strict_destination_policy", c.Policy.RequireZeroRetentionNoTraining)
	} else {
		out.measure("strict_destination_policy", 0, 0)
	}
	out.measure("zero_retention_no_training", current, destinations)
	out.measure("model_region_allowlist", regions, models)
	out.measure("signed_model_scan", scans, models)
	out.measure("tool_application_task_scope", scoped, tasks)
	out.check("enabled_principal", principals > 0)
	out.measure("current_principal_lease", leases, principals)
	out.measure("pinned_document_with_lease", pinned, documents)
	out.check("enabled_resource", documents+destinations > 0)
	out.Renewals = []AIRenewal{scan, modelTerms, toolTerms, personal, access}
	out.Actions = monitorActions(out.Controls, out.Renewals)
	if out.Selection.Mode != "" {
		out.selectMarkets(countries, unknown)
	}
	out.Reviews = []AIMarketReview{}
	for _, market := range out.Catalog.Markets {
		r := AIMarketReview{Code: market.Code, UnresolvedModelRegions: unknown, OtherMarketModels: int(models) - unknown - countries[market.Code],
			ReviewTopics: []string{"role_sector_and_effective_dates", "lawful_use_and_impact", "notice_and_human_review", "incident_reporting_and_retention"}}
		if len(market.Sources) == 0 {
			r.ReviewTopics = append(r.ReviewTopics, "local_sources_required", "resolve_processing_jurisdiction")
		}
		if len(market.Developments) > 0 {
			r.ReviewTopics = append(r.ReviewTopics, "track_pending_policy")
		}
		if market.SourceLevel == "local_reference" {
			r.ReviewTopics = append(r.ReviewTopics, "confirm_binding_local_rules")
		}
		if market.PrivacyTracker != "listed" || market.PrivacyDocuments == 0 {
			r.ReviewTopics = append(r.ReviewTopics, "verify_local_privacy_text")
		}
		if market.CybercrimeTracker != "listed" || market.CybercrimeDocuments == 0 {
			r.ReviewTopics = append(r.ReviewTopics, "verify_local_cybercrime_text")
		}
		if out.Catalog.RefreshRequired {
			r.ReviewTopics = append(r.ReviewTopics, "refresh_sources")
		}
		// A matching region label is never evidence of physical residency.
		if destinations > 0 {
			r.ReviewTopics = append(r.ReviewTopics, "verify_service_locations_and_subprocessors")
		}
		if unknown > 0 || r.OtherMarketModels > 0 || tools > 0 {
			r.ReviewTopics = append(r.ReviewTopics, "assess_international_transfers")
		}
		if market.PrivacyAuthorityDirectory != "" {
			r.ReviewTopics = append(r.ReviewTopics, "model_data_protection")
		}
		if governanceops.EUMember(market.Code) {
			r.ReviewTopics = append(r.ReviewTopics, "post_market_monitoring", "content_provenance")
		}
		if market.ReadinessReportURL != "" {
			r.ReviewTopics = append(r.ReviewTopics, "review_country_readiness")
		}
		if governanceops.FrenchOverseas(market.Code) {
			r.ReviewTopics = append(r.ReviewTopics, "territorial_applicability")
		}
		if governanceops.AustralianDisclosure(market.Code) {
			r.ReviewTopics = append(r.ReviewTopics, "significant_decision_disclosure")
		}
		if governanceops.USHealthData(market.Code) {
			r.ReviewTopics = append(r.ReviewTopics, "health_data_cloud_scope")
		}
		switch market.Code {
		case "CG", "GN", "KI", "LS", "MR", "SO", "SZ":
			r.ReviewTopics = append(r.ReviewTopics, "automated_profiling_safeguards")
		case "TM":
			r.ReviewTopics = append(r.ReviewTopics, "local_storage_and_transfers")
		case "BD":
			r.ReviewTopics = append(r.ReviewTopics, "classified_data_transfers")
		}
		// A narrow statute or public-sector program is not a complete
		// privacy framework. Surface its scope before interpreting it.
		switch market.Code {
		case "DM", "FM", "GM", "GQ", "GS", "GT", "HN", "HT", "IO", "KP", "LA", "LY", "MS", "PW", "SD", "SR", "SY", "TC", "TK", "VE", "YE":
			r.ReviewTopics = append(r.ReviewTopics, "verify_sector_scope")
		}
		switch market.Code {
		case "FK", "GW", "PN", "SH":
			r.ReviewTopics = append(r.ReviewTopics, "protect_private_communications")
		case "GM", "PG", "TC":
			r.ReviewTopics = append(r.ReviewTopics, "protect_outsourced_data")
		}
		if market.Code == "AM" {
			r.ReviewTopics = append(r.ReviewTopics, "employment_decision_evidence")
		}
		if market.Code == "BS" {
			r.ReviewTopics = append(r.ReviewTopics, "insurance_tool_usage")
		}
		if market.Code == "CN" {
			r.ReviewTopics = append(r.ReviewTopics, "content_provenance")
		}
		if market.Code == "GH" {
			r.ReviewTopics = append(r.ReviewTopics, "financial_sector_recordkeeping")
		}
		out.Reviews = append(out.Reviews, r)
	}
	out.ReviewTasks = groupMarketTasks(out.Reviews)
}

// AIMarketReadiness reads the published revision, digest, review, gateway and
// receipt coverage in one tenant snapshot. Draft changes cannot improve it.
func (s *Store) AIMarketReadiness(ctx context.Context, ws, actor int64, codes []string) (out AIMarketReadiness, err error) {
	if len(codes) == 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, ws, actor, false); err != nil {
			return err
		}
		var err error
		out.AsOf, err = aiSnapshotTime(ctx, tx)
		if err != nil {
			return err
		}
		switch {
		case len(codes) == 1 && codes[0] == "auto":
			out.Selection.Mode = "auto"
			out.Catalog = governanceops.MarketDirectory(out.AsOf)
		case len(codes) == 1 && codes[0] == "all":
			out.Selection.Mode = "all"
			out.Catalog, _ = governanceops.Markets(nil, out.AsOf)
		default:
			out.Selection.Mode = "explicit"
			catalog, ok := governanceops.Markets(codes, out.AsOf)
			if !ok {
				return ErrInvalid
			}
			out.Catalog = catalog
		}
		if err := readAIControls(ctx, tx, ws, &out); err != nil {
			return err
		}
		out.Intake, err = readAIResultIntake(ctx, tx, ws, out.AsOf)
		return err
	})
	return out, storeError(err)
}

func readAIControls(ctx context.Context, tx pgx.Tx, ws int64, out *AIMarketReadiness) error {
	var reviewed bool
	err := tx.QueryRow(ctx, `SELECT
			COALESCE((SELECT published_revision FROM plume.ai_security_configurations WHERE workspace_id=$1),0),
            COALESCE((SELECT renewal_days FROM plume.ai_security_monitors WHERE workspace_id=$1),30),
			COALESCE((SELECT service_markets FROM plume.ai_security_monitors WHERE workspace_id=$1),'{}'::text[]),
			EXISTS(SELECT FROM plume.ai_security_configurations c
			 JOIN plume.ai_security_evaluations e ON e.workspace_id=c.workspace_id AND e.configuration_revision=c.published_revision AND e.catalog_digest=c.published_digest AND e.status='passed'
			 JOIN plume.ai_security_publication_reviews r ON r.evaluation_id=e.id AND r.configuration_revision=c.published_revision AND r.actor_id=c.published_by
			 WHERE c.workspace_id=$1 AND r.engine_version=$2 AND r.rechecked_at<=$3 AND e.created_at<=r.rechecked_at
              AND e.result#>>'{pack,digest}'=r.pack_digest AND e.result->>'engineVersion'=r.engine_version
              AND e.result->'gateEligible'='true'::jsonb AND (c.revision<>c.published_revision OR c.updated_by<>r.actor_id)),
			(SELECT max(last_seen_at)+interval '90 seconds' FROM plume.ai_gateway_nodes WHERE workspace_id=$1 AND status='healthy' AND last_seen_at>$3::timestamptz-interval '90 seconds' AND last_seen_at<=$3)`,
		ws, aisecurity.RuntimeProtocolVersion, out.AsOf).Scan(&out.PublishedRevision, &out.RenewalDays, &out.Selection.ServiceMarkets, &reviewed, &out.nodeDeadline)
	if err != nil {
		return err
	}
	if !validServiceMarkets(out.Selection.ServiceMarkets) {
		return ErrInvalid
	}
	c := aisecurity.DefaultConfig()
	var digest string
	if out.PublishedRevision > 0 {
		c, digest, err = publishedAISecurityCatalog(ctx, tx, ws)
		if err != nil {
			return err
		}
	}
	out.PublicationReviewSource = "missing"
	if reviewed {
		out.PublicationReviewSource = "recorded"
	} else if out.PublishedRevision > 0 {
		reviewed, err = verifiedLegacyPublication(ctx, tx, ws, c, out.AsOf)
		if err != nil {
			return err
		}
		if reviewed {
			out.PublicationReviewSource = "legacy_verified"
		}
	}
	g, err := gatewayConfig(ctx, tx, ws, "")
	if err != nil {
		return err
	}
	out.GatewayRevision = g.Revision
	out.Coverage, _, err = readAIPublishedCoverage(ctx, tx, ws, out.AsOf)
	if err != nil {
		return err
	}
	out.assess(c, g, digest, reviewed, out.nodeDeadline != nil)
	return nil
}

// AIResultIntake measures received results. It cannot establish that a
// customer enabled or enforced a control.
type AIResultIntake struct {
	RetentionDays  int             `json:"retentionDays"`
	ExpiredPending bool            `json:"expiredPending"`
	WindowDays     int             `json:"windowDays"`
	Truncated      bool            `json:"truncated"`
	Groups         []AIResultGroup `json:"groups"`
}

type AIResultGroup struct {
	Kind       string `json:"kind"`
	Received   int64  `json:"received"`
	Incomplete int64  `json:"incomplete"`
}

func readAIResultIntake(ctx context.Context, tx pgx.Tx, ws int64, asOf time.Time) (out AIResultIntake, err error) {
	out.WindowDays = aiRuntimeObservationDays
	err = tx.QueryRow(ctx, `SELECT w.result_retention_days,EXISTS (
		SELECT FROM plume.structured_results r WHERE r.workspace_id=w.id
		AND r.observed_at <= $2::timestamptz-w.result_retention_days*interval '24 hours')
		FROM plume.workspaces w WHERE w.id=$1`, ws, asOf).Scan(&out.RetentionDays, &out.ExpiredPending)
	if err != nil {
		return out, err
	}
	// Bounded by the workspace/observed_at/id index, even on a busy tenant.
	const limit = 1000
	rows, err := tx.Query(ctx, `SELECT COALESCE(result->>'kind',''),COALESCE(result->>'code'='incomplete' OR
		result#>>'{execution,outcome}' IN ('failed','unknown'),false)
		FROM plume.retained_structured_results WHERE workspace_id=$1
		AND observed_at BETWEEN $2 AND $3 AND received_at BETWEEN $2 AND $3
		ORDER BY observed_at DESC,id DESC LIMIT $4`, ws, asOf.AddDate(0, 0, -out.WindowDays), asOf, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for _, kind := range []string{"gateway", "classification_training", "classification_evaluation", "api_validation", "rule_calibration", "discovery", "openapi_scan", "other"} {
		out.Groups = append(out.Groups, AIResultGroup{Kind: kind})
	}
	var total int
	for rows.Next() {
		if total == limit {
			out.Truncated = true
			break
		}
		var kind string
		var incomplete bool
		if err = rows.Scan(&kind, &incomplete); err != nil {
			return out, err
		}
		if (aisecurity.Result{Kind: kind}).GatewayKind() {
			kind = "gateway"
		}
		i := slices.IndexFunc(out.Groups, func(g AIResultGroup) bool { return g.Kind == kind })
		if i < 0 {
			i = len(out.Groups) - 1
		}
		out.Groups[i].Received++
		if incomplete {
			out.Groups[i].Incomplete++
		}
		total++
	}
	return out, rows.Err()
}
