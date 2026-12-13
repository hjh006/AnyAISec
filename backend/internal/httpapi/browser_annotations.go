package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) browserAnnotationRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/browser-annotations"
	mux.HandleFunc("GET "+base, s.workspace(false, s.browserAnnotations))
	retired := s.workspace(false, func(w http.ResponseWriter, _ *http.Request, _ store.User, _ store.Workspace) {
		fail(w, http.StatusGone, "请在客户侧提取字段标注，使用结果接口提交页面代号和字段槽号。")
	})
	mux.HandleFunc("POST "+base, retired)
	mux.HandleFunc("POST "+base+"/match", retired)
	mux.HandleFunc("POST "+base+"/results", s.workspace(false, s.createBrowserAnnotation))
	mux.HandleFunc("POST "+base+"/results/match", s.workspace(false, s.matchBrowserAnnotation))
	mux.HandleFunc("GET "+base+"/{id}", s.workspace(false, s.browserAnnotation))
}

// Inspect exact keys before decoding Go structs, whose ordinary JSON decoding
// permits repeated keys and case-insensitive aliases.
func browserResultObject(raw json.RawMessage, keys []string) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool, len(keys))
	for d.More() {
		t, err = d.Token()
		key, ok := t.(string)
		if err != nil || !ok || seen[key] || !slices.Contains(keys, key) {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) {
			return false
		}
		if key == "fields" {
			var fields []json.RawMessage
			if json.Unmarshal(value, &fields) != nil || len(fields) == 0 || len(fields) > 100 {
				return false
			}
			for _, field := range fields {
				if !browserResultObject(field, []string{"slot", "category", "elementKind", "apiFieldSlot"}) {
					return false
				}
			}
		}
	}
	_, err = d.Token()
	return err == nil
}

func browserAnnotationResult(w http.ResponseWriter, r *http.Request) (store.BrowserAnnotationInput, bool) {
	var raw json.RawMessage
	var input store.BrowserAnnotationInput
	if !readJSONLimit(w, r, &raw, 16<<10) {
		return input, false
	}
	if !browserResultObject(raw, []string{"assetId", "pageRef", "scanId", "fields"}) || json.Unmarshal(raw, &input) != nil {
		browserAnnotationFailure(w, store.ErrInvalid)
		return input, false
	}
	return input, true
}

func (s *server) matchBrowserAnnotation(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	input, ok := browserAnnotationResult(w, r)
	if !ok {
		return
	}
	after, limit, e := parseAfterLimit(r, store.BrowserAnnotationMatchLimit)
	if e != nil || after < 0 || limit < 1 || limit > store.BrowserAnnotationMatchLimit {
		fail(w, http.StatusBadRequest, "候选分页参数无效。")
		return
	}
	page, e := s.store.MatchBrowserAnnotation(r.Context(), ws.ID, u.ID, input, after, limit)
	if e != nil {
		browserAnnotationFailure(w, e)
		return
	}
	respond(w, 200, map[string]any{"candidates": page.Candidates, "nextCursor": page.NextCursor, "hasMore": page.HasMore, "coverage": "registered_scan_asset_field_categories", "status": "candidate"})
}
func browserAnnotationFailure(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, store.ErrInvalid):
		fail(w, 400, "请检查页面代号、字段槽号、类别和关联资产，每次可提交 1 至 100 个字段。")
	case errors.Is(e, store.ErrForbidden):
		fail(w, 403, "仅工作区负责人或操作员可保存人工字段标注。")
	default:
		storeFailure(w, e)
	}
}

// The existing reader displays labels. Build those exclusively from safe
// result references, including when only metadata survives for a legacy row.
type browserFieldView struct {
	store.BrowserAnnotationField
	Label       string `json:"label"`
	TargetField string `json:"targetField,omitempty"`
}

type browserPageView struct {
	store.BrowserAnnotationPage
	Title string `json:"title"`
}

type browserAnnotationView struct {
	store.BrowserAnnotation
	AssetName string             `json:"assetName"`
	Actor     string             `json:"actor"`
	Page      browserPageView    `json:"page"`
	Fields    []browserFieldView `json:"fields"`
}

func viewBrowserAnnotation(item store.BrowserAnnotation) browserAnnotationView {
	title := "页面 " + item.Page.PageRef
	if item.Legacy {
		title = fmt.Sprintf("历史标注 #%d", item.ID)
	}
	view := browserAnnotationView{BrowserAnnotation: item, AssetName: fmt.Sprintf("资产 #%d", item.AssetID), Actor: fmt.Sprintf("成员 #%d", item.ActorID), Page: browserPageView{item.Page, title}, Fields: make([]browserFieldView, 0, len(item.Fields))}
	for _, field := range item.Fields {
		v := browserFieldView{BrowserAnnotationField: field, Label: fmt.Sprintf("字段 #%d", field.Slot)}
		if field.APIFieldSlot > 0 {
			v.TargetField = fmt.Sprintf("扫描 #%d · 接口字段 #%d", item.Page.ScanID, field.APIFieldSlot)
		}
		view.Fields = append(view.Fields, v)
	}
	return view
}

func (s *server) browserAnnotations(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	asset, ok := optionalQueryID(w, r, "assetId")
	if !ok {
		return
	}
	before, ok := optionalQueryID(w, r, "before")
	if !ok {
		return
	}
	items, e := s.store.ListBrowserAnnotations(r.Context(), ws.ID, u.ID, asset, before)
	if e != nil {
		browserAnnotationFailure(w, e)
		return
	}
	var next *int64
	if len(items) == 50 {
		next = &items[len(items)-1].ID
	}
	views := make([]browserAnnotationView, 0, len(items))
	for _, item := range items {
		views = append(views, viewBrowserAnnotation(item))
	}
	respond(w, 200, map[string]any{"items": views, "limit": 50, "nextCursor": next})
}
func (s *server) createBrowserAnnotation(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	input, ok := browserAnnotationResult(w, r)
	if !ok {
		return
	}
	item, e := s.store.CreateBrowserAnnotation(r.Context(), ws.ID, u.ID, input)
	if e != nil {
		browserAnnotationFailure(w, e)
		return
	}
	respond(w, 201, item)
}
func (s *server) browserAnnotation(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, ok := discoveryID(w, r)
	if !ok {
		return
	}
	item, e := s.store.GetBrowserAnnotation(r.Context(), ws.ID, u.ID, id)
	if e != nil {
		browserAnnotationFailure(w, e)
		return
	}
	respond(w, 200, viewBrowserAnnotation(item))
}
