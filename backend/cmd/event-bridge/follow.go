package main

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

type eventWatcher struct {
	cursor   agentpoll.ResultCursor
	listener agentpoll.Listener
}

func (w *eventWatcher) poll(ctx context.Context, client *http.Client, target, token, path string) error {
	if err := (agentpoll.Scope{Channel: "security_events"}).Preflight(ctx, client, target, token); err != nil {
		return err
	}
	err := w.cursor.Poll(ctx, path, target, token, func(line []byte) error {
		var raw store.SecurityEventInput
		if jsonv2.Unmarshal(line, &raw, jsonv2.RejectUnknownMembers(true)) != nil {
			return errors.New("安全事件结果字段无效或重复")
		}
		// Only already projected events may be followed on disk. Raw integrations
		// continue to use the in-memory adapter before creating any result file.
		v, e := store.ProjectExternalEvent(raw, nil, "", time.Now().UTC())
		if e != nil {
			return errors.New("请仅追加已在客户侧转换的有效结果")
		}
		body, e := json.Marshal(v)
		if e != nil {
			return errors.New("无法编码事件结果")
		}
		return deliverSecurityEventContext(ctx, client, target, token, body)
	})
	if err != nil {
		w.listener.DeliveryFailed()
	} else {
		w.listener.Delivered()
	}
	beat := w.listener.Beat(ctx, client, target, token, "security_events")
	if err != nil {
		return err
	}
	return beat
}

func watchEvents(target, token, path, checkpointDir string, interval time.Duration, ready bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client := agentpoll.Client()
	defer client.CloseIdleConnections()
	if ready {
		if err := (agentpoll.Scope{Channel: "security_events"}).Preflight(ctx, client, target, token); err != nil {
			return err
		}
		fmt.Println(agentpoll.Ready)
		return nil
	}
	if interval < 30*time.Second || interval > 2*time.Minute {
		return errors.New("事件监听周期为 30 至 120 秒")
	}
	var watcher eventWatcher
	watcher.cursor.CheckpointDir = checkpointDir
	return agentpoll.Run(ctx, interval, false, func(ctx context.Context) error {
		return watcher.poll(ctx, client, target, token, path)
	}, func(err error) { fmt.Fprintln(os.Stderr, "事件结果待重试", err) })
}
