package main

import (
	"errors"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

// The owner can post this minimal object directly. Omitting scheduling
// fields uses the server defaults and leaves cadence under owner control.
type registration struct {
	Source   string   `json:"source"`
	Provider string   `json:"provider"`
	System   string   `json:"system"`
	Database string   `json:"database"`
	Service  string   `json:"service,omitempty"`
	Scopes   []string `json:"scopes"`
}

func (a *localDiscovery) localConfig() (collector.DiscoveryConfig, error) {
	c := collector.DiscoveryConfig{Provider: a.provider, System: a.system, Database: a.database, Service: a.service, Scopes: a.scopes}
	if c.Provider == "" || c.Database == "" {
		return c, errors.New("请设置 SCARLET_DISCOVERY_PROVIDER 和 SCARLET_DISCOVERY_DATABASE")
	}
	if c.Provider == "openmetadata" {
		c.System = collector.OpenMetadataSystem(c.System)
		if c.System == "" || c.Service == "" {
			return c, errors.New("OpenMetadata 需要 SCARLET_DISCOVERY_SERVICE 和 SCARLET_DISCOVERY_SYSTEM")
		}
	} else {
		if c.System == "" {
			c.System = c.Provider
		}
		if c.System != c.Provider && !(c.Provider == "mysql" && c.System == "tidb") || c.Service != "" {
			return c, errors.New("请核对客户侧提供方、系统类型和服务配置")
		}
	}
	if (c.Provider == "mysql" || c.Provider == "mariadb") && c.System != "tidb" && len(c.Scopes) == 0 {
		c.Scopes = []string{c.Database}
	}
	if len(c.Scopes) == 0 {
		return c, errors.New("请配置 SCARLET_DISCOVERY_ALLOWED_SCOPES，以明确本地授权范围")
	}
	return c, nil
}

func (a *localDiscovery) registration() (registration, error) {
	c, e := a.localConfig()
	if e != nil {
		return registration{}, e
	}
	r, e := collector.PrivateDiscoveryConfig(c, a.key)
	if e != nil {
		return registration{}, e
	}
	return registration{Source: c.Provider + "-" + r.Database, Provider: r.Provider, System: r.System, Database: r.Database, Service: r.Service, Scopes: r.Scopes}, nil
}

func (a *localDiscovery) bind(task collector.DiscoveryConfig) (collector.DiscoveryConfig, bool) {
	if collector.PrivateDiscoveryRequested(task) {
		c, e := a.localConfig()
		if e != nil {
			return collector.DiscoveryConfig{}, false
		}
		return collector.ResolvePrivateDiscovery(c, task, a.key)
	}
	return task, !a.privateOnly && a.permits(task) && collector.ValidDatabaseScopes(task)
}
