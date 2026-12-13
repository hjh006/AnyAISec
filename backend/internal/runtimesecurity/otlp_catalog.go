package runtimesecurity

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

// Each row authorizes the exact customer-side trace scope to refer to one
// registered catalog source revision. The mapping and its secret stay local.
type CatalogTraceScope struct {
	SourceID int64  `json:"sourceId"`
	Revision int64  `json:"revision"`
	Provider string `json:"provider"`
	System   string `json:"system"`
	Source   string `json:"source"`
	Database string `json:"database"`
	Schema   string `json:"schema"`
}

type CatalogTraceMapping struct {
	key    []byte
	scopes []CatalogTraceScope
}

func NewCatalogTraceMapping(raw, key []byte) (*CatalogTraceMapping, error) {
	if len(key) != 32 || len(raw) > 64<<10 {
		return nil, ErrInvalidObservation
	}
	var scopes []CatalogTraceScope
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&scopes) != nil || decoder.Decode(new(any)) != io.EOF || len(scopes) == 0 || len(scopes) > 100 {
		return nil, ErrInvalidObservation
	}
	type identity struct{ system, source, database, schema string }
	seen := map[identity]bool{}
	for _, scope := range scopes {
		id := identity{scope.System, scope.Source, scope.Database, scope.Schema}
		if seen[id] || scope.SourceID <= 0 || scope.Revision <= 0 || !validDatabaseSystem(scope.System) || !slices.Contains([]string{"postgresql", "mysql", "mariadb", "mongodb", "openmetadata"}, scope.Provider) || !collector.ValidSource(scope.Source) || !databaseIdentifier.MatchString(scope.Database) || scope.Schema != "" && !databaseIdentifier.MatchString(scope.Schema) || scope.System == "postgresql" && scope.Schema == "" {
			return nil, ErrInvalidObservation
		}
		seen[id] = true
	}
	return &CatalogTraceMapping{key: slices.Clone(key), scopes: scopes}, nil
}

func (m *CatalogTraceMapping) target(t DatabaseTarget) (DatabaseTarget, bool) {
	if m == nil {
		return DatabaseTarget{}, false
	}
	for _, scope := range m.scopes {
		if scope.System != t.System || scope.Source != t.Source || scope.Database != t.Database || scope.Schema != t.Schema {
			continue
		}
		schema := t.Schema
		if (scope.Provider == "mysql" || scope.Provider == "mariadb") && schema == "" {
			schema = scope.Database
		}
		ref := collector.CatalogAlias(m.key, "table", scope.Provider, scope.Database, schema, t.Table)
		return DatabaseTarget{System: t.System, CatalogSourceID: scope.SourceID, CatalogRevision: scope.Revision, Table: ref, Operation: t.Operation}, true
	}
	return DatabaseTarget{}, false
}

func (t DatabaseTarget) validCatalogTarget() bool {
	return t.CatalogSourceID > 0 && t.CatalogRevision > 0 && t.Source == "" && t.Database == "" && t.Schema == "" && collector.ValidCatalogAlias("table", t.Table)
}
