package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

type collectSource func(context.Context, *runResult) error

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	provider := flag.String("provider", "", "postgresql、openmetadata、cmdb 或 feishu")
	source := flag.String("source", "", "任务绑定的资产来源别名")
	service := flag.String("service", "", "OpenMetadata 数据库服务名")
	interval := flag.Duration("interval", 15*time.Minute, "每次采集结束后到下一次采集的间隔")
	localDocker := flag.Bool("local-docker", false, "仅限本地 Docker 样例数据库与平台")
	transfer := flag.Int64("transfer-revision", 0, "离线生成指定修订的迁移请求，只输出新凭据摘要")
	registration := flag.Bool("registration", false, "离线生成 CMDB 任务登记引用，无需连接来源或平台")
	ready := flag.Bool("check-ready", false, "只核对采集任务授权和绑定，不连接业务源")
	check := flag.Bool("check-config", false, "仅核对本地配置，不连接来源或平台")
	once := flag.Bool("once", false, "只采集和提交一次")
	allowLoopback := flag.Bool("allow-insecure-loopback", false, "允许本机开发使用明文回环连接")
	var schemas []string
	flag.Func("schema", "要采集的 PostgreSQL schema，可重复指定", func(name string) error {
		schemas = append(schemas, name)
		return nil
	})
	flag.Parse()
	if *ready && (*check || *once || *transfer > 0 || *registration) || *transfer < 0 || *transfer > 0 && (*provider != "postgresql" || *once || *check) || *check && *once {
		return errors.New("请分别执行配置检查、接入检查、PostgreSQL 接入迁移或单次采集")
	}
	if flag.NArg() != 0 || *interval < time.Minute || *interval > 24*time.Hour {
		return errors.New("请使用采集标志，定期间隔为 1 分钟至 24 小时")
	}
	if *registration {
		if *provider != "cmdb" || *transfer != 0 || *localDocker || *check || *once || *service != "" || len(schemas) != 0 {
			return errors.New("请单独使用 -provider cmdb -source 来源代号 -registration")
		}
		key, err := collector.CatalogReferenceKey(os.Getenv("SCARLET_CATALOG_KEY_HEX"))
		if err != nil {
			return err
		}
		job, err := store.CMDBRegistration(*source, key)
		if err != nil {
			return errors.New("请检查 CMDB 来源代号")
		}
		return json.NewEncoder(os.Stdout).Encode(job)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := directHTTPClient(15 * time.Second)
	defer client.CloseIdleConnections()
	pgConfig := collector.DiscoveryConfig{Provider: "postgresql", Scopes: schemas}
	pgConn := collector.DiscoveryConnection{DSN: os.Getenv("SCARLET_PG_DSN"), AllowInsecureLoopback: *allowLoopback, LocalDocker: *localDocker}
	if *localDocker {
		pgConfig.Database = "scarlet_sample"
		if *provider != "postgresql" || *allowLoopback || len(schemas) != 1 || schemas[0] != "inventory" ||
			collector.CheckConnectionSettings(pgConfig, pgConn) != nil {
			return errors.New("本地 Docker 仅允许已授权的 PostgreSQL 样例范围")
		}
	}
	collect, err := sourceCollector(client, *provider, *source, *service, schemas, *allowLoopback, *once || *check || *ready, *localDocker)
	if err != nil {
		return err
	}
	token := os.Getenv("SCARLET_AGENT_TOKEN")
	delivery, err := newDelivery(client, os.Getenv("SCARLET_AGENT_URL"), token, *allowLoopback, *localDocker)
	if err != nil {
		return err
	}

	if *provider != "feishu" {
		if _, err = collector.CatalogReferenceKey(os.Getenv("SCARLET_CATALOG_KEY_HEX")); err != nil {
			return err
		}
	}
	if raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(token, "spl_")); !strings.HasPrefix(token, "spl_") || len(token) != 47 || err != nil || len(raw) != 32 {
		return errors.New("请检查 SCARLET_AGENT_TOKEN 的采集凭据格式")
	}
	binding, err := inventoryBinding(*provider, *source)
	if err != nil {
		return err
	}
	if *check || *ready || *transfer > 0 {
		if *provider == "postgresql" {
			if err = collector.ValidatePostgreSQLSchemas(schemas); err != nil {
				return err
			}
			if err = collector.CheckConnectionSettings(pgConfig, pgConn); err != nil {
				return err
			}
		}
		if *provider == "openmetadata" {
			if err = collector.CheckConnectionSettings(collector.DiscoveryConfig{Provider: "openmetadata"}, collector.DiscoveryConnection{DSN: os.Getenv("SCARLET_OPENMETADATA_URL"), Token: os.Getenv("SCARLET_OPENMETADATA_TOKEN"), AllowInsecureLoopback: *allowLoopback}); err != nil {
				return err
			}
		}
		if *transfer > 0 {
			digest := sha256.Sum256([]byte(token))
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"revision": *transfer, "apply": true, "tokenDigest": hex.EncodeToString(digest[:])})
		}
		if *ready {
			if err := delivery.preflight(ctx, binding); err != nil {
				return err
			}
			fmt.Println("任务绑定与授权核对通过，未连接业务源或写入运行记录。")
			return nil
		}
		fmt.Println(agentpoll.Checked)
		return nil
	}
	failures := 0
	for ctx.Err() == nil {
		err := collectAuthorized(ctx, *provider, binding, collect, delivery)
		if ctx.Err() != nil {
			return nil
		}
		var rejected *deliveryRejected
		if *once || errors.As(err, &rejected) {
			return err
		}
		if err != nil {
			failures = min(failures+1, 7)
			fmt.Fprintln(os.Stderr, err)
		} else {
			failures = 0
		}
		if !wait(ctx, agentpoll.Delay(*interval, failures, err)) {
			break
		}
	}
	return nil
}

func sourceCollector(client *http.Client, provider, source, service string, schemas []string, allowLoopback, once, localDocker bool) (collectSource, error) {
	switch provider {
	case "postgresql":
		dsn := os.Getenv("SCARLET_PG_DSN")
		if dsn == "" || len(schemas) == 0 || service != "" || !collector.ValidSource(source) {
			return nil, errors.New("PostgreSQL 任务需要 SCARLET_PG_DSN、-source 和至少一个 -schema")
		}
		return assetCollector(provider, source, func(ctx context.Context) ([]collector.Asset, error) {
			if localDocker {
				return collector.PostgreSQLDockerSample(ctx, dsn, schemas)
			}
			return collector.PostgreSQL(ctx, dsn, schemas, allowLoopback)
		}), nil
	case "openmetadata":
		metadataURL, token := os.Getenv("SCARLET_OPENMETADATA_URL"), os.Getenv("SCARLET_OPENMETADATA_TOKEN")
		if metadataURL == "" || token == "" || service == "" || len(schemas) != 0 || !collector.ValidSource(source) {
			return nil, errors.New("OpenMetadata 任务需要 SCARLET_OPENMETADATA_URL、SCARLET_OPENMETADATA_TOKEN、-source 和 -service")
		}
		return assetCollector(provider, source, func(ctx context.Context) ([]collector.Asset, error) {
			return collector.OpenMetadata(ctx, metadataURL, token, service, allowLoopback)
		}), nil
	case "cmdb":
		if service != "" || len(schemas) != 0 || !collector.ValidSource(source) {
			return nil, errors.New("CMDB 需要 -source 来源代号，不接受服务名或 schema")
		}
		return cmdbCollector(client, source, allowLoopback)
	case "feishu":
		if source != "" || service != "" || len(schemas) != 0 {
			return nil, errors.New("飞书任务从环境变量读取已绑定的文档和协作者")
		}
		return feishuCollector(client, once)
	default:
		return nil, errors.New("-provider 必须为 postgresql、openmetadata、cmdb 或 feishu")
	}
}

func assetCollector(provider, source string, collect func(context.Context) ([]collector.Asset, error)) collectSource {
	return func(ctx context.Context, result *runResult) error {
		key, err := collector.CatalogReferenceKey(os.Getenv("SCARLET_CATALOG_KEY_HEX"))
		if err != nil {
			return err
		}
		assets, err := collect(ctx)
		if err != nil {
			return err
		}
		result.Assets, err = collector.EncodeAssetResults(provider, source, assets, key, true)
		return err
	}
}

func collectAndDeliver(ctx context.Context, provider string, collect collectSource, delivery deliveryClient) error {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return errors.New("无法生成采集编号")
	}
	result := runResult{RunID: hex.EncodeToString(id[:]), Provider: provider}
	collection, cancel := context.WithTimeout(ctx, 30*time.Second)
	err := collect(collection, &result)
	if err != nil {
		result.Assets = nil
		result.Feishu = nil
		result.CMDB = nil
		result.ErrorCode = "collection_failed"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(collection.Err(), context.DeadlineExceeded) {
			result.ErrorCode = "collection_timeout"
		}
	}
	cancel()
	if result.CMDB == nil {
		result.ObservedAt = time.Now().UTC()
	}
	if result.Feishu != nil {
		result.ObservedAt = result.Feishu.ObservedAt.UTC()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := delivery.submit(ctx, result); err != nil {
		return err
	}
	if result.ErrorCode != "" {
		failure := fmt.Errorf("采集失败，平台已记录结果（%s）", result.ErrorCode)
		var retry agentpoll.WaitError
		if errors.As(err, &retry) {
			return agentpoll.WaitError{Err: failure, After: retry.After}
		}
		return failure
	}
	fmt.Println("采集结果已送达平台")
	return nil
}

func wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func cmdbCollector(client *http.Client, source string, allowLoopback bool) (collectSource, error) {
	key, err := collector.CatalogReferenceKey(os.Getenv("SCARLET_CATALOG_KEY_HEX"))
	if err != nil {
		return nil, err
	}
	feed, err := agentpoll.NewFeed(os.Getenv("SCARLET_CMDB_API_URL"), os.Getenv("SCARLET_CMDB_API_TOKEN"), os.Getenv("SCARLET_AGENT_URL"), os.Getenv("SCARLET_AGENT_TOKEN"), allowLoopback)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, result *runResult) error {
		raw, err := feed.Fetch(ctx, client, 1<<20)
		if err != nil {
			return err
		}
		projected, at, err := store.ProjectCMDBDocument(raw, source, key, true, time.Now())
		if err != nil {
			return agentpoll.ErrSource
		}
		result.CMDB, result.ObservedAt = &projected, at
		return nil
	}, nil
}
