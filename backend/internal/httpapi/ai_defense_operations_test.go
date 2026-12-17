package httpapi

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationai"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestDefenseBriefingIsReadOnlyAndAdviceRequiresCurrentConsent(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	var calls atomic.Int64
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 16384))
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal(raw, &body) != nil || len(body.Messages) != 2 || body.Messages[1].Content != `{"intent":"overview","counts":{"activeCases":0,"activeHolds":0,"criticalCases":0,"unverifiedHolds":0}}` || strings.Contains(string(raw), f.ws.Slug) {
			t.Error("outbound data exceeded visible aggregate")
		}
		w.Header().Set("Content-Type", "application/json")
		content := `{"summary":"当前未结预警为零，仍需确认覆盖范围。","nextCheck":"核对每个来源的最后一次接收。"}`
		if calls.Load() > 1 {
			content = `{"summary":"已执行","nextCheck":"放行","action":"approve"}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": content}}}})
	}))
	defer upstream.Close()
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	parsed, _ := url.Parse(upstream.URL)
	manager, e := classificationai.NewWithRootCAs(strings.Repeat("ab", 32), parsed.Host, roots)
	if e != nil {
		t.Fatal(e)
	}
	h := NewWithClassificationAI(f.repo, "https://app.example.invalid", true, nil, manager)
	base := "/api/v1/workspaces/" + f.ws.Slug
	get := func(path string, status int) *httptest.ResponseRecorder {
		return identityHTTPRequest(t, h, "GET", base+"/ai-defense/"+path, "", f.cookie, "", status)
	}
	for _, path := range []string{"landscape", "briefing?intent=overview", "briefing?intent=impact"} {
		identityHTTPRequest(t, h, "GET", base+"/ai-defense/"+path, "", f.viewerCookie, "", 403)
	}
	for _, path := range []string{"landscape", "quality?hours=1", "quality?hours=168", "proofs?limit=5", "briefing?intent=permissions", "briefing?intent=sensitive", "briefing?intent=impact", "briefing?intent=benign", "briefing?intent=quality", "briefing?intent=knowledge", "briefing?intent=plan"} {
		get(path, 200)
	}
	get("briefing?intent=delete", 400)
	get("briefing?intent=impact&credentialId=99999999", 404)
	get("briefing?intent=overview&caseId=1", 400)
	get("briefing?intent=plan&caseId=99999999", 404)
	get("briefing?intent=overview&prompt=secret", 400)
	var out store.DefenseBrief
	if e = json.Unmarshal(get("briefing?intent=overview", 200).Body.Bytes(), &out); e != nil {
		t.Fatal(e)
	}
	var profile store.ClassificationAIProfile
	raw := fmt.Sprintf(`{"name":"private-connection","baseUrl":%q,"protocol":"chat_completions","model":"fixture-chat","enabled":true,"allowMetadata":true,"apiKey":"fixture-key-only"}`, upstream.URL+"/v1/")
	r := identityHTTPRequest(t, h, "POST", base+"/classification/ai/profiles", raw, f.cookie, "", 201)
	if e = json.Unmarshal(r.Body.Bytes(), &profile); e != nil {
		t.Fatal(e)
	}
	data := map[string]any{"question": map[string]any{"intent": "overview"}, "digest": out.Digest, "profileId": profile.ID, "revision": profile.Revision, "engineRevision": 1}
	post := func(cookie *http.Cookie, status int) {
		t.Helper()
		encoded, _ := json.Marshal(data)
		identityHTTPRequest(t, h, "POST", base+"/ai-defense/briefing/advice", string(encoded), cookie, "", status)
	}
	post(f.cookie, 400)
	data["consent"] = true
	post(f.viewerCookie, 403)
	data["prompt"] = "PRIVATE"
	post(f.cookie, 400)
	delete(data, "prompt")
	data["digest"] = strings.Repeat("a", 64)
	post(f.cookie, 409)
	data["digest"] = out.Digest
	data["revision"] = profile.Revision + 1
	post(f.cookie, 409)
	if calls.Load() != 0 {
		t.Fatal("unexpected outbound model request")
	}
	data["revision"] = profile.Revision
	post(f.cookie, 403)
	engine, e := f.repo.SaveClassificationEngineSettings(t.Context(), f.ws.ID, f.owner.ID, store.ClassificationEngineSettingsInput{Mode: "hybrid", DefaultProfileID: &profile.ID})
	if e != nil {
		t.Fatal(e)
	}
	data["engineRevision"] = engine.Revision
	post(f.cookie, 200)
	post(f.cookie, 502)
	if calls.Load() != 2 {
		t.Fatal("incorrect number of calls")
	}
	if _, e = f.pool.Exec(t.Context(), `UPDATE plume.classification_ai_profiles SET allow_metadata=false WHERE id=$1`, profile.ID); e != nil {
		t.Fatal(e)
	}
	post(f.cookie, 403)
	if calls.Load() != 2 {
		t.Fatal("used disabled consent")
	}
}
