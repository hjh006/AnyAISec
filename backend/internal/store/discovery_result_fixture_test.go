package store

import (
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func CatalogFixtureRef(kind string, parts ...string) string {
	return collector.CatalogAlias(make([]byte, 32), kind, parts...)
}

func CatalogFixtureResult(t *testing.T, c collector.DiscoveryConfig, in DiscoverySubmission) DiscoverySubmission {
	t.Helper()
	if in.Status == "error" {
		in.Result = collector.DiscoveryResult{}
		return in
	}
	result, err := collector.ProjectDiscovery(c, in.Result, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	in.Result = result
	return in
}

func CatalogFixtureCMDB(t *testing.T, in CMDBImport) CMDBImport {
	t.Helper()
	out, err := ProjectCMDB(in, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return out
}
