package agentpoll

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

const HeartbeatPath = "/api/v1/automation/feeds/heartbeat"

type ListenerHeartbeat struct {
	Channel    string    `json:"channel"`
	State      string    `json:"state"`
	ObservedAt time.Time `json:"observedAt"`
}

// This represents a bound listener or a running event spool, never a business event.
type Listener struct{ blocked atomic.Bool }

func (l *Listener) DeliveryFailed() { l.blocked.Store(true) }
func (l *Listener) Delivered()      { l.blocked.Store(false) }

func (l *Listener) Beat(ctx context.Context, client *http.Client, platform, token, channel string) error {
	failed := errors.New("未确认监听状态，请检查来源授权和时钟")
	u, err := url.Parse(platform)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || token == "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || (u.Hostname() != "app" && u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback()))) {
		return failed
	}
	u.Path, u.RawPath = HeartbeatPath, ""
	state := "listening"
	if l.blocked.Load() {
		state = "blocked"
	}
	body, err := json.Marshal(ListenerHeartbeat{channel, state, time.Now().UTC()})
	if err != nil {
		return failed
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return failed
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Cache-Control", "no-store")
	direct := *client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	direct.Jar = nil
	resp, err := direct.Do(r)
	if err != nil {
		return failed
	}
	defer resp.Body.Close()
	if d := RetryAfter(resp); d > 0 {
		return WaitError{Err: failed, After: d}
	}
	if resp.StatusCode != http.StatusNoContent {
		return failed
	}
	return nil
}

// Bind before reporting readiness. Losing the listener stops heartbeats even
// when the parent process remains alive to drain the delivery queue.
func (l *Listener) Serve(ctx context.Context, server *http.Server, client *http.Client, platform, token, channel string) error {
	ln, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go Run(ctx, time.Minute, false, func(ctx context.Context) error {
		return l.Beat(ctx, client, platform, token, channel)
	}, nil)
	if server.TLSConfig != nil {
		return server.ServeTLS(ln, "", "")
	}
	return server.Serve(ln)
}
