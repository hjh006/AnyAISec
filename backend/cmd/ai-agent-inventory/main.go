// ai-agent-inventory projects approved deployments from stdin or a fixed customer API.
package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
)

func main() {
	namespace := flag.String("namespace", "", "Kubernetes namespace approved for collection")
	origin := flag.String("origin", "", "Scarlet HTTPS origin, omit to output the projection on stdout")
	local := flag.Bool("local", false, "allow an explicitly local HTTP loopback for tests")
	scopeOnly := flag.Bool("namespace-ref", false, "print the opaque namespace reference for source registration")
	interval := flag.Duration("interval", 15*time.Minute, "authorized customer feed collection interval")
	ready := flag.Bool("check-ready", false, "核对平台授权和命名空间引用，不读取客户接口")
	check := flag.Bool("check-config", false, "离线检查自动采集和上报配置")
	once := flag.Bool("once", false, "read one authorized customer feed snapshot")
	manual := flag.Bool("manual", false, "project a local manual inventory from stdin to stdout for file import")
	var apps []string
	flag.Func("application-id", "approved published application ID, repeat for each permitted catalog link", func(value string) error { apps = append(apps, value); return nil })
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("no positional arguments are accepted")
	}
	key, err := hex.DecodeString(os.Getenv("SCARLET_AGENT_INVENTORY_PRIVACY_KEY"))
	if err != nil || len(key) != 32 {
		log.Fatal("configure a dedicated 32-byte hex inventory privacy key")
	}
	if !aiagentinventory.ValidApplicationIDs(apps) {
		log.Fatal("请配置最多 100 个不重复的授权应用编号")
	}
	if (*ready || *check || *once) && (*scopeOnly || *manual) || *ready && (*check || *once) || *check && *once {
		log.Fatal("请分别执行离线投影、配置检查、授权检查或单次采集")
	}
	if *manual {
		if *scopeOnly || *namespace != "" || *origin != "" || *local {
			log.Fatal("manual projection accepts only local input and application IDs")
		}
		result, err := aiagentinventory.ProjectManualInventory(os.Stdin, key, apps)
		if err != nil {
			log.Fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			log.Fatal("could not write manual inventory results")
		}
		return
	}
	if *scopeOnly {
		ref, err := aiagentinventory.NamespaceRef(key, *namespace)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(ref)
		return
	}
	token := os.Getenv("SCARLET_AGENT_INVENTORY_TOKEN")
	feedURL, credential := os.Getenv("SCARLET_AGENT_INVENTORY_API_URL"), os.Getenv("SCARLET_AGENT_INVENTORY_API_TOKEN")
	if feedURL != "" || credential != "" {
		if !aiagentinventory.ValidNamespace(*namespace) || !aiagentinventory.ValidToken(token) {
			log.Fatal("configure one authorized namespace and inventory token")
		}
		feed, e := agentpoll.NewFeed(feedURL, credential, *origin, token, *local)
		if e != nil {
			log.Fatal(e)
		}
		if e = agentpoll.ValidateInterval(*interval); e != nil {
			log.Fatal(e)
		}
		if *check {
			fmt.Println(agentpoll.Checked)
			return
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		client := agentpoll.Client()
		defer client.CloseIdleConnections()
		ref, e := aiagentinventory.NamespaceRef(key, *namespace)
		if e != nil {
			log.Fatal(e)
		}
		scope := agentpoll.Scope{Channel: "kubernetes", NamespaceRef: ref}
		if *ready {
			if e = scope.Preflight(ctx, client, *origin, token); e != nil {
				log.Fatal(e)
			}
			fmt.Println(agentpoll.Ready)
			return
		}
		e = agentpoll.Run(ctx, *interval, *once, func(ctx context.Context) error {
			if err := scope.Preflight(ctx, client, *origin, token); err != nil {
				return err
			}
			raw, err := feed.Fetch(ctx, client, aiagentinventory.MaxDeploymentListBytes)
			if err != nil {
				return err
			}
			return process(ctx, client, bytes.NewReader(raw), os.Stdout, *namespace, *origin, token, *local, key, apps)
		}, func(err error) { log.Print("inventory pull failed: ", err) })
		if e != nil && !errors.Is(e, context.Canceled) {
			log.Fatal(e)
		}
		return
	}
	if *check || *ready || *once {
		log.Fatal("请设置 SCARLET_AGENT_INVENTORY_API_URL 和独立只读凭据后再使用自动采集选项")
	}
	if err := run(os.Stdin, os.Stdout, *namespace, *origin, token, *local, key, apps); err != nil {
		log.Fatal(err)
	}
}

func run(in io.Reader, out io.Writer, namespace, origin, token string, local bool, key []byte, apps []string) error {
	client := agentpoll.Client()
	defer client.CloseIdleConnections()
	return process(context.Background(), client, in, out, namespace, origin, token, local, key, apps)
}

func process(ctx context.Context, client *http.Client, in io.Reader, out io.Writer, namespace, origin, token string, local bool, key []byte, apps []string) error {
	observation, err := aiagentinventory.ReadDeployments(in, namespace, time.Now().UTC(), key, apps)
	if err != nil {
		return err
	}
	if origin == "" {
		return json.NewEncoder(out).Encode(observation)
	}
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.Path != "" && u.Path != "/" {
		return errors.New("a Scarlet HTTPS origin without a path, credentials, query or fragment is required")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(local && u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())) {
		return errors.New("HTTPS is required for inventory submission")
	}
	if !aiagentinventory.ValidToken(token) {
		return errors.New("SCARLET_AGENT_INVENTORY_TOKEN must contain the dedicated source token")
	}
	payload, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	u.Path, u.RawPath = aiagentinventory.KubernetesPath, ""
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(req)
	if err != nil {
		return errors.New("could not submit inventory to the configured Scarlet origin")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		err := fmt.Errorf("inventory submission returned HTTP %d", response.StatusCode)
		if d := agentpoll.RetryAfter(response); d > 0 {
			return agentpoll.WaitError{Err: err, After: d}
		}
		return err
	}
	expected, err := aiagentinventory.ResultReceipt(observation)
	if err != nil || len(response.Header.Values(aiagentinventory.ResultReceiptHeader)) != 1 || response.Header.Get(aiagentinventory.ResultReceiptHeader) != expected {
		return errors.New("inventory acknowledgement does not match the submitted result")
	}
	_, err = fmt.Fprintf(out, "Submitted %d opt-in Agent deployments from %d deployments.\n",
		len(observation.Assets), observation.DeploymentCount)
	return err
}
