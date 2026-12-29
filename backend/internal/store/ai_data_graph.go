package store

import (
	"context"
	"strconv"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const dataGraphLinkLimit = 128
const dataGraphPathLimit = 256

// DataGraphScope binds an approved asset, document and app. A shared source
// can have different grants per application, so these edges must stay together.
type DataGraphScope struct {
	Ref         string         `json:"ref"`
	Asset       string         `json:"asset"`
	Application string         `json:"application"`
	Document    string         `json:"document"`
	CategoryGap bool           `json:"categoryGap"`
	Paths       []DataLinkPath `json:"paths,omitempty"`
	Truncated   bool           `json:"truncated"`
}

func (g *riskGraphBuilder) addDataLinks(ctx context.Context, tx pgx.Tx, ws int64, cfg aisecurity.Config) error {
	if g.CatalogSource != "published" {
		return nil
	}
	links, e := loadDataLinks(ctx, tx, `AND l.state='approved' AND l.expires_at>now() AND l.catalog_digest=$2 ORDER BY l.id DESC LIMIT $3`, ws, g.digest, dataGraphLinkLimit+1)
	if e != nil || len(links) == 0 {
		return e
	}
	if len(links) > dataGraphLinkLimit {
		g.Truncated = true
		links = links[:dataGraphLinkLimit]
	}
	ids := make([]int64, len(links))
	for i, l := range links {
		ids[i] = l.ActivityID
	}
	scopes, e := loadDataScopes(ctx, tx, ws, ids)
	if e != nil {
		return e
	}
	x := newLinkContext(g.key, cfg, g.digest, g.GeneratedAt)
	budget := dataGraphPathLimit
	for _, l := range links {
		s := scopes[l.ActivityID]
		x.resolve(s, &l, &budget)
		if l.Status != "approved" {
			continue
		}
		app := g.catalog[riskAsset{"application", s.application}]
		doc := g.catalog[riskAsset{"document", x.documents[l.DocumentRef].ID}]
		asset := AIRiskGraphNode{ID: x.assetRef(s.asset), Kind: "data_asset", Status: "active", Sensitive: s.sensitive(), PolicyRef: x.key.ref("asset-classification", strconv.FormatInt(s.asset, 10)+"/"+strconv.FormatInt(s.classification, 10))}
		if len(g.Edges)+2 > riskGraphEdgeLimit {
			g.Truncated = true
			break
		}
		g.link(asset, doc, "reviewed", "asset_document", AgentBehaviorStep{})
		g.link(asset, app, "reviewed", "asset_application", AgentBehaviorStep{})
		if !g.nodes[asset.ID] || !g.nodes[doc.ID] || !g.nodes[app.ID] {
			g.Truncated = true
			continue
		}
		scope := DataGraphScope{Ref: x.key.ref("data-link", strconv.FormatInt(l.ID, 10)), Asset: asset.ID, Application: app.ID, Document: doc.ID, CategoryGap: l.CategoryGap, Truncated: l.Truncated}
		for _, path := range l.Paths {
			if !g.nodes[path.Principal] || !g.nodes[path.Target] {
				scope.Truncated = true
				continue
			}
			scope.Paths = append(scope.Paths, path)
		}
		g.Truncated = g.Truncated || scope.Truncated
		g.DataScopes = append(g.DataScopes, scope)
	}
	return nil
}
