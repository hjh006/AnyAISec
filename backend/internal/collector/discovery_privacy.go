package collector

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"strings"
)

// Use a secret known only to this customer's collector. It is separate from
// API authentication so token rotation does not create a new catalog.
func CatalogReferenceKey(secret string) ([]byte, error) {
	if len(secret) != 64 {
		return nil, errors.New("请设置客户侧专用 SCARLET_CATALOG_KEY_HEX（32 字节十六进制密钥）")
	}
	key, err := hex.DecodeString(secret)
	if err != nil {
		return nil, errors.New("目录引用密钥格式无效")
	}
	return key, nil
}

func CatalogAlias(key []byte, kind string, values ...string) string {
	mac := hmac.New(sha256.New, key)
	io.WriteString(mac, kind)
	for _, v := range values {
		mac.Write([]byte{0})
		io.WriteString(mac, v)
	}
	return catalogPrefix(kind) + hex.EncodeToString(mac.Sum(nil)[:16])
}

func catalogPrefix(kind string) string {
	// Database identifiers also travel through the catalog/trace join.
	switch kind {
	case "schema", "table", "field":
		return kind + "_"
	default:
		return kind + "-"
	}
}

func ValidCatalogAlias(kind, value string) bool {
	v, ok := strings.CutPrefix(value, catalogPrefix(kind))
	if !ok || len(v) != 32 || strings.ToLower(v) != v {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}

var discoveryCategories = []string{"", "email", "phone", "national_id", "financial_account", "credential", "personal_name", "address", "ip_address", "personal_information", "business"}

var resultWarningCodes = []string{"aggregate_unavailable", "aggregate_timeout", "sample_incomplete", "content_budget_exceeded", "custom_content_sample_unavailable", "custom_content_unavailable", "columns_without_select", "source_relation_changed", "sample_permission_or_query_unavailable", "source_permissions_unknown", "permissions_unknown", "sample_inferred_schema", "sample_limit_200_fields_16", "source_acl_unknown", "content_not_collected", "lineage_unknown", "grants_only_current_account", "source_reported_limits"}

// ProjectTableWarnings preserves known limitation codes from a stored or local result.
func ProjectTableWarnings(warnings []string) []string {
	out := []string{}
	for _, v := range warnings {
		if !slices.Contains(resultWarningCodes, v) {
			v = "source_reported_limits"
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// Historical runs may have free-form descriptions. Preserve recognized
// coverage and limitations from both current and earlier collector versions.
func ProjectDiscoveryCoverage(c DiscoveryCoverage) DiscoveryCoverage {
	code := func(value string, allowed ...string) string {
		if value == "" || slices.Contains(allowed, value) {
			return value
		}
		return "unknown"
	}
	c.Metadata = code(c.Metadata, "projected", "file_metadata", "observed", "declared_validator_and_sample_inference", "openmetadata_declared_columns_comments_tags_constraints")
	c.Content = code(c.Content, "bounded_sample", "not_collected", "bounded_local_file_content", "source_aggregate_builtin_only", "source_aggregate_and_bounded_customer_custom_rules")
	c.Permissions = code(c.Permissions, "unknown", "observed", "current_account_visible_grants")
	c.Lineage = code(c.Lineage, "unknown", "per_table_api")
	if c.RowLimit < 0 || c.RowLimit > 200 {
		c.RowLimit = 0
	}
	if c.TableLimit < 0 || c.TableLimit > 100 {
		c.TableLimit = 0
	}
	warnings := []string{}
	for _, w := range c.Warnings {
		switch w {
		case "sample_is_not_full_database", "no_raw_values_uploaded", "source_reported_limits",
			"postgres_custom_rules_metadata_only_use_existing_postgres_content_aggregates", "custom_content_unavailable",
			"source_database_acl_unknown_openmetadata_ownership_is_not_acl", "metadata_tags_are_candidates_not_confirmed_classification",
			"mysql_grants_only_current_account_not_effective_all_principals", "tidb_read_only_requires_source_permissions",
			"mongo_schema_inferred_from_200_documents_not_exhaustive", "mongo_acl_and_lineage_unknown":
		default:
			if !slices.Contains(fileCoverageWarnings, w) {
				w = "source_reported_limits"
			}
		}
		if !slices.Contains(warnings, w) {
			warnings = append(warnings, w)
		}
	}
	c.Warnings = warnings
	return c
}

func tableNameIsScope(c DiscoveryConfig) bool {
	return c.Provider == "mongodb" || c.Provider == "mysql" && c.System == "tidb"
}

// ProjectDiscovery runs after the local detector and before serialization.
// Registered database/scope names came from the task. Other identifiers are
// opaque within the source, and ACL, lineage, samples and comments stay local.
func ProjectDiscovery(c DiscoveryConfig, src DiscoveryResult, key []byte) (DiscoveryResult, error) {
	if len(key) != 32 {
		return DiscoveryResult{}, errors.New("目录引用密钥无效")
	}
	if c.Provider != "local_files" {
		if err := ValidateDiscoveryResult(c, src); err != nil {
			return DiscoveryResult{}, err
		}
	}
	dst := DiscoveryResult{Tables: []DiscoveryTable{}, Coverage: DiscoveryCoverage{Metadata: "projected", Content: "bounded_sample", Permissions: "unknown", Lineage: "unknown", RowLimit: 200, TableLimit: 100, Warnings: []string{"sample_is_not_full_database", "no_raw_values_uploaded"}}}
	if c.Provider == "openmetadata" {
		dst.Coverage.Content = "not_collected"
	}
	if c.Provider == "local_files" {
		dst.Coverage = src.Coverage
		for _, f := range src.Files {
			f.ContentDigest = ""
			f.Fingerprints = nil
			f.Locations = []FileLocation{}
			dst.Files = append(dst.Files, f)
		}
	} else {
		for _, t := range src.Tables {
			schema := t.Schema
			if schema != "" && schema != c.Database && !slices.Contains(c.Scopes, schema) {
				schema = CatalogAlias(key, "schema", c.Provider, c.Database, schema)
			}
			tableRef := CatalogAlias(key, "table", c.Provider, c.Database, t.Schema, t.Name)
			name := tableRef
			if tableNameIsScope(c) && slices.Contains(c.Scopes, t.Name) {
				name = t.Name
			}
			out := blankDiscoveryTable(c.Database, schema, name)
			out.CatalogRef = tableRef
			rules := c.Rules
			if len(rules) == 0 {
				rules = BuiltinDiscoveryRules()
			}
			out.Context = objectSignals(rules, t.Name, t.Comment)
			if c.Provider != "openmetadata" {
				out.ScannedRows = t.ScannedRows
			}
			if slices.Contains([]string{"observed", "current_account_visible_grants"}, t.PermissionsStatus) {
				out.PermissionsStatus = t.PermissionsStatus
				out.PermissionCount = len(t.Permissions)
				dst.Coverage.Permissions = t.PermissionsStatus
			}

			if len(t.Warnings) > 0 {
				out.Warnings = ProjectTableWarnings(t.Warnings)
			}
			for _, f := range t.Fields {
				if c.Provider == "openmetadata" {
					// A metadata catalog cannot attest to sampled source values.
					f.Sampled = nil
					f.Hits = slices.DeleteFunc(slices.Clone(f.Hits), func(h DiscoveryHit) bool { return h.Method != "metadata" })
				}
				cat := f.Sensitivity
				if !slices.Contains(discoveryCategories, cat) {
					cat = MetadataSensitivity(f.Name, f.Type)
				}
				out.Fields = append(out.Fields, DiscoveryField{Name: CatalogAlias(key, "field", c.Provider, c.Database, t.Schema, t.Name, f.Name), Type: "observed", Nullable: f.Nullable, Sensitivity: cat, Hits: f.Hits, Sampled: f.Sampled})
			}
			dst.Tables = append(dst.Tables, out)
		}
		if len(src.Coverage.Warnings) > 0 {
			dst.Coverage.Warnings = append(dst.Coverage.Warnings, "source_reported_limits")
		}
	}
	if err := ValidateProjectedDiscovery(c, dst); err != nil {
		return DiscoveryResult{}, err
	}
	return dst, nil
}

func ValidateProjectedDiscovery(c DiscoveryConfig, r DiscoveryResult) error {
	bad := errors.New("采集结果包含不允许的元数据")
	if err := ValidateDiscoveryResult(c, r); err != nil {
		return err
	}
	cv := r.Coverage
	if !slices.Contains([]string{"unknown", "observed", "current_account_visible_grants"}, cv.Permissions) || cv.Lineage != "unknown" || cv.RowLimit != 200 || cv.TableLimit != 100 {
		return bad
	}
	if c.Provider == "local_files" {
		if cv.Permissions != "unknown" || cv.Metadata != "file_metadata" || cv.Content != "bounded_local_file_content" {
			return bad
		}
		for _, f := range r.Files {
			if f.ContentDigest != "" || len(f.Fingerprints) != 0 || len(f.Locations) != 0 {
				return bad
			}
		}
		return nil
	}
	if cv.Metadata != "projected" || !slices.Contains([]string{"bounded_sample", "not_collected"}, cv.Content) {
		return bad
	}
	for _, w := range cv.Warnings {
		if !slices.Contains([]string{"sample_is_not_full_database", "no_raw_values_uploaded", "source_reported_limits"}, w) {
			return bad
		}
	}
	rules := c.Rules
	if len(rules) == 0 {
		rules = BuiltinDiscoveryRules()
	}
	allowed := make(map[string]DiscoveryRule, len(rules))
	for _, rule := range rules {
		allowed[rule.Key] = rule
	}
	for _, t := range r.Tables {
		if c.Provider == "openmetadata" && t.ScannedRows != 0 {
			return bad
		}
		if t.Schema != "" && t.Schema != c.Database && !slices.Contains(c.Scopes, t.Schema) && !ValidCatalogAlias("schema", t.Schema) {
			return bad
		}
		if !ValidCatalogAlias("table", t.CatalogRef) || ValidCatalogAlias("table", t.Name) && t.CatalogRef != t.Name {
			return bad
		}
		if !ValidCatalogAlias("table", t.Name) && !(tableNameIsScope(c) && slices.Contains(c.Scopes, t.Name)) {
			return bad
		}
		if t.Comment != "" || !slices.Contains([]string{"unknown", "observed", "current_account_visible_grants"}, t.PermissionsStatus) || t.PermissionCount < 0 || t.PermissionCount > 500 || t.PermissionCount > 0 && t.PermissionsStatus == "unknown" || len(t.Permissions)+len(t.Constraints)+len(t.Lineage) > 0 || !slices.Equal(t.Warnings, ProjectTableWarnings(t.Warnings)) {
			return bad
		}
		seenContext := map[string]bool{}
		for _, h := range t.Context {
			ref, ok := allowed[h.RuleKey]
			if _, valid := MatchBuiltinHit(h); !valid || !ok || ref.Version != h.RuleVersion || ref.Category != h.Category || seenContext[h.RuleKey] || !strings.HasPrefix(h.Basis, "table_") {
				return bad
			}
			seenContext[h.RuleKey] = true
		}
		for _, f := range t.Fields {
			if f.Sampled != nil && (*f.Sampled < 0 || *f.Sampled > t.ScannedRows || c.Provider == "openmetadata") {
				return bad
			}
			seen := make(map[string]bool, len(f.Hits))
			for _, hit := range f.Hits {
				ref, ok := allowed[hit.RuleKey]
				if !ok || ref.Version != hit.RuleVersion || hit.Category != ref.Category || seen[hit.RuleKey] || !ValidHitBasis(hit) ||
					hit.Method == "metadata" && hit.Basis != "" && !slices.Contains([]string{"name", "comment", "name_comment"}, hit.Basis) ||
					hit.Method == "bounded_customer_sample" && f.Sampled != nil && hit.ScannedCount > *f.Sampled {
					return bad
				}
				seen[hit.RuleKey] = true
				if strings.HasPrefix(hit.RuleKey, "builtin.") {
					if _, valid := MatchBuiltinHit(hit); !valid || ref.Target == "content" && (c.Provider == "openmetadata" || hit.MatchCount > t.ScannedRows) {
						return bad
					}
				}
			}
			if !ValidCatalogAlias("field", f.Name) || f.Type != "observed" || f.Comment != "" || !slices.Contains(discoveryCategories, f.Sensitivity) {
				return bad
			}
		}
	}
	return nil
}
