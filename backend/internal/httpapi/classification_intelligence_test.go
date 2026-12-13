package httpapi

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"github.com/hjh006/scarlet-plume/backend/internal/classificationai"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClassificationKnowledgeAndLocalTrainingHTTP(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(pool.Close)
	repo := store.New(pool)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(repo.Migrate(ctx))
	slug := fmt.Sprintf("intelligence-%d", time.Now().UnixNano())
	must(repo.Bootstrap(ctx, slug, "unused", slug, "Intelligence fixture"))
	must(repo.ProvisionReviewer(ctx, slug, slug+"-reviewer", "unused"))
	must(repo.Bootstrap(ctx, slug+"-foreign", "unused", slug+"-foreign", "Foreign"))
	owner, e := repo.FindUser(ctx, slug)
	must(e)
	reader, e := repo.FindUser(ctx, slug+"-reviewer")
	must(e)
	foreign, e := repo.FindUser(ctx, slug+"-foreign")
	must(e)
	ws, e := repo.Membership(ctx, owner.ID, slug)
	must(e)
	t.Cleanup(func() {
		c, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_, e := pool.Exec(c, "DELETE FROM plume.workspaces WHERE slug=ANY($1)", []string{slug, slug + "-foreign"})
		if e != nil {
			t.Error(e)
		}
		_, e = pool.Exec(c, "DELETE FROM plume.users WHERE id=ANY($1)", []int64{owner.ID, reader.ID, foreign.ID})
		if e != nil {
			t.Error(e)
		}
	})
	cookie := func(id int64) string {
		token, e := sessionToken()
		must(e)
		must(repo.CreateSession(ctx, id, sessionHash(token), time.Now().Add(time.Hour)))
		return token
	}
	own, read, other := cookie(owner.ID), cookie(reader.ID), cookie(foreign.ID)
	asset, e := repo.CreateAsset(ctx, ws.ID, "客户 数据 分类分级 安全", "Synthetic CRM", "Security")
	must(e)
	var revision int64
	must(pool.QueryRow(ctx, "SELECT classification_revision FROM plume.assets WHERE id=$1", asset.ID).Scan(&revision))
	var upstreamCalls atomic.Int64
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if !strings.Contains(string(raw), "references") || !strings.Contains(string(raw), "gbt-43697-2024") || strings.Contains(string(raw), "企业原文标记") {
			t.Error("actual augmented request lost its selected reference")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"category\":\"personal\",\"businessLevel\":\"internal\",\"rationale\":\"Contact metadata and the selected reference support a human review.\"}"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(upstream.Close)
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	parsed, e := url.Parse(upstream.URL)
	must(e)
	manager, e := classificationai.NewWithRootCAs(strings.Repeat("ab", 32), parsed.Host, roots)
	must(e)
	handler := NewWithClassificationAI(repo, "https://console.invalid", true, nil, manager)
	base := "/api/v1/workspaces/" + slug + "/classification"
	call := func(method, path string, body any, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		raw, e := json.Marshal(body)
		must(e)
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://console.invalid")
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-scarlet-session", Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d want%d %.250s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	call("GET", base+"/knowledge", nil, "", 401)
	docInput := store.ClassificationKnowledgeSelectionInput{StandardID: "gbt-43697-2024", Enabled: true}
	rawBody := map[string]string{"content": "企业原文标记"}
	call("POST", base+"/knowledge", rawBody, read, 403)
	call("POST", base+"/knowledge", rawBody, own, 410)
	call("POST", base+"/knowledge/references", rawBody, own, 400)
	call("POST", base+"/knowledge/references", docInput, read, 403)
	var doc store.ClassificationKnowledge
	must(json.Unmarshal(call("POST", base+"/knowledge/references", docInput, own, 201).Body.Bytes(), &doc))
	scope := map[string]any{"assetId": asset.ID, "revision": revision}
	var preview struct {
		References []store.ClassificationKnowledgeReference `json:"references"`
	}
	must(json.Unmarshal(call("POST", base+"/knowledge/search", scope, own, 200).Body.Bytes(), &preview))
	if len(preview.References) != 1 || !strings.Contains(doc.Content, preview.References[0].Excerpt) {
		t.Fatal("no exact versioned retrieval")
	}
	profile, e := repo.SaveClassificationAIProfile(ctx, ws.ID, owner.ID, 0, store.ClassificationAIProfileInput{Name: "Fixture", BaseURL: upstream.URL + "/v1", Protocol: "chat_completions", Model: "fixture", Enabled: true, AllowMetadata: true})
	must(e)
	_, e = repo.SaveClassificationEngineSettings(ctx, ws.ID, owner.ID, store.ClassificationEngineSettings{Mode: "hybrid", DefaultProfileID: &profile.ID})
	must(e)
	request := func(d store.ClassificationKnowledge, allow bool) map[string]any {
		return map[string]any{"assetId": asset.ID, "revision": revision, "profileId": profile.ID, "allowKnowledge": allow, "references": []store.ClassificationKnowledgeSelection{{ID: d.ID, Revision: d.Revision, Digest: d.Digest}}}
	}
	call("POST", base+"/knowledge/suggest", request(doc, false), own, 403)
	call("POST", base+"/knowledge/suggest", request(doc, true), own, 403)
	docInput.Revision = doc.Revision
	docInput.AllowAI = true
	var allowed store.ClassificationKnowledge
	must(json.Unmarshal(call("PUT", base+"/knowledge/references/"+fmt.Sprint(doc.ID), docInput, own, 200).Body.Bytes(), &allowed))
	call("POST", base+"/knowledge/suggest", request(doc, true), own, 409)
	if upstreamCalls.Load() != 0 {
		t.Fatal("unapproved or obsolete reference reached the model")
	}
	var suggestion store.ClassificationAISuggestion
	must(json.Unmarshal(call("POST", base+"/knowledge/suggest", request(allowed, true), own, 201).Body.Bytes(), &suggestion))
	if upstreamCalls.Load() != 1 || len(suggestion.KnowledgeContext) != 1 || suggestion.KnowledgeContext[0].Revision != allowed.Revision {
		t.Fatal("augmented suggestion not frozen")
	}
	docInput.Revision = allowed.Revision
	docInput.Enabled = false
	call("PUT", base+"/knowledge/references/"+fmt.Sprint(doc.ID), docInput, own, 200)
	var history struct {
		Items []store.ClassificationAISuggestion
	}
	must(json.Unmarshal(call("GET", base+"/ai/suggestions?assetId="+fmt.Sprint(asset.ID), nil, own, 200).Body.Bytes(), &history))
	if len(history.Items) != 1 || len(history.Items[0].KnowledgeContext) != 1 || history.Items[0].KnowledgeContext[0].ID != doc.ID || history.Items[0].KnowledgeContext[0].Excerpt != "" {
		t.Fatal("private history context was not limited to a versioned reference")
	}
	call("POST", base+"/training/models", rawBody, read, 403)
	call("POST", base+"/training/models", rawBody, own, 410)
	call("GET", base+"/training/models/1", nil, other, 404)
	var retained int
	must(pool.QueryRow(ctx, "SELECT count(*) FROM plume.classification_training_models WHERE workspace_id=$1", ws.ID).Scan(&retained))
	if retained != 0 {
		t.Fatal("raw upload created training state")
	}
}
