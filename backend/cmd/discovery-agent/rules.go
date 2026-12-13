package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

// Read again at the start of each task so an atomic secret-volume rotation
// takes effect at the next attempt. Never copy a file into the agent state.
func localRules(refs []collector.DiscoveryRule) ([]collector.DiscoveryRule, error) {
	raw, path := os.Getenv("SCARLET_DISCOVERY_RULES"), os.Getenv("SCARLET_DISCOVERY_RULES_FILE")
	if path != "" {
		bad := errors.New("请单独指定 SCARLET_DISCOVERY_RULES_FILE 的绝对路径，并核对只读配置文件")
		if raw != "" || !filepath.IsAbs(path) {
			return nil, bad
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() < 2 || info.Size() > collector.MaxLocalRuleBytes {
			return nil, bad
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, bad
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
			return nil, bad
		}
		b, err := io.ReadAll(io.LimitReader(f, collector.MaxLocalRuleBytes+1))
		if err != nil || len(b) < 2 || len(b) > collector.MaxLocalRuleBytes {
			return nil, bad
		}
		raw = string(b)
	}
	return collector.ResolveLocalDiscoveryRules(refs, raw)
}
