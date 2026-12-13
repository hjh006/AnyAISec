package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestListenerPolicyReadback(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	other := newIdentityHTTPFixture(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/v1/workspaces/" + f.ws.Slug
	path := base + "/automation/listeners/policy"
	for _, channel := range []string{"gateway", "otlp", "security_events"} {
		t.Run(channel, func(t *testing.T) {
			token, err := sessionToken()
			must(err)
			var id int64
			list := base + "/api-security/runtime/sources"
			revoke := f.repo.RevokeRuntimeSource
			if channel == "security_events" {
				source, err := f.repo.CreateOperationsSource(ctx, f.ws.ID, f.owner.ID, store.OperationsSourceInput{
					Name: "event-feed", Kind: channel, OwnerTeam: "ops",
				}, sessionHash(token))
				must(err)
				id, list, revoke = source.ID, base+"/operations/sources", f.repo.RevokeOperationsSource
				// Newer revoked credentials cannot crowd the active listener out of the list.
				_, err = f.pool.Exec(ctx, `INSERT INTO plume.operations_sources
					(workspace_id,actor_id,name,kind,owner_team,token_digest,revoked_at)
					SELECT $1::bigint,$2::bigint,'old','security_events','ops',
					encode(sha256(($1::bigint::text || '-' || n)::bytea),'hex'),now()
					FROM generate_series(1,100) n`, f.ws.ID, f.owner.ID)
				must(err)
			} else {
				source, err := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.owner.ID, channel, "app", channel, sessionHash(token))
				must(err)
				id = source.ID
			}
			query := fmt.Sprintf("%s?channel=%s&sourceId=%d", path, channel, id)
			check := func(want bool) {
				t.Helper()
				w := identityHTTPRequest(t, f.handler, "GET", query, "", f.viewerCookie, "", 200)
				var policy store.ListenerPolicy
				must(json.Unmarshal(w.Body.Bytes(), &policy))
				if policy.Channel != channel || policy.SourceID != id || policy.RequireActivity == nil || *policy.RequireActivity != want {
					t.Fatalf("wrong policy for %s/%d, expected %t", channel, id, want)
				}
				var fields map[string]json.RawMessage
				must(json.Unmarshal(w.Body.Bytes(), &fields))
				if len(fields) != 3 || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("unexpected policy fields or cache policy")
				}
				w = identityHTTPRequest(t, f.handler, "GET", list, "", f.cookie, "", 200)
				var sources struct {
					Items []struct {
						ID              int64  `json:"id"`
						Kind            string `json:"kind"`
						RequireActivity *bool  `json:"requireActivity"`
					} `json:"items"`
				}
				must(json.Unmarshal(w.Body.Bytes(), &sources))
				found := false
				for _, item := range sources.Items {
					if item.ID == id && item.Kind == channel {
						found = item.RequireActivity != nil && *item.RequireActivity == want
					} else if item.RequireActivity != nil {
						t.Fatal("inactive source advertised a policy")
					}
				}
				if !found || strings.Contains(w.Body.String(), sessionHash(token)) {
					t.Fatal("source list missing saved setting or exposing credential digest")
				}
			}
			identityHTTPRequest(t, f.handler, "GET", query, "", nil, token, 401)
			otherPath := strings.Replace(path, f.ws.Slug, other.ws.Slug, 1)
			identityHTTPRequest(t, other.handler, "GET", strings.Replace(query, path, otherPath, 1), "", other.cookie, "", 404)
			identityHTTPRequest(t, other.handler, "PUT", otherPath, fmt.Sprintf(`{"channel":%q,"sourceId":%d,"requireActivity":true}`, channel, id), other.cookie, "", 404)
			check(false)
			for _, value := range []bool{true, false} {
				payload := fmt.Sprintf(`{"channel":%q,"sourceId":%d,"requireActivity":%t}`, channel, id, value)
				identityHTTPRequest(t, f.handler, "PUT", path, payload, f.viewerCookie, "", 403)
				identityHTTPRequest(t, f.handler, "PUT", path, payload, f.cookie, "", 204)
				identityHTTPRequest(t, f.handler, "PUT", path, payload, f.cookie, "", 204)
				identityHTTPRequest(t, f.handler, "PUT", path, fmt.Sprintf(`{"channel":%q,"sourceId":%d}`, channel, id), f.cookie, "", 400)
				check(value)
			}
			if channel == "gateway" {
				identityHTTPRequest(t, f.handler, "GET", strings.Replace(query, "gateway", "otlp", 1), "", f.cookie, "", 404)
			}
			if _, err := f.repo.ListenerPolicy(ctx, f.ws.ID, -1, channel, id); !errors.Is(err, store.ErrNotFound) {
				t.Fatal("non-member could read policy", err)
			}
			must(revoke(ctx, f.ws.ID, f.owner.ID, id))
			identityHTTPRequest(t, f.handler, "GET", query, "", f.cookie, "", 404)
		})
	}
	for _, query := range []string{"", "sourceId=1", "channel=otlp", "channel=postgres_control&sourceId=1",
		"channel=otlp&sourceId=0", "channel=otlp&sourceId=01", "channel=otlp&sourceId=-1", "channel=otlp&sourceId=1.0",
		"channel=otlp&sourceId=1&sourceId=2", "channel=otlp&channel=gateway&sourceId=1", "channel=otlp&sourceId=1&other=1"} {
		identityHTTPRequest(t, f.handler, "GET", path+"?"+query, "", f.cookie, "", 400)
	}
	var count int
	must(f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND action='listener.policy_changed'`, f.ws.ID).Scan(&count))
	if count != 6 {
		t.Fatalf("expected one audit entry per change, got %d", count)
	}
}

func TestPassiveListenerHealthDoesNotCreateTraffic(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	token := func() string { v, e := sessionToken(); must(e); return "spr_" + v }
	otlp, events := token(), token()
	s, e := f.repo.CreateRuntimeSource(ctx, f.ws.ID, f.owner.ID, "runtime-qa", "app", "otlp", sessionHash(otlp))
	must(e)
	ops, e := f.repo.CreateOperationsSource(ctx, f.ws.ID, f.owner.ID, store.OperationsSourceInput{Name: "events-qa", Kind: "security_events", OwnerTeam: "ops"}, sessionHash(events))
	must(e)
	for _, tc := range []struct {
		token, channel string
		status         int
	}{{otlp, "otlp", 204}, {otlp, "gateway", 401}, {otlp, "security_events", 401}, {events, "otlp", 401}, {events, "security_events", 204}} {
		identityHTTPRequest(t, f.handler, "POST", feedPreflightPath, gatewayHTTPJSON(t, agentpoll.PreflightRequest{Scope: agentpoll.Scope{Channel: tc.channel}, Nonce: strings.Repeat("b", 32)}), nil, tc.token, tc.status)
	}
	age := func(table string, id int64) {
		_, e := f.pool.Exec(ctx, "update plume."+table+" set created_at=now()-interval '2 days' where id=$1", id)
		must(e)
	}
	age("runtime_security_sources", s.ID)
	age("operations_sources", ops.ID)
	body := func(channel, state string, at time.Time) string {
		b, e := json.Marshal(agentpoll.ListenerHeartbeat{Channel: channel, State: state, ObservedAt: at.UTC()})
		must(e)
		return string(b)
	}
	post := func(token, channel, state string, code int) {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, "POST", listenerHeartbeatPath, body(channel, state, time.Now()), nil, token, code)
		if strings.Contains(r.Body.String(), token) {
			t.Fatal("credential reflected")
		}
	}
	check := func(manual, quiet int) {
		t.Helper()
		v, e := f.repo.AutomationStatus(ctx, f.ws.ID, f.owner.ID)
		must(e)
		total := 0
		for _, c := range v.Channels {
			if c.Kind != "runtime" && c.Kind != "operations" {
				continue
			}
			if c.LastObservedAt != nil || c.Healthy > 0 || c.Listening != len(c.ListeningTargetIDs) {
				t.Fatal("heartbeats became evidence", c)
			}
			total += c.Listening
		}
		if v.ManualAttention != manual || total != quiet {
			t.Fatal("unexpected health summary", v.ManualAttention, total, v.Actions)
		}
	}
	check(2, 0)
	post(otlp, "gateway", "listening", 401)
	post(otlp, "security_events", "listening", 401)
	post(events, "otlp", "listening", 401)
	post(events, "security_events", "unknown", 400)
	sample := body("otlp", "listening", time.Now())
	identityHTTPRequest(t, f.handler, "POST", listenerHeartbeatPath, sample, f.cookie, otlp, 403)
	for _, raw := range []string{body("otlp", "listening", time.Now().Add(-3*time.Minute)), body("otlp", "listening", time.Now().Add(30*time.Second)), strings.Replace(sample, "{", `{"payload":"private",`, 1), strings.Replace(sample, "{", `{"state":"blocked",`, 1)} {
		identityHTTPRequest(t, f.handler, "POST", listenerHeartbeatPath, raw, nil, otlp, 400)
	}
	check(2, 0)
	post(otlp, "otlp", "listening", 204)
	post(events, "security_events", "listening", 204)
	check(0, 2)
	post(events, "security_events", "blocked", 204)
	check(1, 1)
	identityHTTPRequest(t, f.handler, "POST", listenerHeartbeatPath, body("security_events", "listening", time.Now().Add(-time.Second)), nil, events, 204)
	check(1, 1)
	post(events, "security_events", "listening", 204)
	check(0, 2)
	path := "/api/v1/workspaces/" + f.ws.Slug + "/automation/listeners/policy"
	policy := fmt.Sprintf(`{"channel":"otlp","sourceId":%d,"requireActivity":true}`, s.ID)
	identityHTTPRequest(t, f.handler, "PUT", path, policy, f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "PUT", path, policy, f.cookie, "", 204)
	identityHTTPRequest(t, f.handler, "PUT", path, policy, f.cookie, "", 204)
	check(1, 1)
	_, e = f.pool.Exec(ctx, `UPDATE plume.operations_sources SET listener_at=now()-interval '5 minutes' WHERE id=$1`, ops.ID)
	must(e)
	check(2, 0)
	var good bool
	must(f.pool.QueryRow(ctx, `SELECT (SELECT count(*)=1 FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND action='listener.policy_changed')
 AND (SELECT last_seen IS NULL AND receipt_count=0 FROM plume.runtime_security_sources WHERE id=$2)
 AND (SELECT last_seen IS NULL FROM plume.operations_sources WHERE id=$3) AND NOT EXISTS(SELECT 1 FROM plume.operations_security_events WHERE source_id=$3)`, f.ws.ID, s.ID, ops.ID).Scan(&good))
	if !good {
		t.Fatal("non-idempotent audit or observation created")
	}
	must(f.repo.RevokeRuntimeSource(ctx, f.ws.ID, f.owner.ID, s.ID))
	post(otlp, "otlp", "listening", 401)
}
