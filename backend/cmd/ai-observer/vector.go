package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

// Local operator configuration only. No endpoint, field, query, cursor or key
// is set by the remote platform or included in the resulting observation.
type vectorConfig struct {
	source, origin, collection, text, tenant, database string
	limit                                              int
	interval                                           time.Duration
	fields                                             []string
	key                                                string
}

func (v *vectorConfig) flags() {
	flag.StringVar(&v.source, "vector-source", "", "只读抽检 qdrant/milvus/elasticsearch/opensearch/weaviate/chroma")
	flag.StringVar(&v.origin, "vector-url", "", "向量或检索服务的 HTTPS 地址，不含路径")
	flag.StringVar(&v.collection, "collection", "", "已授权的单个集合名、索引名或 Chroma 集合 UUID")
	flag.StringVar(&v.text, "text-fields", "", "明确授权的文本属性，英文逗号分隔，最多 4 个。Chroma 仅可选 documents")
	flag.StringVar(&v.tenant, "chroma-tenant", "default_tenant", "Chroma 租户")
	flag.StringVar(&v.database, "chroma-database", "default_database", "Chroma 数据库")
	flag.IntVar(&v.limit, "vector-limit", 20, "每轮只读抽检的文档数量上限，1 到 50")
	flag.DurationVar(&v.interval, "vector-interval", 0, "抽检间隔，例如 1h。默认为单次，定时模式在内存中轮换抽检页")
}

var (
	invalidVector   = errors.New("请核对只读服务地址、密钥、集合和文本字段，须明确启用 -inspect-content")
	vectorReadError = errors.New("未取得完整的只读抽检结果，请检查权限、字段、接口版本与响应大小")
	vectorName      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,126}$`)
	attrName        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,95}$`)
	uuidName        = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)
)

func (v *vectorConfig) validate(o *observer, local bool) error {
	u, err := agentpoll.FixedURL(v.origin, local)
	if err != nil || u.Path != "" && u.Path != "/" || !o.inspect || v.limit < 1 || v.limit > 50 || !vectorName.MatchString(v.collection) || strings.Contains(v.collection, "..") || strings.HasPrefix(v.collection, "_") || v.interval != 0 && agentpoll.ValidateInterval(v.interval) != nil {
		return invalidVector
	}
	v.origin = strings.TrimSuffix(u.String(), "/")
	if v.key != "" && (v.key == o.token || v.key == o.ingress || len(v.key) > 2048 || strings.IndexFunc(v.key, func(r rune) bool { return r < 33 || r > 126 }) >= 0) {
		return invalidVector
	}
	switch v.source {
	case "qdrant", "elasticsearch", "opensearch":
	case "milvus", "weaviate":
		if !attrName.MatchString(v.collection) {
			return invalidVector
		}
	case "chroma":
		if v.text != "documents" || !uuidName.MatchString(v.collection) || !vectorName.MatchString(v.tenant) || !vectorName.MatchString(v.database) {
			return invalidVector
		}
	default:
		return invalidVector
	}
	v.fields = strings.Split(v.text, ",")
	if len(v.fields) > 4 {
		return invalidVector
	}
	for i, field := range v.fields {
		if !attrName.MatchString(field) || strings.HasPrefix(field, "_") || slices.Contains(v.fields[:i], field) || slices.Contains([]string{"vector", "vectors", "embedding", "embeddings"}, strings.ToLower(field)) {
			return invalidVector
		}
	}
	return nil
}

type vectorPage struct {
	offset int
	point  any
}
type vectorDoc = map[string]any

func (v vectorConfig) request(ctx context.Context, page vectorPage) (*http.Request, error) {
	var path string
	body := vectorDoc{}
	header, prefix := "Authorization", "Bearer "
	switch v.source {
	case "qdrant":
		header, prefix = "api-key", ""
		path = "/collections/" + v.collection + "/points/scroll"
		body = vectorDoc{"limit": v.limit, "with_vector": false, "with_payload": v.fields}
		if page.point != nil {
			body["offset"] = page.point
		}
	case "milvus":
		path = "/v2/vectordb/entities/query"
		body = vectorDoc{"collectionName": v.collection, "filter": "", "outputFields": v.fields, "limit": v.limit, "offset": page.offset}
	case "opensearch", "elasticsearch":
		path = "/" + v.collection + "/_search"
		prefix = "ApiKey "
		body = vectorDoc{"_source": v.fields, "size": v.limit, "from": page.offset, "track_total_hits": false, "sort": []string{"_doc"}}
	case "weaviate":
		path = "/v1/graphql"
		body["query"] = fmt.Sprintf("{ Get { %s(limit: %d, offset: %d) { %s } } }", v.collection, v.limit, page.offset, strings.Join(v.fields, " "))
	case "chroma":
		header, prefix = "x-chroma-token", ""
		path = "/api/v2/tenants/" + v.tenant + "/databases/" + v.database + "/collections/" + v.collection + "/get"
		body = vectorDoc{"limit": v.limit, "offset": page.offset, "include": []string{"documents"}}
	default:
		return nil, invalidVector
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, invalidVector
	}
	r, err := http.NewRequestWithContext(ctx, "POST", v.origin+path, bytes.NewReader(raw))
	if err != nil {
		return nil, invalidVector
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cache-Control", "no-store")
	if v.key != "" {
		r.Header.Set(header, prefix+v.key)
	}
	return r, nil
}
func object(parent vectorDoc, name string) vectorDoc { v, _ := parent[name].(vectorDoc); return v }
func (v vectorConfig) parse(raw []byte, page vectorPage) ([][]string, vectorPage, error) {
	var root vectorDoc
	next := vectorPage{}
	fail := func() ([][]string, vectorPage, error) { return nil, vectorPage{}, vectorReadError }
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !utf8.Valid(raw) || !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))) || decoder.Decode(&root) != nil || decoder.Decode(new(any)) != io.EOF || root["error"] != nil {
		return fail()
	}
	var list any
	switch v.source {
	case "qdrant":
		if root["status"] != "ok" {
			return fail()
		}
		result := object(root, "result")
		list = result["points"]
		switch offset := result["next_page_offset"].(type) {
		case nil:
		case json.Number:
			if _, err := strconv.ParseUint(offset.String(), 10, 64); err != nil {
				return fail()
			}
			next.point = offset
		case string:
			if !uuidName.MatchString(offset) {
				return fail()
			}
			next.point = offset
		default:
			return fail()
		}
	case "milvus":
		if root["code"] != json.Number("0") {
			return fail()
		}
		list = root["data"]
	case "opensearch", "elasticsearch":
		if root["timed_out"] != false || object(root, "_shards")["failed"] != json.Number("0") {
			return fail()
		}
		list = object(root, "hits")["hits"]
	case "weaviate":
		if root["errors"] != nil {
			return fail()
		}
		list = object(object(root, "data"), "Get")[v.collection]
	case "chroma":
		list = root["documents"]
	}
	records, ok := list.([]any)
	if !ok || len(records) > v.limit {
		return fail()
	}
	if v.source != "qdrant" && len(records) == v.limit && page.offset+v.limit*2 <= 10000 {
		next.offset = page.offset + v.limit
	}
	rows := make([][]string, 0, len(records))
	for _, r := range records {
		m, ok := r.(vectorDoc)
		if v.source == "chroma" {
			m = vectorDoc{"documents": r}
		} else if !ok {
			return fail()
		}
		switch v.source {
		case "qdrant":
			m = object(m, "payload")
		case "elasticsearch", "opensearch":
			m = object(m, "_source")
		}
		var row []string
		for _, k := range v.fields {
			if m[k] == nil {
				continue
			}
			s, ok := m[k].(string)
			if !ok {
				return fail()
			}
			row = append(row, s)
		}
		rows = append(rows, row)
	}
	return rows, next, nil
}
func (v vectorConfig) read(ctx context.Context, o *observer, page vectorPage) (aiobserve.Batch, vectorPage, error) {
	fail := func() (aiobserve.Batch, vectorPage, error) { return aiobserve.Batch{}, vectorPage{}, vectorReadError }
	req, err := v.request(ctx, page)
	if err != nil {
		return fail()
	}
	// The client does not follow redirects or use environment HTTP proxies.
	resp, err := o.client.Do(req)
	if err != nil {
		return fail()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > aiobserve.MaxBytes || resp.Header.Get("Content-Encoding") != "" {
		return fail()
	}
	raw, err := readLimited(resp.Body)
	if err != nil {
		return fail()
	}
	rows, next, err := v.parse(raw, page)
	if err != nil {
		return fail()
	}
	batch, err := aiobserve.KnowledgeSample(v.source, rows, aiobserve.Options{Key: []byte(o.token), InspectContent: o.inspect})
	if err != nil {
		return fail()
	}
	return batch, next, nil
}
func (v vectorConfig) run(ctx context.Context, o *observer, local bool) error {
	v.key = os.Getenv("SCARLET_AI_VECTOR_KEY")
	if err := v.validate(o, local); err != nil {
		return err
	}
	interval := v.interval
	if interval == 0 {
		interval = time.Minute
	}
	var page, next vectorPage
	var pending aiobserve.Batch
	return agentpoll.Run(ctx, interval, v.interval == 0, func(ctx context.Context) error {
		if err := o.preflight(ctx); err != nil {
			return err
		}
		if len(pending.Events) > 0 && time.Since(pending.Events[0].ObservedAt()) > 23*time.Hour {
			log.Print("上轮抽检结果过期，将重新读取当前页")
			pending = aiobserve.Batch{}
		}
		if len(pending.Events) == 0 {
			var err error
			pending, next, err = v.read(ctx, o, page)
			if err != nil {
				return err
			}
		}
		if len(pending.Events) == 0 {
			page = vectorPage{}
			fmt.Println("本页没有文档，未写入观测。")
			return nil
		}
		if err := o.submit(ctx, pending); err != nil {
			return err
		}
		var risks, absent int
		for _, e := range pending.Events {
			if e.Inspection == "absent" {
				absent++
			}
			if e.Signal != "none" {
				risks++
			}
		}
		fmt.Printf("抽检 %d 条，缺少所选文本 %d 条，风险 %d 条。已收到平台回执。\n", len(pending.Events), absent, risks)
		page = next
		pending = aiobserve.Batch{}
		return nil
	}, func(err error) { log.Print(err) })
}
