package collector

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/jackc/pgx/v5"
)

// DiscoveryRule is evaluated in the customer collector. No sampled values leave it.
type DiscoveryRule struct {
	substring  *regexp.Regexp
	compiled   *regexp.Regexp
	exact      map[string]struct{}
	Key        string   `json:"key"`
	Version    int      `json:"version"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Target     string   `json:"target"`
	Category   string   `json:"category"`
	Expression string   `json:"expression"`
	Dictionary []string `json:"dictionary"`
	Status     string   `json:"status,omitempty"`
}
type DiscoveryHit struct {
	Basis        string `json:"basis,omitempty"`
	RuleKey      string `json:"ruleKey"`
	RuleVersion  int    `json:"ruleVersion"`
	Category     string `json:"category"`
	Method       string `json:"method"`
	MatchCount   int64  `json:"matchCount"`
	ScannedCount int64  `json:"scannedCount"`
}
type DiscoveryField struct {
	Sampled     *int64         `json:"sampled,omitempty"`
	Name        string         `json:"name"`
	Type        string         `json:"type"`
	Comment     string         `json:"comment"`
	Nullable    bool           `json:"nullable"`
	Sensitivity string         `json:"sensitivity,omitempty"`
	Hits        []DiscoveryHit `json:"hits"`
}
type DiscoveryTable struct {
	Context           []DiscoveryHit   `json:"context,omitempty"`
	CatalogRef        string           `json:"catalogRef,omitempty"`
	Database          string           `json:"database"`
	Schema            string           `json:"schema"`
	Name              string           `json:"name"`
	Comment           string           `json:"comment"`
	Fields            []DiscoveryField `json:"fields"`
	PermissionCount   int              `json:"permissionCount,omitempty"`
	PermissionsStatus string           `json:"permissionsStatus"`
	Permissions       []string         `json:"permissions"`
	Constraints       []string         `json:"constraints"`
	Lineage           []string         `json:"lineage"`
	Warnings          []string         `json:"warnings"`
	ScannedRows       int64            `json:"scannedRows"`
}
type DiscoveryCoverage struct {
	Metadata    string   `json:"metadata"`
	Content     string   `json:"content"`
	Permissions string   `json:"permissions"`
	Lineage     string   `json:"lineage"`
	RowLimit    int      `json:"rowLimit"`
	TableLimit  int      `json:"tableLimit"`
	Warnings    []string `json:"warnings"`
}
type DiscoveryResult struct {
	ReusedFiles int               `json:"-"`
	Tables      []DiscoveryTable  `json:"tables"`
	Files       []FileEvidence    `json:"files,omitempty"`
	Coverage    DiscoveryCoverage `json:"coverage"`
}
type DiscoveryConfig struct {
	Provider string          `json:"provider"`
	System   string          `json:"system"`
	Database string          `json:"database"`
	Scopes   []string        `json:"scopes"`
	Service  string          `json:"service"`
	Rules    []DiscoveryRule `json:"rules"`
}

func coreDiscoveryRules() []DiscoveryRule {
	return []DiscoveryRule{
		{Key: "builtin.email", Version: 1, Name: "邮箱格式", Kind: "regexp", Target: "content", Category: "email", Expression: dataformat.EmailPattern},
		{Key: "builtin.phone", Version: 1, Name: "中国大陆手机号格式", Kind: "regexp", Target: "content", Category: "phone", Expression: `^(\+86[- ]?)?1[3-9][0-9]{9}$`},
		{Key: "builtin.national_id", Version: 1, Name: "中国居民身份证格式与校验位", Kind: "regexp", Target: "content", Category: "national_id", Expression: `^[1-9][0-9]{5}(18|19|20)[0-9]{2}(0[1-9]|1[0-2])(0[1-9]|[12][0-9]|3[01])[0-9]{3}[0-9Xx]$`},
		{Key: "builtin.financial_account", Version: 1, Name: "银行卡格式与Luhn校验", Kind: "regexp", Target: "content", Category: "financial_account", Expression: `^[1-9][0-9]{15,18}$`},
		{Key: "builtin.metadata.personal", Version: 1, Name: "个人信息字段名候选", Kind: "keyword", Target: "metadata", Category: "personal_information", Expression: "email,phone,mobile,身份证,手机号,邮箱,姓名"},
	}
}
func ValidateDiscoveryRule(rule DiscoveryRule) error {
	if !validText(rule.Key, 80) || !validText(rule.Name, 160) || !validText(rule.Category, 80) || rule.Version < 1 || len(rule.Expression) > 2048 || len(rule.Dictionary) > 1000 {
		return errors.New("识别规则标识、名称、版本或长度无效")
	}
	if rule.Target != "metadata" && rule.Target != "content" {
		return errors.New("识别范围必须是metadata或content")
	}
	switch rule.Kind {
	case "regexp":
		if _, e := regexp.Compile(rule.Expression); e != nil || rule.Expression == "" {
			return errors.New("请输入有效的RE2正则表达式")
		}
	case "keyword":
		if strings.TrimSpace(rule.Expression) == "" {
			return errors.New("关键词不能为空")
		}
	case "dictionary":
		if len(rule.Dictionary) == 0 {
			return errors.New("词典不能为空")
		}
		for _, v := range rule.Dictionary {
			if !validText(v, 256) {
				return errors.New("词典项无效")
			}
		}
	default:
		return errors.New("规则类型无效")
	}
	return nil
}
func discoveryMatch(rule DiscoveryRule, value string) bool {
	if strings.HasPrefix(rule.Key, "builtin.field.") {
		return fieldPolicyMatches(metadataIndexes(value), rule.Key)
	}
	if code, ok := strings.CutPrefix(rule.Key, "builtin.profile."); ok {
		return matchProfileValue(code, strings.TrimSpace(value))
	}
	if code, ok := strings.CutPrefix(rule.Key, "builtin.format."); ok {
		return matchRecognitionFormat(code, value)
	}
	if rule.Target == "content" {
		switch rule.Key {
		case "builtin.email", "builtin.phone", "builtin.national_id", "builtin.financial_account":
			return dataformat.Matches(strings.TrimPrefix(rule.Key, "builtin."), value)
		}
	}
	switch rule.Kind {
	case "regexp":
		if rule.compiled != nil {
			return rule.compiled.MatchString(value)
		}
		r, e := regexp.Compile(rule.Expression)
		return e == nil && r.MatchString(value)
	case "keyword":
		for _, v := range strings.Split(rule.Expression, ",") {
			if v = strings.TrimSpace(v); v != "" && strings.Contains(strings.ToLower(value), strings.ToLower(v)) {
				return true
			}
		}
	case "dictionary":
		if rule.exact != nil {
			_, ok := rule.exact[value]
			return ok
		}
		for _, v := range rule.Dictionary {
			if value == v {
				return true
			}
		}
	}
	return false
}

func prepareDiscoveryRule(rule DiscoveryRule) DiscoveryRule {
	if rule.Kind == "regexp" {
		rule.compiled, _ = regexp.Compile(rule.Expression)
		if strings.HasPrefix(rule.Key, "builtin.") && rule.Target == "content" {
			rule.substring, _ = regexp.Compile(strings.TrimSuffix(strings.TrimPrefix(rule.Expression, "^"), "$"))
			if rule.substring != nil {
				// Some formats have alternatives with the same prefix (e.g. 8 and 20 digits).
				rule.substring.Longest()
			}
		}
	}
	if rule.Kind == "dictionary" {
		rule.exact = make(map[string]struct{}, len(rule.Dictionary))
		for _, value := range rule.Dictionary {
			rule.exact[value] = struct{}{}
		}
	}
	return rule
}
func discoveryFieldHits(f *DiscoveryField, rules []DiscoveryRule, values []string) {
	if f.Hits == nil {
		f.Hits = []DiscoveryHit{}
	}
	names, comments := metadataIndexes(f.Name), metadataIndexes(f.Comment)
	for _, rule := range rules {
		if rule.Target != "metadata" {
			continue
		}
		basis := ""
		if strings.HasPrefix(rule.Key, "builtin.field.") {
			basis = metadataBasis(fieldPolicyMatches(names, rule.Key), fieldPolicyMatches(comments, rule.Key))
			if basis == "" {
				continue
			}
		} else if !discoveryMatch(rule, f.Name+" "+f.Comment+" "+f.Type) {
			continue
		}
		f.Hits = append(f.Hits, DiscoveryHit{RuleKey: rule.Key, RuleVersion: rule.Version, Category: rule.Category, Method: "metadata", MatchCount: 1, ScannedCount: 1, Basis: basis})
	}
	sampleFieldContent(f, rules, values)
	if f.Sensitivity == "" {
		f.Sensitivity = PostgreSQLMetadataSensitivity(f.Name, f.Type, f.Comment)
	}
}

// MySQL and MariaDB read the selected database. Only the TiDB adapter
// currently binds a table allowlist into the metadata query.
func ValidDatabaseScopes(c DiscoveryConfig) bool {
	if (c.Provider != "mysql" && c.Provider != "mariadb") || c.Provider == "mysql" && c.System == "tidb" {
		return true
	}
	return len(c.Scopes) == 0 || len(c.Scopes) == 1 && c.Scopes[0] == c.Database
}

func validDiscoveryConfig(c DiscoveryConfig) error {
	if !ValidDatabaseScopes(c) {
		return errors.New("MySQL 和 MariaDB 的授权范围应为所选数据库，按表授权仅支持 TiDB")
	}
	if !validText(c.Database, 128) || len(c.Scopes) > 100 {
		return errors.New("请指定数据库与不超过100项范围")
	}
	for _, s := range c.Scopes {
		if !validText(s, 128) {
			return errors.New("采集范围无效")
		}
	}
	for _, r := range c.Rules {
		if e := ValidateDiscoveryRule(r); e != nil {
			return e
		}
	}
	return nil
}
func Discover(ctx context.Context, c DiscoveryConfig, dsn, token string, insecure bool) (DiscoveryResult, error) {
	return DiscoverWithConnection(ctx, c, DiscoveryConnection{DSN: dsn, Token: token, AllowInsecureLoopback: insecure})
}

func DiscoverWithConnection(ctx context.Context, c DiscoveryConfig, connection DiscoveryConnection) (DiscoveryResult, error) {
	if err := ValidateDiscoveryConnection(c, connection); err != nil {
		return DiscoveryResult{}, err
	}
	dsn, token, insecure := connection.DSN, connection.Token, connection.AllowInsecureLoopback
	if e := validDiscoveryConfig(c); e != nil {
		return DiscoveryResult{}, e
	}
	if len(c.Rules) == 0 {
		c.Rules = BuiltinDiscoveryRules()
	}
	for i := range c.Rules {
		c.Rules[i] = prepareDiscoveryRule(c.Rules[i])
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	switch c.Provider {
	case "local_files":
		return DiscoverLocalFiles(ctx, c, dsn, FileScanOptions{})
	case "postgresql":
		return discoverPostgres(ctx, c, dsn, insecure, connection.LocalDocker)
	case "mysql", "mariadb":
		return discoverMySQL(ctx, c, dsn, insecure, connection.LocalDocker)
	case "mongodb":
		return discoverMongo(ctx, c, dsn, insecure, connection.LocalDocker)
	case "openmetadata":
		return discoverOpenMetadata(ctx, c, dsn, token, insecure, connection.LocalDocker)
	}
	return DiscoveryResult{}, errors.New("采集提供方无效")
}
func newDiscoveryResult() DiscoveryResult {
	return DiscoveryResult{Tables: []DiscoveryTable{}, Coverage: DiscoveryCoverage{Metadata: "observed", Content: "bounded_sample", Permissions: "unknown", Lineage: "unknown", RowLimit: 200, TableLimit: 100, Warnings: []string{"sample_is_not_full_database", "no_raw_values_uploaded"}}}
}
func blankDiscoveryTable(db, schema, name string) DiscoveryTable {
	return DiscoveryTable{Database: db, Schema: schema, Name: name, Fields: []DiscoveryField{}, PermissionsStatus: "unknown", Permissions: []string{}, Constraints: []string{}, Lineage: []string{}, Warnings: []string{}}
}
func discoverPostgres(ctx context.Context, c DiscoveryConfig, dsn string, insecure, localDocker bool) (DiscoveryResult, error) {
	u, parseErr := url.Parse(dsn)
	if parseErr != nil || strings.TrimPrefix(u.Path, "/") != c.Database {
		return DiscoveryResult{}, errors.New("PostgreSQL连接数据库与任务范围不一致")
	}
	r := newDiscoveryResult()
	r.Coverage.Content = "source_aggregate_builtin_only"
	r.Coverage.Permissions = "observed"
	enabled := map[string]bool{}
	content := false
	for _, rule := range c.Rules {
		enabled[rule.Key] = true
		content = content || rule.Target == "content"
	}
	err := withPostgreSQLCatalog(ctx, dsn, c.Scopes, insecure, localDocker, func(ctx context.Context, tx pgx.Tx, schemas []string) error {
		tables, ids, err := postgresInspectionSnapshot(ctx, tx, schemas, true)
		if err != nil {
			return err
		}
		for i, t := range tables {
			d := blankDiscoveryTable(c.Database, t.Schema, t.Name)
			d.Comment = t.Comment
			d.PermissionsStatus = "observed"
			for _, g := range t.Grants {
				d.Permissions = append(d.Permissions, g.Grantee+":"+g.Privilege)
			}
			for _, con := range t.Constraints {
				d.Constraints = append(d.Constraints, con.Name+":"+con.Type+":"+strings.Join(con.Columns, ","))
			}
			for _, f := range t.Columns {
				field := DiscoveryField{Name: f.Name, Type: f.Type, Comment: f.Comment, Nullable: f.Nullable, Sensitivity: f.Sensitivity}
				discoveryFieldHits(&field, c.Rules, nil)
				if t.ContentAnalysis != nil {
					d.ScannedRows = t.ContentAnalysis.RowsScanned
					for _, cs := range t.ContentAnalysis.Columns {
						if cs.Column == f.Name {
							for _, hit := range cs.Matches {
								if hit.Count > 0 && enabled["builtin."+hit.Category] {
									field.Hits = append(field.Hits, DiscoveryHit{RuleKey: "builtin." + hit.Category, RuleVersion: 1, Category: hit.Category, Method: "source_aggregate", MatchCount: hit.Count, ScannedCount: cs.NonNullRows})
								}
							}
						}
					}
				}
				d.Fields = append(d.Fields, field)
			}
			d.Warnings = append(d.Warnings, t.Warnings...)
			if t.ContentAnalysis != nil {
				d.Warnings = append(d.Warnings, t.ContentAnalysis.Warnings...)
			}
			if i < postgreSQLContentTableLimit && content {
				var eligible []int
				for index, col := range t.Columns {
					if col.CanSelect && (profileTypeSupported(col) || slices.Contains([]string{"json", "jsonb", "inet", "cidr", "macaddr", "macaddr8", "uuid", "xml"}, col.BaseType)) {
						eligible = append(eligible, index)
					}
				}
				selected := sampleColumns(d.Fields, eligible)
				if len(selected) > 0 {
					if err := samplePostgreSQLTable(ctx, tx, &d, ids[i], selected, c.Rules); err != nil {
						d.Warnings = append(d.Warnings, "custom_content_sample_unavailable")
					} else {
						r.Coverage.Content = "source_aggregate_and_bounded_customer_custom_rules"
					}
				}
			}
			r.Tables = append(r.Tables, d)
		}
		return nil
	})
	if err != nil {
		return DiscoveryResult{}, err
	}
	return r, nil
}

// Only the customer discovery process may materialize these short prefixes.
// The managed service's inspection path receives aggregates exclusively.
func samplePostgreSQLTable(ctx context.Context, tx pgx.Tx, t *DiscoveryTable, oid uint32, selected []int, rules []DiscoveryRule) error {
	n := len(selected)
	cols := make([]string, n)
	values := make([][]string, n)
	for j, index := range selected {
		cols[j] = "pg_catalog.left(" + pgx.Identifier{t.Fields[index].Name}.Sanitize() + "::text,257)"
		values[j] = []string{}
	}
	name := pgx.Identifier{t.Schema, t.Name}.Sanitize()
	var scanned int64
	err := pgx.BeginFunc(ctx, tx, func(sample pgx.Tx) error {
		rows, e := sample.Query(ctx, "SELECT "+strings.Join(cols, ",")+" FROM "+name+" WHERE pg_catalog.to_regclass($1)::oid=$2::oid LIMIT 200", name, oid)
		if e != nil {
			return e
		}
		defer rows.Close()
		data := make([]*string, n)
		dest := make([]any, n)
		for j := range n {
			dest[j] = &data[j]
		}
		for rows.Next() {
			if e = rows.Scan(dest...); e != nil {
				return e
			}
			scanned++
			for j, v := range data {
				if v != nil {
					values[j] = append(values[j], *v)
				}
			}
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	t.ScannedRows = max(t.ScannedRows, scanned)
	for j, index := range selected {
		sampleFieldContent(&t.Fields[index], rules, values[j])
	}
	return nil
}

// ValidateDiscoveryResult guards the agent boundary, including exact scopes and bounded metadata.
func ValidateDiscoveryResult(c DiscoveryConfig, r DiscoveryResult) error {
	if c.Provider == "local_files" {
		return validateFileDiscoveryResult(c, r)
	}
	if len(r.Files) > 0 {
		return errors.New("文件证据必须来自文件来源")
	}
	if len(r.Tables) > 100 || len(r.Coverage.Warnings) > 100 {
		return errors.New("采集范围超过上限")
	}
	seen := map[string]bool{}
	count := 0
	for _, t := range r.Tables {
		key := t.Database + "\x00" + t.Schema + "\x00" + t.Name
		if t.Database != c.Database || !validText(t.Name, 128) || len(t.Schema) > 128 || len(t.Comment) > 2048 || seen[key] || t.ScannedRows < 0 || t.ScannedRows > 200 || len(t.Fields) > 1000 || len(t.Permissions) > 500 || len(t.Lineage) > 100 {
			return errors.New("采集表范围或元数据无效")
		}
		seen[key] = true
		scope := t.Schema
		if c.Provider == "mysql" && c.System == "tidb" && t.Schema != c.Database {
			return errors.New("TiDB采集表必须归属任务数据库")
		}
		if c.Provider == "mongodb" || c.Provider == "mysql" && c.System == "tidb" {
			scope = t.Name
		}
		if len(c.Scopes) > 0 && !slices.Contains(c.Scopes, scope) {
			return errors.New("采集结果超出授权范围")
		}
		seenFields := map[string]bool{}
		for _, f := range t.Fields {
			if seenFields[f.Name] {
				return errors.New("重复的字段路径")
			}
			seenFields[f.Name] = true
			count++
			if !validText(f.Name, 256) || len(f.Type) > 256 || len(f.Comment) > 2048 || !utf8.ValidString(f.Comment) || len(f.Sensitivity) > 160 || len(f.Hits) > 100+len(recognition.rules) {
				return errors.New("字段元数据无效")
			}
			for _, h := range f.Hits {
				if h.MatchCount <= 0 || h.ScannedCount < 0 || h.MatchCount > max(h.ScannedCount, 1) || h.ScannedCount > 200 || !validText(h.Category, 80) || !validText(h.RuleKey, 80) || h.RuleVersion < 1 || (h.Method != "metadata" && h.Method != "bounded_customer_sample" && h.Method != "source_aggregate") {
					return fmt.Errorf("规则统计无效")
				}
			}
		}
	}
	if count > 10000 {
		return errors.New("字段数量超过10000项")
	}
	return nil
}
