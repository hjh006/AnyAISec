package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

// Local ceilings are optional, are never sent to the platform and may only
// narrow the source bound to the customer token. Empty requested scopes mean
// an entire database on some adapters, so cannot satisfy a finite allowlist.
type localDiscovery struct {
	provider, database, service, system   string
	privateOnly                           bool
	scopes                                []string
	key                                   []byte
	insecure, localDocker, full, pdf, ocr bool
	cache                                 collector.FileScanCache
	upstream                              upstreamStatus
}

func (a *localDiscovery) configure() error {
	a.provider = os.Getenv("SCARLET_DISCOVERY_PROVIDER")
	if err := a.upstream.configure(a.provider); err != nil {
		return err
	}
	a.database = os.Getenv("SCARLET_DISCOVERY_DATABASE")
	a.service = os.Getenv("SCARLET_DISCOVERY_SERVICE")
	a.system = os.Getenv("SCARLET_DISCOVERY_SYSTEM")
	switch os.Getenv("SCARLET_DISCOVERY_BINDING") {
	case "", "auto":
		a.privateOnly = false
	case "private":
		a.privateOnly = true
	default:
		return errors.New("SCARLET_DISCOVERY_BINDING 可选 auto 或 private")
	}
	a.scopes = nil
	if a.provider != "" && !slices.Contains([]string{"postgresql", "mysql", "mariadb", "mongodb", "openmetadata", "local_files"}, a.provider) {
		return errors.New("SCARLET_DISCOVERY_PROVIDER 不在支持列表内")
	}
	if raw, ok := os.LookupEnv("SCARLET_DISCOVERY_ALLOWED_SCOPES"); ok {
		invalid := errors.New("SCARLET_DISCOVERY_ALLOWED_SCOPES 需为 1 至 100 项明确授权的 JSON 字符串数组")
		if len(raw) > 65536 || json.Unmarshal([]byte(raw), &a.scopes) != nil || len(a.scopes) == 0 || len(a.scopes) > 100 {
			return invalid
		}
		for _, s := range a.scopes {
			if strings.TrimSpace(s) == "" || len(s) > 512 {
				return invalid
			}
		}
		if a.provider == "local_files" && !collector.ValidFileScopes(a.scopes) {
			return invalid
		}
	}
	if a.provider != "" && a.provider != "openmetadata" && a.service != "" {
		return errors.New("仅 OpenMetadata 接受 SCARLET_DISCOVERY_SERVICE")
	}
	if a.privateOnly {
		_, e := a.registration()
		return e
	}
	if a.system != "" && a.provider == "openmetadata" {
		a.system = collector.OpenMetadataSystem(a.system)
		if a.system == "" {
			return errors.New("SCARLET_DISCOVERY_SYSTEM 无效")
		}
	}
	return nil
}

func (a *localDiscovery) permits(c collector.DiscoveryConfig) bool {
	if a.system != "" && c.System != a.system || a.provider != "" && c.Provider != a.provider || a.database != "" && c.Database != a.database || a.service != "" && c.Service != a.service {
		return false
	}
	if len(a.scopes) == 0 {
		return true
	}
	if len(c.Scopes) == 0 {
		// A database already defines the entire MySQL/MariaDB scope.
		// On TiDB the same omission would widen a table allowlist.
		return (c.Provider == "mysql" || c.Provider == "mariadb") && c.System != "tidb" && len(a.scopes) == 1 && a.scopes[0] == c.Database
	}
	for _, s := range c.Scopes {
		if !slices.Contains(a.scopes, s) {
			return false
		}
	}
	return true
}

func (a *localDiscovery) connection(provider string) collector.DiscoveryConnection {
	conn := collector.DiscoveryConnection{DSN: os.Getenv("SCARLET_DISCOVERY_DSN"), AllowInsecureLoopback: a.insecure, LocalDocker: a.localDocker}
	if provider == "openmetadata" {
		conn.DSN, conn.Token = os.Getenv("SCARLET_OPENMETADATA_URL"), os.Getenv("SCARLET_OPENMETADATA_TOKEN")
	}
	return conn
}

func (a *localDiscovery) checkLocal() error {
	if !a.upstream.current(time.Now()) {
		return errors.New("上游元数据抽取状态缺失、失败或超时，请检查最近一次抽取与时间同步")
	}
	if a.provider != "" && a.provider != "local_files" {
		c, e := a.localConfig()
		if e != nil {
			return e
		}
		if _, e = collector.PrivateDiscoveryConfig(c, a.key); e != nil {
			return e
		}
		return collector.CheckConnectionSettings(c, a.connection(a.provider))
	}
	root := os.Getenv("SCARLET_FILE_ROOT")
	if a.provider == "" && (root == "" || os.Getenv("SCARLET_DISCOVERY_DSN") != "" || os.Getenv("SCARLET_OPENMETADATA_URL") != "") {
		return errors.New("离线核对数据库配置时请指定 SCARLET_DISCOVERY_PROVIDER 和本地授权范围")
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("请将 SCARLET_FILE_ROOT 设为客户侧已授权的本地目录")
	}
	if a.pdf {
		if _, err := exec.LookPath("pdftotext"); err != nil {
			return errors.New("已启用 PDF 识别，请在客户节点安装 pdftotext")
		}
	}
	if a.ocr {
		if _, err := exec.LookPath("tesseract"); err != nil {
			return errors.New("已启用图片识别，请在客户节点安装 tesseract")
		}
	}
	return nil
}

func (a *localDiscovery) collect(ctx context.Context, claim *store.DiscoveryClaim) (store.DiscoverySubmission, int) {
	input := store.DiscoverySubmission{SourceID: claim.SourceID, Revision: claim.Revision, RunRef: claim.RunRef}
	failed := func(code string) (store.DiscoverySubmission, int) {
		input.ObservedAt = time.Now().UTC()
		input.Status, input.ErrorCode = "error", code
		return input, 0
	}
	c, ok := a.bind(claim.Config)
	if !ok {
		return failed("scope_denied")
	}
	rules, e := localRules(c.Rules)
	if e != nil {
		return failed("rules_unavailable")
	}
	c.Rules = rules
	if !a.upstream.current(time.Now()) {
		return failed("upstream_stale")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var raw collector.DiscoveryResult
	if c.Provider == "local_files" {
		root := os.Getenv("SCARLET_FILE_ROOT")
		if root == "" {
			return failed("configuration_required")
		}
		opts := collector.FileScanOptions{DigestKey: a.key, PDF: a.pdf, OCR: a.ocr, OCRLanguages: os.Getenv("SCARLET_FILE_OCR_LANGUAGES"), Revision: claim.Revision, Offset: claim.FileOffset}
		if !a.full && claim.FileScan != "full" && claim.Mode == "collect" {
			opts.Cache = &a.cache
		}
		raw, e = collector.DiscoverLocalFiles(ctx, c, root, opts)
	} else {
		conn := a.connection(c.Provider)
		if conn.DSN == "" || c.Provider == "openmetadata" && conn.Token == "" {
			return failed("configuration_required")
		}
		raw, e = collector.DiscoverWithConnection(ctx, c, conn)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(e, context.DeadlineExceeded) {
		return failed("collection_timeout")
	}
	if errors.Is(e, collector.ErrPostgreSQLSchemaUnavailable) {
		return failed("scope_denied")
	}
	if e != nil {
		return failed("collection_failed")
	}
	if !a.upstream.current(time.Now()) {
		return failed("upstream_stale")
	}
	var projected collector.DiscoveryResult
	if collector.PrivateDiscoveryRequested(claim.Config) {
		projected, e = collector.ProjectPrivateDiscovery(c, claim.Config, raw, a.key)
	} else {
		projected, e = collector.ProjectDiscovery(claim.Config, raw, a.key)
	}
	if e != nil {
		return failed("collection_failed")
	}
	input.ObservedAt = time.Now().UTC()
	input.Status, input.Result = "success", projected
	if encoded, err := json.Marshal(input); err != nil || len(encoded) > 4<<20 {
		input.Result = collector.DiscoveryResult{}
		return failed("result_limit")
	}
	return input, raw.ReusedFiles
}
