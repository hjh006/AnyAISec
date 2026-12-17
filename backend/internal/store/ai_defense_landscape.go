package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// A portrait is computed from trusted identifiers and current declarations.
// It is never consulted by admission, billing, publication, or isolation.
type DefensePortrait struct {
	ID              string               `json:"id"`
	Name            string               `json:"name"`
	Published       bool                 `json:"published"`
	Enabled         bool                 `json:"enabled"`
	Gateway         bool                 `json:"gateway"`
	Drift           bool                 `json:"drift"`
	Models          []string             `json:"models"`
	Tools           []string             `json:"tools"`
	Documents       int                  `json:"documents"`
	MCP             []string             `json:"mcp"`
	Impact          []string             `json:"impact"`
	Mismatch        []string             `json:"mismatch"`
	ModelMismatch   []string             `json:"modelMismatch"`
	Categories      []string             `json:"categories"`
	Sources         []DefenseAttribution `json:"sources"`
	Owners          []string             `json:"owners"`
	Principals      int                  `json:"principals"`
	CredentialCount int                  `json:"credentialCount"`
	Holds           int                  `json:"holds"`
	Executions      int64                `json:"executions"`
	Sensitive       int64                `json:"sensitive"`
	Confidential    int64                `json:"confidential"`
	LastAt          *time.Time           `json:"lastAt,omitempty"`
	ActiveCases     int64                `json:"activeCases"`
}
type DefenseAttribution struct {
	Reference    string     `json:"reference,omitempty"`
	Key          string     `json:"key,omitempty"`
	Kind         string     `json:"kind"`
	Name         string     `json:"name"`
	Basis        string     `json:"basis"`
	Count        int64      `json:"count"`
	At           *time.Time `json:"at,omitempty"`
	Suggested    []string   `json:"suggested,omitempty"`
	Matched      string     `json:"matched,omitempty"`
	Revision     int64      `json:"revision,omitempty"`
	Signature    string     `json:"signature,omitempty"`
	sourceDigest string
}
type DefenseLandscape struct {
	AsOf                time.Time            `json:"asOf"`
	CanReview           bool                 `json:"canReview"`
	Applications        []*DefensePortrait   `json:"applications"`
	Pending             []DefenseAttribution `json:"pending"`
	Limited             bool                 `json:"limited"`
	UnmatchedExecutions int64                `json:"unmatchedExecutions"`
	UnmatchedSensitive  int64                `json:"unmatchedSensitive"`
	catalog             string
}

type attributionRow struct {
	Key, SourceDigest, ApplicationID, CatalogDigest string
	Revision                                        int64
}
type portraitIndex struct {
	apps         map[string]*DefensePortrait
	catalog      string
	observations []DefenseAttribution
}

func uniqueText(list []string, values ...string) []string {
	for _, value := range values {
		if value != "" && !slices.Contains(list, value) {
			list = append(list, value)
		}
	}
	return list
}
func (idx *portraitIndex) get(id, name string) *DefensePortrait {
	if idx.apps[id] == nil {
		if name == "" {
			name = id
		}
		idx.apps[id] = &DefensePortrait{ID: id, Name: name, Models: []string{}, Tools: []string{}, Impact: []string{}, MCP: []string{}, Mismatch: []string{}, ModelMismatch: []string{}, Sources: []DefenseAttribution{}, Categories: []string{}, Owners: []string{}}
	}
	return idx.apps[id]
}
func catalogIndex(config aisecurity.Config, digest string, gateway GatewayConfig) portraitIndex {
	idx := portraitIndex{apps: map[string]*DefensePortrait{}, catalog: gatewayDigest([]any{digest, gateway.Revision, gateway.CatalogDigest})}
	docs := map[string]aisecurity.Document{}
	models := map[string]aisecurity.Model{}
	for _, model := range config.Models {
		models[model.ID] = model
	}
	tools := map[string]aisecurity.Tool{}
	for _, d := range config.Documents {
		docs[d.ID] = d
	}
	for _, tool := range config.Tools {
		tools[tool.ID] = tool
	}
	for _, a := range config.Applications {
		app := idx.get(a.ID, a.Name)
		app.Published, app.Enabled = true, a.Enabled
		app.Models = uniqueText(app.Models, a.ModelIDs...)
		app.Tools = uniqueText(app.Tools, a.ToolIDs...)
		app.Principals = len(a.PrincipalIDs)
		for _, id := range a.DocumentIDs {
			if d, ok := docs[id]; ok && d.Enabled {
				app.Documents++
				app.Categories = uniqueText(app.Categories, d.Categories...)
			}
		}
		for _, id := range a.ModelIDs {
			model, ok := models[id]
			if !ok || !model.Enabled || !slices.Contains(model.AllowedApplicationIDs, a.ID) {
				app.ModelMismatch = uniqueText(app.ModelMismatch, id)
			}
		}
		for _, id := range a.ToolIDs {
			tool, ok := tools[id]
			if !ok || !tool.Enabled || !slices.Contains(tool.AllowedApplicationIDs, a.ID) {
				app.Mismatch = uniqueText(app.Mismatch, id)
				continue
			}
			if tool.Protocol == "mcp_http" {
				app.MCP = append(app.MCP, id)
			}
			if tool.HighImpact {
				app.Impact = append(app.Impact, id)
			}
		}
		app.Sources = append(app.Sources, DefenseAttribution{Kind: "catalog", Name: app.Name, Basis: "published", Count: 1})
	}
	// An authorization on only one side also merits review when it
	// originates at a model or tool instead of at the application.
	for _, model := range config.Models {
		for _, id := range model.AllowedApplicationIDs {
			if app := idx.apps[id]; model.Enabled && app != nil && !slices.Contains(app.Models, model.ID) {
				app.ModelMismatch = uniqueText(app.ModelMismatch, model.ID)
			}
		}
	}
	for _, tool := range config.Tools {
		for _, id := range tool.AllowedApplicationIDs {
			if app := idx.apps[id]; tool.Enabled && app != nil && !slices.Contains(app.Tools, tool.ID) {
				app.Mismatch = uniqueText(app.Mismatch, tool.ID)
			}
		}
	}
	for _, a := range gateway.Applications {
		app := idx.get(a.ID, a.Name)
		app.Gateway = a.Enabled && gateway.Enabled
		if !app.Published {
			app.Enabled = app.Gateway
		}
		app.Drift = digest != "" && (!app.Published || gateway.CatalogDigest != digest || app.Gateway && !app.Enabled)
		for _, id := range a.ModelIDs {
			if app.Published && !slices.Contains(app.Models, id) {
				app.ModelMismatch = uniqueText(app.ModelMismatch, id)
			}
		}
		for _, id := range a.ToolIDs {
			if app.Published && !slices.Contains(app.Tools, id) {
				app.Mismatch = uniqueText(app.Mismatch, id)
			}
		}
		app.Models = uniqueText(app.Models, a.ModelIDs...)
		app.Tools = uniqueText(app.Tools, a.ToolIDs...)
		basis := "gateway"
		if !app.Gateway {
			basis = "disabled"
		} else if app.Drift {
			basis = "conflict"
		}
		app.Sources = append(app.Sources, DefenseAttribution{Kind: "gateway", Name: a.Name, Basis: basis, Count: 1})
	}
	return idx
}

// An identifier from a controlled schema can join the matching catalog entry.
// A name is only a suggestion, even if there is exactly one candidate.
func (idx *portraitIndex) addCandidate(kind, stable, name, declared string, seen *time.Time, n int64, fingerprint any, stale bool) {
	c := DefenseAttribution{Reference: stable, Kind: kind, Name: name, At: seen, Count: n, Basis: "unassigned"}
	if stale {
		c.Basis = "stale"
	} else if declared != "" {
		if app := idx.apps[declared]; app != nil && app.Published && app.Enabled && !app.Drift {
			c.Basis = "identifier"
			c.Matched = app.ID
			app.Sources = append(app.Sources, c)
			return
		}
		c.Basis = "conflict"
	}
	if !stale {
		c.Key = gatewayDigest([]string{kind, stable})
		c.sourceDigest = gatewayDigest([]any{c.Key, fingerprint, declared})
		for _, a := range idx.apps {
			if a.Enabled && !a.Drift && (strings.EqualFold(strings.TrimSpace(name), a.Name) || strings.EqualFold(strings.TrimSpace(name), a.ID)) {
				c.Suggested = append(c.Suggested, a.ID)
			}
		}
		slices.Sort(c.Suggested)
		if len(c.Suggested) > 1 {
			c.Basis = "conflict"
		} else if len(c.Suggested) == 1 && c.Basis != "conflict" {
			c.Basis = "similar"
		}
	}
	idx.observations = append(idx.observations, c)
}

func (idx *portraitIndex) resolve(out *DefenseLandscape, saved []attributionRow) {
	links := map[string]attributionRow{}
	for _, row := range saved {
		links[row.Key] = row
	}
	out.catalog = idx.catalog
	for _, c := range idx.observations {
		if c.Key != "" {
			row := links[c.Key]
			c.Revision = row.Revision
			c.Signature = gatewayDigest([]any{idx.catalog, c.sourceDigest, c.Revision})
			if row.ApplicationID != "" {
				a := idx.apps[row.ApplicationID]
				if a != nil && a.Enabled && !a.Drift && row.CatalogDigest == idx.catalog && row.SourceDigest == c.sourceDigest {
					c.Basis = "reviewed"
					c.Matched = a.ID
					a.Sources = append(a.Sources, c)
					continue
				}
				c.Basis = "changed"
			}
		}
		out.Pending = append(out.Pending, c)
	}
	for _, app := range idx.apps {
		out.Applications = append(out.Applications, app)
	}
	slices.SortFunc(out.Applications, func(a, b *DefensePortrait) int {
		if n := cmp.Compare(b.ActiveCases, a.ActiveCases); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

func defenseAssetRole(ctx context.Context, tx pgx.Tx, ws, actor int64, write bool) (bool, error) {
	role, e := checkRole(ctx, tx, ws, actor, write)
	if e != nil {
		return false, e
	}
	if (write && role != "owner") || (!checkEditor(role) && role != "reviewer") {
		return false, ErrForbidden
	}
	return role == "owner", nil
}

func (s *Store) DefenseLandscape(ctx context.Context, ws, actor int64) (out DefenseLandscape, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		var e error
		out, e = loadLandscape(ctx, tx, ws, actor, false)
		return e
	})
	return out, storeError(err)
}

func loadLandscape(ctx context.Context, tx pgx.Tx, ws, actor int64, write bool) (out DefenseLandscape, err error) {
	out.Applications = []*DefensePortrait{}
	out.Pending = []DefenseAttribution{}
	if out.CanReview, err = defenseAssetRole(ctx, tx, ws, actor, write); err != nil {
		return
	}
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&out.AsOf); err != nil {
		return
	}
	cfg, digest, e := publishedAISecurityCatalog(ctx, tx, ws)
	if e != nil && !errors.Is(e, ErrNotFound) {
		return out, e
	}
	gw, e := gatewayConfig(ctx, tx, ws, "")
	if e != nil {
		return out, e
	}
	idx := catalogIndex(cfg, digest, gw)
	idx.catalog = gatewayDigest([]any{ws, idx.catalog})
	if e = idx.landscapeSources(ctx, tx, ws, digest, &out); e != nil {
		return out, e
	}
	if !write {
		if e = idx.landscapeActivity(ctx, tx, ws, digest, &out); e != nil {
			return out, e
		}
	}
	links, e := listDefenseRows[attributionRow](ctx, tx, `SELECT candidate_key,source_digest,application_id,catalog_digest,revision FROM plume.ai_defense_attributions WHERE workspace_id=$1`, ws)
	if e != nil {
		return out, e
	}
	idx.resolve(&out, links)
	return out, nil
}

func (idx *portraitIndex) landscapeSources(ctx context.Context, tx pgx.Tx, ws int64, digest string, out *DefenseLandscape) error {
	agents, e := aiAgentInventorySources(ctx, tx, ws, out.AsOf)
	if e != nil {
		return e
	}
	for _, s := range agents {
		kind := "manual"
		if strings.HasPrefix(s.SourceID, "k8s:") {
			kind = "kubernetes"
		}
		for _, a := range s.Assets {
			idx.addCandidate(kind, s.SourceID+"/"+a.ID, a.Name, a.ApplicationID, &s.ObservedAt, 1, a, s.Stale)
		}
	}
	type obs struct {
		ID           int64
		Name, Status string
		Count        int64
		Seen         *time.Time
	}
	observers, e := listDefenseRows[obs](ctx, tx, `SELECT id,name,status,event_count,last_observed_at FROM plume.ai_observer_health WHERE workspace_id=$1 ORDER BY id`, ws)
	if e != nil {
		return e
	}
	for _, s := range observers {
		idx.addCandidate("observer", fmt.Sprint(s.ID), s.Name, "", s.Seen, s.Count, s.Name, s.Status == "source_owner")
	}
	// The endpoint protocol has fixed product codes. Do not return device IDs or
	// infer that a locally installed app actually used a model.
	type tool struct {
		Source  int64
		ID      string
		Seen    time.Time
		Devices int64
	}
	products, e := listDefenseRows[tool](ctx, tx, `SELECT x.source_id,t.id,max(x.observed_at),count(DISTINCT x.device_ref)
 FROM plume.current_ai_endpoint_inventory x JOIN plume.operations_sources s ON s.workspace_id=x.workspace_id AND s.id=x.source_id
 JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner'
 CROSS JOIN LATERAL jsonb_array_elements_text(x.report->'tools') t(id)
 WHERE x.workspace_id=$1 AND x.result_protocol=1 AND s.revoked_at IS NULL
 AND x.observed_at>transaction_timestamp()-interval '24 hours'
 GROUP BY x.source_id,t.id ORDER BY 3 DESC,x.source_id,t.id LIMIT 501`, ws)
	if e != nil {
		return e
	}
	if len(products) > 500 {
		products = products[:500]
		out.Limited = true
	}
	for _, p := range products {
		name := aiendpointdiscovery.ToolName(p.ID)
		if name == "" {
			continue
		}
		match := ""
		if app := idx.apps[p.ID]; app != nil && app.Published {
			match = p.ID
		}
		idx.addCandidate("endpoint", fmt.Sprintf("%d/%s", p.Source, p.ID), name, match, &p.Seen, p.Devices, p.ID, false)
	}
	return nil
}

func (idx *portraitIndex) landscapeActivity(ctx context.Context, tx pgx.Tx, ws int64, digest string, out *DefenseLandscape) error {
	type counter struct {
		ID                        string
		Credentials, Holds, Cases int
	}
	accounts, e := listDefenseRows[counter](ctx, tx, `SELECT c.application_id,
 count(*) FILTER(WHERE c.enabled AND c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at>statement_timestamp())),
 count(*) FILTER(WHERE EXISTS(SELECT FROM plume.ai_defense_holds h WHERE h.workspace_id=c.workspace_id AND h.credential_id=c.id AND h.released_at IS NULL AND h.until_at>statement_timestamp())),
 COALESCE(sum((SELECT count(*) FROM plume.ai_defense_cases a WHERE a.workspace_id=c.workspace_id AND a.credential_id=c.id AND a.state<>'resolved' AND a.changed_at>statement_timestamp()-interval '90 days')),0)::bigint
 FROM plume.ai_gateway_credentials c WHERE c.workspace_id=$1 GROUP BY c.application_id`, ws)
	if e != nil {
		return e
	}
	for _, c := range accounts {
		if a := idx.apps[c.ID]; a != nil {
			a.CredentialCount = c.Credentials
			a.Holds = c.Holds
			a.ActiveCases = int64(c.Cases)
		}
	}
	type marker struct {
		ID    string
		Count int64
		Seen  *time.Time
	}
	sources, e := listDefenseRows[marker](ctx, tx, `SELECT s.application_id,count(*),max(s.last_observed_at)
 FROM plume.ai_security_runtime_sources s JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.created_by AND m.role='owner'
 WHERE s.workspace_id=$1 AND s.catalog_digest=$2 AND s.revoked_at IS NULL GROUP BY s.application_id`, ws, digest)
	if e != nil {
		return e
	}
	for _, src := range sources {
		if a := idx.apps[src.ID]; a != nil && a.Published {
			a.Sources = append(a.Sources, DefenseAttribution{Kind: "runtime", Name: "运行时来源", Basis: "authorized", Count: src.Count, At: src.Seen})
		}
	}
	type dataAsset struct {
		ID, Team, Level, Provider, Class string
		Count                            int64
	}
	assets, e := listDefenseRows[dataAsset](ctx, tx, `SELECT b.application_id,x.owner_team,x.business_level,coalesce(x.source_provider,''),x.category,count(DISTINCT x.id)
 FROM plume.ai_activity_applications b JOIN plume.activities r ON r.workspace_id=b.workspace_id AND r.id=b.activity_id AND r.revision=b.activity_revision AND r.kind='ai' AND r.asset_id=b.asset_id
 JOIN plume.assets x ON x.workspace_id=b.workspace_id AND x.id=r.asset_id
 WHERE b.workspace_id=$1 AND b.catalog_digest=$2 GROUP BY 1,2,3,4,5 ORDER BY 1,2,3,4,5`, ws, digest)
	if e != nil {
		return e
	}
	for _, r := range assets {
		if a := idx.apps[r.ID]; a != nil && a.Published {
			a.Owners = uniqueText(a.Owners, r.Team)
			a.Categories = uniqueText(a.Categories, r.Class)
			kind := "asset"
			if strings.Contains(strings.ToLower(r.Provider), "cmdb") {
				kind = "cmdb"
			}
			a.Sources = append(a.Sources, DefenseAttribution{Kind: kind, Name: r.Level, Basis: "activity", Count: r.Count})
		}
	}
	activity, e := readDefenseActivity(ctx, tx, ws)
	if e != nil {
		return e
	}
	for _, r := range activity {
		a := idx.apps[r.ID]
		if a == nil || r.Kind == "gateway_history" || r.Kind == "gateway_receipt" && a.Drift {
			out.UnmatchedExecutions += r.Executions
			out.UnmatchedSensitive += r.Sensitive
			continue
		}
		a.Executions += r.Executions
		a.Sensitive += r.Sensitive
		a.Confidential += r.Confidential
		if a.LastAt == nil || r.Last.After(*a.LastAt) {
			a.LastAt = &r.Last
		}
		a.Sources = append(a.Sources, DefenseAttribution{Kind: r.Kind, Name: "执行回执", Basis: "observed", Count: r.Executions, At: &r.Last})
	}
	return nil
}

type defenseActivity struct {
	ID, Kind                            string
	Executions, Sensitive, Confidential int64
	Last                                time.Time
}

// Only direct completed execution reports. An observer binding, category in
// the catalog or pre-dispatch denial is not evidence of actual processing.
func readDefenseActivity(ctx context.Context, tx pgx.Tx, ws int64) ([]defenseActivity, error) {
	return listDefenseRows[defenseActivity](ctx, tx, `WITH activity AS (
 SELECT r.application_id AS app,
 CASE WHEN r.authorized->>'catalogDigest'=g.configuration->>'catalogDigest' AND r.authorized->>'configRevision'=g.revision::text
      THEN 'gateway_receipt' ELSE 'gateway_history' END AS kind,
 x.observed_at AS seen,x.result->'categories' AS categories
 FROM plume.retained_structured_results x JOIN plume.ai_gateway_reservations r ON r.workspace_id=x.workspace_id AND r.id=x.reservation_id
 LEFT JOIN plume.ai_gateway_settings g ON g.workspace_id=r.workspace_id
 WHERE x.workspace_id=$1 AND x.source_id IS NULL AND x.observed_at BETWEEN transaction_timestamp()-interval '24 hours' AND transaction_timestamp()
 AND x.result->>'stage'='completed' AND x.result#>>'{execution,attempted}'='true'
 UNION ALL
 SELECT s.application_id,'runtime_receipt',r.observed_at,r.result->'categories'
 FROM plume.ai_security_runtime_sources s
 JOIN plume.ai_security_configurations c ON c.workspace_id=s.workspace_id AND c.published_digest=s.catalog_digest
 JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.created_by AND m.role='owner'
 JOIN plume.retained_structured_results r ON r.workspace_id=s.workspace_id AND r.source_id=s.id
 WHERE s.workspace_id=$1 AND s.revoked_at IS NULL AND r.observed_at BETWEEN transaction_timestamp()-interval '24 hours' AND transaction_timestamp()
 AND NOT r.historical_source_replay AND r.result->>'stage'='completed' AND r.result#>>'{execution,attempted}'='true'
 )
 SELECT app,kind,count(*),count(*) FILTER(WHERE jsonb_array_length(categories)>0),
 count(*) FILTER(WHERE categories ? 'confidential'),max(seen) FROM activity GROUP BY app,kind ORDER BY app,kind`, ws)
}

type DefenseLinkInput struct {
	Unlink        bool   `json:"unlink"`
	Key           string `json:"key"`
	ApplicationID string `json:"applicationId"`
	Signature     string `json:"signature"`
	Revision      int64  `json:"revision"`
}

// An explicit unbind keeps a tombstone revision, so a stale tab cannot reapply
// an earlier decision. Source/catalog changes invalidate joins on the next read.
func (s *Store) SaveDefenseAttribution(ctx context.Context, ws, actor int64, in DefenseLinkInput) error {
	if in.Unlink != (in.ApplicationID == "") || !gatewayHash.MatchString(in.Key) || !gatewayHash.MatchString(in.Signature) || in.Revision < 0 || len(in.ApplicationID) > 320 {
		return ErrInvalid
	}
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, e := defenseAssetRole(ctx, tx, ws, actor, true); e != nil {
			return e
		}
		if e := defenseLock(ctx, tx, ws); e != nil {
			return e
		}
		view, e := loadLandscape(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		var chosen DefenseAttribution
		eligible := false
		for _, a := range view.Applications {
			if a.ID == in.ApplicationID && a.Enabled && !a.Drift {
				eligible = true
			}
			for _, c := range a.Sources {
				if c.Key == in.Key {
					chosen = c
				}
			}
		}
		for _, c := range view.Pending {
			if c.Key == in.Key {
				chosen = c
			}
		}
		if chosen.Key == "" || chosen.Revision != in.Revision || chosen.Signature != in.Signature {
			return ErrConflict
		}
		if in.ApplicationID == "" {
			if chosen.Basis != "reviewed" && chosen.Basis != "changed" {
				return ErrConflict
			}
		} else if !eligible || chosen.Matched != "" {
			return ErrInvalid
		}
		tag, e := tx.Exec(ctx, `INSERT INTO plume.ai_defense_attributions AS a(workspace_id,candidate_key,source_digest,application_id,catalog_digest,actor_id,revision)
   VALUES($1,$2,$3,$4,$5,$6,$7::bigint+1) ON CONFLICT(workspace_id,candidate_key) DO UPDATE SET
   source_digest=excluded.source_digest,application_id=excluded.application_id,catalog_digest=excluded.catalog_digest,
   actor_id=excluded.actor_id,revision=excluded.revision,updated_at=clock_timestamp() WHERE a.revision=$7`,
			ws, in.Key, chosen.sourceDigest, in.ApplicationID, view.catalog, actor, in.Revision)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		return identityAudit(ctx, tx, ws, actor, "defense.attribution", "defense", map[string]any{"kind": chosen.Kind, "linked": in.ApplicationID != "", "revision": in.Revision + 1, "change": gatewayDigest(in)})
	}))
}
