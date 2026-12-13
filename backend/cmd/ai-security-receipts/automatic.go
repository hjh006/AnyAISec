package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
)

// Only the dedicated ingest secret lives in this customer-owned file.
// The registration may be replayed without rotating the working credential.
func registerReceiptToken(path string, revision int64, application int, out io.Writer) error {
	if path == "" || revision < 1 || application < 1 || application > 128 {
		return errors.New("请指定独立令牌文件、已发布修订和应用序号")
	}

	b, err := registerBinding(path, application)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(receipt.AIIntakeRegistration{PublishedRevision: revision, Bindings: []receipt.AIIntakeBinding{b}})
}

// Read only the unmodified, empty-request plan returned by the workspace.
// Sequence numbers cannot contribute any user-controlled path components.
func registerIntakePlan(dir string, input io.Reader, out io.Writer) error {
	bad := errors.New("请提供当前目录的完整接收缺项清单，核对剩余容量和应用序号")
	raw, err := io.ReadAll(io.LimitReader(input, 4097))
	var plan receipt.AIIntakePlan
	if err != nil || len(raw) > 4096 || jsonv2.Unmarshal(raw, &plan, jsonv2.RejectUnknownMembers(true)) != nil ||
		plan.PublishedRevision < 1 || plan.NeedsBinding == nil || plan.Assignments == nil || len(plan.Assignments) != 0 || plan.RemainingSlots > 100 || len(plan.NeedsBinding) > plan.RemainingSlots {
		return bad
	}
	prev := 0
	for _, slot := range plan.NeedsBinding {
		if slot <= prev || slot > 128 {
			return bad
		}
		prev = slot
	}
	req := receipt.AIIntakeRegistration{PublishedRevision: plan.PublishedRevision, Bindings: []receipt.AIIntakeBinding{}}
	if len(plan.NeedsBinding) > 0 {
		st, e := os.Lstat(dir)
		if e != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
			return errors.New("请为当前工作区指定独立的 0700 私有令牌目录")
		}
	}
	seen := map[string]bool{}
	for _, slot := range plan.NeedsBinding {
		name := fmt.Sprintf("revision-%d-application-%d.token", plan.PublishedRevision, slot)
		binding, e := registerBinding(filepath.Join(dir, name), slot)
		if e != nil {
			return e
		}
		if seen[binding.TokenDigest] {
			return errors.New("应用令牌应相互独立，请检查客户侧令牌目录")
		}
		seen[binding.TokenDigest] = true
		req.Bindings = append(req.Bindings, binding)
	}
	return json.NewEncoder(out).Encode(req)
}
func registerBinding(path string, application int) (receipt.AIIntakeBinding, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		var secret [32]byte
		if _, err = rand.Read(secret[:]); err == nil {
			_, err = f.WriteString("spai_" + base64.RawURLEncoding.EncodeToString(secret[:]) + "\n")
		}
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return receipt.AIIntakeBinding{}, errors.New("客户密钥未成功写入，请检查文件权限并更换空路径")
		}
	} else if !errors.Is(err, os.ErrExist) {
		return receipt.AIIntakeBinding{}, errors.New("无法创建客户密钥文件")
	}
	token, err := readReceiptToken(path)
	if err != nil {
		return receipt.AIIntakeBinding{}, err
	}
	hash := sha256.Sum256([]byte(token))
	return receipt.AIIntakeBinding{Application: application, TokenDigest: hex.EncodeToString(hash[:])}, nil
}

func readReceiptToken(path string) (string, error) {
	f, _, err := agentpoll.PrivateFile(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	secret, err := io.ReadAll(io.LimitReader(f, 257))
	if err != nil || len(secret) > 256 {
		return "", errors.New("请检查独立回执令牌文件")
	}
	token := string(bytes.TrimSpace(secret))
	if err = checkReceiptToken(token); err != nil {
		return "", err
	}
	return token, nil
}

type receiptFollower struct{ agentpoll.ResultCursor }

func (s *receiptFollower) poll(ctx context.Context, client *http.Client, target, token, path string) error {
	if err := (agentpoll.Scope{Channel: "ai_receipts"}).Preflight(ctx, client, target, token); err != nil {
		return err
	}
	return s.Poll(ctx, path, target, token, func(line []byte) error {
		_, err := forwardReceipts(ctx, bytes.NewReader(line), client, target, token, 1)
		return err
	})
}
func followReceipts(ctx context.Context, client *http.Client, target, token, path, checkpointDir string, interval time.Duration) error {
	var s receiptFollower
	s.CheckpointDir = checkpointDir
	return agentpoll.Run(ctx, interval, false, func(ctx context.Context) error {
		return s.poll(ctx, client, target, token, path)
	}, func(e error) { fmt.Fprintln(os.Stderr, "待重试", e) })
}
