// discovery-agent runs in the customer's environment; database credentials never enter platform configuration.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func main() {
	interval := flag.Duration("poll", 15*time.Second, "任务轮询周期（生产最少5s，本地Docker最少2s）")
	localDocker := flag.Bool("local-docker", false, "仅连接固定本地Docker平台与样例数据库")
	insecure := flag.Bool("allow-insecure-loopback", false, "仅允许回环明文开发连接")
	once := flag.Bool("once", false, "只领取一次任务")
	pdf := flag.Bool("file-pdf", false, "本地文件显式启用Poppler文本提取")
	ocr := flag.Bool("file-ocr", false, "本地文件显式启用Tesseract图片OCR")
	full := flag.Bool("full", false, "始终重新执行文件内容提取与识别")
	check := flag.Bool("check-config", false, "仅检查本地必填项和授权范围格式，不联网或读取业务内容")
	ready := flag.Bool("check-ready", false, "核对平台任务绑定与本地规则，无需领取任务或连接业务源")
	registration := flag.Bool("registration", false, "离线生成仅含引用的登记 JSON，无需平台地址、令牌或连接业务源")
	flag.Parse()
	if *registration && (*check || *ready || *once) || *check && (*once || *ready) || *ready && *once {
		log.Fatal("请分别执行登记、配置检查、接入检查或单次运行")
	}
	if flag.NArg() != 0 {
		log.Fatal("不接受位置参数")
	}
	minimum := 5 * time.Second
	if *localDocker {
		minimum = 2 * time.Second
	}
	if *interval < minimum {
		log.Fatal("轮询周期低于当前模式允许的最短周期")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	referenceKey, e := collector.CatalogReferenceKey(os.Getenv("SCARLET_CATALOG_KEY_HEX"))
	if e != nil {
		log.Fatal(e)
	}

	agent := localDiscovery{key: referenceKey, insecure: *insecure, localDocker: *localDocker, full: *full, pdf: *pdf, ocr: *ocr}
	if err := agent.configure(); err != nil {
		log.Fatal(err)
	}
	if *registration {
		r, err := agent.registration()
		if err != nil {
			log.Fatal(err)
		}
		if json.NewEncoder(os.Stdout).Encode(r) != nil {
			log.Fatal("无法写入登记引用")
		}
		return
	}
	endpoint, token := os.Getenv("SCARLET_URL"), os.Getenv("SCARLET_DISCOVERY_TOKEN")
	if b, err := base64.RawURLEncoding.Strict().DecodeString(token); len(token) != 43 || err != nil || len(b) != 32 {
		log.Fatal("请配置有效的 SCARLET_DISCOVERY_TOKEN")
	}
	if e := validatePlatform(endpoint, *insecure, *localDocker); e != nil {
		log.Fatal(e)
	}
	if *check || *ready {
		if _, err := localRules(nil); err != nil {
			log.Fatal(err)
		}
		if err := agent.checkLocal(); err != nil {
			log.Fatal(err)
		}
		if *check {
			log.Print(agentpoll.Checked)
			return
		}
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer transport.CloseIdleConnections()
	platform := platformClient{client: client, endpoint: endpoint, token: token}
	if *ready {
		n, err := platform.preflight(ctx, &agent)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("平台绑定与 %d 项规则检查通过，未领取任务或连接业务源", n)
		return
	}
	failures := 0
	for ctx.Err() == nil {
		claim, err := platform.claim(ctx)
		failed := false
		if err == nil && claim != nil {
			submission, reused := agent.collect(ctx, claim)
			if ctx.Err() != nil {
				return
			}
			err = platform.submit(ctx, submission)
			if err == nil {
				failed = submission.Status != "success"
				log.Printf("来源 #%d %s %s 表 %d 文件 %d 复用 %d", claim.SourceID, submission.Status, submission.ErrorCode, len(submission.Result.Tables), len(submission.Result.Files), reused)
			}
		}
		delay := *interval
		if err != nil {
			failures = min(failures+1, 6)
			delay = max(delay, min(5*time.Minute, 5*time.Second<<failures))
			var retry agentpoll.WaitError
			if errors.As(err, &retry) {
				delay = max(delay, retry.After)
			}
			log.Printf("平台通信失败：%v", err)
		} else {
			failures = 0
		}
		if *once && (err != nil || failed) {
			log.Fatal("本次任务未完成")
		}
		if *once {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
