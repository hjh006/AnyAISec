package httpapi

import (
	"errors"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"net/http"
)

const legacyCryptoTransformPath = "/api/v1/runtime/crypto-transforms"
const CryptoTransformPath = legacyCryptoTransformPath + "/results"

func (s *server) cryptoTransformRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+legacyCryptoTransformPath, func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusGone, "请升级转换证据 SDK，提交使用客户密钥派生的链路引用。")
	})
	mux.HandleFunc("POST "+CryptoTransformPath, s.receiveCryptoTransforms)
}
func (s *server) receiveCryptoTransforms(w http.ResponseWriter, r *http.Request) {
	token := runtimeDigest(r.Header.Get("Authorization"))
	if token == "" {
		fail(w, 401, "运行时来源令牌无效。")
		return
	}
	var input store.CryptoTransformInput
	if !readCustomerJSON(w, r, &input, 128<<10) {
		return
	}
	count, e := s.store.RecordCryptoTransforms(r.Context(), token, input)
	if errors.Is(e, store.ErrEvidenceRequired) {
		fail(w, 409, "请先提交同一来源、同一时间范围的链路观察，并核对客户侧引用密钥。")
		return
	}
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, map[string]int{"accepted": count})
}
