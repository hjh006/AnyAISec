package collector

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// A private registration contains no database, service, schema, collection
// or directory names. Separate contexts prevent a scope from another source
// (or another adapter semantics) from becoming a valid authorization.
func bindingRef(key []byte, kind string, c DiscoveryConfig, value string) string {
	s := CatalogAlias(key, kind, c.Provider, c.System, c.Service, c.Database, value)
	// Keep random digits from resembling administrative phone/ID labels.
	i := len(s) - 32
	return s[:i+8] + "-" + s[i+8:i+16] + "-" + s[i+16:i+24] + "-" + s[i+24:]
}

const refShape = "([a-f0-9]{8}-){3}[a-f0-9]{8}$"

var privateDatabase = regexp.MustCompile("^dbref-" + refShape)
var privateScope = regexp.MustCompile("^scoperef-" + refShape)
var privateService = regexp.MustCompile("^svcref-" + refShape)

// Reject mixed clear and private references at registration time. A private
// registration always specifies a finite set of scopes.
func ValidRegisteredScopes(c DiscoveryConfig) bool {
	if !PrivateDiscoveryRequested(c) {
		if strings.HasPrefix(c.Database, "dbref-") || strings.HasPrefix(c.Service, "svcref-") {
			return false
		}
		for _, v := range c.Scopes {
			if strings.HasPrefix(v, "scoperef-") {
				return false
			}
		}
		return ValidDatabaseScopes(c)
	}
	if len(c.Scopes) == 0 || (c.Provider == "openmetadata" && !privateService.MatchString(c.Service)) || c.Provider != "openmetadata" && c.Service != "" {
		return false
	}
	if (c.Provider == "mysql" || c.Provider == "mariadb") && c.System != "tidb" && len(c.Scopes) != 1 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range c.Scopes {
		if !privateScope.MatchString(v) || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

func PrivateDiscoveryConfig(c DiscoveryConfig, key []byte) (DiscoveryConfig, error) {
	var out DiscoveryConfig
	if !ValidDatabaseScopes(c) {
		return out, errors.New("MySQL 和 MariaDB 的授权范围应为所选数据库，按表授权仅支持 TiDB")
	}
	if len(key) != 32 || validDiscoveryConfig(c) != nil || len(c.Scopes) == 0 {
		return out, errors.New("请指定客户侧数据库名或文件来源代号及 1 至 100 项明确授权的范围")
	}
	if c.Provider == "openmetadata" && !validText(c.Service, 256) {
		return out, errors.New("请设置客户侧 OpenMetadata 服务名")
	}
	if c.Provider == "local_files" && !ValidFileScopes(c.Scopes) {
		return out, errors.New("请配置授权根目录下的相对路径")
	}
	out.Provider, out.System = c.Provider, c.System
	out.Database = bindingRef(key, "dbref", c, "")
	if c.Service != "" {
		out.Service = bindingRef(key, "svcref", c, "")
	}
	seen := map[string]bool{}
	for _, v := range c.Scopes {
		if seen[v] {
			return DiscoveryConfig{}, errors.New("客户侧授权范围存在重复项")
		}
		seen[v] = true
		out.Scopes = append(out.Scopes, bindingRef(key, "scoperef", c, v))
	}
	return out, nil
}

func PrivateDiscoveryRequested(c DiscoveryConfig) bool {
	return privateDatabase.MatchString(c.Database)
}

// Resolve only the subset selected in the platform task, in the same order
// as the task. An omitted scope cannot widen access to a whole source.
func ResolvePrivateDiscovery(local, task DiscoveryConfig, key []byte) (DiscoveryConfig, bool) {
	refs, err := PrivateDiscoveryConfig(local, key)
	if err != nil || task.Provider != refs.Provider || task.System != refs.System || task.Database != refs.Database ||
		task.Service != refs.Service || len(task.Scopes) == 0 || len(task.Scopes) > len(refs.Scopes) {
		return DiscoveryConfig{}, false
	}
	out := local
	out.Rules = task.Rules
	out.Scopes = make([]string, 0, len(task.Scopes))
	for _, ref := range task.Scopes {
		i := slices.Index(refs.Scopes, ref)
		if i < 0 || slices.Contains(out.Scopes, local.Scopes[i]) {
			return DiscoveryConfig{}, false
		}
		out.Scopes = append(out.Scopes, local.Scopes[i])
	}
	return out, true
}

// Use customer-local names for validation and keyed table/field identifiers,
// then replace even the registered identifiers before any serialization.
func ProjectPrivateDiscovery(local, task DiscoveryConfig, raw DiscoveryResult, key []byte) (DiscoveryResult, error) {
	invalid := errors.New("本地授权范围与登记引用不一致")
	if resolved, ok := ResolvePrivateDiscovery(local, task, key); !ok || !slices.Equal(resolved.Scopes, local.Scopes) {
		return DiscoveryResult{}, invalid
	}
	dst, e := ProjectDiscovery(local, raw, key)
	if e != nil {
		return DiscoveryResult{}, e
	}
	for i := range dst.Files {
		f := &dst.Files[i]
		idx := slices.Index(local.Scopes, f.Scope)
		if idx < 0 {
			return DiscoveryResult{}, invalid
		}
		f.Scope = task.Scopes[idx]
	}
	for i := range dst.Tables {
		t := &dst.Tables[i]
		t.Database = task.Database
		if tableNameIsScope(local) {
			idx := slices.Index(local.Scopes, t.Name)
			if idx < 0 {
				return DiscoveryResult{}, invalid
			}
			t.Name = task.Scopes[idx]
			if t.Schema != "" {
				if t.Schema != local.Database {
					return DiscoveryResult{}, invalid
				}
				t.Schema = task.Database
			}
		} else {
			idx := slices.Index(local.Scopes, t.Schema)
			if idx < 0 {
				return DiscoveryResult{}, invalid
			}
			t.Schema = task.Scopes[idx]
		}
	}
	if e = ValidateProjectedDiscovery(task, dst); e != nil {
		return DiscoveryResult{}, invalid
	}
	return dst, nil
}
