package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

var errArtifactRead = errors.New("制品读取未完成，请检查只读挂载、文件大小和文件是否在核验期间发生变化")

// Stream a single, explicitly approved file. Never load a model, deserialize
// the data, materialize a second copy or return the local digest to the caller.
func matchArtifact(ctx context.Context, path, expected string, limit int64) (bool, error) {
	if ctx.Err() != nil || limit < 1 || !artifactScanDigest.MatchString(expected) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false, errArtifactRead
	}
	canonical, e := filepath.EvalSymlinks(path)
	if e != nil || canonical != path {
		return false, errArtifactRead
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	parent, e := os.Lstat(dir)
	if e != nil || !parent.IsDir() {
		return false, errArtifactRead
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return false, errArtifactRead
	}
	defer root.Close()
	opened, e := root.Stat(".")
	if e != nil || !os.SameFile(parent, opened) {
		return false, errArtifactRead
	}
	original, e := root.Lstat(base)
	if e != nil || !original.Mode().IsRegular() || original.Size() < 1 || original.Size() > limit {
		return false, errArtifactRead
	}
	stable := func(info os.FileInfo, err error) bool {
		return err == nil && original.Mode() == info.Mode() && original.Size() == info.Size() && original.ModTime().Equal(info.ModTime()) && os.SameFile(original, info)
	}
	f, e := root.OpenFile(base, integrityOpenFlags, 0)
	if e != nil {
		return false, errArtifactRead
	}
	defer f.Close()
	if !stable(f.Stat()) {
		return false, errArtifactRead
	}
	sum := sha256.New()
	buf := make([]byte, 128<<10)
	defer clear(buf)
	r := io.LimitReader(f, original.Size()+1)
	var total int64
	for {
		if ctx.Err() != nil {
			return false, errArtifactRead
		}
		n, e := r.Read(buf)
		if n > 0 {
			total += int64(n)
			sum.Write(buf[:n])
		}
		if e == io.EOF {
			break
		}
		if n == 0 || e != nil {
			return false, errArtifactRead
		}
	}
	if total != original.Size() || !stable(f.Stat()) || !stable(root.Lstat(base)) || !stable(os.Lstat(path)) || ctx.Err() != nil {
		return false, errArtifactRead
	}
	return hex.EncodeToString(sum.Sum(nil)) == expected, nil
}

func runIntegrity(origin, kind string, assetID, limitMiB int64, interval time.Duration, local, check, ready, once bool) error {
	u, e := agentpoll.FixedURL(origin, local)
	token := os.Getenv("SCARLET_OPERATIONS_TOKEN")
	path, expected := os.Getenv("SCARLET_ARTIFACT_LOCAL_FILE"), os.Getenv("SCARLET_ARTIFACT_EXPECTED_SHA256")
	if e != nil || u.Path != "" && u.Path != "/" || !runtimesecurity.ValidSourceToken(token) {
		return errors.New("请设置固定平台地址和安全事件来源令牌")
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\n\r") || !artifactScanDigest.MatchString(expected) {
		return errors.New("请在客户节点设置规范的绝对文件路径及独立登记的 64 位小写 SHA-256")
	}
	if assetID <= 0 || kind != "model_weights" && kind != "dataset" || limitMiB < 1 || limitMiB > 262144 {
		return errors.New("请核对绑定资产、制品类型及文件大小上限（1 至 262144 MiB）")
	}
	if e = agentpoll.ValidateInterval(interval); e != nil {
		return e
	}
	if check {
		fmt.Println(agentpoll.Checked)
		return nil
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	client := agentpoll.Client()
	defer client.CloseIdleConnections()
	scope := agentpoll.Scope{Channel: "artifact", AssetID: assetID}
	if ready {
		if e = scope.Preflight(ctx, client, origin, token); e != nil {
			return e
		}
		fmt.Println(agentpoll.Ready)
		return nil
	}
	return agentpoll.Run(ctx, interval, once, func(ctx context.Context) error {
		if err := scope.Preflight(ctx, client, origin, token); err != nil {
			return err
		}
		scan, end := context.WithTimeout(ctx, 30*time.Minute)
		matched, readErr := matchArtifact(scan, path, expected, limitMiB<<20)
		end()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		result := store.ArtifactCheck{Method: "local_sha256", Kind: kind, AssetID: assetID, IntervalSeconds: int(interval / time.Second), CheckedAt: now, Status: "error"}
		if readErr == nil {
			result.ScannedAt = &now
			result.Status = "matched"
			if !matched {
				result.Status = "mismatch"
				result.Findings = 1
			}
		}
		if err := deliverArtifactCheck(ctx, client, origin, token, result); err != nil {
			return err
		}
		if readErr != nil {
			return readErr
		}
		if !matched {
			mismatch := errors.New("制品与登记摘要不一致，已上报并要求复核")
			if once {
				return mismatch
			}
			fmt.Fprintln(os.Stderr, mismatch)
		} else if once {
			fmt.Println("制品完整性比对一致，已上报结果。")
		}
		return nil
	}, func(e error) { fmt.Fprintln(os.Stderr, e) })
}
