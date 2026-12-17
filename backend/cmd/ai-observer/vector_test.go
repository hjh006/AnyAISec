package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
)

func TestReadOnlySources(t *testing.T) {
	const id = "12345678-1234-1234-1234-1234567890ab"
	for _, test := range []struct{ source, collection, field, path, header, prefix, marker, result string }{
		{"qdrant", "Docs", "text", "/collections/Docs/points/scroll", "api-key", "", `"with_vector":false`, `{"status":"ok","result":{"points":[{"id":123,"payload":{"text":"TEXT"}}],"next_page_offset":18446744073709551615}}`},
		{"milvus", "Docs", "text", "/v2/vectordb/entities/query", "Authorization", "Bearer ", `"outputFields":["text"]`, `{"code":0,"data":[{"id":123,"text":"TEXT"}]}`},
		{"elasticsearch", "docs", "text", "/docs/_search", "Authorization", "ApiKey ", `"_source":["text"]`, `{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_source":{"text":"TEXT"}}]}}`},
		{"opensearch", "docs", "text", "/docs/_search", "Authorization", "ApiKey ", `"_source":["text"]`, `{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_source":{"text":"TEXT"}}]}}`},
		{"weaviate", "Docs", "text", "/v1/graphql", "Authorization", "Bearer ", "Docs(limit: 1, offset: 0) { text }", `{"data":{"Get":{"Docs":[{"text":"TEXT"}]}}}`},
		{"chroma", id, "documents", "/api/v2/tenants/private/databases/warehouse/collections/" + id + "/get", "x-chroma-token", "", `"include":["documents"]`, `{"ids":["private"],"documents":["TEXT"]}`},
	} {
		t.Run(test.source, func(t *testing.T) {
			o, f := setup(t)
			t.Setenv("SCARLET_AI_VECTOR_KEY", "private-read-key")
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != test.path || r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get(test.header) != test.prefix+"private-read-key" || strings.Contains(r.Header.Get("Authorization"), o.token) {
					t.Error("unexpected target")
				}
				var payload vectorDoc
				if json.NewDecoder(r.Body).Decode(&payload) != nil {
					t.Error("payload")
				}
				raw, _ := json.Marshal(payload)
				if !bytes.Contains(raw, []byte(test.marker)) || bytes.Contains(raw, []byte("embeddings")) {
					t.Error("unexpected query")
				}
				_, _ = w.Write([]byte(strings.ReplaceAll(test.result, "TEXT", strings.Repeat("a", 800)+" "+canary)))
			}))
			defer s.Close()
			v := vectorConfig{source: test.source, collection: test.collection, text: test.field, tenant: "private", database: "warehouse", limit: 1, origin: s.URL}
			if v.run(t.Context(), o, false) == nil {
				t.Fatal("HTTP without opt-in")
			}
			f.reject.Store(true)
			if v.run(t.Context(), o, true) == nil || calls.Load() != 0 {
				t.Fatal("missing source authorization")
			}
			f.reject.Store(false)
			if err := v.run(t.Context(), o, true); err != nil || calls.Load() != 1 || f.attempts.Load() != 1 {
				t.Fatal("read", err)
			}
			e := f.last.Load().Events[0]
			if e.Operation != "knowledge_scan" || e.Signal != "sensitive_storage" || e.Format != v.source || e.Inspection != "limited" || len(e.Categories) != 1 || e.Categories[0] != "email" || e.Trace != "" {
				t.Fatalf("%+v", e)
			}
			if v.validate(o, true) != nil {
				t.Fatal("validation")
			}
			_, next, err := v.parse([]byte(test.result), vectorPage{})
			if err != nil || test.source == "qdrant" && next.point != json.Number("18446744073709551615") || test.source != "qdrant" && next.offset != 1 {
				t.Fatal("pagination", err)
			}
		})
	}
}
func TestBoundedVectorSource(t *testing.T) {
	o, _ := setup(t)
	v := vectorConfig{source: "qdrant", collection: "docs", text: "message", origin: "https://vector.test", limit: 20}
	for _, edit := range []func(*vectorConfig){
		func(c *vectorConfig) { c.origin = "http://vector.test" },
		func(c *vectorConfig) { c.origin = "https://u:pw@vector.test" },
		func(c *vectorConfig) { c.origin = "https://vector.test/admin" },
		func(c *vectorConfig) { c.collection = "_all" },
		func(c *vectorConfig) { c.collection = "../docs" },
		func(c *vectorConfig) { c.text = "*" },
		func(c *vectorConfig) { c.text = "__typename" },
		func(c *vectorConfig) { c.text = "embedding" },
		func(c *vectorConfig) { c.text = "msg,msg" },
		func(c *vectorConfig) { c.text = "text} bad{" },
		func(c *vectorConfig) { c.text = "a,b,c,d,e" },
		func(c *vectorConfig) { c.limit = 51 },
		func(c *vectorConfig) { c.interval = 10 * time.Second },
		func(c *vectorConfig) { c.key = o.token },
	} {
		x := v
		edit(&x)
		if x.validate(o, true) == nil {
			t.Fatal("unsafe config")
		}
	}
	o.inspect = false
	if v.validate(o, true) == nil {
		t.Fatal("no opt in")
	}
	o.inspect = true
	if v.validate(o, true) != nil {
		t.Fatal("valid")
	}
	for _, data := range []string{`{}`, `{"status":"ok","status":"ok","result":{"points":[]}}`, `{"status":"ok","result":{"points":[],"next_page_offset":"private"}}`, `{"status":"ok","result":{"points":[{"payload":{"message":[1,2]}}]}}`, `{"status":"error","result":{"points":[]}}`} {
		if _, _, err := v.parse([]byte(data), vectorPage{}); err == nil {
			t.Fatal("invalid or unbounded data")
		}
	}
	b, err := aiobserve.KnowledgeSample("milvus", [][]string{{"  "}, {"public"}}, aiobserve.Options{Key: []byte(o.token), InspectContent: true})
	if err != nil || !b.Valid() || b.Events[0].Inspection != "absent" || b.Events[1].Inspection != "sampled" || b.Events[1].Signal != "none" {
		t.Fatal("coverage")
	}
}
