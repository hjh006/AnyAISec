package store

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/jackc/pgx/v5"
)

type catalogRuleVersion struct {
	key     string
	version int
}

// A result may refer to a published rule or a retired version that really
// existed in the workspace. Never infer a rule identity from legacy JSON.
type catalogRules map[catalogRuleVersion]collector.DiscoveryRule

func loadCatalogRules(ctx context.Context, db pgx.Tx, ws int64) (catalogRules, error) {
	rules := catalogRules{}
	for _, r := range collector.BuiltinDiscoveryRules() {
		rules[catalogRuleVersion{r.Key, r.Version}] = r
	}
	rows, err := db.Query(ctx, `SELECT rule_key,version,kind,target,category FROM plume.discovery_rule_versions WHERE workspace_id=$1 AND status IN ('published','retired')`, ws)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r collector.DiscoveryRule
		if err = rows.Scan(&r.Key, &r.Version, &r.Kind, &r.Target, &r.Category); err != nil {
			return nil, err
		}
		if collector.ValidDiscoveryRuleRef(r) && !strings.HasPrefix(r.Key, "builtin.") {
			rules[catalogRuleVersion{r.Key, r.Version}] = r
		}
	}
	return rules, rows.Err()
}

func catalogBusinessValue(key, value string) bool {
	return catalogBusinessKeys[key] && key != "description" && key != "sharingRecipients" && (key == "region" && regionCodePattern.MatchString(value) || collector.ValidCatalogAlias("ref", value))
}

func catalogRawObject(raw []byte) map[string]json.RawMessage {
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &obj)
	return obj
}

func catalogBusinessFields(obj map[string]json.RawMessage) map[string]any {
	out := map[string]any{}
	for key := range catalogBusinessKeys {
		var v string
		if json.Unmarshal(obj[key], &v) == nil && catalogBusinessValue(key, v) {
			out[key] = v
		}
	}
	return out
}

func catalogConflicts(raw []byte) map[string]any {
	out := map[string]any{}
	for key, field := range catalogRawObject(raw) {
		var v struct {
			Incoming  string `json:"incoming"`
			Confirmed string `json:"confirmed"`
			Source    string `json:"source"`
		}
		if json.Unmarshal(field, &v) == nil && catalogBusinessValue(key, v.Incoming) && catalogBusinessValue(key, v.Confirmed) && collector.ValidCatalogAlias("source", v.Source) {
			out[key] = v
		}
	}
	return out
}

func (rules catalogRules) hits(hits []collector.DiscoveryHit) []collector.DiscoveryHit {
	out := []collector.DiscoveryHit{}
	for _, h := range hits {
		r, ok := rules[catalogRuleVersion{h.RuleKey, h.RuleVersion}]
		if ok && collector.ValidHitBasis(h) && h.Category == r.Category && h.MatchCount > 0 && h.ScannedCount >= 0 && h.ScannedCount <= 200 && h.MatchCount <= max(1, h.ScannedCount) && slices.Contains([]string{"metadata", "source_aggregate", "bounded_customer_sample", "bounded_local_file"}, h.Method) {
			out = append(out, h)
		}
	}
	return out
}

var fileResultField = regexp.MustCompile(`^(text|column_[0-9]+|field_[0-9]+)$`)

func (rules catalogRules) file(f collector.FileEvidence) map[string]any {
	if !securityHex(f.Ref, 64) || !slices.Contains([]string{"txt", "csv", "json", "jsonl", "docx", "pptx", "xlsx", "pdf", "png", "jpg", "jpeg"}, f.MediaType) || f.SizeBytes < 0 {
		return nil
	}
	out := map[string]any{"ref": f.Ref, "name": "file-" + f.Ref[:12] + "." + f.MediaType, "mediaType": f.MediaType, "sizeBytes": f.SizeBytes, "modifiedAt": f.ModifiedAt}
	if f.Coverage.BytesScanned >= 0 && f.Coverage.BytesScanned <= collector.MaxFileBytes && f.Coverage.UnitsScanned >= 0 && f.Coverage.UnitsScanned <= collector.MaxFileUnits {
		coverage := map[string]any{"status": resultEnum(f.Coverage.Status, "complete", "partial", "unknown"), "bytesScanned": f.Coverage.BytesScanned, "unitsScanned": f.Coverage.UnitsScanned}
		if len(f.Coverage.Warnings) > 0 {
			coverage["warnings"] = collector.ProjectFileWarnings(f.Coverage.Warnings)
		}
		out["coverage"] = coverage
	}
	fields := []collector.DiscoveryField{}
	for _, f := range f.Fields {
		if fileResultField.MatchString(f.Name) && len(f.Name) <= 32 && f.Type == "text" {
			fields = append(fields, collector.DiscoveryField{Name: f.Name, Type: "text", Hits: rules.hits(f.Hits)})
		}
	}
	out["fields"] = fields
	return out
}

// The same projection is used before serving a revision and before copying
// it. Unknown keys and malformed optional sections do not mask valid peers.
func (rules catalogRules) observed(raw []byte) map[string]any {
	obj := catalogRawObject(raw)
	out := catalogBusinessFields(obj)
	for key, allowed := range map[string][]string{
		"discoveryProvider": {"postgresql", "mysql", "mariadb", "mongodb", "openmetadata", "local_files"},
		"permissionsStatus": {"unknown", "observed", "current_account_visible_grants"},
		"type":              {"observed"}, "sensitivityCandidate": {"email", "phone", "national_id", "financial_account", "credential", "personal_name", "address", "ip_address", "personal_information", "business"},
	} {
		var v string
		if json.Unmarshal(obj[key], &v) == nil && slices.Contains(allowed, v) {
			out[key] = v
		}
	}
	var ref string
	if json.Unmarshal(obj["catalogRef"], &ref) == nil && collector.ValidCatalogAlias("table", ref) {
		out["catalogRef"] = ref
	}
	var nullable *bool
	if json.Unmarshal(obj["nullable"], &nullable) == nil && nullable != nil {
		out["nullable"] = *nullable
	}
	for _, key := range []string{"scannedRows", "permissionCount", "classificationRevision"} {
		var n *int64
		if json.Unmarshal(obj[key], &n) == nil && n != nil && *n >= 0 {
			out[key] = *n
		}
	}
	var coverage *collector.DiscoveryCoverage
	if json.Unmarshal(obj["coverage"], &coverage) == nil && coverage != nil {
		out["coverage"] = collector.ProjectDiscoveryCoverage(*coverage)
	}
	var warnings []string
	if json.Unmarshal(obj["warnings"], &warnings) == nil {
		out["warnings"] = collector.ProjectTableWarnings(warnings)
	}
	var hits []collector.DiscoveryHit
	if json.Unmarshal(obj["ruleHits"], &hits) == nil {
		out["ruleHits"] = rules.hits(hits)
	}
	var refs []struct {
		Key     string
		Version int
	}
	if json.Unmarshal(obj["appliedRules"], &refs) == nil {
		projected := []map[string]any{}
		for _, r := range refs {
			if a, ok := rules[catalogRuleVersion{r.Key, r.Version}]; ok {
				projected = append(projected, map[string]any{"key": a.Key, "version": a.Version, "category": a.Category, "kind": a.Kind, "target": a.Target})
			}
		}
		out["appliedRules"] = projected
	}
	var file *collector.FileEvidence
	if json.Unmarshal(obj["fileEvidence"], &file) == nil && file != nil {
		if safe := rules.file(*file); safe != nil {
			out["fileEvidence"] = safe
		}
	}
	var evaluation *classificationstandards.Evaluation
	if json.Unmarshal(obj["classification"], &evaluation) == nil && evaluation != nil {
		out["classification"] = catalogEvaluation(*evaluation)
	}
	return out
}

func catalogEvaluation(e classificationstandards.Evaluation) classificationstandards.Evaluation {
	out := resultClassification(&AutomaticClassification{Evaluation: e}).Evaluation
	out.Version = resultEnum(e.Version, "catalog-bounded-rules-v1", "catalog-bounded-rules-v2")
	projectFacts := func(facts []classificationstandards.Fact) []classificationstandards.Fact {
		safe := []classificationstandards.Fact{}
		for _, f := range facts {
			f.Kind = resultEnum(f.Kind, "column_count", "constraint_count", "estimated_row_count", "row_security", "metadata_candidate", "content_scope", "sampled_row_count", "format_match")
			f.Source = resultEnum(f.Source, "catalog", "column_name", "column_comment", "source_aggregate", "customer_collector_aggregate")
			if !collector.IsRecognitionCategory(f.Category) {
				f.Category = resultEnum(f.Category, "credential", "address", "business")
			}
			if f.Kind == "" || f.Source == "" {
				continue
			}
			if !collector.ValidCatalogAlias("field", f.Column) {
				f.Column = ""
			}
			if f.Count != nil && *f.Count < 0 {
				f.Count = nil
			}
			f.Note = ""
			safe = append(safe, f)
		}
		return safe
	}
	out.Facts = projectFacts(e.Facts)
	factsByRule := map[string][]classificationstandards.Fact{}
	for _, r := range e.Rules {
		factsByRule[r.Rule.ID] = r.Facts
	}
	for i := range out.Rules {
		out.Rules[i].Facts = projectFacts(factsByRule[out.Rules[i].Rule.ID])
	}
	for _, level := range out.Standard.Levels {
		if level.Code == e.LevelCode {
			out.LevelCode = level.Code
			out.StatutoryCategory = level.StatutoryCategory
			break
		}
	}
	return out
}

type catalogMetadataSnapshot struct {
	Observed  map[string]any `json:"observed"`
	Confirmed map[string]any `json:"confirmed"`
	Conflicts map[string]any `json:"conflicts"`
}

func (rules catalogRules) snapshot(observed, confirmed, conflicts []byte) catalogMetadataSnapshot {
	return catalogMetadataSnapshot{rules.observed(observed), catalogBusinessFields(catalogRawObject(confirmed)), catalogConflicts(conflicts)}
}

func catalogHistoryOrigin(v string) string {
	if v == "manual" || v == "discovery" {
		return v
	}
	if source, ok := strings.CutPrefix(v, "cmdb:"); ok && collector.ValidCatalogAlias("source", source) {
		return v
	}
	return "historical"
}
