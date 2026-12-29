package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
)

func (s *server) aidrSignalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+aidrsignal.Path, s.operationsExternal("aidr", s.receiveAIDRSignal))
}

func (s *server) receiveAIDRSignal(w http.ResponseWriter, r *http.Request, digest string) {
	w.Header().Set("Cache-Control", "no-store")
	nonce, ok := gatewayReceiptChallenge(w, r)
	if !ok {
		return
	}
	if nonce == "" || len(r.Header.Values("X-Scarlet-Workspace")) > 0 {
		fail(w, 400, "请提供回执请求标识，工作区由 AIDR 来源令牌确定。")
		return
	}
	var in aidrsignal.Report
	if !readCustomerJSON(w, r, &in, 1024) {
		return
	}
	out, e := s.store.ReceiveAIDRSignal(r.Context(), digest, in)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	confirmGatewayWrite(w, nonce, in.EventRef, out)
}
