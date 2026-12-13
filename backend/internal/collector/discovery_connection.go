package collector

import (
	"errors"
	"net/url"
	"strings"

	"github.com/go-sql-driver/mysql"
)

// DiscoveryConnection stays in the customer process; none of these credentials
// are serialized into platform configuration or collection results.
type DiscoveryConnection struct {
	DSN                   string `json:"-"`
	Token                 string `json:"-"`
	AllowInsecureLoopback bool   `json:"-"`
	LocalDocker           bool   `json:"-"`
}

// ValidateDiscoveryConnection bounds the explicitly selected Docker fixture
// mode before dialing. Production adapters retain their TLS verification path.
func ValidateDiscoveryConnection(c DiscoveryConfig, connection DiscoveryConnection) error {
	if !connection.LocalDocker {
		return nil
	}
	invalid := errors.New("本地Docker发现仅允许固定样例服务、端口和样例数据库")
	switch c.Provider {
	case "mysql", "mariadb":
		cfg, e := mysql.ParseDSN(connection.DSN)
		if e != nil || cfg.Net != "tcp" || cfg.Addr != c.Provider+":3306" || cfg.DBName != "discovery_sample" || c.Database != "discovery_sample" || cfg.MultiStatements || cfg.AllowAllFiles {
			return invalid
		}
	case "mongodb":
		u, e := url.Parse(connection.DSN)
		if e != nil || u.Scheme != "mongodb" || u.Host != "mongodb:27017" || u.Path != "/discovery_sample" || c.Database != "discovery_sample" || u.Fragment != "" {
			return invalid
		}
	case "postgresql":
		u, e := url.Parse(connection.DSN)
		if e != nil || (u.Scheme != "postgresql" && u.Scheme != "postgres") || u.Host != "sample-db:5432" || strings.TrimPrefix(u.Path, "/") != "scarlet_sample" || c.Database != "scarlet_sample" || u.Query().Get("sslmode") != "disable" {
			return invalid
		}
	case "openmetadata":
		if (connection.DSN != "http://openmetadata:8585" && connection.DSN != "http://openmetadata:8585/api") || c.System != "postgresql" || c.Database != "scarlet_sample" || len(c.Scopes) != 1 || c.Scopes[0] != "inventory" {
			return invalid
		}
	default:
		return invalid
	}
	return nil
}

// CheckConnectionSettings performs no dial. In particular, MongoDB SRV names
// are checked syntactically without asking the driver to resolve the seed list.
func CheckConnectionSettings(c DiscoveryConfig, connection DiscoveryConnection) error {
	if e := ValidateDiscoveryConnection(c, connection); e != nil {
		return e
	}
	invalid := errors.New("请检查客户侧连接地址、授权数据库、凭据和 TLS 设置")
	switch c.Provider {
	case "postgresql":
		cfg, e := parsePostgresConfig(connection.DSN, connection.AllowInsecureLoopback, connection.LocalDocker)
		if e != nil || c.Database != "" && cfg.Database != c.Database {
			return invalid
		}
		if len(c.Scopes) > 0 {
			return ValidatePostgreSQLSchemas(c.Scopes)
		}
	case "openmetadata":
		if connection.Token == "" || len(connection.Token) > 8192 || strings.ContainsAny(connection.Token, "\r\n") {
			return invalid
		}
		if !connection.LocalDocker {
			if _, e := metadataURL(connection.DSN, connection.AllowInsecureLoopback); e != nil {
				return invalid
			}
		}
	case "mongodb":
		if _, _, e := mongoDiscoveryURI(connection.DSN, c.Database); e != nil {
			return invalid
		}
	case "mysql", "mariadb":
		if _, e := mysqlDiscoveryConfig(c, connection.DSN, connection.AllowInsecureLoopback, connection.LocalDocker); e != nil {
			return invalid
		}
	default:
		return invalid
	}
	return nil
}
