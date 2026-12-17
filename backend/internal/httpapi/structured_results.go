package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

// Credentials and protocol metadata must be unambiguous. A machine upload
// never needs a browser session, query parameters or HTTP trailers.
func checkCustomerUpload(w http.ResponseWriter, r *http.Request) bool {
	if len(r.Header.Values("Cookie")) != 0 || len(r.Header.Values("Origin")) != 0 {
		fail(w, http.StatusForbidden, "请通过独立客户节点提交结果。")
		return false
	}
	if r.URL.RawQuery != "" || len(r.Trailer) != 0 || len(r.Header.Values("Trailer")) != 0 {
		fail(w, http.StatusBadRequest, "结果请求不接受附加参数。")
		return false
	}
	for _, name := range []string{"Authorization", "X-Scarlet-Node-Protocol", "X-Scarlet-Workspace", "X-Scarlet-Receipt", aisecurity.GatewayDenialHeader, receipt.GatewayNonceHeader} {
		if len(r.Header.Values(name)) > 1 {
			fail(w, http.StatusBadRequest, "结果请求标头重复。")
			return false
		}
	}
	if len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) > 1 {
		fail(w, http.StatusUnsupportedMediaType, "请指定唯一的结果格式。")
		return false
	}
	typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(params) != 0 && (len(params) != 1 || !strings.EqualFold(params["charset"], "utf-8")) {
		fail(w, 415, "请提交 JSON。")
		return false
	}
	return true
}

func readCustomerJSON(w http.ResponseWriter, r *http.Request, dest any, limit int64) bool {
	return checkCustomerUpload(w, r) && readStrictResultJSON(w, r, dest, limit)
}

// Both machine observations and owner-enrolled baselines must have a single
// interpretation, including nested identities and the compare-and-set revision.
func readStrictResultJSON(w http.ResponseWriter, r *http.Request, dest any, limit int64) bool {
	if len(r.Header.Values("Content-Encoding")) != 0 {
		fail(w, http.StatusUnsupportedMediaType, "请提交未压缩的 JSON 结果。")
		return false
	}
	var raw json.RawMessage
	if !readJSONLimit(w, r, &raw, limit) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) ||
		!uniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))) || d.Decode(dest) != nil {
		fail(w, http.StatusBadRequest, "结果字段无效或重复。")
		return false
	}
	return true
}

func retiredGatewayAuditUpload(w http.ResponseWriter, r *http.Request) {
	fail(w, http.StatusGone, "请使用版本 1 的结构化结果上报接口。")
}
func readResult(w http.ResponseWriter, r *http.Request, v *aisecurity.ResultEnvelope) bool {
	if !checkCustomerUpload(w, r) {
		return false
	}
	if len(r.Header.Values("Content-Encoding")) != 0 {
		fail(w, 415, "请提交未压缩的 JSON 结果。")
		return false
	}
	if r.ContentLength > 8192 {
		fail(w, http.StatusRequestEntityTooLarge, "结果超过大小限制。")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil {
		fail(w, 413, "结果超过大小限制或读取失败。")
		return false
	}
	if !utf8.Valid(raw) || aisecurity.DecodeResultEnvelope(raw, v) != nil {
		fail(w, 400, "结果格式或字段无效。")
		return false
	}
	return true
}
func gatewayReceiptChallenge(w http.ResponseWriter, r *http.Request) (string, bool) {
	values := r.Header.Values(receipt.GatewayNonceHeader)
	if len(values) == 0 {
		return "", true
	}
	if len(values) != 1 || !aisecurity.ValidResultID(values[0]) {
		fail(w, http.StatusBadRequest, "回执请求标识无效。")
		return "", false
	}
	return values[0], true
}

func confirmGatewayWrite(w http.ResponseWriter, nonce, ref string, result any) {
	if nonce != "" {
		w.Header().Set(receipt.GatewayBindingHeader, receipt.GatewayBinding(nonce, ref))
	}
	respond(w, http.StatusOK, result)
}

func (s *server) receiveGatewayResult(w http.ResponseWriter, r *http.Request) {
	slug := r.Header.Get("X-Scarlet-Workspace")
	if slug == "" || len(r.Header.Values("X-Scarlet-Workspace")) != 1 {
		fail(w, 400, "请选择结果所属工作区。")
		return
	}
	ctx, authenticated := s.gatewayMachine(w, r, slug, false)
	if !authenticated {
		return
	}
	nonce, ok := gatewayReceiptChallenge(w, r)
	if !ok {
		return
	}
	var in aisecurity.ResultEnvelope
	if !readResult(w, r, &in) {
		return
	}
	out, err := s.store.ReceiveGatewayResultWithProof(ctx, slug, in, r.Header.Get(aisecurity.GatewayDenialHeader))
	if err != nil {
		gatewayFailure(w, err)
		return
	}
	confirmGatewayWrite(w, nonce, in.Result.EventID, out)
}
func (s *server) getStructuredResults(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	after, limit, err := gatewayPagination(r)
	if err != nil {
		gatewayFailure(w, store.ErrInvalid)
		return
	}
	page, err := s.store.StructuredResults(r.Context(), ws.ID, u.ID, after, limit)
	if err != nil {
		gatewayFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, page)
}

func (s *server) resultRetention(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var days *int
	if r.Method == http.MethodPut {
		var input struct {
			Days int `json:"days"`
		}
		if !readJSONLimit(w, r, &input, 1024) {
			return
		}
		days = &input.Days
	}
	n, err := s.store.ResultRetention(r.Context(), ws.ID, u.ID, days)
	if err != nil {
		gatewayFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, map[string]int{"days": n})
}
