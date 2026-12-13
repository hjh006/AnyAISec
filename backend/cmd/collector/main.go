package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	provider := flag.String("provider", "", "postgresql、openmetadata 或 cmdb（从标准输入读取清单）")
	source := flag.String("source", "", "客户侧数据源别名")
	service := flag.String("service", "", "OpenMetadata 数据库服务名")
	allowInsecureLoopback := flag.Bool("allow-insecure-loopback", false, "仅本地开发，允许明文连接回环地址")
	var schemas []string
	flag.Func("schema", "要采集的 PostgreSQL schema，可重复指定", func(name string) error {
		schemas = append(schemas, name)
		return nil
	})
	flag.Parse()
	if flag.NArg() != 0 || !collector.ValidSource(*source) {
		return errors.New("请指定有效的 -source 别名，并使用标志传入采集参数")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	key, err := collector.CatalogReferenceKey(os.Getenv("SCARLET_CATALOG_KEY_HEX"))
	if err != nil {
		return err
	}
	if *provider == "cmdb" {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, (1<<20)+1))
		if err != nil || len(raw) > 1<<20 {
			return errors.New("CMDB 清单无效或超过 1 MiB")
		}
		result, _, err := store.ProjectCMDBDocument(raw, *source, key, false, time.Now())
		if err != nil {
			return errors.New("请核对版本 1 清单、来源代号、唯一资产引用及结果大小")
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	var assets []collector.Asset
	switch *provider {
	case "postgresql":
		if *service != "" {
			return errors.New("-service 只用于 OpenMetadata")
		}
		assets, err = collector.PostgreSQL(ctx, os.Getenv("SCARLET_PG_DSN"), schemas, *allowInsecureLoopback)
	case "openmetadata":
		if len(schemas) != 0 {
			return errors.New("-schema 只用于 PostgreSQL")
		}
		assets, err = collector.OpenMetadata(ctx, os.Getenv("SCARLET_OPENMETADATA_URL"),
			os.Getenv("SCARLET_OPENMETADATA_TOKEN"), *service, *allowInsecureLoopback)
	default:
		return errors.New("-provider 必须为 postgresql、openmetadata 或 cmdb（从标准输入读取清单）")
	}
	if err != nil {
		return err
	}
	content, err := collector.EncodeAssetResults(*provider, *source, assets, key, false)
	if err != nil {
		return err
	}
	if _, err := os.Stdout.Write(content); err != nil {
		return errors.New("无法写入资产快照")
	}
	return nil
}
